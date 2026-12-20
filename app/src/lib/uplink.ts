import type { EthPort } from "../types";
import type { DeviceRole } from "./roleCache";

/**
 * Resuelve el puerto que el Overview muestra como uplink (#1319).
 *
 * En un gateway el uplink ES el puerto WAN: si la WAN está activa se usa ese
 * puerto; si no, se usa el que la placa declara en /etc/board.json (board_wan)
 * aunque esté caído, y si no hay ninguno no se inventa (sin uplink). En un AP
 * o un switch el uplink es un puerto LAN hacia el router, y ahí sí vale la
 * heurística de "puerto activo con dispositivo y más velocidad".
 */
export function resolveUplink(ports: EthPort[] | undefined, role: DeviceRole): EthPort | undefined {
  if (!ports || ports.length === 0) return undefined;
  const activeWan = ports.find((p) => p.wan);
  if (activeWan) return activeWan;
  if (role === "router") {
    // La placa puede declarar un puerto WAN aunque no haya enlace: en un
    // gateway ese es el uplink, y no se adivina desde un LAN con clientes.
    return ports.find((p) => p.board_wan);
  }
  return [...ports]
    .filter((p) => p.up)
    .sort((a, b) =>
      (Number(b.wan) - Number(a.wan)) ||
      (b.devices.length > 0 ? 1 : 0) - (a.devices.length > 0 ? 1 : 0) ||
      b.speed_mbps - a.speed_mbps)[0];
}
