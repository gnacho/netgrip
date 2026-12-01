/**
 * Rol cacheado del equipo (#941). Es el mismo registro que usa useMode
 * (localStorage) y existe para que el idioma pueda nombrar al equipo
 * (router, punto de acceso o switch) incluso antes de que el panel tenga
 * sesión o cuando el backend no responde: justo el caso del aviso
 * "no pudimos hablar con el equipo. Reintentando…".
 */

export type DeviceRole = "router" | "ap" | "switch";

/** Misma clave que useMode: si cambia allí, cambia aquí. */
export const MODE_CACHE_KEY = "netgrip.mode.v1";

/** Rol del último probe, tolerante a datos rotos. Sin rol explícito (probes
 *  antiguos) se deriva de mode, igual que hace Shell. */
export function readCachedRole(): DeviceRole | undefined {
  try {
    const raw = localStorage.getItem(MODE_CACHE_KEY);
    if (!raw) return undefined;
    const v = JSON.parse(raw) as { role?: unknown; mode?: unknown };
    if (v.role === "router" || v.role === "ap" || v.role === "switch") return v.role;
    if (v.mode === "ap") return "ap";
    if (v.mode === "router") return "router";
    return undefined;
  } catch {
    return undefined;
  }
}
