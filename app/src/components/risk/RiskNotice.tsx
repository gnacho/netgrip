import { useTranslation } from "react-i18next";
import { ArrowUpRight, TriangleAlert } from "lucide-react";

/** Lo que el servidor ha calculado del cambio (#1158): avisos concretos y la
 *  dirección nueva, para que el diálogo no diga solo "dejará de responder". */
const CODES = [
  "address_moves",
  "leaves_subnet",
  "same_subnet",
  "mask_change",
  "dhcp_outside",
  "ap_dhcp",
  "dnsmasq_off",
  "firewall_off",
  "wan_becomes_lan",
  "lan_static_restored",
] as const;

export function RiskNotice({ warnings, newUrl }: { warnings: string[]; newUrl?: string }) {
  const { t } = useTranslation();
  const known = CODES.filter((c) => warnings.includes(c));
  if (known.length === 0 && !newUrl) return null;
  return (
    <div className="mt-3 flex flex-col gap-2 text-small">
      {known.length > 0 && (
        <ul className="flex flex-col gap-1">
          {known.map((code) => (
            <li key={code} className="flex items-start gap-2 text-muted">
              <TriangleAlert size={14} className="mt-0.5 shrink-0 text-warn" aria-hidden="true" />
              <span>{t(`risk.${code}`)}</span>
            </li>
          ))}
        </ul>
      )}
      {newUrl && (
        <a
          href={newUrl}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 font-mono text-xs text-accent hover:underline"
        >
          {newUrl}
          <ArrowUpRight size={12} aria-hidden="true" />
        </a>
      )}
    </div>
  );
}
