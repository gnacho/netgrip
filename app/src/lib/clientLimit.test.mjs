import test from "node:test";
import assert from "node:assert/strict";
import { LIMIT_MAX_MBPS, parseLimitField, unappliedLimits } from "./clientLimit.ts";

// What the field holds against what is sent for that direction. Zero is "not
// capped" on the wire and undefined is "not a value the modal can save".
const fields = [
  // An empty field is the way to leave one direction without a cap.
  ["", 0],
  ["   ", 0],
  // Whole numbers in the range the router takes.
  ["1", 1],
  ["10", 10],
  ["007", 7],
  [" 12 ", 12],
  ["100000", 100000],
  // A zero typed on purpose says the same as the empty field.
  ["0", 0],
  ["000", 0],
  // A decimal was floored: 0.5 became 0 and removed the limit (#1607).
  ["0.5", undefined],
  ["1.9", undefined],
  ["10.0", undefined],
  ["10,5", undefined],
  [".5", undefined],
  // The exponent was read up to the "e": 1e3 was saved as 1.
  ["1e3", undefined],
  // Out of range.
  ["-1", undefined],
  ["-0", undefined],
  ["100001", undefined],
  ["99999999999999999999999", undefined],
  // Pasted with its unit, or not a number at all.
  ["10 Mbps", undefined],
  ["10Mbps", undefined],
  ["10M", undefined],
  ["+5", undefined],
  ["0x10", undefined],
  ["1 000", undefined],
  ["abc", undefined],
  ["Infinity", undefined],
];

for (const [raw, want] of fields) {
  test(`limit field ${JSON.stringify(raw)} is ${want === undefined ? "refused" : want}`, () => {
    assert.equal(parseLimitField(raw), want);
  });
}

test("the highest cap matches the one the router validates", () => {
  // normalizeLimit in internal/modules/client_limits.go refuses above this.
  assert.equal(LIMIT_MAX_MBPS, 100000);
  assert.equal(parseLimitField(String(LIMIT_MAX_MBPS)), LIMIT_MAX_MBPS);
  assert.equal(parseLimitField(String(LIMIT_MAX_MBPS + 1)), undefined);
});

test("a refused field is never a zero, which would remove the limit", () => {
  for (const raw of ["0.5", "1e3", "10 Mbps", "-1"]) {
    assert.notEqual(parseLimitField(raw), 0, raw);
  }
});

test("a limit that is saved but not in place is reported", () => {
  const on = { ip: "192.168.1.50", down: 10, up: 0, active: true };
  const off = { ip: "192.168.1.51", down: 0, up: 5, active: false };
  assert.deepEqual(unappliedLimits({ tc_installed: true, limits: [on, off] }), [off]);
  assert.deepEqual(unappliedLimits({ tc_installed: true, limits: [on] }), []);
  assert.deepEqual(unappliedLimits({ tc_installed: true, limits: [] }), []);
});

test("without tc the card has its own notice", () => {
  const off = { ip: "192.168.1.51", down: 0, up: 5, active: false };
  assert.deepEqual(unappliedLimits({ tc_installed: false, limits: [off] }), []);
});
