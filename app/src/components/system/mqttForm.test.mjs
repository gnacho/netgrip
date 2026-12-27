/* global Response, setTimeout */
// The status poll used to refill the switches from the saved configuration on
// every tick, so a switch turned on and left alone for ten seconds went back,
// and "Save" then sent the old value (#1796). The real component, mounted in
// the real React over the shared fake DOM.
import test, { after, mock } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

// The API client caches, and the component keeps its own state.
const STATEFUL = /\/src\/(components\/system\/MQTTSettings\.tsx|api\.ts)$/;

const POLL_MS = 10_000;

const SAVED = {
  enabled: false, configured: true, host: "broker.lan", port: 1883, user: "rt",
  node_id: "rt3", interval: 60, tls: false, tls_insecure: false, connected: false,
};

/**
 * Mounts the card and drives it. `steps` runs against a handle that can read
 * the switches, press them, let the poll fire and press Save, and `served`
 * decides what /api/mqtt answers each time it is asked.
 */
async function card(steps, served = () => SAVED) {
  invalidate(STATEFUL);
  const mod = await vite.ssrLoadModule("/src/components/system/MQTTSettings.tsx");
  mock.timers.enable({ apis: ["setTimeout", "setInterval", "Date"], now: 1_800_000_000_000 });
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    const posted = [];
    let asked = 0;
    globalThis.fetch = async (path, init) => {
      if (init?.method && init.method !== "GET") {
        const body = JSON.parse(init.body);
        posted.push(body);
        // What the router answers a save with: the configuration it now holds,
        // in the API's own field names, which are not the request's.
        return new Response(JSON.stringify({
          ...served(0),
          enabled: body.enabled, host: body.host, user: body.user,
          node_id: body.nodeId, interval: body.interval,
          tls: body.tls,
          // The two the router really does normalise, so the answer is not
          // just the request echoed back: a port of zero or less becomes the
          // conventional one, and insecure TLS cannot be on without TLS
          // (internal/modules/mqtt.go:196-203).
          port: body.port > 0 ? body.port : (body.tls ? 8883 : 1883),
          tls_insecure: body.tls && body.tlsInsecure,
        }), { headers: { "content-type": "application/json" } });
      }
      const body = served(asked++);
      await new Promise((r) => setTimeout(r, 1));
      return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    };

    root.render(createElement(mod.MQTTSettings, { active: true }));
    await settle();
    mock.timers.tick(5);
    await settle();

    const switches = () => document.body.find((n) => n.attrs.role === "switch");
    // In the order the card lays them out: host, port, user, password, node id,
    // interval.
    const fields = () => document.body.find((n) => n.tagName === "INPUT");
    const handle = {
      /** What every text field holds, as the user would read it. */
      values: () => fields().map((n) => String(n.value)),
      typeIn: async (i, value) => {
        fireProp(fields()[i], "onChange", { target: { value } });
        await settle();
      },
      posted,
      asked: () => asked,
      /** aria-checked of every switch on screen, in order. */
      checked: () => switches().map((s) => s.attrs["aria-checked"] === "true"),
      press: async (i) => {
        fireProp(switches()[i], "onClick");
        await settle();
      },
      poll: async (times = 1) => {
        for (let i = 0; i < times; i++) {
          mock.timers.tick(POLL_MS);
          await settle();
          mock.timers.tick(5);
          await settle();
        }
      },
      save: async () => {
        // The harness keeps no text, so the buttons are told apart by the
        // classes the Button component puts on them - the card also has the
        // reveal button inside the password field, which is not one of these.
        // Asserting the count means a change in that markup fails here instead
        // of silently pressing something else.
        const actions = document.body.find((n) => n.tagName === "BUTTON"
          && (n.attrs.class ?? "").includes("rounded-md font-medium"));
        assert.equal(actions.length, 2, "expected exactly Save and Test");
        fireProp(actions[0], "onClick");
        await settle();
        mock.timers.tick(5);
        await settle();
      },
    };
    return await steps(handle);
  } finally {
    root.unmount();
    await settle();
    mock.timers.reset();
  }
}

test("a switch turned on survives the status poll", async () => {
  await card(async (c) => {
    assert.deepEqual(c.checked(), [false, false], "the card did not load the saved configuration");
    await c.press(0);
    assert.deepEqual(c.checked(), [true, false], "pressing the switch did nothing");

    await c.poll(3);
    assert.ok(c.asked() > 1, "the poll never ran, so this proves nothing");
    assert.deepEqual(c.checked(), [true, false], "the poll put the switch back to the saved value");
  });
});

test("and Save then sends what is on screen, not what was saved", async () => {
  const { posted } = await card(async (c) => {
    await c.press(0);
    await c.poll(2);
    await c.save();
    return c;
  });
  assert.equal(posted.length, 1, `${posted.length} saves`);
  assert.equal(posted[0].enabled, true, "Save sent the old value: half a minute of editing thrown away");
});

// TLS is the one with a side effect - it swaps the conventional port - so it is
// worth checking that the poll does not undo that half way either.
test("turning TLS on keeps both the switch and the port it chose", async () => {
  const { posted } = await card(async (c) => {
    await c.press(1);
    assert.deepEqual(c.checked(), [false, true, false], "TLS did not reveal its insecure switch");
    await c.poll(2);
    assert.deepEqual(c.checked(), [false, true, false], "the poll turned TLS back off");
    await c.save();
    return c;
  });
  assert.equal(posted[0].tls, true);
  assert.equal(posted[0].port, 8883, "the port TLS chose was reverted by the poll");
});

// The other direction, which the simple "load once" fix would have broken: a
// NetPulse server can reconfigure MQTT behind the panel (applyMQTTConfigureOp),
// and a card nobody has touched has no reason to show values that are gone.
test("an untouched card follows a configuration changed elsewhere", async () => {
  await card(async (c) => {
    assert.deepEqual(c.checked(), [false, false]);
    await c.poll(1);
    // Three now: TLS on reveals the "accept a self-signed certificate" switch.
    assert.deepEqual(c.checked(), [true, true, false],
      "the card ignored a configuration it had no local edits to defend");
  }, (asked) => (asked === 0 ? SAVED : { ...SAVED, enabled: true, tls: true, port: 8883 }));
});

// A save has to put the router's answer back in the form, not leave what was
// typed: the router fills a port of zero in for you, and a form left showing
// the zero would differ from the saved configuration for as long as the card
// is open, which under this fix means never following the router again.
test("a value the router corrected on save shows corrected", async () => {
  const { posted } = await card(async (c) => {
    assert.equal(c.values()[1], "1883", "the port field did not load");
    await c.typeIn(1, "");
    assert.equal(c.values()[1], "0", "clearing the port field left something else");

    await c.save();
    assert.equal(c.values()[1], "1883", "the card still shows a port the router did not keep");

    // And being clean again, it follows the router.
    await c.poll(1);
    assert.deepEqual(c.checked(), [false, true, false], "the corrected card stopped following the router");
    return c;
  }, (asked) => (asked === 0 ? SAVED : { ...SAVED, tls: true, port: 8883 }));
  assert.equal(posted[0].port, 0, "the test never sent the empty port it is about");
});

// And after saving, the form is clean again: it has to go back to following the
// router, or one edit would freeze the card for as long as it stays open.
test("after a save the card follows the router again", async () => {
  await card(async (c) => {
    await c.press(0);
    await c.save();
    assert.deepEqual(c.checked(), [true, false], "the save did not leave the card showing what it saved");
    await c.poll(1);
    // The router now reports something else entirely, and the card takes it:
    // the switch it had turned on goes back, and TLS comes on.
    assert.deepEqual(c.checked(), [false, true, false],
      "the card stayed frozen on its own values after saving");
    // A save does not count as a poll here: only GETs advance the script.
  }, (asked) => (asked === 0 ? SAVED : { ...SAVED, tls: true, port: 8883 }));
});
