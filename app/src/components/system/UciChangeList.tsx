import { useTranslation } from "react-i18next";
import type { UCIChange } from "../../types";
import { prettifyOption, uciChangeCategoryKey, uciChangeFieldKey } from "../../lib/uciChangeLabels";

/** Una lista de cambios de UCI, opcion a opcion, con el valor de ahora al lado
 *  del que quedaria y los borrados marcados.
 *
 *  La leen dos sitios que apuntan en direcciones opuestas: el aviso de cambios
 *  de otra sesion, que describe lo que YA esta puesto a la espera, y la vista
 *  previa de un formulario, que describe lo que ESTA A PUNTO de escribirse
 *  (#1351). Un solo componente porque lo que se lee es lo mismo - "esta opcion
 *  pasaria de esto a esto" - y porque una credencial se oculta igual en los
 *  dos: si cada sitio se pintara aparte, taparla en uno y olvidarla en el otro
 *  es cuestion de tiempo.
 *
 *  `origin` es lo unico que cambia: de donde vienen los cambios solo importa
 *  cuando no los ha hecho esta sesion. */
export function UciChangeList({ changes, origin = false }: { changes: UCIChange[]; origin?: boolean }) {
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
                  web session's one does not (#1331). */}
              {origin && c.source && (
                <span className="text-faint">
                  {c.source === "session" ? t("uciChanges.fromSession") : t("uciChanges.fromCli")}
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
