/* global Response, setTimeout */
// Removing the code or the page sent the whole form, so it applied edits that
// were not saved and then lost the ones it did not send (#1838).
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const STORED = {
  applicable: true, installed: true, active: true, running: true, interface: "guest",
  title: "Casa", message: "Hola", session_minutes: 60, has_access_code: true, custom_html: true, has_image: false,
};

/** Mounts the panel with a code and a page stored, and runs `steps`. */
async function panel(steps, status = "applied") {
  invalidate(/\/src\/(components\/wifi\/CaptivePortalPanel\.tsx|api\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/wifi/CaptivePortalPanel.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    const sent = [];
    globalThis.fetch = async (_path, init) => {
      let body = STORED;
      if ((init?.method ?? "GET") !== "GET") {
        const cfg = JSON.parse(init.body);
        sent.push(cfg);
        const state = { ...STORED, title: cfg.title, message: cfg.message, session_minutes: cfg.session_minutes };
        body = { status, rolled_back: status !== "applied", state: status === "applied" ? state : STORED };
      }
      return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    };
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    root.render(createElement(mod.CaptivePortalPanel, { gateway: true }));
    await breathe();

    const all = (tag) => document.body.find((n) => n.tagName === tag);
    const press = async (key) => {
      const hits = all("BUTTON").filter((b) => b.find((n) => n.text === key).length);
      assert.ok(hits.length, `no button ${key}`);
      const button = hits.at(-1); // the dialog is mounted after the card
      assert.equal(button.attrs.disabled, undefined, `${key} is disabled`);
      fireProp(button, "onClick");
      await breathe();
    };
    // The panel answers for good only when the action cycle ends, and until
    // then its buttons are disabled.
    const finish = async () => {
      const busy = () => all("BUTTON").some((b) => b.attrs.disabled !== undefined
        && b.find((n) => n.text === "captiveportal.codeRemove").length);
      assert.ok(busy(), "no action is running");
      for (let i = 0; busy(); i++) {
        assert.ok(i < 100, "the action did not finish");
        await breathe();
      }
      await breathe();
    };
    // Title, code, session; message, page.
    const fields = () => ({
      title: all("INPUT")[0], code: all("INPUT")[1], session: all("INPUT")[2],
      message: all("TEXTAREA")[0], page: all("TEXTAREA")[1],
    });
    await steps({
      sent, press, finish,
      type: async (name, value) => { fireProp(fields()[name], "onChange", { target: { value } }); await settle(); },
      form: () => Object.fromEntries(Object.entries(fields()).map(([k, n]) => [k, String(n.value)])),
    });
  } finally {
    root.unmount();
    await settle();
  }
}

for (const [name, key, flag, own, other] of [
  ["code", "captiveportal.codeRemove", "clear_access_code", "code", "page"],
  ["page", "captiveportal.customRemove", "clear_custom_html", "page", "code"],
]) {
  test(`removing the ${name} sends only that, and keeps the unsaved edits`, async () => {
    await panel(async (p) => {
      const edits = { title: "Bar", message: "Nuevo", session: "x", code: "a b", page: "<p>" };
      for (const [field, value] of Object.entries(edits)) await p.type(field, value);
      await p.press(key);
      assert.equal(p.sent.length, 0, "removed without asking");
      await p.press(key);
      assert.deepEqual(p.sent, [{ enabled: true, title: "Casa", message: "Hola", session_minutes: 60, [flag]: true }]);
      await p.finish();
      assert.deepEqual(p.form(), { ...edits, [own]: "" }, `the edits, ${other} included, did not stay`);
    });
  });

  test(`a removal of the ${name} that was undone keeps its field`, async () => {
    await panel(async (p) => {
      await p.type(own, "nuevo");
      await p.press(key);
      await p.press(key);
      assert.equal(p.sent.length, 1);
      await p.finish();
      assert.equal(p.form()[own], "nuevo");
    }, "rolled_back");
  });
}

// The control: a save does send the form, and shows what the router stored.
test("saving sends the form", async () => {
  await panel(async (p) => {
    await p.type("title", "Bar");
    await p.type("code", "abcd");
    await p.press("captiveportal.save");
    assert.equal(p.sent[0].title, "Bar");
    assert.equal(p.sent[0].access_code, "abcd");
    await p.finish();
    assert.equal(p.form().title, "Bar");
  });
});

test("a save that was undone keeps the edits", async () => {
  await panel(async (p) => {
    await p.type("title", "Bar");
    await p.press("captiveportal.save");
    assert.equal(p.sent.length, 1);
    await p.finish();
    assert.equal(p.form().title, "Bar");
  }, "rolled_back");
});
