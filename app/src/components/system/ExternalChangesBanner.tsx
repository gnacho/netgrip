import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { FilePenLine } from "lucide-react";
import { api } from "../../api";
import type { UCIChange, UCIChangesProbe } from "../../types";
import { prettifyOption, uciChangeCategoryKey, uciChangeFieldKey } from "../../lib/uciChangeLabels";
import { Banner, Button, Modal } from "../ui";

/** Pending UCI changes left by another session (LuCI, a shell, another
 *  admin). NetGrip commits only the config it writes, so anything listed here
 *  would be committed along the next write of that same config. The banner
 *  says so before it happens, and the dialog shows old value against staged
 *  value. Read only: discarding someone else's staged work is not a decision
 *  a status banner should take. */
export function ExternalChangesBanner() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<UCIChangesProbe>();
  const [open, setOpen] = useState(false);

  const load = useCallback(() => {
    api.uciChanges().then(setProbe).catch(() => { /* sin sesión o sin uci: sin banner */ });
  }, []);

  useEffect(() => {
    load();
    // Slow on purpose: this is a cross-session warning, not live data, and
    // every probe forks uci. Refresh on focus covers coming back from LuCI.
    const id = window.setInterval(load, 5 * 60 * 1000);
    const onVisible = () => { if (!document.hidden) load(); };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);

  const changes = probe?.changes ?? [];
  if (!probe || probe.read_error || changes.length === 0) return null;

  const count = changes.length;
  const configs = probe.configs.join(", ");

  return (
    <>
      <Banner
        tone="warn"
        icon={FilePenLine}
        className="mb-4"
        action={
          <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>
            {t("uciChanges.review")}
          </Button>
        }
      >
        {t("uciChanges.banner", { count, configs })}
      </Banner>

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("uciChanges.title")}
        footer={
          <div className="flex items-center justify-end gap-2 w-full">
            <Button variant="secondary" size="sm" onClick={() => { load(); setOpen(false); }}>
              {t("common.close")}
            </Button>
          </div>
        }
      >
        <p className="text-small text-muted mb-3">{t("uciChanges.hint")}</p>
        <ul className="flex flex-col gap-1.5">
          {changes.map((c, i) => {
            const categoryKey = uciChangeCategoryKey(c.config, c.section_type);
            const fieldKey = uciChangeFieldKey(c.option);
            const field = fieldKey ? t(fieldKey) : c.option ? prettifyOption(c.option) : undefined;
            return (
            <li key={`${c.config}.${c.section}.${c.option}.${i}`}
              className="rounded-md bg-surface-2/60 px-2.5 py-2">
              <div className="text-caption text-text">
                {categoryKey ? t(categoryKey) : t("uciChanges.category.fallback", { config: c.config })}
                {field && <span className="text-muted">{" · "}{field}</span>}
              </div>
              <div className="font-mono text-faint text-[11px] break-all">
                {changeKey(c)}
              </div>
              <div className="mt-1 flex flex-wrap items-center gap-1.5 text-caption">
                <span className="rounded bg-warn-soft px-1.5 py-0.5 text-warn">
                  {t(`uciChanges.action.${c.action}`)}
                </span>
                {/* Where it is staged decides what happens next: a shell's
                    delta travels along NetGrip's next save of that config, a
                    web session's one does not (#1331). */}
                {c.source && (
                  <span className="text-faint">
                    {t(c.source === "session" ? "uciChanges.fromSession" : "uciChanges.fromCli")}
                  </span>
                )}
                {/* Una credencial se dice, no se enseña: el servidor no manda
                    su valor y aqui no hay nada que ocultar a medias (#1397). */}
                {c.secret ? (
                  <span className="text-muted">
                    {c.action === "delete" ? t("uciChanges.secretRemoved") : t("uciChanges.secretChanged")}
                  </span>
                ) : c.action === "delete" ? (
                  <span className="text-muted">{t("uciChanges.willRemove", { value: c.current || "…" })}</span>
                ) : c.staged ? (
                  <span className="text-muted">
                    {c.current
                      ? t("uciChanges.beforeAfter", { before: c.current, after: c.staged })
                      : t("uciChanges.willSet", { value: c.staged })}
                  </span>
                ) : null}
              </div>
            </li>
            );
          })}
        </ul>
        {probe.truncated && (
          <p className="mt-3 text-caption text-warn">{t("uciChanges.truncated")}</p>
        )}
      </Modal>
    </>
  );
}

function changeKey(c: UCIChange): string {
  const base = c.section ? `${c.config}.${c.section}` : c.config;
  return c.option ? `${base}.${c.option}` : base;
}
