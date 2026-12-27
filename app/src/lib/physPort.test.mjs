import test from "node:test";
import assert from "node:assert/strict";
import { mtuToApply } from "./physPort.ts";

// What the MTU field holds, on a port at 1500, against what Apply sends.
// undefined is "Apply stays disabled".
const drafts = [
  // Untouched, or back to the MTU the port already has: nothing to apply.
  [undefined, undefined],
  ["1500", undefined],
  ["01500", undefined],
  // A whole number that differs from the current one.
  ["1400", 1400],
  ["9000", 9000],
  [" 1492 ", 1492],
  // An empty field was NaN, which is not 1500, so Apply was enabled (#1607).
  ["", undefined],
  ["   ", undefined],
  // Not a whole number: these were cut at the first odd character.
  ["1400.5", undefined],
  ["15e2", undefined],
  ["1400abc", undefined],
  ["abc", undefined],
  // Too long to be an exact number.
  ["99999999999999999999", undefined],
  // The range is the router's to refuse, with its own message.
  ["0", 0],
  ["-5", -5],
  ["99999", 99999],
];

for (const [draft, want] of drafts) {
  test(`MTU field ${JSON.stringify(draft)} applies ${want}`, () => {
    assert.equal(mtuToApply(draft, 1500), want);
  });
}

test("an empty MTU field never travels as null", () => {
  // NaN is serialized as null, which the router reads as "leave the MTU
  // alone" and answers "applied".
  assert.equal(JSON.stringify({ mtu: mtuToApply("", 1500) }), "{}");
});
