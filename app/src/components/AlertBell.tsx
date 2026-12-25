import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Bell, CheckCircle2, TriangleAlert, Wand2, X, XCircle } from "lucide-react";
import { api } from "../api";
import { checkReason } from "../lib/selfTest";
import { settingsFromProfile } from "../lib/usteerSettings";
import type { SelfTestResult } from "../types";
import { useToast } from "./ui";

/**
 * Alertas de la barra superior. Una campana con el número de avisos de salud de
 * la red, sacados del autodiagnóstico que ya existe (internet, wan, dns, ntp).
 *
 * Coste: el autodiagnóstico hace pings y una resolución, así que no se llama en
 * cada render. Se pide al montar y cada cinco minutos, que es un ritmo con el
 * que un corte se ve sin martillear el router. Si la petición falla no se
 * inventa un aviso: la campana se queda como estaba.
 *
 * "Con fallos" es un check que falla de verdad; "sin confirmar" es uno que no
 * se pudo probar, que se lista en ámbar.
 */
type Alert = { key: string; detail: string; text: string; critical: boolean };

// A dismissed alert is remembered by key+detail: the same problem stays hidden
// so it can be cleared, but if the detail changes (a different gateway, a new
// reason) the alert comes back, so silencing one never hides the next.
const DISMISS_KEY = "netgrip.dismissedAlerts";

function loadDismissed(): Record<string, string> {
  try { return JSON.parse(localStorage.getItem(DISMISS_KEY) || "{}"); } catch { return {}; }
}
function alertId(a: Alert): string { return a.key; }

// Where fixing an alert actually happens, when it is not the general health
// page. fleet_roaming's home is the roaming card, not the diagnostics tab.
const ALERT_LINK: Partial<Record<string, string>> = {
  fleet_roaming: "#/mesh",
  address_overlap: "#/lan",
};

export function AlertBell() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<SelfTestResult>();
  const rootRef = useRef<HTMLSpanElement>(null);
  const [dismissed, setDismissed] = useState<Record<string, string>>(() => loadDismissed());
  const [matching, setMatching] = useState(false);

  const load = useCallback(() => {
    api.selftest().then(setResult).catch(() => { /* keep the last known state */ });
  }, []);

  useEffect(() => {
    load();
    const id = setInterval(load, 5 * 60 * 1000);
    return () => clearInterval(id);
  }, [load]);

  // Click outside closes the panel, same as the row menus.
  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const rawAlerts: Alert[] = (result?.checks ?? [])
    // What another fault explains is not a second alert.
    .filter((c) => !c.ok && !c.because)
    .map((c) => ({ key: c.key, detail: c.detail ?? "", text: checkReason(t, c), critical: !c.info }));

  // An alert is hidden only while its detail matches what was dismissed.
  const visible = rawAlerts.filter((a) => dismissed[alertId(a)] !== a.detail);
  const dismissedNow = rawAlerts.filter((a) => dismissed[alertId(a)] === a.detail);
  const alerts = visible;

  const recall = () => {
    setDismissed({});
    try { localStorage.removeItem(DISMISS_KEY); } catch { /* ignore */ }
  };

  // Matches every drifted node to this router in one go, from the alert
  // itself. It asks for a live preflight (not the cache) because it is a
  // deliberate click, not a poll, and the fresh node list is what decides
  // who gets the push; the fleet apply underneath is the same the status
  // card uses, just scoped to all drifted nodes instead of one.
  const matchAll = async () => {
    setMatching(true);
    try {
      const report = await api.fleetUsteerPreflight();
      const local = report.nodes.find((n) => n.local)?.profile;
      const drifted = report.nodes.filter((n) => !n.local && (n.drift?.length ?? 0) > 0);
      if (!local || drifted.length === 0) {
        push({ tone: "ok", text: t("alerts.nothingToMatch") });
        return;
      }
      const res = await api.fleetUsteerApply(drifted.map((n) => n.id), settingsFromProfile(local));
      const failed = res.results.filter((r) => !r.ok).length;
      push({
        tone: failed === 0 ? "ok" : "danger",
        text: failed === 0
          ? t("alerts.matchedAll", { count: drifted.length })
          : t("alerts.matchedSome", { ok: drifted.length - failed, total: drifted.length }),
      });
      load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : t("aps.adoptFailed") });
    } finally {
      setMatching(false);
    }
  };

  const critical = alerts.filter((a) => a.critical).length;
  const warn = alerts.length - critical;
  const status = critical > 0 ? "danger" : warn > 0 ? "warn" : "ok";

  return (
    <span className="relative" ref={rootRef}>
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        title={t("alerts.title")}
        aria-label={t("alerts.title")}
        aria-expanded={open}
        aria-haspopup="true"
        className="relative inline-flex h-9 w-9 items-center justify-center rounded-md text-muted hover:text-text hover:bg-surface-2 ring-focus transition-colors"
      >
        <Bell size={18} />
        {alerts.length > 0 && (
          <span
            className={`absolute right-1 top-1 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] font-semibold leading-none text-white ${critical > 0 ? "bg-danger" : "bg-warn"}`}
            aria-hidden="true"
          >
            {alerts.length}
          </span>
        )}
      </button>

      {open && (
        <>
          <div className="fixed inset-0 z-30" onClick={() => setOpen(false)} aria-hidden="true" />
          <div className="absolute right-0 z-40 mt-1 w-80 max-sm:fixed max-sm:inset-x-3 max-sm:w-auto overflow-hidden rounded-md border border-border bg-surface shadow-elevated">
            <div className="flex items-center justify-between gap-2 border-b border-border/60 px-3 py-2">
              <span className="text-small font-semibold">{t("alerts.title")}</span>
              {result && (
                <span className={`text-caption ${status === "danger" ? "text-danger" : status === "warn" ? "text-warn" : "text-ok"}`}>
                  {status === "ok" ? t("alerts.allGood") : t("alerts.some", { count: alerts.length })}
                </span>
              )}
            </div>

            {!result ? (
              <p className="px-3 py-4 text-small text-muted">{t("alerts.loading")}</p>
            ) : alerts.length === 0 ? (
              <p className="flex items-center gap-2 px-3 py-4 text-small text-muted">
                <CheckCircle2 size={16} className="text-ok" aria-hidden="true" />
                {t("alerts.none")}
              </p>
            ) : (
              <ul className="max-h-72 divide-y divide-border/50 overflow-y-auto">
                {alerts.map((a) => {
                  const link = ALERT_LINK[a.key];
                  // Offering to match every node only makes sense for the
                  // drift case: a node that is down or has usteer stopped
                  // needs fixing there, not a settings push.
                  const canMatchAll = a.key === "fleet_roaming" && !a.critical;
                  return (
                  <li key={a.key} className="flex items-start gap-2 px-3 py-2">
                    {a.critical
                      ? <XCircle size={15} className="mt-0.5 shrink-0 text-danger" aria-hidden="true" />
                      : <TriangleAlert size={15} className="mt-0.5 shrink-0 text-warn" aria-hidden="true" />}
                    <div className="min-w-0 flex-1">
                      <p className="text-small font-medium">{t(`diagnostics.${a.key}`)}</p>
                      {a.text && <p className="break-words text-caption text-muted">{a.text}</p>}
                      {(link || canMatchAll) && (
                        <div className="mt-1 flex flex-wrap items-center gap-2.5">
                          {link && (
                            <a href={link} onClick={() => setOpen(false)}
                              className="text-caption text-accent ring-focus hover:underline">
                              {t("alerts.viewHere")}
                            </a>
                          )}
                          {canMatchAll && (
                            <button
                              type="button"
                              onClick={() => void matchAll()}
                              disabled={matching}
                              className="inline-flex items-center gap-1 text-caption text-accent ring-focus hover:underline disabled:opacity-60"
                            >
                              <Wand2 size={12} aria-hidden="true" />
                              {matching ? t("alerts.matching") : t("alerts.matchAll")}
                            </button>
                          )}
                        </div>
                      )}
                    </div>
                    <button
                      type="button"
                      onClick={() => {
                        const next = { ...dismissed, [alertId(a)]: a.detail };
                        setDismissed(next);
                        try { localStorage.setItem(DISMISS_KEY, JSON.stringify(next)); } catch { /* ignore */ }
                      }}
                      title={t("alerts.dismiss")}
                      aria-label={`${t("alerts.dismiss")}: ${t(`diagnostics.${a.key}`)}`}
                      className="shrink-0 rounded-sm p-0.5 text-muted hover:text-text hover:bg-surface-2 ring-focus"
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  </li>
                  );
                })}
              </ul>
            )}

            {dismissedNow.length > 0 && (
              <button type="button" onClick={recall}
                className="block w-full border-t border-border/60 px-3 py-2 text-left text-caption text-muted hover:bg-surface-2 ring-focus">
                {t("alerts.restore", { count: dismissedNow.length })}
              </button>
            )}

            <a
              href="#/diagnostics"
              onClick={() => setOpen(false)}
              className="block border-t border-border/60 px-3 py-2 text-small text-accent hover:bg-surface-2 ring-focus"
            >
              {t("alerts.openHealth")}
            </a>
          </div>
        </>
      )}
    </span>
  );
}
