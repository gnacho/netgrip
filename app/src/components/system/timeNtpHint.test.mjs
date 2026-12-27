/* global Response, setTimeout */
// Saving a server in the time card turns the NTP client on - SetNTPServer
// writes `enabled 1` and runs `sysntpd enable`. That is deliberate, and until
// #1788 nothing on screen said so, so somebody who had turned the client off
// from LuCI got it back without being told.
//
// The note is shown only while the client is off, which is the only time it is
// news. Mounted in real React over the shared fake DOM (#1606, #1796).
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { document, fireProp, invalidate, react, reactDom, settle, vite } from "../mountHarness.mjs";

const { createElement } = react;
const { createRoot } = reactDom;

after(() => vite.close());

const PROBE = {
  applicable: true,
  zone: "Europe/Madrid",
  posix_tz: "CET-1CEST,M3.5.0,M10.5.0/3",
  ntp_server: "",
  ntp_enabled: true,
  ntp_synced: true,
  local_time: "2026-12-27T22:00:00+01:00",
  utc: "2026-12-27T21:00:00Z",
  zones: [{ id: "Europe/Madrid", label: "Madrid" }],
};

/** Mounts the card with that probe, opens the editor, runs `steps`. */
async function card(probe, steps) {
  invalidate(/\/src\/(components\/system\/TimeCard\.tsx|api\.ts)$/);
  const mod = await vite.ssrLoadModule("/src/components/system/TimeCard.tsx");
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  try {
    globalThis.fetch = async () =>
      new Response(JSON.stringify(probe), { headers: { "content-type": "application/json" } });

    root.render(createElement(mod.TimeCard));
    const breathe = async () => {
      await settle();
      await new Promise((r) => setTimeout(r, 40));
      await settle();
    };
    await breathe();

    // The pencil in the header is the only labelled button at rest.
    const pencil = document.body
      .find((n) => n.tagName === "BUTTON")
      .find((b) => (b.attrs["aria-label"] ?? "") === "clock.edit");
    assert.ok(pencil, "the card never rendered its edit button");
    fireProp(pencil, "onClick");
    await breathe();

    return await steps({
      // The fake DOM holds no text, so the note is found by the testid the
      // card puts on it - the same way WireguardCard marks its branches.
      warned: () => document.body.find((n) => n.attrs["data-testid"] === "ntp-will-start").length,
      fields: () => document.body.find((n) => n.tagName === "INPUT"),
    });
  } finally {
    root.unmount();
    await settle();
  }
}

test("the card warns that saving a server will start a stopped client", async () => {
  await card({ ...PROBE, ntp_enabled: false, ntp_synced: false }, async (c) => {
    assert.ok(c.fields().length > 0, "the editor did not open");
    assert.equal(c.warned(), 1, "a client that is off was not mentioned anywhere");
  });
});

test("and says nothing about it while the client is running", async () => {
  await card(PROBE, async (c) => {
    assert.ok(c.fields().length > 0, "the editor did not open");
    assert.equal(c.warned(), 0, "the warning is shown to everybody, which makes it noise");
  });
});
