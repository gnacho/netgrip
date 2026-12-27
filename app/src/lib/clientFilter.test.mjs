import test from "node:test";
import assert from "node:assert/strict";
import { matchesFilters, paginate, PAGE_SIZE } from "./clientFilter.ts";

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

test("pages are cut at PAGE_SIZE and a page past the end is clamped", () => {
  const items = Array.from({ length: PAGE_SIZE + 3 }, (_, i) => i);
  assert.equal(paginate(items, 0).rows.length, PAGE_SIZE);
  assert.deepEqual(paginate(items, 9), { page: 1, pages: 2, start: PAGE_SIZE, rows: items.slice(PAGE_SIZE) });
  assert.deepEqual(paginate([], 3), { page: 0, pages: 1, start: 0, rows: [] });
});
