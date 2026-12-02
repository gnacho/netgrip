import type { Board, DriftProbe, EthPort, GuestProbe, IoTProbe, ModeProbe, SystemInfo, WanStatus, WirelessRadio } from "../../types";
import type { HealthScore } from "../../hooks/useHealthScore";

/** Props comunes de las variantes por rol del Resumen (#487). */
export interface OverviewVariantProps {
  board?: Board;
  system?: SystemInfo;
  wan?: WanStatus;
  drift?: DriftProbe;
  onDriftChange: (d: DriftProbe) => void;
  health: HealthScore;
  mode?: ModeProbe;
  wireless?: WirelessRadio[];
  ethports?: EthPort[];
  /** #916: estado de invitados e IoT, pedido en el arranque del Shell para la
   *  fila de identidad del Resumen. */
  iot?: IoTProbe;
  guest?: GuestProbe;
  onNavigate: (page: string, anchor?: string) => void;
}
