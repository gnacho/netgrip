import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowRight, Check, Circle, DownloadCloud, Loader2, AlertTriangle } from "lucide-react";
import { api } from "../../api";
import { parseChangelog, type ChangelogInline } from "../../lib/changelog";
import type { SelfUpdateCheck, SelfUpdateStatus } from "../../types";
import { Button, Modal } from "../ui";

const STEP_ORDER = ["downloading", "installing", "restarting"] as const;

export function SelfUpdateDialog({ open, onClose, initialCheck }: {
  open: boolean;
  onClose: () => void;
  initialCheck?: SelfUpdateCheck;
}) {
  const { t } = useTranslation();
  const [check, setCheck] = useState<SelfUpdateCheck | undefined>(initialCheck);
  const [status, setStatus] = useState<SelfUpdateStatus>({ phase: "idle", progress: 0 });
  const [ack, setAck] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pollRef = useRef<ReturnType<typeof setInterval> | undefined>(undefined);
  const reloadRef = useRef<ReturnType<typeof setInterval> | undefined>(undefined);

  const active = status.phase === "downloading" || status.phase === "installing" || status.phase === "restarting";

  const clearTimers = useCallback(() => {
    if (pollRef.current) clearInterval(pollRef.current);
    if (reloadRef.current) clearInterval(reloadRef.current);
    pollRef.current = undefined;
    reloadRef.current = undefined;
  }, []);

  // Once the apply finished the binary on disk is a different one, so every
  // piece of state on the page is stale: the version, the check and the Shell
  // ribbon that prompted this dialog. Waiting for the new process and reloading
  // covers both endings, including the race where the restart wins and the poll
  // only ever sees `idle` (#679).
  const reloadWhenBack = useCallback(() => {
    if (reloadRef.current) return;
    reloadRef.current = setInterval(() => {
      api.me().then(() => {
        if (reloadRef.current) clearInterval(reloadRef.current);
        window.location.reload();
      }).catch(() => {});
    }, 2000);
  }, []);

  useEffect(() => {
    if (initialCheck) setCheck(initialCheck);
  }, [initialCheck]);

  useEffect(() => {
    if (!open) {
      clearTimers();
      setError(null);
      setAck(false);
      return;
    }
    setError(null);
    setAck(false);
    if (!check) {
      api.selfUpdateCheck().then(setCheck).catch(() => {});
    }
  }, [open, check, clearTimers]);

  useEffect(() => {
    if (!active) return;
    pollRef.current = setInterval(() => {
      api.selfUpdateStatus().then((s) => {
        setStatus(s);
        if (s.phase === "restarting") {
          // backend ya reinició el servicio: esperamos a que vuelva
          if (pollRef.current) clearInterval(pollRef.current);
          reloadWhenBack();
        } else if (s.phase === "error") {
          if (pollRef.current) clearInterval(pollRef.current);
          setError(s.message || t("selfupdate.failed"));
        } else if (s.phase === "idle") {
          // Terminó con el proceso nuevo ya en marcha: el primer sondeo después
          // del apply puede ver `idle` antes que `restarting`. La versión en
          // disco cambió igualmente, así que se recarga (#679). La fase se queda
          // en `restarting` a propósito: `active` sigue true y el cleanup del
          // efecto no mata el intervalo de recarga.
          if (pollRef.current) clearInterval(pollRef.current);
          setStatus({ phase: "restarting", progress: 100 });
          reloadWhenBack();
        }
      }).catch(() => {});
    }, 800);
    return clearTimers;
  }, [active, clearTimers, reloadWhenBack, t]);

  const apply = async () => {
    setError(null);
    try {
      await api.selfUpdateApply();
      setStatus({ phase: "downloading", progress: 0 });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("selfupdate.failed"));
    }
  };

  const changelog = useMemo(() => parseChangelog(check?.notes ?? ""), [check?.notes]);

  const stepIndex = STEP_ORDER.indexOf(status.phase as typeof STEP_ORDER[number]);

  return (
    <Modal open={open} onClose={() => { if (!active) onClose(); }} xlarge>
      <div className="flex flex-col gap-4 md:flex-1 md:min-h-0">
        <div className="flex items-center gap-2">
          <DownloadCloud size={22} className="text-accent" />
          <h2 className="text-h2 flex-1">{t("selfupdate.dialogTitle")}</h2>
        </div>

        {/* The last update installed a version that is not the one running.
            Shown before anything else: it explains why the panel is still on
            the old version, which otherwise reads as an update that never
            happened (#1274). */}
        {!active && status.unconfirmed && (
          <div className="flex items-start gap-2 rounded-lg border border-warn/40 bg-warn/10 px-3.5 py-3">
            <AlertTriangle size={18} className="mt-0.5 shrink-0 text-warn" />
            <div className="flex min-w-0 flex-col gap-1">
              <p className="text-small text-text">
                {t("selfupdate.unconfirmed", {
                  expected: status.unconfirmed.expected,
                  running: status.unconfirmed.running,
                })}
              </p>
              {status.unconfirmed.recover && (
                <code className="break-all font-mono text-caption text-muted">
                  {status.unconfirmed.recover}
                </code>
              )}
            </div>
          </div>
        )}

        {!active && !error && (
          <>
            <p className="text-body text-muted">{t("selfupdate.dialogDesc")}</p>

            <div className="flex items-center justify-center gap-3 rounded-lg border border-border bg-surface-2 px-4 py-3">
              <span className="font-mono text-small text-muted">{check?.current ?? "—"}</span>
              <ArrowRight size={16} className="text-muted" />
              <span className="font-mono text-small font-semibold text-accent">{check?.latest ?? "—"}</span>
            </div>

            {changelog.length > 0 && (
              <div className="flex flex-col gap-2 md:flex-1 md:min-h-0">
                <p className="text-eyebrow text-faint">{t("selfupdate.changelogTitle")}</p>
                <div className="max-h-44 overflow-y-auto md:max-h-none md:flex-1 rounded-lg border border-border bg-surface-2 px-3.5 py-2.5">
                  <div className="flex flex-col gap-1.5">
                    {changelog.map((block, i) =>
                      block.kind === "heading" ? (
                        <p key={i} className="pt-1 text-small font-semibold text-text first:pt-0">
                          <Inline parts={block.parts} />
                        </p>
                      ) : block.kind === "item" ? (
                        <div key={i} className="flex items-start gap-2 text-small text-muted">
                          <span className="mt-1.5 h-1 w-1 shrink-0 rounded-full bg-text-muted/60" />
                          <span className="min-w-0 break-words">
                            <Inline parts={block.parts} />
                          </span>
                        </div>
                      ) : (
                        <p key={i} className="text-small text-muted">
                          <Inline parts={block.parts} />
                        </p>
                      ),
                    )}
                  </div>
                </div>
              </div>
            )}

            <label className="flex cursor-pointer items-start gap-2.5 rounded-lg bg-warn-soft px-3.5 py-2.5 text-small leading-snug text-warn md:mt-auto">
              <input
                type="checkbox"
                checked={ack}
                onChange={(e) => setAck(e.target.checked)}
                className="mt-0.5 h-4 w-4 accent-warn shrink-0"
              />
              <span>{t("selfupdate.downtimeNotice")}</span>
            </label>
          </>
        )}

        {active && (
          <div className="flex flex-col gap-4" role="status">
            <ul className="flex flex-col gap-2.5">
              {STEP_ORDER.map((s, i) => {
                const done = stepIndex > i;
                const current = stepIndex === i;
                return (
                  <li key={s} className="flex items-center gap-2.5 text-body">
                    {done ? (
                      <Check size={18} className="shrink-0 text-ok" />
                    ) : current ? (
                      <Loader2 size={18} className="shrink-0 animate-spin text-accent" />
                    ) : (
                      <Circle size={18} className="shrink-0 text-muted/40" />
                    )}
                    <span className={done ? "text-muted" : current ? "font-medium text-text" : "text-faint"}>
                      {t(`selfupdate.step${s.charAt(0).toUpperCase() + s.slice(1)}`)}
                    </span>
                  </li>
                );
              })}
            </ul>
            <div className="flex flex-col gap-1.5">
              <div className="w-full bg-border/60 rounded-full h-1.5">
                <div className="bg-accent h-1.5 rounded-full transition-all duration-300" style={{ width: `${status.progress}%` }} />
              </div>
              <div className="flex justify-between text-caption text-muted">
                <span>{t(`selfupdate.step${status.phase.charAt(0).toUpperCase() + status.phase.slice(1)}`)}…</span>
                <span className="font-mono tabular-nums">{status.progress}%</span>
              </div>
            </div>
            <p className="text-center text-caption text-muted">{t("selfupdate.reloadSoon")}</p>
          </div>
        )}

        {error && !active && (
          <div className="flex items-start gap-3 rounded-lg bg-danger/10 px-4 py-3">
            <AlertTriangle size={20} className="shrink-0 text-danger mt-0.5" />
            <div>
              <p className="text-body text-danger">{t("selfupdate.failed")}</p>
              {error && <p className="text-caption text-muted mt-1">{error}</p>}
            </div>
          </div>
        )}

        <div className="flex justify-end gap-2 mt-2 md:mt-auto">
          {!active && !error && (
            <>
              <Button variant="ghost" onClick={onClose}>{t("selfupdate.cancel")}</Button>
              <Button onClick={apply} disabled={!ack}>{t("selfupdate.start")}</Button>
            </>
          )}
          {error && !active && (
            <Button variant="ghost" onClick={onClose}>{t("selfupdate.close")}</Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

/** Draws the inline pieces of one line of release notes (#1883). An image is
 *  a link with its alt text: the dialog is small and the images the notes
 *  carry are the release page's own demos. */
function Inline({ parts }: { parts: ChangelogInline[] }) {
  return (
    <>
      {parts.map((p, i) => {
        switch (p.kind) {
          case "bold":
            return <strong key={i} className="font-semibold text-text"><Inline parts={p.parts} /></strong>;
          case "code":
            return <code key={i} className="font-mono text-caption text-text">{p.text}</code>;
          case "link":
            return (
              <a key={i} href={p.href} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                <Inline parts={p.parts} />
              </a>
            );
          case "image":
            return (
              <a key={i} href={p.href} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                {p.alt || p.href}
              </a>
            );
          default:
            return <span key={i}>{p.text}</span>;
        }
      })}
    </>
  );
}
