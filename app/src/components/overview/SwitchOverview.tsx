import { DriftSection, HealthHero, LiveTrafficCard, ResourcesCard } from "./cards";
import { VlansCard } from "./VlansCard";
import { StpStatusCard } from "./StpStatusCard";
import { EthPortsCard } from "../ports/EthPortsCard";
import { PortStatsCard } from "../ports/PortStatsCard";
import type { OverviewVariantProps } from "./props";

/**
 * Resumen modo switch (#487, mockup de rediseño): arriba la salud y el
 * uplink; el protagonista es el chasis de bocas a ancho completo, seguido
 * de las VLANs que atraviesan el equipo, el estado STP y el tráfico por
 * boca. Sin tarjetas de gateway (Internet/WAN, Wi-Fi): no las gestiona. Los
 * recursos sí: la sonda lee el sistema local y un switch también se queda sin
 * memoria o sin overlay (#1111).
 */
export function SwitchOverview(props: OverviewVariantProps) {
  const { board, system, health, ethports, drift, onDriftChange, onNavigate } = props;
  return (
    <>
      <HealthHero health={health} board={board} system={system} onNavigate={onNavigate}
        ports={ethports} ap={false} role="switch" />
      <LiveTrafficCard />
      <ResourcesCard system={system} onNavigate={onNavigate} />
      {/* El protagonista del switch: el chasis de bocas, a ancho completo. */}
      <EthPortsCard ports={ethports} index={3} className="md:col-span-12" />
      {/* Qué redes separadas pasan por el chasis y quién vigila los bucles. */}
      <VlansCard index={4} />
      <StpStatusCard index={4} />
      {/* Tráfico por boca en vivo (probe portstats ya existente). */}
      <div className="md:col-span-12">
        <PortStatsCard />
      </div>
      {/* Un switch guarda VLANs y puertos que conviene poder restaurar (#1167). */}
      <DriftSection drift={drift} onChange={onDriftChange} />
    </>
  );
}
