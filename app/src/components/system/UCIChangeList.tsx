import { useTranslation } from "react-i18next";
import type { UCIChange } from "../../types";
import { prettifyOption, uciChangeCategoryKey, uciChangeFieldKey } from "../../lib/uciChangeLabels";

/** One UCI change per row: what it is in words, the raw key underneath, and
 *  what the value does.
 *
 *  Shared by the two directions a change can be read from (#1351). The banner
 *  shows what another session already staged; the WAN form shows what a save
 *  is about to write. Same shape, same reading, so the same rows - including
 *  the part that matters most, a credential being named without being shown
 *  (#1397). A second renderer would be a second place to forget that. */
export function UCIChangeList({ changes }: { changes: UCIChange[] }) {
  const { t } = useTranslation();
  return (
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
                  web session's one does not (#1331). A planned change has no
                  source - it is not staged anywhere yet. */}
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
  );
}

function changeKey(c: UCIChange): string {
  const base = c.section ? `${c.config}.${c.section}` : c.config;
  return c.option ? `${base}.${c.option}` : base;
}
