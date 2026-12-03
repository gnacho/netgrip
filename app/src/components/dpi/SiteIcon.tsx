import { useState } from "react";
import { AppIcon, brandSlug } from "./appIcons";

/**
 * Icono de un sitio (#1010). Orden: la marca ya incrustada en `appIcons`
 * (simple-icons, sin llamadas de red), si no el favicon del propio sitio
 * (el navegador lo pide con `no-referrer`, nunca un servicio de terceros) y
 * si falla, la inicial del dominio en una casilla neutra.
 */
export function SiteIcon({ domain, size = 16 }: { domain: string; size?: number }) {
  const [failed, setFailed] = useState(false);
  const host = domain.replace(/^www\./, "");
  const labels = host.split(".");
  const registrable = labels.length >= 2 ? labels[labels.length - 2] : host;
  const slug = brandSlug(registrable) || brandSlug(host) || brandSlug(labels[0] ?? "");
  if (slug) return <AppIcon name={slug} size={size} />;
  if (!failed) {
    return (
      <img
        src={`https://${domain}/favicon.ico`}
        width={size}
        height={size}
        alt=""
        loading="lazy"
        referrerPolicy="no-referrer"
        onError={() => setFailed(true)}
        className="shrink-0 rounded-[3px]"
      />
    );
  }
  return (
    <span
      aria-hidden="true"
      className="inline-flex shrink-0 items-center justify-center rounded-[3px] bg-surface-2 text-[10px] font-semibold uppercase text-muted"
      style={{ width: size, height: size }}
    >
      {registrable.slice(0, 1) || "?"}
    </span>
  );
}
