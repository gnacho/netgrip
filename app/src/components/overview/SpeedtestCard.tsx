import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Gauge, Pencil } from "lucide-react";
import { api } from "../../api";
import type { SpeedTestConfig, SpeedTestProbe } from "../../types";
import { Banner, Button, Card, Field, Pill, SkeletonRows, Toggle } from "../ui";
import { fmtDate, fmtTime } from "../../lib/format";

/**
 * Velocidad de la línea (#919), en el Resumen.
 *
 * El router es el único que puede medir la línea del operador: el test corre
 * contra los endpoints HTTP de Cloudflare (el mismo runner que NetPulse), sin
 * binarios externos. La tarjeta enseña la línea declarada (proveedor y
 * velocidad contratada), la última medida CON su hora, y el botón para medir
 * ahora. En un AP no hay WAN: lo dice y no ofrece botón.
 */
export function SpeedtestCard({ index = 2, className = "md:col-span-8" }: { index?: number; className?: string }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<SpeedTestProbe>();
  const [draft, setDraft] = useState<SpeedTestConfig>();
  const [saving, setSaving] = useState(false);
  const [starting, setStarting] = useState(false);
  const [actionError, setActionError] = useState<string>();

  const load = useCallback(() => {
    api.speedtest().then(setProbe).catch(() => {});
  }, []);

  useEffect(() => { load(); }, [load]);

  // Mientras mide, se pregunta cada 2 s: la tarjeta enseña en qué fase está.
  useEffect(() => {
    if (!probe?.running) return;
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [probe?.running, load]);

  const run = async () => {
    setStarting(true);
    setActionError(undefined);
    try {
      setProbe(await api.startSpeedtest());
    } catch (e) {
      // 409 = ya hay uno en marcha o no hay WAN: se dice tal cual.
      setActionError(e instanceof Error ? e.message : String(e));
      load();
    } finally {
      setStarting(false);
    }
  };

  const save = async () => {
    if (!draft) return;
    setSaving(true);
    setActionError(undefined);
    try {
      setProbe(await api.speedtestConfig(draft));
      setDraft(undefined);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const cfg = probe?.config;
  const last = probe && probe.finished_at ? probe : undefined;
  const mbps = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));
  const declaredSpeed = cfg && (cfg.down_mbps > 0 || cfg.up_mbps > 0)
    ? `${cfg.down_mbps > 0 ? `${cfg.down_mbps}↓` : "—"} / ${cfg.up_mbps > 0 ? `${cfg.up_mbps}↑` : "—"} Mb/s`
    : t("speedtest.undeclared");

  return (
    <Card index={index} className={className} id="velocidad" title={t("speedtest.title")} icon={Gauge}
      action={!draft && probe?.applicable ? (
        <Button size="sm" variant="secondary" icon={Pencil} onClick={() => setDraft(probe.config)}>
          {t("speedtest.edit")}
        </Button>
      ) : undefined}>
      {!probe ? (
        <SkeletonRows rows={2} />
      ) : !probe.applicable ? (
        <p className="text-small text-muted">{t("speedtest.noWan")}</p>
      ) : draft ? (
        <div className="flex flex-col gap-3">
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field label={t("speedtest.isp")}>
              <input
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 text-body outline-none"
                value={draft.isp}
                maxLength={64}
                placeholder={t("speedtest.ispPlaceholder")}
                onChange={(e) => setDraft({ ...draft, isp: e.target.value })}
              />
            </Field>
            <Field label={t("speedtest.downContracted")}>
              <input
                type="number" min={0} max={100000} step={1}
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 font-mono text-body outline-none"
                value={draft.down_mbps || ""}
                placeholder="0"
                onChange={(e) => setDraft({ ...draft, down_mbps: Number(e.target.value) || 0 })}
              />
            </Field>
            <Field label={t("speedtest.upContracted")}>
              <input
                type="number" min={0} max={100000} step={1}
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 font-mono text-body outline-none"
                value={draft.up_mbps || ""}
                placeholder="0"
                onChange={(e) => setDraft({ ...draft, up_mbps: Number(e.target.value) || 0 })}
              />
            </Field>
            <Field label={t("speedtest.interval")} hint={t("speedtest.intervalHint")}>
              <select
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 text-body outline-none"
                value={draft.interval_hours}
                onChange={(e) => setDraft({ ...draft, interval_hours: Number(e.target.value) })}
              >
                <option value={6}>{t("speedtest.every6h")}</option>
                <option value={12}>{t("speedtest.every12h")}</option>
                <option value={24}>{t("speedtest.every24h")}</option>
                <option value={168}>{t("speedtest.every168h")}</option>
              </select>
            </Field>
          </div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Toggle checked={draft.enabled} label={t("speedtest.periodic")}
              onChange={(v) => setDraft({ ...draft, enabled: v })} />
            <span className="text-small">{t("speedtest.periodic")}</span>
            <span className="text-small text-muted">{t("speedtest.periodicHint", { mb: probe.data_usage_mb })}</span>
            <span className="ml-auto inline-flex items-center gap-2">
              <Button size="sm" variant="ghost" onClick={() => setDraft(undefined)}>{t("common.cancel")}</Button>
              <Button size="sm" loading={saving} onClick={save}>{t("common.save")}</Button>
            </span>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {/* Línea declarada y programación, en una fila. */}
          <div className="flex flex-wrap items-baseline gap-x-8 gap-y-2">
            <div>
              <p className="text-eyebrow text-faint">{t("speedtest.isp")}</p>
              <p className="text-body">{cfg?.isp || t("speedtest.undeclared")}</p>
            </div>
            <div>
              <p className="text-eyebrow text-faint">{t("speedtest.contracted")}</p>
              <p className="text-body font-mono">{declaredSpeed}</p>
            </div>
            <div>
              <p className="text-eyebrow text-faint">{t("speedtest.next")}</p>
              <p className="text-body">
                {!cfg?.enabled
                  ? t("speedtest.periodicOff")
                  : probe.next_run
                    ? `${fmtDate(probe.next_run)}`
                    : t("speedtest.never")}
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3 border-t border-border pt-3">
            <div className="min-w-0">
              <p className="mb-1 flex flex-wrap items-center gap-2 text-eyebrow text-faint">
                {t("speedtest.last")}
                {last && (
                  <Pill tone={probe.state === "error" ? "warn" : "ok"}>
                    {fmtDate(last.finished_at!)}{" "}
                    {t(last.origin === "scheduled" ? "speedtest.bySchedule" : "speedtest.byHand")}
                  </Pill>
                )}
              </p>
              {last ? (
                <p className="flex flex-wrap items-center gap-x-5 gap-y-1">
                  <span className="inline-flex items-center gap-1.5">
                    <ArrowDown size={16} aria-hidden="true" className="text-ok" />
                    <span className="stat-md">{mbps(last.down_mbps)}</span>
                    <span className="text-small text-muted">Mb/s</span>
                  </span>
                  <span className="inline-flex items-center gap-1.5">
                    <ArrowUp size={16} aria-hidden="true" className="text-accent" />
                    <span className="stat-md">{mbps(last.up_mbps)}</span>
                    <span className="text-small text-muted">Mb/s</span>
                  </span>
                  {last.ping_ms ? (
                    <span className="text-small text-muted">{t("speedtest.ping")} {last.ping_ms.toFixed(1)} ms</span>
                  ) : null}
                </p>
              ) : (
                <p className="text-body text-muted">{t("speedtest.never")}</p>
              )}
              {probe.running && (
                <p className="mt-1 text-small text-muted" role="status">
                  {probe.phase === "upload" ? t("speedtest.uploading") : t("speedtest.downloading")}
                </p>
              )}
            </div>
            <div className="flex flex-col items-end gap-1">
              <Button size="sm" icon={Gauge} loading={starting || probe.running}
                disabled={starting || probe.running} onClick={run}>
                {probe.running ? t("speedtest.running") : t("speedtest.runNow")}
              </Button>
              <span className="text-caption text-faint">{t("speedtest.dataCost", { mb: probe.data_usage_mb })}</span>
            </div>
          </div>

          {probe.state === "error" && probe.last_error && (
            <Banner tone="danger">
              {last
                ? t("speedtest.failedKeepsLast", { time: fmtTime(probe.last_error_at ?? 0), error: probe.last_error })
                : t("speedtest.failedNoNumber", { error: probe.last_error })}
            </Banner>
          )}
          {actionError && <Banner tone="danger">{actionError}</Banner>}
        </div>
      )}
    </Card>
  );
}
