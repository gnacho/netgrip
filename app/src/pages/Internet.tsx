import { useEffect, useState } from "react";
import { api } from "../api";
import type { DNSConfig, IPv6Probe, MultiWanProbe } from "../types";
import { WanPage } from "./Wan";
import { Ipv6Card } from "../components/services/Ipv6Card";
import { DnsCard } from "../components/lan/DnsCard";

/**
 * Internet (#487): la pantalla de salida a Internet para la puerta de enlace.
 * Todo lo de la línea y del nombre: la WAN con su multiWAN, IPv6 y el DNS del
 * router. El tráfico por aplicación (DPI) se fue a Tráfico y calidad, donde
 * están las vistas de lo que pasa por la línea.
 */
export function InternetPage({ mwan, onMwanChange }: {
  mwan?: MultiWanProbe;
  onMwanChange: (p: MultiWanProbe) => void;
}) {
  const [ipv6, setIpv6] = useState<IPv6Probe>();
  const [dns, setDns] = useState<DNSConfig>();

  useEffect(() => {
    api.ipv6().then(setIpv6).catch(() => {});
    api.dns().then(setDns).catch(() => {});
  }, []);

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {/* La tarjeta de modo del dispositivo no se repite aquí: ya vive en
          Sistema. */}
      {/* Cada bloque lleva id para que las tarjetas de otras páginas puedan
          enlazar a su sección concreta (#628). */}
      <div id="page-wan"><WanPage mwan={mwan} onMwanChange={onMwanChange} hideMode /></div>
      {ipv6 && <Ipv6Card probe={ipv6} onChange={setIpv6} index={5} />}
      {/* DNS del router solo cuando AdGuard Home no lleva el DNS: con AdGuard
          activo estos ajustes no se aplican y su tarjeta vive en Seguridad. */}
      {dns && !dns.adguard_active && <DnsCard index={6} />}
    </div>
  );
}
