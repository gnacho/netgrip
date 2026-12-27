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

// The demo answers after a simulated delay: run it on a mocked clock.
const settle = async (promise) => {
  let done = false;
  let result;
  promise.then((r) => { done = true; result = r; });
  for (let i = 0; i < 100 && !done; i++) {
    mock.timers.tick(500);
    await new Promise((r) => setImmediate(r));
  }
  assert.ok(done, "the demo never answered");
  return result;
};

// What the form sends when only the title was edited: the code and the page
// are write-only, so their fields go out empty.
const form = (fields) => ({ enabled: true, title: "Welcome", message: "", access_code: "", session_minutes: 0, custom_html: "", ...fields });

test("saving the demo portal keeps the code and the page until they are removed", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const save = async (fields) => {
      await settle(demoApi.setCaptiveportal(form(fields)));
      const { has_access_code, custom_html } = await settle(demoApi.captiveportal());
      return { has_access_code, custom_html };
    };
    const both = { has_access_code: true, custom_html: true };

    assert.deepEqual(await save({ access_code: "guest2026", custom_html: "<p>hi</p>" }), both);
    assert.deepEqual(await save({ title: "New title" }), both, "a save with empty fields");
    assert.deepEqual(await save({ clear_access_code: true }), { has_access_code: false, custom_html: true });
    assert.deepEqual(await save({ access_code: "guest2027", clear_custom_html: true }), { has_access_code: true, custom_html: false });
  } finally {
    mock.timers.reset();
  }
});
