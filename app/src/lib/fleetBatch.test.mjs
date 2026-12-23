import test from "node:test";
import assert from "node:assert/strict";
import { bareVersion, pendingUpdates, reachedVersion, runFleetUpdateBatch, waitForVersion } from "./fleetBatch.ts";

const node = (id, extra = {}) => ({
  id, name: id, address: `192.168.1.${id.length}`, reachable: true,
  current_version: "0.92.2", latest_version: "0.92.3", update_available: true, ...extra,
});

const timing = { intervalMs: 10, timeoutMs: 100 };

/** Reloj falso: sleep avanza el tiempo sin esperar de verdad. */
function fakeClock() {
  let t = 0;
  return { now: () => t, sleep: async (ms) => { t += ms; } };
}

/** Flota simulada: cada nodo tarda `polls` comprobaciones en volver con la
 *  versión nueva tras el trigger; `fail` hace que no vuelva nunca. */
function fakeFleet(spec) {
  const log = [];
  const left = {};
  const deps = {
    ...fakeClock(),
    trigger: async (id) => {
      log.push(`trigger ${id}`);
      if (spec[id]?.triggerError) throw new Error(spec[id].triggerError);
      left[id] = spec[id]?.polls ?? 2;
    },
    check: async (id) => {
      log.push(`check ${id}`);
      if (spec[id]?.fail) return node(id, { reachable: false, error: "unreachable" });
      left[id]--;
      if (left[id] > 0) return node(id, { reachable: false, error: "restarting" });
      return node(id, { current_version: "0.92.3", update_available: false });
    },
  };
  return { deps, log };
}

test("solo entran los nodos con respuesta y algo pendiente, en el orden de la lista", () => {
  const list = [node("ap1"), node("ap2", { update_available: false }), node("ap3", { reachable: false }), node("ap4")];
  assert.deepEqual(pendingUpdates(list).map((n) => n.id), ["ap1", "ap4"]);
});

test("aceptar el POST no es estar actualizado: hace falta ver la versión nueva", () => {
  assert.equal(reachedVersion(node("a"), "0.92.2", "0.92.3"), false);
  assert.equal(reachedVersion(node("a", { reachable: false }), "0.92.2", "0.92.3"), false);
  assert.equal(reachedVersion(node("a", { current_version: "v0.92.3" }), "0.92.2", "0.92.3"), true);
  // salió otra release mientras tanto: llegó a una más nueva y no le queda nada
  assert.equal(reachedVersion(node("a", { current_version: "0.92.4", update_available: false }), "0.92.2", "0.92.3"), true);
});

test("mientras reinicia no responde, y eso no cuenta como fallo", async () => {
  const { deps } = fakeFleet({ ap1: { polls: 3 } });
  await deps.trigger("ap1");
  const res = await waitForVersion("ap1", "0.92.2", "0.92.3", deps, timing);
  assert.equal(res.ok, true);
});

test("un nodo que no vuelve agota el tiempo y dice qué vio por última vez", async () => {
  const { deps } = fakeFleet({ ap1: { fail: true } });
  const res = await waitForVersion("ap1", "0.92.2", "0.92.3", deps, timing);
  assert.equal(res.ok, false);
  assert.match(res.error, /^timeout \(unreachable\)$/);
});

test("el lote va de uno en uno: no dispara el siguiente hasta que el anterior ha vuelto", async () => {
  const { deps, log } = fakeFleet({ ap1: { polls: 2 }, ap2: { polls: 1 } });
  const rows = await runFleetUpdateBatch([node("ap1"), node("ap2")], deps, timing);
  assert.deepEqual(rows.map((r) => r.state), ["done", "done"]);
  assert.deepEqual(log, ["trigger ap1", "check ap1", "check ap1", "trigger ap2", "check ap2"]);
  assert.equal(rows[0].to, "0.92.3");
});

test("se para en el primer fallo y no toca los que quedan", async () => {
  const { deps, log } = fakeFleet({ ap1: { fail: true } });
  const rows = await runFleetUpdateBatch([node("ap1"), node("ap2"), node("ap3")], deps, timing);
  assert.deepEqual(rows.map((r) => r.state), ["failed", "skipped", "skipped"]);
  assert.equal(log.includes("trigger ap2"), false);
  assert.match(rows[0].error, /timeout/);
});

test("un rechazo del nodo al pedirle la actualización también para el lote, con su motivo", async () => {
  const { deps } = fakeFleet({ ap1: { triggerError: "update failed: HTTP 400: explicit confirmation required" } });
  const rows = await runFleetUpdateBatch([node("ap1"), node("ap2")], deps, timing);
  assert.deepEqual(rows.map((r) => r.state), ["failed", "skipped"]);
  assert.match(rows[0].error, /explicit confirmation required/);
});

test("cada cambio de fila se avisa con la lista completa, para pintar el progreso", async () => {
  const { deps } = fakeFleet({ ap1: { polls: 1 } });
  const seen = [];
  await runFleetUpdateBatch([node("ap1")], { ...deps, onRows: (r) => seen.push(r.map((x) => x.state).join()) }, timing);
  assert.deepEqual(seen, ["pending", "updating", "waiting", "done"]);
});

test("la versión se pinta sin la v del tag, venga con ella o sin ella", () => {
  // selfUpdateCheck da "v0.92.3" y los nodos "0.92.3": el aviso del gateway
  // salía como "vv0.92.3" en el router real.
  assert.equal(bareVersion("v0.92.3"), "0.92.3");
  assert.equal(bareVersion("0.92.3"), "0.92.3");
  assert.equal(bareVersion(" V0.92.3 "), "0.92.3");
  assert.equal(bareVersion(undefined), "");
});
