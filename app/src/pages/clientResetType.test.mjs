/* global Response, setTimeout */
// "Remove type" used to send the form's reservation fields along with the type,
// so clearing the "Reserve IP" box or editing the address and then pressing it
// applied that too - and unlike "Save", it has no address check, so an
// incomplete one went to the server and came back as an error after half the
// action had already gone through (#1805, fixed in #1828 with no test).
//
// These assert on the requests that leave the real page, so they hold whichever
// way the separation is done: a handler of its own, as now, or an argument the
// save path can be called without.
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../components/mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const STATEFUL = /\/src\/(pages\/Clients\.tsx|api\.ts)$/;

const CLIENT = {
  mac: "aa:bb:cc:dd:ee:ff", ip: "192.168.1.50", name: "Portatil", device_type: "laptop",
  reserved: true, reservable: true, rx_bytes: 1, tx_bytes: 1,
  type: "wifi", iface: "wlan0", online: true, blocked: false,
};

/** Mounts the clients page, opens the editor for the one client, runs `steps`. */
async function editor(steps) {
  invalidate(STATEFUL);
  const mod = await vite.ssrLoadModule("/src/pages/Clients.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    const sent = [];
    globalThis.fetch = async (path, init) => {
      const method = init?.method ?? "GET";
      if (method !== "GET") sent.push({ path, body: JSON.parse(init.body) });
      const body = path === "/api/clients" ? { clients: [CLIENT], bands: ["2g"], ts: 1 }
        : path === "/api/client-limits" ? { enabled: false, clients: [] }
        : path === "/api/parental" ? { entries: [] }
        : path === "/api/quotas" ? { entries: [] }
        : path === "/api/clients/meta" ? { meta: {} }
        : { status: "ok" };
      return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    };

    root.render(createElement(mod.ClientsPage));
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    await breathe();

    const buttons = () => document.body.find((n) => n.tagName === "BUTTON");
    const labelled = (prefix) => buttons().find((b) => (b.attrs["aria-label"] ?? "").startsWith(prefix));
    fireProp(labelled("clients.edit"), "onClick");
    await breathe();

    // The editor's footer, in the order the modal lays it out. The count is
    // asserted so a change there fails here instead of pressing the wrong one:
    // this client has a type, so the first is "Remove type".
    const footer = () => buttons().filter((b) => (b.attrs.class ?? "").includes("rounded-md font-medium"));
    assert.equal(footer().length, 3, "expected Remove type, Cancel and Save");
    const inputs = () => document.body.find((n) => n.tagName === "INPUT");
    // The one checkbox in the editor is "Reserve IP"; the address follows it.
    const reserveBox = () => inputs().find((n) => typeof n.checked === "boolean" && n.value === undefined);
    const ipField = () => inputs().at(-1);

    return await steps({
      sent,
      breathe,
      reserved: () => reserveBox().checked,
      ip: () => String(ipField().value),
      toggleReserve: async () => {
        fireProp(reserveBox(), "onChange", { target: { checked: !reserveBox().checked } });
        await settle();
      },
      typeIp: async (value) => {
        fireProp(ipField(), "onChange", { target: { value } });
        await settle();
      },
      removeType: async () => {
        fireProp(footer()[0], "onClick");
        await breathe();
      },
      save: async () => {
        fireProp(footer()[2], "onClick");
        await breathe();
      },
      /** Whether Save refuses the address currently in the form. */
      saveBlocked: () => footer()[2].attrs.disabled !== undefined,
    });
  } finally {
    root.unmount();
    await settle();
  }
}

test("clearing the reservation box and pressing Remove type leaves the fixed IP alone", async () => {
  await editor(async (c) => {
    assert.equal(c.reserved(), true, "the editor did not load the reservation");
    await c.toggleReserve();
    assert.equal(c.reserved(), false, "the box did not clear");

    await c.removeType();

    const paths = c.sent.map((r) => r.path);
    assert.deepEqual(paths, ["/api/clients/meta"],
      `Remove type sent ${paths.join(" and ")}: it took the unsaved reservation with it`);
    assert.equal(c.sent[0].body.device_type, "", "the type was not the thing it cleared");
  });
});

test("an incomplete address does not stop Remove type, and is not sent either", async () => {
  await editor(async (c) => {
    await c.typeIp("192.168.1.");
    assert.equal(c.saveBlocked(), true, "Save accepted an incomplete address: the premise is gone");

    await c.removeType();

    assert.deepEqual(c.sent.map((r) => r.path), ["/api/clients/meta"],
      "the half-typed address went to the server");
  });
});

// The control: Save still does reserve, or the two tests above would pass with
// the reservation request deleted outright.
test("Save still applies the reservation the editor was changed to", async () => {
  await editor(async (c) => {
    await c.toggleReserve();
    await c.save();

    const reserve = c.sent.find((r) => r.path === "/api/clients/reserve");
    assert.ok(reserve, `Save sent only ${c.sent.map((r) => r.path).join(", ")}`);
    assert.equal(reserve.body.reserved, false, "Save sent the reservation it was asked to clear");
  });
});

// And an untouched reservation is not re-sent by Save either, which is the
// behaviour reservationChanged was there for before any of this.
test("Save with nothing changed about the address sends no reservation", async () => {
  await editor(async (c) => {
    fireProp(document.body.find((n) => n.tagName === "INPUT")[1], "onChange", { target: { value: "Otro" } });
    await settle();
    await c.save();

    assert.deepEqual(c.sent.map((r) => r.path), ["/api/clients/meta"],
      "Save re-sent a reservation nobody touched");
  });
});
