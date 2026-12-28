/* global Response, setTimeout */
// The portal card sent whatever was typed, so a message with a semicolon or a
// line break came back as an English refusal from the router (#1679).
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const STORED = {
  applicable: true, installed: true, active: true, running: true, interface: "guest",
  title: "Casa", message: "Hola", session_minutes: 60, has_access_code: false, custom_html: false, has_image: false,
};

test("a message with a character the router refuses disables Save and says why", async () => {
  invalidate(/\/src\/(components\/wifi\/CaptivePortalPanel\.tsx|api\.ts|lib\/captivePortalText\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/wifi/CaptivePortalPanel.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    globalThis.fetch = async () => new Response(JSON.stringify(STORED), { headers: { "content-type": "application/json" } });
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    root.render(createElement(mod.CaptivePortalPanel, { gateway: true }));
    await breathe();

    const message = () => document.body.find((n) => n.tagName === "TEXTAREA")[0];
    const save = () => document.body.find((n) => n.tagName === "BUTTON"
      && n.find((c) => c.text === "captiveportal.save").length).at(-1);
    const reason = () => document.body.find((n) => n.text === "captiveportal.textBad");

    assert.equal(save().attrs.disabled, undefined, "Save is disabled before anything is typed");
    fireProp(message(), "onChange", { target: { value: "Hola; adios" } });
    await settle();
    assert.notEqual(save().attrs.disabled, undefined, "Save stays enabled with a semicolon");
    assert.ok(reason().length, "no reason shown for the refused characters");

    fireProp(message(), "onChange", { target: { value: "Hola, adios" } });
    await settle();
    assert.equal(save().attrs.disabled, undefined, "Save stays disabled with a clean message");
    assert.equal(reason().length, 0, "the reason stays after fixing the message");
  } finally {
    root.unmount();
    await settle();
  }
});
