import test from "node:test";
import assert from "node:assert/strict";
import { matchesFilters, paginate } from "./clientFilter.ts";

const iotBlocked = { type: "wifi24", network: "iot", blocked: true };
const lanWifi = { type: "wifi5", network: "lan" };
const wired = { type: "cable" };

test("no filter keeps everything", () => {
  for (const c of [iotBlocked, lanWifi, wired]) assert.equal(matchesFilters(c, []), true);
});

test("filters of one group widen, groups narrow", () => {
  assert.equal(matchesFilters(wired, ["wifi", "cable"]), true);
  assert.equal(matchesFilters(iotBlocked, ["wifi", "net:iot", "blocked"]), true);
  assert.equal(matchesFilters(lanWifi, ["wifi", "blocked"]), false);
  assert.equal(matchesFilters(lanWifi, ["net:iot", "net:guest"]), false);
});

test("pages are cut at the given size and a page past the end is clamped", () => {
  const items = Array.from({ length: 13 }, (_, i) => i);
  assert.equal(paginate(items, 0, 10).rows.length, 10);
  assert.deepEqual(paginate(items, 9, 10), { page: 1, pages: 2, start: 10, rows: [10, 11, 12] });
  assert.deepEqual(paginate([], 3, 10), { page: 0, pages: 1, start: 0, rows: [] });
});
