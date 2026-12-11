import type { ReactNode } from "react";
import { HelpTip } from "../ui";

/**
 * ServiceRow (#260): estado "no instalado" de un servicio en UNA sola fila —
 * icono + título a la izquierda y el CTA de instalar a la derecha — en vez de
 * la EmptyState apilada que ocupa toda la card.
 *
 * El detalle va en el chip (i) y no en una línea bajo el título: el título ya
 * dice que falta, y repetirlo debajo solo hacía la fila más alta.
 */
export function ServiceRow({ icon, title, help, action }: {
  icon?: ReactNode;
  title: string;
  /** Texto del chip: qué implica instalarlo. */
  help?: { title: string; body: string };
  action?: ReactNode;
}) {
  return (
    <div className="flex items-center gap-3 py-1">
      {icon && <span className="shrink-0 text-faint" aria-hidden="true">{icon}</span>}
      <div className="min-w-0 flex-1">
        <p className="flex items-center gap-1.5 text-body font-semibold">
          <span className="truncate">{title}</span>
          {help && <HelpTip title={help.title} body={help.body} />}
        </p>
      </div>
      {action && <span className="shrink-0">{action}</span>}
    </div>
  );
}
