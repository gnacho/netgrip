/* global Response, setTimeout */
// The form that changes the root password is throttled since #1754, because
// the current password it checks is the one the login checks. The error the
// client throws for a 429 carries "rate limited", which is not a sentence and
// is in no catalog, so the card has to say it in its own words - otherwise the
// new limit surfaces as two English words in the middle of a translated form.
//
// Mounted in real React over the shared fake DOM (#1606, #1796). Without an
// i18n instance t() answers with the key, so the key is what is asserted.
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

/** Opens the card's dialog, fills the three fields and submits. */
async function submitChange(answer) {
  invalidate(/\/src\/(components\/system\/SecurityCard\.tsx|api\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/system/SecurityCard.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    globalThis.fetch = async () => answer();
    root.render(createElement(mod.SecurityCard, { onLogout: () => {} }));
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    await breathe();

    // At rest the card has exactly one button, the one that opens the dialog.
    const [opener] = document.body.find((n) => n.tagName === "BUTTON");
    assert.ok(opener, "the card never rendered its button");
    fireProp(opener, "onClick");
    await breathe();

    const inputs = document.body.find((n) => n.tagName === "INPUT");
    assert.equal(inputs.length, 3, "the dialog shows current, next and confirm");
    // The new password has to pass the card's own rules - eight characters and
    // the two copies equal - or the submit never reaches the panel.
    fireProp(inputs[0], "onChange", { target: { value: "whatever-it-was" } });
    await breathe();
    for (const i of [1, 2]) {
      fireProp(document.body.find((n) => n.tagName === "INPUT")[i], "onChange",
        { target: { value: "a-long-enough-one" } });
      await breathe();
    }

    const [form] = document.body.find((n) => n.tagName === "FORM");
    assert.ok(form, "the dialog has no form");
    fireProp(form, "onSubmit", { preventDefault() {} });
    await breathe();

    // A single string child is written with textContent, which the fake DOM
    // keeps on the element itself instead of making a text node of it, so
    // both places have to be read or the only child that matters is missed.
    return document.body.find((n) => typeof n.text === "string").map((n) => n.text);
  } finally {
    root.unmount();
    document.body.childNodes = [];
  }
}

test("a throttled password change is explained in the panel's own words", async () => {
  const texts = await submitChange(() =>
    new Response(JSON.stringify({ error: "too many attempts, try again in 8 seconds" }), {
      status: 429,
      headers: { "content-type": "application/json", "retry-after": "8" },
    }));
  assert.ok(texts.includes("login.errorThrottled"),
    `the card did not show the throttled message, texts: ${JSON.stringify(texts)}`);
  assert.ok(!texts.includes("rate limited"),
    `the card showed the raw error, texts: ${JSON.stringify(texts)}`);
});

test("any other refusal still shows what the panel answered", async () => {
  const texts = await submitChange(() =>
    new Response(JSON.stringify({ error: "current password is wrong" }), {
      status: 400,
      headers: { "content-type": "application/json" },
    }));
  assert.ok(texts.includes("current password is wrong"),
    `the card hid the reason, texts: ${JSON.stringify(texts)}`);
});
