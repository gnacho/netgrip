import {
  ClientsCard, DriftSection, HealthHero, InternetCard, LiveTrafficCard, ResourcesCard,
} from "./cards";
import { EthPortsCard } from "../ports/EthPortsCard";
import { SpeedtestCard } from "./SpeedtestCard";
import type { OverviewVariantProps } from "./props";

/**
 * Resumen modo gateway (#487, mockup de rediseño): arriba la salud y la
 * conexión a Internet; después el tráfico en vivo, los recursos, un
 * mini-chasis con el cableado del equipo y, al final, dispositivos y
 * configuración protegida. Es la variante más completa: la puerta de enlace
 * es la que más superficie gestiona.
 */
export function GatewayOverview(props: OverviewVariantProps) {
  const { board, system, wan, drift, onDriftChange, health, mode, ethports, wireless, iot, guest, onNavigate } = props;
  return (
    <>
      {/* #916: el gateway también pasa sus radios y el estado de invitados e
          IoT: la fila de identidad los necesita y antes no llegaban.
          #918: y sus bocas, para que la columna de uplink salga igual que en
          el AP. Las tres columnas son la forma acordada. */}
      <HealthHero health={health} board={board} system={system} onNavigate={onNavigate}
        wireless={wireless} ports={ethports} iot={iot} guest={guest} role="router" />
      {/* El enlace y su tráfico en vivo, cada uno a todo el ancho (#598). */}
      <InternetCard wan={wan} mode={mode} />
      {/* La línea declarada y su última medida (#919): proveedor, velocidad
          contratada y botón para medir ahora desde el propio router. */}
      <SpeedtestCard index={2} />
      <LiveTrafficCard />
      {/* CPU, memoria y almacenamiento comparten tarjeta (#601). */}
      <ResourcesCard system={system} />
      {/* Las bocas usan el mismo modelo que el Resumen de AP (#602). */}
      <EthPortsCard ports={ethports} index={3} />
      <ClientsCard onNavigate={onNavigate} wireless={wireless} />
      <DriftSection drift={drift} onChange={onDriftChange} />
    </>
  );
}
