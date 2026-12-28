/* global Response, setTimeout */
// The demo has no router to send pushes from and registers no service worker,
// so the App notifications section must not be offered there: tapping it
// would ask for the notification permission and register /sw.js before the
// demo API rejects the call.
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;
after(() => vite.close());

test("the App notifications section is not offered in the demo", async () => {
  globalThis.localStorage.getItem = (k) => (k === "netgrip:demo" ? "1" : null);
  globalThis.fetch = async () => new Response("{}", { headers: { "content-type": "application/json" } });
  const mod = await vite.ssrLoadModule("/src/components/system/IntegrationsCard.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    root.render(createElement(mod.IntegrationsCard));
    await settle();
    await new Promise((r) => setTimeout(r, 30));
    await settle();
    const pushNodes = document.body.find((n) => n.nodeType === 3 && n.text.startsWith("push."));
    assert.equal(pushNodes.length, 0, "the push settings are mounted in the demo");
  } finally {
    root.unmount();
    await settle();
  }
});
