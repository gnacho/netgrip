import test from "node:test";
import assert from "node:assert/strict";
import { fmtKbps, fmtRouterTime } from "./restrictions.ts";

test("a limit reads in the unit that fits", () => {
  assert.equal(fmtKbps(512), "512 kbit/s");
  assert.equal(fmtKbps(20000), "20 Mbit/s");
  assert.equal(fmtKbps(2500), "2.5 Mbit/s");
});

test("router time is printed as the router says it, whatever the browser zone", () => {
  assert.match(fmtRouterTime("2026-10-08T07:00", "en-GB"), /8 Oct.*07:00/);
  assert.equal(fmtRouterTime("nope"), "nope");
});
