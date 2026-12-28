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

test("applying a channel in the demo keeps the mode family of the radio", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    // Each step starts from the mode the previous one left on the radio.
    for (const [htmode, width, want] of [
      ["VHT80", 40, "VHT40"],
      ["EHT160", 80, "EHT80"],
      ["HT40", 20, "HT20"],
      ["HE80", 160, "HE160"],
    ]) {
      await settle(demoApi.setWifiRadio({ radio: "radio1", htmode }));
      await settle(demoApi.setWifiChan({ radio: "radio1", channel: 36, width }));
      const { radios } = await settle(demoApi.wifiChan());
      const radio = radios.find((r) => r.radio === "radio1");
      assert.equal(radio.htmode, want, `a ${htmode} radio moved to ${width} MHz`);
      assert.equal(radio.width, width);
      assert.equal(radio.channel, 36);
    }
  } finally {
    mock.timers.reset();
  }
});

test("the channel card and the radio editor share one radio state", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    // Applying a channel from the card moves the radio the editor reads.
    await settle(demoApi.setWifiChan({ radio: "radio0", channel: 11, width: 20 }));
    const radios = await settle(demoApi.wireless());
    const w = radios.find((r) => r.name === "radio0");
    assert.equal(w.channel, "11");
    assert.equal(w.htmode, "HE20");

    // Editing the radio moves the channel probe the card reads.
    await settle(demoApi.setWifiRadio({ radio: "radio0", channel: "1", htmode: "HE40" }));
    const { radios: probed } = await settle(demoApi.wifiChan());
    const p = probed.find((r) => r.radio === "radio0");
    assert.equal(p.channel, 1);
    assert.equal(p.width, 40);
    assert.equal(p.htmode, "HE40");
    assert.equal(p.suggestion.channel, 1);
    assert.equal(p.plan.channel, 1);
  } finally {
    mock.timers.reset();
  }
});

test("the demo 5 GHz plan only draws usable blocks", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const { radios } = await settle(demoApi.wifiChan());
    const p = radios.find((r) => r.radio === "radio1");
    const channels = p.plan.scores.map((s) => s.channel);
    assert.deepEqual(channels, [36, 52, 100, 116, 132, 149, 165]);
    assert.equal(p.suggestion.channel, p.plan.recommended);
    assert.equal(p.suggestion.reason, p.plan.reason);
  } finally {
    mock.timers.reset();
  }
});
