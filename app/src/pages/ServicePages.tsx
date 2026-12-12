import { useEffect, useState } from "react";
import { api } from "../api";
import type { DDNSProbe, FwdProbe, OVPNProbe, SQMProbe, TSProbe, WGProbe } from "../types";
import { WireguardCard } from "../components/services/WireguardCard";
import { OpenvpnCard } from "../components/services/OpenvpnCard";
import { TailscaleCard } from "../components/services/TailscaleCard";
import { DdnsCard } from "../components/services/DdnsCard";
import { SqmCard } from "../components/services/SqmCard";
import { NlbwmonCard } from "../components/services/NlbwmonCard";
import { LanServicesCard } from "../components/services/LanServicesCard";
import { PortForwardCard } from "../components/ports/PortForwardCard";

/**
 * Secciones de Servicios desglosadas como entradas propias del menú (#691).
 * Eran grupos dentro de una única página; el menú ahora las nombra una a una
 * y cada una abre solo sus tarjetas.
 */

export function WireguardPage({ wg, onWgChange }: { wg: WGProbe | undefined; onWgChange: (p: WGProbe) => void }) {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <WireguardCard probe={wg} onChange={onWgChange} index={0} />
    </div>
  );
}

export function OpenvpnPage({ ovpn, onOvpnChange }: { ovpn: OVPNProbe | undefined; onOvpnChange: (p: OVPNProbe) => void }) {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <OpenvpnCard probe={ovpn} onChange={onOvpnChange} index={0} />
    </div>
  );
}

export function TailscalePage({ ts, onTsChange }: { ts: TSProbe | undefined; onTsChange: (p: TSProbe) => void }) {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <TailscaleCard probe={ts} onChange={onTsChange} index={0} />
    </div>
  );
}

export function QualityPage({ sqm, onSqmChange }: {
  sqm: SQMProbe | undefined;
  onSqmChange: (p: SQMProbe) => void;
}) {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <SqmCard probe={sqm} onChange={onSqmChange} index={0} />
      <NlbwmonCard index={1} />
    </div>
  );
}

export function DdnsPage({ ddns, onDdnsChange }: {
  ddns: DDNSProbe | undefined;
  onDdnsChange: (p: DDNSProbe) => void;
}) {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <DdnsCard probe={ddns} onChange={onDdnsChange} index={0} />
    </div>
  );
}

export function LanServicesPage() {
  const [fwd, setFwd] = useState<FwdProbe>();
  useEffect(() => { api.portforward().then(setFwd).catch(() => {}); }, []);
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <LanServicesCard />
      {/* La tarjeta de puertos abiertos a Internet vive aquí (#782): antes
          estaba en Internet y esta página tenía una lista resumida de lo
          mismo, con menos funciones. Una sola tarjeta, en un solo sitio. */}
      <div id="page-forwards"><PortForwardCard probe={fwd} onChange={setFwd} /></div>
    </div>
  );
}
