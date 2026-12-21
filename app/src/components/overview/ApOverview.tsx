import { ClientsCard, DriftSection, HealthHero, LiveTrafficCard, ResourcesCard } from "./cards";
import { EthPortsCard } from "../ports/EthPortsCard";
import { SpeedtestCard } from "./SpeedtestCard";
import type { OverviewVariantProps } from "./props";

/**
 * Resumen modo punto de acceso (#487, mockup de rediseño): arriba la salud
 * y el uplink hacia el router; después el tráfico que mueve y, lo que de
 * verdad gestiona un AP, sus radios, sus bocas (#500: la página Puertos
 * desaparece en APs y su detalle vive aquí) y sus clientes. Sin tarjetas
 * de gateway (Internet/WAN, dnsmasq) ni de switch (VLANs, STP).
 */
export function ApOverview(props: OverviewVariantProps) {
  const { board, system, health, wireless, ethports, iot, guest, drift, onDriftChange, onNavigate } = props;
  return (
    <>
      <HealthHero health={health} board={board} system={system} onNavigate={onNavigate}
        wireless={wireless} ports={ethports} iot={iot} guest={guest} ap role="ap" />
      <LiveTrafficCard />
      {/* CPU, memoria y disco: un AP también es una caja Linux y se satura
          por su cuenta (#1111). */}
      <ResourcesCard system={system} onNavigate={onNavigate} />
      {/* Lo que gestiona un AP: sus bocas y clientes asociados. */}
      <EthPortsCard ports={ethports} />
      <ClientsCard onNavigate={onNavigate} wireless={wireless} role="ap" className="md:col-span-7" />
      {/* Sin WAN no hay línea que medir: la tarjeta lo dice y no ofrece botón
          (#919). */}
      <SpeedtestCard index={4} className="md:col-span-5" />
      {/* Un AP también tiene configuración que perder: una mala red o un
          cambio de Wi-Fi deja el equipo fuera de alcance (#1167). */}
      <DriftSection drift={drift} onChange={onDriftChange} />
    </>
  );
}
