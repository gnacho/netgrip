/* global setImmediate, URL */
import test, { after, mock } from "node:test";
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

const settle = async (promise) => {
  let done = false;
  let result;
  let error;
  promise.then((r) => { done = true; result = r; }, (e) => { done = true; error = e; });
  for (let i = 0; i < 100 && !done; i++) {
    mock.timers.tick(500);
    await new Promise((r) => setImmediate(r));
  }
  assert.ok(done, "the demo never answered");
  if (error) throw error;
  return result;
};

// The router refuses a forward whose external port is already taken; the demo
// used to stack one next to the other (#1678).
test("adding a duplicate port forward in the demo is refused", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    // 8080 is free in the demo data.
    const first = await settle(demoApi.addFwdRule("8080", "192.168.8.50", "80", "tcp"));
    assert.equal(first.status, "applied");

    await assert.rejects(
      settle(demoApi.addFwdRule("8080", "192.168.8.51", "80", "tcp")),
      /already exists/,
    );
    // Same external port on another protocol to another host is allowed.
    const udp = await settle(demoApi.addFwdRule("8080", "192.168.8.51", "80", "udp"));
    assert.equal(udp.status, "applied");
    // Same host, second protocol: the router asks for one TCP+UDP rule.
    await assert.rejects(
      settle(demoApi.addFwdRule("8080", "192.168.8.50", "80", "udp")),
      /already forwarded/,
    );

    const probe = await settle(demoApi.portforward());
    assert.equal(probe.rules.filter((r) => r.src_dport === "8080").length, 2);
  } finally {
    mock.timers.reset();
  }
});
