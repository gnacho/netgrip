/* global Response, setTimeout */
// Editing a redirect that was written without a proto option opened the
// dialog with no protocol selected; Save then sent proto "" and the server
// refused it. TCP+UDP is what the router applies to that rule (#1870).
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const text = (node) => node.text ?? node.childNodes.map(text).join("");

// SegmentedControl reads el.children; the shared fake DOM only has childNodes.
const nodeProto = Object.getPrototypeOf(document.createElement("div"));
if (!Object.getOwnPropertyDescriptor(nodeProto, "children")) {
  Object.defineProperty(nodeProto, "children", { get() { return this.childNodes; } });
}

test("editing a rule without a protocol preselects TCP+UDP and saves it", async () => {
  invalidate(/\/src\/(components\/ports\/PortForwardCard\.tsx|api\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/ports/PortForwardCard.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    globalThis.fetch = async () =>
      new Response(JSON.stringify({ clients: [] }), { headers: { "content-type": "application/json" } });
    const drafts = [];
    const rule = {
      section: "cfg1", name: "", src_dport: "8080", dest_ip: "192.168.1.10", dest_port: "80",
      proto: "", kind: "forward", managed: true,
    };
    root.render(createElement(mod.NewRuleModal, {
      rule,
      probe: { rules: [rule] },
      busy: false,
      onClose() {},
      onConfirm: (d) => drafts.push(d),
    }));
    await settle();
    await new Promise((r) => setTimeout(r, 20));
    await settle();

    const tabs = document.body.find((n) => n.tagName === "BUTTON" && n.attrs.role === "tab");
    const selected = tabs.filter((b) => b.attrs["aria-selected"] === "true");
    assert.equal(selected.length, 1, "the protocol control has no option selected");
    assert.equal(text(selected[0]), "TCP+UDP");

    const save = document.body.find((n) => n.tagName === "BUTTON" && text(n) === "common.save");
    assert.equal(save.length, 1, "the Save button is missing");
    fireProp(save[0], "onClick");
    await settle();
    assert.equal(drafts.length, 1, "Save did not call onConfirm");
    assert.equal(drafts[0].proto, "tcpudp");
  } finally {
    root.unmount();
    await settle();
  }
});
