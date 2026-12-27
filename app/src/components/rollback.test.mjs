/* global clearInterval, clearTimeout, Response, setImmediate, setInterval, setTimeout, URL */
import test, { after, mock } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

// The real component in the real React, over the few DOM calls react-dom makes
// to mount it: no browser and no DOM library needed (#1606).
class FakeNode {
  constructor(nodeType, name, doc) {
    Object.assign(this, {
      nodeType, nodeName: name.toUpperCase(), tagName: name.toUpperCase(), ownerDocument: doc,
      childNodes: [], parentNode: null, attrs: {}, style: { setProperty() {} },
      namespaceURI: "http://www.w3.org/1999/xhtml",
    });
  }
  get firstChild() { return this.childNodes[0] ?? null; }
  get lastChild() { return this.childNodes.at(-1) ?? null; }
  set textContent(text) { this.childNodes = []; this.text = text; }
  insertBefore(child, ref) {
    child.parentNode?.removeChild(child);
    this.childNodes.splice(ref ? this.childNodes.indexOf(ref) : this.childNodes.length, 0, child);
    child.parentNode = this;
    return child;
  }
  appendChild(child) { return this.insertBefore(child, null); }
  removeChild(child) {
    this.childNodes.splice(this.childNodes.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  removeAttribute(name) { delete this.attrs[name]; }
  addEventListener() {}
  removeEventListener() {}
  querySelector() { return null; }
  find(match) {
    return [...(match(this) ? [this] : []), ...this.childNodes.flatMap((c) => c.find(match))];
  }
}

const document = new FakeNode(9, "#document", null);
document.createElement = (name) => new FakeNode(1, name, document);
document.createElementNS = (_ns, name) => new FakeNode(1, name, document);
document.createTextNode = () => new FakeNode(3, "#text", document);
document.hidden = false;
document.documentElement = document.appendChild(document.createElement("html"));
document.body = document.documentElement.appendChild(document.createElement("body"));
document.activeElement = document.body;
document.defaultView = globalThis.window = {
  document,
  location: { hostname: "router.lan", port: "", protocol: "http:", search: "", origin: "http://router.lan" },
  HTMLIFrameElement: class {},
  addEventListener() {},
  removeEventListener() {},
  // Looked up on every call, so the component runs on the mocked clock.
  setTimeout: (...args) => setTimeout(...args),
  clearTimeout: (id) => clearTimeout(id),
  setInterval: (...args) => setInterval(...args),
  clearInterval: (id) => clearInterval(id),
};
globalThis.document = document;
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)),
  configFile: false,
  logLevel: "error",
  appType: "custom",
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});
after(() => vite.close());

const { createElement, Fragment } = await import("react");
const { createRoot } = await import("react-dom/client");

// Module-level state: the open window, and what the API client knows.
const STATEFUL = /\/src\/(components\/rollback\.tsx|api\.ts|lib\/routerClock\.ts)$/;

const RTT = 5;
const settle = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setImmediate(r));
};

/**
 * Mounts the ribbon plus `cards` consumers of the hook, as a page does, against
 * a router whose clock reads `skew` seconds more than the browser's and whose
 * window closes in `left` seconds. `date` is what the Date header says: the
 * router's clock by default, null for none, or a number of seconds of error.
 * `remaining` makes the router send the seconds left as well, and `step` sets
 * its clock `by` seconds ahead at `at` ms. Keep is pressed at `keepAt`
 * ms, and the router refuses it.
 */
async function run({
  skew = 0, left, ms, kind = "config", date = 0, start = 0, cards = 1,
  remaining = false, step = { at: Infinity, by: 0 }, keepAt,
}) {
  for (const [file, modules] of vite.moduleGraph.fileToModulesMap) {
    if (STATEFUL.test(file)) for (const m of modules) vite.moduleGraph.invalidateModule(m);
  }
  const mod = await vite.ssrLoadModule("/src/components/rollback.tsx");
  mock.timers.enable({ apis: ["setTimeout", "setInterval", "Date"], now: 1_800_000_000_000 + start });
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    const begun = Date.now();
    const routerNow = () => Date.now() / 1000 + skew + (Date.now() - begun >= step.at ? step.by : 0);
    const closes = begun / 1000 + skew + left;
    const secondsOpen = () => begun / 1000 + left - Date.now() / 1000;
    const calls = [];
    globalThis.fetch = async (path, init) => {
      if (path === "/api/config/confirm") calls.push(Date.now() - begun);
      await new Promise((r) => setTimeout(r, RTT));
      if (init?.method === "POST") return new Response("{}", { status: 404 });
      const open = secondsOpen() > 0;
      const expires = Math.floor(closes);
      const secs = Math.ceil(secondsOpen());
      const body = path === "/api/config/confirm"
        ? kind === "config" && open ? { pending: true, id: "w1", expires, ...(remaining && { remaining: secs }) } : { pending: false }
        : { panel: kind === "port" && open
          ? { pending_from: 8090, pending_id: "p1", pending_until: new Date(expires * 1000).toISOString(),
            ...(remaining && { pending_remaining: secs }) }
          : {} };
      const headers = date === null ? {}
        : { Date: typeof date === "string" ? date : new Date((routerNow() + date) * 1000).toUTCString() };
      return new Response(JSON.stringify(body), { headers });
    };
    const Card = () => { mod.useRollbackConfirm(); return null; };
    root.render(createElement(Fragment, null,
      createElement(mod.GlobalConfirmRibbon),
      ...Array.from({ length: cards }, (_, key) => createElement(Card, { key }))));
    await settle();

    // What is on screen every RTT: null when there is no window.
    const shown = [];
    for (let t = RTT; t <= ms; t += RTT) {
      mock.timers.tick(RTT);
      await settle();
      if (t === keepAt) {
        const keep = document.body.find((n) => n.tagName === "BUTTON").at(-1);
        keep[Object.keys(keep).find((k) => k.startsWith("__reactProps"))].onClick();
        await settle();
      }
      const bar = document.body.find((n) => n.attrs.role === "progressbar")[0];
      shown.push({ t, seconds: bar ? Number(bar.attrs["aria-valuenow"]) : null, left: left - t / 1000 });
    }
    return {
      calls,
      shown,
      alerts: document.body.find((n) => n.attrs.role === "alert").length,
      buttons: document.body.find((n) => n.tagName === "BUTTON").length,
      at: (t) => shown.find((s) => s.t === t).seconds,
      trace: shown.map((s) => s.seconds).filter((s, i, all) => i === 0 || s !== all[i - 1]),
    };
  } finally {
    root.unmount();
    await settle();
    mock.timers.reset();
  }
}

/** The most calls made in any second, whatever second that is. */
const busiest = (calls) => Math.max(0, ...calls.map((t) => calls.filter((c) => c >= t && c < t + 1000).length));

// Two hooks are mounted, each allowed one read a second, plus the 3 s poll.
const PER_SECOND = 3;

test("a router clock behind the browser's does not turn the window into a request storm", async () => {
  const { calls, at } = await run({ skew: -3600, left: 30, ms: 2000 });
  assert.ok(calls.length <= 2, `${calls.length} requests in 2 s`);
  assert.ok([29, 30].includes(at(1000)), `${at(1000)} s shown with 29 s left`);
});

test("equal clocks: the last fraction of a second is not a storm either", async () => {
  const { calls, shown } = await run({ left: 3.9, ms: 6000 });
  assert.ok(busiest(calls) <= PER_SECOND, `${busiest(calls)} requests in one second, ${calls.length} in the window`);
  assert.equal(shown.at(-1).seconds, null);
});

test("the keep-this-port dialog shows with the router further behind than the window", async () => {
  const { buttons, at } = await run({ kind: "port", skew: -300, left: 30, ms: 1000 });
  assert.ok(buttons >= 2, `${buttons} buttons on screen: nobody can keep the port`);
  assert.ok([29, 30].includes(at(1000)), `${at(1000)} s shown with 29 s left`);
});

test("a router clock ahead does not show time the window does not have", async () => {
  const { shown } = await run({ skew: 60, left: 10, ms: 9000 });
  for (const s of shown) {
    // One second for the resolution of Date, one for rounding up.
    if (s.seconds !== null) assert.ok(s.seconds <= s.left + 2, `${s.seconds} s shown with ${s.left} s left`);
  }
});

test("0 s is never shown while the router still has the window open", async () => {
  for (const start of [0, 500, 995]) {
    for (const left of [2, 2.995]) {
      for (const skew of [-3600, 3600]) {
        const { shown } = await run({ start, left, skew, ms: 4500 });
        const zero = shown.find((s) => s.seconds === 0 && s.left > 0);
        assert.equal(zero, undefined, `start ${start}, left ${left}, skew ${skew}: 0 s with ${zero?.left} s left`);
        const lingering = shown.find((s) => s.seconds !== null && s.left < -1.1);
        assert.equal(lingering, undefined, `start ${start}, left ${left}, skew ${skew}: still open after the revert`);
      }
    }
  }
});

test("a wrong offset still costs one request a second per hook at most", async () => {
  for (const date of [-3600, -20, 20, 3600]) {
    for (const cards of [0, 3]) {
      const { calls } = await run({ left: 4, ms: 5500, date, cards });
      const limit = cards + 2;
      assert.ok(busiest(calls) <= limit, `Date off by ${date} s, ${cards} cards: ${busiest(calls)} in one second`);
    }
  }
});

// Read off the component before #1606, which had no other clock to go by.
test("without a usable Date header the browser's clock decides, as before", async () => {
  for (const date of [null, "not a date", "Thu, 01 Jan 1970 00:00:00 GMT"]) {
    const same = await run({ date, left: 4, ms: 6000 });
    assert.deepEqual(same.trace, [4, 3, 2, 1, 0, null]);
    const behind = await run({ date, skew: -3600, left: 30, ms: 2000 });
    assert.deepEqual(behind.trace, [0]);
    const ahead = await run({ date, skew: 60, left: 30, ms: 2000 });
    assert.deepEqual(ahead.trace, [90, 89]);
    const port = await run({ date, kind: "port", skew: -300, left: 30, ms: 1000 });
    assert.deepEqual(port.trace, [null]);
    const portSame = await run({ date, kind: "port", left: 4.5, ms: 6000 });
    assert.deepEqual(portSame.trace, [null, 4, 3, 2, 1, 0, null]);
  }
});

test("the countdown survives the router setting its clock with the window open", async () => {
  for (const kind of ["config", "port"]) {
    for (const by of [-3600, 3600]) {
      const { shown } = await run({ kind, left: 20, ms: 21500, remaining: true, step: { at: 4000, by } });
      const wrong = shown.find((s) => s.t >= 100 && s.left > 0 && (s.seconds === null || Math.abs(s.seconds - s.left) > 1.1));
      assert.equal(wrong, undefined, `${kind}, clock moved ${by} s: ${wrong?.seconds} s shown with ${wrong?.left} s left`);
      assert.equal(shown.at(-1).seconds, null, `${kind}, clock moved ${by} s: still open after the revert`);
    }
  }
});

test("the seconds left win over a clock that never matched", async () => {
  for (const date of [null, -3600, 3600]) {
    const { at } = await run({ skew: -3600, left: 30, ms: 2000, date, remaining: true });
    assert.ok([29, 30].includes(at(1000)), `Date ${date}: ${at(1000)} s shown with 29 s left`);
  }
});

test("a window that waits past its deadline asks once a second per hook at most", async () => {
  const { calls } = await run({ left: 4, ms: 5500, remaining: true, cards: 3 });
  assert.ok(busiest(calls) <= 5, `${busiest(calls)} in one second`);
});

test("a refused Keep of the window still on screen says it was too late", async () => {
  const { alerts, shown } = await run({ left: 4, ms: 6500, remaining: true, keepAt: 3500 });
  assert.equal(shown.at(-1).seconds, null);
  assert.equal(alerts, 1);
});
