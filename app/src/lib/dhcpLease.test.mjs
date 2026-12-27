import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { LEASES, fmtLease } from "./dhcpLease.ts";

const t = (key) => key;

test("each preset sends its duration in minutes, the unit of the API", () => {
  const sent = Object.fromEntries(LEASES.map((l) => [l.labelKey, Number(l.value)]));
  assert.deepEqual(sent, {
    "lan.lease1h": 60,
    "lan.lease12h": 12 * 60,
    "lan.lease24h": 24 * 60,
    "lan.lease7d": 7 * 24 * 60,
  });
});

test("the stock 12h lease reads back as its preset", () => {
  assert.equal(fmtLease(t, 720), "lan.lease12h");
});

test("a lease outside the presets shows its real duration", () => {
  assert.equal(fmtLease(t, 120), "2 h");
  // What picking 12 h used to store: 720h, 30 days.
  assert.equal(fmtLease(t, 43200), "720 h");
  assert.equal(fmtLease(t, 30), "30 min");
  assert.equal(fmtLease(t, 90), "90 min");
});

test("the demo LAN uses one of the presets", () => {
  const data = readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../demo/data.ts"), "utf8");
  const m = data.match(/dhcp: \{ enabled: true, start: 100, limit: 150, lease_time: (\d+)/);
  assert.ok(m, "demoLan.dhcp not found");
  assert.equal(fmtLease(t, Number(m[1])), "lan.lease12h");
});

test("an infinite lease set by hand has its own label", () => {
  assert.equal(fmtLease(t, 0), "lan.leaseInfinite");
});
