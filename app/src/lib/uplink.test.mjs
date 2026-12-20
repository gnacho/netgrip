import test from "node:test";
import assert from "node:assert/strict";
import { resolveUplink } from "./uplink.ts";

/** Puerto mínimo con los campos que lee resolveUplink. */
const port = (name, overrides = {}) => ({
  name,
  wan: false,
  board_wan: false,
  up: false,
  speed_mbps: 0,
  devices: [],
  rx_bytes: 0,
  tx_bytes: 0,
  ...overrides,
});

test("gateway con un LAN con cliente y sin WAN marcada no reporta el LAN como uplink", () => {
  const ports = [
    port("lan1", { up: true, speed_mbps: 1000, devices: [{ mac: "aa:bb" }] }),
    port("lan2"),
    port("wan"),
  ];
  assert.equal(resolveUplink(ports, "router"), undefined);
});

test("gateway con WAN caída pero declarada en la placa resuelve ese puerto, marcado caído", () => {
  const ports = [
    port("lan1", { up: true, speed_mbps: 1000, devices: [{ mac: "aa:bb" }] }),
    port("wan", { board_wan: true, up: false }),
  ];
  const uplink = resolveUplink(ports, "router");
  assert.equal(uplink?.name, "wan");
  assert.equal(uplink?.up, false);
});

test("AP sigue resolviendo su uplink por la heurística de dispositivo+velocidad", () => {
  const ports = [
    port("lan1", { up: true, speed_mbps: 100, devices: [{ mac: "aa:bb" }] }),
    port("lan2", { up: true, speed_mbps: 1000, devices: [{ mac: "cc:dd" }] }),
    // En un AP la placa sigue declarando un puerto WAN, pero no debe mandar.
    port("wan", { board_wan: true }),
  ];
  assert.equal(resolveUplink(ports, "ap")?.name, "lan2");
});

test("gateway con WAN activa resuelve exactamente igual que antes", () => {
  const ports = [
    port("lan1", { up: true, speed_mbps: 1000, devices: [{ mac: "aa:bb" }] }),
    port("wan", { wan: true, up: true, speed_mbps: 1000 }),
  ];
  assert.equal(resolveUplink(ports, "router")?.name, "wan");
});
