/* global Response, setTimeout */
// A traffic rule that targets a device by its IPv4 address only matches that
// device's IPv4 traffic: its IPv6 traffic keeps flowing (#1707). The editor
// says so whenever the rule carries an IPv4 source or destination, and stays
// quiet when it does not.
import test, { after, mock } from "node:test";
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

const PROBE = {
  applicable: true,
  mgmt_cidr: "192.168.1.0/24",
  zones: [
    { name: "lan", input: "ACCEPT", output: "ACCEPT", forward: "ACCEPT", network: ["lan"], masq: false },
  ],
  rules: [
    {
      name: "Block the TV at night", section: "netgrip_fw_1", proto: "tcp",
      src_ip: "192.168.1.50", target: "REJECT", enabled: true, managed: true, editable: true,
    },
    {
      name: "Any to any deny", section: "netgrip_fw_2", proto: "",
      target: "DROP", enabled: true, managed: true, editable: true,
    },
    {
      name: "Printer on IPv6 only", section: "netgrip_fw_3", proto: "",
      dest_ip: "2001:db8::10", target: "DROP", enabled: true, managed: true, editable: true,
    },
  ],
};

/** Mounts the card, runs `steps`. */
async function card(steps) {
  invalidate(/\/src\/(components\/firewall\/TrafficRulesCard\.tsx|api\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/firewall/TrafficRulesCard.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  // useRollbackConfirm starts a module-level poll interval that outlives the
  // component, so keep it on the mocked clock.
  mock.timers.enable({ apis: ["setInterval"], now: 1_800_000_000_000 });
  try {
    globalThis.fetch = async () =>
      new Response(JSON.stringify(PROBE), { headers: { "content-type": "application/json" } });
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    root.render(createElement(mod.TrafficRulesCard));
    await breathe();

    const buttons = () => document.body.find((n) => n.tagName === "BUTTON");
    const note = () => document.body.find((n) => n.attrs["data-testid"] === "ipv4-only-note").length;
    const press = async (predicate, label) => {
      const hit = buttons().find(predicate);
      assert.ok(hit, `no button ${label}`);
      fireProp(hit, "onClick");
      await breathe();
    };
    const type = async (placeholder, value) => {
      const field = document.body
        .find((n) => n.tagName === "INPUT" && n.attrs.placeholder === placeholder);
      assert.equal(field.length, 1, `no input ${placeholder}`);
      fireProp(field[0], "onChange", { target: { value } });
      await settle();
    };
    await steps({ press, type, note, buttons });
  } finally {
    root.unmount();
    await settle();
    mock.timers.reset();
  }
}

test("editing a rule with an IPv4 source shows the IPv4-only note", async () => {
  await card(async ({ press, note }) => {
    await press((b) => (b.attrs["aria-label"] ?? "") === "trafficRules.edit Block the TV at night", "edit");
    assert.ok(document.body.find((n) => n.tagName === "H2").length > 0, "the editor did not open");
    assert.equal(note(), 1, "the IPv4-only note is missing");
  });
});

test("the note stays away from rules without an IPv4 address", async () => {
  await card(async ({ press, note }) => {
    // No IP at all, then an IPv6 destination.
    await press((b) => (b.attrs["aria-label"] ?? "") === "trafficRules.edit Any to any deny", "edit");
    assert.equal(note(), 0, "a rule with no address was flagged");
    await press((b) => (b.attrs["aria-label"] ?? "") === "×", "close");
    await press((b) => (b.attrs["aria-label"] ?? "") === "trafficRules.edit Printer on IPv6 only", "edit");
    assert.equal(note(), 0, "an IPv6 destination was flagged as IPv4-only");
  });
});

test("a new rule shows the note as soon as an IPv4 address is typed, and hides it for IPv6", async () => {
  await card(async ({ press, type, note, buttons }) => {
    await press((b) => text(b) === "trafficRules.newRule", "new rule");
    assert.equal(note(), 0, "the empty form was flagged");
    await press((b) => text(b) === "IP/CIDR", "IP/CIDR");
    await type("192.168.1.0/24", "192.168.1.50");
    assert.equal(note(), 1, "the IPv4 source was not flagged");
    await type("192.168.1.0/24", "2001:db8::20");
    assert.equal(note(), 0, "an IPv6 source was flagged as IPv4-only");
    await type("10.0.0.9", "10.0.0.9");
    assert.equal(note(), 1, "the IPv4 destination was not flagged");
    assert.ok(buttons().length > 0);
  });
});
