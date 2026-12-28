/* global URL */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { isWirelessPort, wiredPorts } from "./wirelessPort.ts";

for (const [port, want] of [
  ["lan1", false],
  ["eth0", false],
  ["eth1", false],
  ["swp2", false],
  ["port3", false],
  ["enp2s0", false],
  ["phy0-ap0", true],
  ["phy1-ap2", true],
  ["wlan0", true],
  ["wlan1", true],
]) {
  test(`${port} is wireless: ${want}`, () => {
    assert.equal(isWirelessPort(port), want);
  });
}

test("the LAN ports of a board that does not name them lan* are listed", () => {
  // The bug (#1700): only lan* passed, so eth1 and friends were missing.
  const ports = ["lan1", "lan2", "eth1", "swp1", "phy0-ap0", "phy1-ap0", "wlan0"].map((port) => ({ port }));
  assert.deepEqual(
    wiredPorts(ports).map((p) => p.port),
    ["lan1", "lan2", "eth1", "swp1"],
  );
});

// The card-level half of #1700: a card that filters by the lan prefix again
// hides every other wired port, and the helper test above would not see it.
test("no per-port card filters ports by the lan prefix", () => {
  for (const file of [
    "components/tools/advanced.tsx",
    "components/ports/StpCards.tsx",
    "components/ports/TrafficCards.tsx",
  ]) {
    const src = readFileSync(new URL("../" + file, import.meta.url), "utf8");
    assert.equal(src.includes('startsWith("lan")'), false, `${file} filters ports by the lan prefix again`);
    assert.equal(src.includes("wiredPorts("), true, `${file} does not use the shared wired-port filter`);
  }
});
