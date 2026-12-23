// Actualizar equipos de la flota de verdad (#1477).
//
// Pedir a un nodo que se actualice solo dispara su autoactualización: el POST
// vuelve en cuanto el nodo acepta, antes de descargar nada. La página marcaba
// el nodo como actualizado en ese instante, así que un fallo posterior nunca
// se veía. Aquí "hecho" significa que el nodo ha vuelto a responder con la
// versión nueva.
//
// El lote va de uno en uno y se para en el primer fallo: si un nodo no vuelve,
// no se toca el siguiente. El gateway, que es este router y el que sirve la
// página, no está en la lista y el lote no lo toca nunca: se ofrece al final,
// desde su propia página de actualizaciones.

import type { FleetNodeStatus } from "../types";

export type FleetBatchState = "pending" | "updating" | "waiting" | "done" | "failed" | "skipped";

export interface FleetBatchRow {
  id: string;
  name: string;
  from: string;
  to: string;
  state: FleetBatchState;
  error?: string;
}

export interface FleetBatchDeps {
  trigger: (id: string) => Promise<unknown>;
  check: (id: string) => Promise<FleetNodeStatus>;
  sleep: (ms: number) => Promise<void>;
  now: () => number;
  /** Se llama con la lista completa cada vez que cambia una fila. */
  onRows?: (rows: FleetBatchRow[]) => void;
}

export interface FleetBatchTiming {
  intervalMs: number;
  timeoutMs: number;
}

/** Un nodo tarda en descargar ~5 MB, verificar la firma y reiniciar el panel:
 *  medio minuto en un AP normal. Cinco minutos cubren un enlace lento. */
export const DEFAULT_TIMING: FleetBatchTiming = { intervalMs: 8_000, timeoutMs: 300_000 };

/** Versión sin la "v" del tag. Los nodos la dan sin ella y la comprobación de
 *  actualizaciones del propio router con ella: pintar "v" + latest daba
 *  "vv0.92.3" en el aviso del gateway. */
export const bareVersion = (v: string | undefined) => (v ?? "").trim().replace(/^v/i, "");
const bare = bareVersion;

/** Nodos que el lote actualizaría, en el orden de la lista. Uno sin respuesta
 *  no entra: no se puede saber qué versión tiene ni comprobar que vuelve. */
export function pendingUpdates(nodes: readonly FleetNodeStatus[]): FleetNodeStatus[] {
  return nodes.filter((n) => n.reachable && n.update_available && bare(n.latest_version) !== "");
}

/** ¿El nodo ha llegado a la versión pedida? También vale si ya no tiene nada
 *  pendiente y su versión cambió: puede haber salido otra release entre medias. */
export function reachedVersion(status: FleetNodeStatus, from: string, to: string): boolean {
  if (!status.reachable) return false;
  const now = bare(status.current_version);
  if (now === "") return false;
  if (now === bare(to)) return true;
  return !status.update_available && now !== bare(from);
}

/** Espera a que el nodo vuelva con la versión nueva. Mientras reinicia no
 *  responde, y eso no es un fallo: solo lo es agotar el tiempo. */
export async function waitForVersion(
  id: string, from: string, to: string, deps: FleetBatchDeps, timing: FleetBatchTiming = DEFAULT_TIMING,
): Promise<{ ok: true; status: FleetNodeStatus } | { ok: false; error: string }> {
  const deadline = deps.now() + timing.timeoutMs;
  let last: string;
  for (;;) {
    await deps.sleep(timing.intervalMs);
    try {
      const status = await deps.check(id);
      if (reachedVersion(status, from, to)) return { ok: true, status };
      last = status.reachable ? `v${bare(status.current_version)}` : (status.error ?? "");
    } catch (e) {
      last = e instanceof Error ? e.message : String(e);
    }
    if (deps.now() >= deadline) {
      return { ok: false, error: last ? `timeout (${last})` : "timeout" };
    }
  }
}

/** Actualiza los nodos de uno en uno, en el orden dado, y se para en el primer
 *  fallo: los que quedan pasan a "skipped" sin tocarse. */
export async function runFleetUpdateBatch(
  nodes: readonly FleetNodeStatus[], deps: FleetBatchDeps, timing: FleetBatchTiming = DEFAULT_TIMING,
): Promise<FleetBatchRow[]> {
  const rows: FleetBatchRow[] = nodes.map((n) => ({
    id: n.id, name: n.name, from: bare(n.current_version), to: bare(n.latest_version), state: "pending",
  }));
  const set = (i: number, patch: Partial<FleetBatchRow>) => {
    rows[i] = { ...rows[i], ...patch };
    deps.onRows?.(rows.slice());
  };
  deps.onRows?.(rows.slice());

  for (let i = 0; i < rows.length; i++) {
    set(i, { state: "updating" });
    try {
      await deps.trigger(rows[i].id);
    } catch (e) {
      set(i, { state: "failed", error: e instanceof Error ? e.message : String(e) });
      skipRest(i);
      break;
    }
    set(i, { state: "waiting" });
    const res = await waitForVersion(rows[i].id, rows[i].from, rows[i].to, deps, timing);
    if (!res.ok) {
      set(i, { state: "failed", error: res.error });
      skipRest(i);
      break;
    }
    set(i, { state: "done", to: bare(res.status.current_version) });
  }
  return rows;

  function skipRest(failed: number) {
    for (let j = failed + 1; j < rows.length; j++) set(j, { state: "skipped" });
  }
}
