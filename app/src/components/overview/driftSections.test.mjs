// A changed option in a config with many sections could not be placed: the
// modal listed the lines with no hint of which section each belonged to
// (#1682).
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const DRIFT = {
  has_baseline: true,
  snapshot_id: "20261221-130000",
  snapshot_ts: 1700000000,
  changes: 3,
  configs: [{
    config: "firewall",
    lines: [
      { kind: "removed", text: "\toption input 'REJECT'", section: "config zone 'wan'" },
      { kind: "added", text: "\toption input 'ACCEPT'", section: "config zone 'wan'" },
      { kind: "added", text: "\toption target 'ACCEPT'", section: "config rule 'ssh'" },
    ],
  }],
};

test("drift lines show their section header once, when the section changes", async () => {
  invalidate(/\/src\/components\/overview\/cards\.tsx$/);
  const mod = await vite.ssrLoadModule("/src/components/overview/cards.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    root.render(createElement(mod.DriftSection, { drift: DRIFT, onChange: () => {} }));
    await settle();
    const open = document.body.find((n) => n.tagName === "BUTTON"
      && n.find((c) => c.text === "drift.viewChanges").length)[0];
    assert.ok(open, "no button to open the diff");
    fireProp(open, "onClick");
    await settle();

    const heads = (text) => document.body.find((n) => n.text === text);
    assert.equal(document.body.find((n) => n.text === "\toption input 'REJECT'").length, 1, "the removed line is listed");
    assert.equal(document.body.find((n) => n.text === "\toption input 'ACCEPT'").length, 1, "the added line is listed");
    assert.equal(heads("config zone 'wan'").length, 1, "the zone header is repeated or missing");
    assert.equal(heads("config rule 'ssh'").length, 1, "the rule header is repeated or missing");
  } finally {
    root.unmount();
    await settle();
  }
});
