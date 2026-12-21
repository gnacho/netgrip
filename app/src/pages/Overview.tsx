import { useMode } from "../hooks/useMode";
import type { Board, DriftProbe, EthPort, GuestProbe, IoTProbe, ModeProbe, SystemInfo, WanStatus, WirelessRadio } from "../types";
import type { HealthScore } from "../hooks/useHealthScore";
import {
  ClientsCard, DriftSection, HealthHero, LiveTrafficCard, ResourcesCard, UplinkCard,
} from "../components/overview/cards";
import { GatewayOverview } from "../components/overview/GatewayOverview";
import { ApOverview } from "../components/overview/ApOverview";
import { SwitchOverview } from "../components/overview/SwitchOverview";

/**
 * Resumen (#487): composición distinta según el rol del equipo, como en el
 * mockup de rediseño - el gateway ve arriba su salud e Internet, el AP sus
 * radios y clientes, y el switch su chasis de bocas. Hasta que useMode no
 * confirma el rol (hidrata desde caché, #484) se pinta el layout genérico
 * histórico, sin parpadeo entre composiciones.
 */
export function Overview({ board, system, wan, drift, onDriftChange, isSwitch, health, mode, wireless, ethports, iot, guest, onNavigate }: {
  board?: Board;
  system?: SystemInfo;
  wan?: WanStatus;
  drift?: DriftProbe;
  onDriftChange: (d: DriftProbe) => void;
  isSwitch: boolean;
  health: HealthScore;
  mode?: ModeProbe;
  wireless?: WirelessRadio[];
  ethports?: EthPort[];
  /** #916: la fila de identidad del héroe también dice el estado de la WiFi
   *  principal, de la red IoT y de la de invitados. */
  iot?: IoTProbe;
  guest?: GuestProbe;
  onNavigate: (page: string) => void;
}) {
  const { mode: probe, modeReady } = useMode();
  const role = probe?.role ?? (probe?.mode === "ap" ? "ap" : "router");

  const props = {
    board, system, wan, drift, onDriftChange, health, mode, wireless, ethports, iot, guest, onNavigate,
  };

  // Layout genérico (el histórico) mientras el rol no es fiable todavía.
  if (!modeReady) {
    return (
      <div className="flex flex-col gap-[var(--card-gap)]">
        <HealthHero health={health} board={board} system={system} onNavigate={onNavigate}
          wireless={wireless} iot={iot} guest={guest}
          role={isSwitch ? "switch" : "router"} />
        {/* El enlace (datos y velocidad) y su tráfico en vivo, cada uno a
            todo el ancho (#598, #927). */}
        {!isSwitch && <UplinkCard wan={wan} mode={mode} />}
        <LiveTrafficCard />
        {/* CPU, memoria y almacenamiento comparten tarjeta (#601). */}
        <ResourcesCard system={system} onNavigate={onNavigate} />
        {/* El consumo (quién gasta más) vive en la página Consumo (#385) y el
            chasis de puertos en Puertos ethernet (#384). */}
        <ClientsCard onNavigate={onNavigate} wireless={wireless} />
        <DriftSection drift={drift} onChange={onDriftChange} />
      </div>
    );
  }

  const Variant = role === "switch" ? SwitchOverview : role === "ap" ? ApOverview : GatewayOverview;
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <Variant {...props} />
    </div>
  );
}
