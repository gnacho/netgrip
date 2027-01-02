import test from "node:test";
import assert from "node:assert/strict";
import process from "node:process";
import { classifyDay, dayStarts, fmtRatio, summarize } from "./wanAvailability.ts";

// Fixed zone so the calendar days do not depend on the machine running this.
process.env.TZ = "Europe/Madrid";

const at = (iso) => Math.floor(new Date(iso).getTime() / 1000);
const uplink = (segments) => ({ name: "wan", source: "link", current: true, segments });

test("31 local midnights, today last, across a DST change", () => {
  const now = at("2026-11-02T12:00:00+01:00");
  const starts = dayStarts(now);
  assert.equal(starts.length, 31);
  assert.equal(starts[30], at("2026-11-02T00:00:00+01:00"));
  // 25 Oct 2026 is the switch from CEST to CET: that day lasts 25 h.
  const i = starts.indexOf(at("2026-10-25T00:00:00+02:00"));
  assert.ok(i >= 0, "25 Oct midnight is in the list");
  assert.equal(starts[i + 1] - starts[i], 25 * 3600);
});

test("day status: no data, clean, some downtime, mostly down", () => {
  assert.equal(classifyDay(0, 0), "nodata");
  assert.equal(classifyDay(3600, 0), "ok");
  assert.equal(classifyDay(3000, 600), "partial");
  assert.equal(classifyDay(3600, 3600), "down");
});

test("a short drop on a day with little data is amber, not red", () => {
  // 5 min measured, 2.5 of them down: most of the time, but not a lost day.
  assert.equal(classifyDay(150, 150), "partial");
  assert.equal(classifyDay(600, 600), "partial");
});

test("an outage lands on its day with its duration, the rest of the day is up", () => {
  const now = at("2026-12-10T12:00:00+01:00");
  const s = summarize(uplink([
    { start: at("2026-12-10T00:00:00+01:00"), end: at("2026-12-10T09:00:00+01:00"), up: true },
    { start: at("2026-12-10T09:00:00+01:00"), end: at("2026-12-10T09:05:00+01:00"), up: false },
    { start: at("2026-12-10T09:05:00+01:00"), end: now - 10, up: true },
  ]), now, 30);
  const today = s.days[30];
  assert.equal(today.status, "partial");
  assert.equal(today.downSec, 300);
  assert.deepEqual(today.outages, [{ start: at("2026-12-10T09:00:00+01:00"), end: at("2026-12-10T09:05:00+01:00"), ongoing: false }]);
  assert.equal(s.outages, 1);
  // The live segment runs to now: 9 h + (3 h - 5 min) up.
  assert.equal(s.upSec, 9 * 3600 + 3 * 3600 - 300);
  assert.equal(s.days[29].status, "nodata");
});

test("a gap is no data, not downtime", () => {
  const now = at("2026-12-10T12:00:00+01:00");
  const s = summarize(uplink([
    { start: at("2026-12-09T08:00:00+01:00"), end: at("2026-12-09T10:00:00+01:00"), up: true },
    // router off from 10:00 on the 9th to 11:00 on the 10th
    { start: at("2026-12-10T11:00:00+01:00"), end: now, up: true },
  ]), now, 30);
  assert.equal(s.downSec, 0);
  assert.equal(s.outages, 0);
  assert.equal(s.ratio, 1);
  assert.equal(s.days[29].status, "ok");
  assert.equal(s.days[30].status, "ok");
});

test("an outage across midnight is split between the two days and counted once", () => {
  const now = at("2026-12-10T12:00:00+01:00");
  const s = summarize(uplink([
    { start: at("2026-12-09T23:00:00+01:00"), end: at("2026-12-10T01:00:00+01:00"), up: false },
    { start: at("2026-12-10T01:00:00+01:00"), end: now, up: true },
  ]), now, 30);
  assert.equal(s.days[29].downSec, 3600);
  assert.equal(s.days[30].downSec, 3600);
  assert.equal(s.days[29].status, "down");
  assert.equal(s.outages, 1);
});

test("a drop that is still going on is marked ongoing and runs to now", () => {
  const now = at("2026-12-10T12:00:00+01:00");
  const s = summarize(uplink([
    { start: at("2026-12-10T11:00:00+01:00"), end: at("2026-12-10T11:50:00+01:00"), up: true },
    { start: at("2026-12-10T11:50:00+01:00"), end: now - 20, up: false },
  ]), now, 30);
  const o = s.days[30].outages;
  assert.equal(o.length, 1);
  assert.equal(o[0].ongoing, true);
  assert.equal(o[0].end, now);
});

test("an old last sample is not stretched to now (panel stopped)", () => {
  const now = at("2026-12-10T12:00:00+01:00");
  const s = summarize(uplink([
    { start: at("2026-12-10T10:00:00+01:00"), end: at("2026-12-10T11:00:00+01:00"), up: false },
  ]), now, 30);
  assert.equal(s.downSec, 3600);
  assert.equal(s.days[30].outages[0].ongoing, false);
});

test("ratio text never shows a real outage as 100 %", () => {
  assert.equal(fmtRatio(1, "en"), "100 %");
  assert.equal(fmtRatio(0.99999, "en"), "99.99 %");
  assert.equal(fmtRatio(0.9971, "en"), "99.71 %");
});
