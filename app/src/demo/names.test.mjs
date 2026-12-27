/* global URL */
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

// The real demo module, loaded the way the panel loads it.
const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)),
  configFile: false,
  logLevel: "error",
  appType: "custom",
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});
after(() => vite.close());

const { demoApi } = await vite.ssrLoadModule("/src/demo/index.ts");

test("every demo card names the home networks the same way", async () => {
  const { interfaces } = await demoApi.wifi();
  const known = new Set(interfaces.map((w) => w.ssid));

  const topology = await demoApi.fleetTopology();
  const drift = await demoApi.fleetWifiDrift();
  const profile = await demoApi.usteerProfile();
  const seen = {
    topology: topology.nodes.flatMap((n) => (n.node?.wifi ?? []).map((w) => w.ssid)),
    drift: drift.members.flatMap((m) => m.ssids),
    usteer: profile.ifaces.map((i) => i.ssid),
  };
  for (const [card, ssids] of Object.entries(seen)) {
    assert.ok(ssids.length > 0, `${card} lists no network`);
    assert.deepEqual(ssids.filter((s) => !known.has(s)), [], `${card} names a network the Wi-Fi page does not have`);
  }
});

test("the steering profile refers to a device of the demo", async () => {
  const { clients } = await demoApi.clients();
  const macs = new Set(clients.map((c) => c.mac.toLowerCase()));
  const profile = await demoApi.usteerProfile();
  assert.ok(profile.aggressiveness_mac_list.length > 0);
  for (const entry of profile.aggressiveness_mac_list) {
    assert.ok(macs.has(entry.split(",")[0].toLowerCase()), "the entry matches no demo client");
  }
});
