import test from "node:test";
import assert from "node:assert/strict";
import { initialUpgradeWatch, observeUpgrade, upgradeStep, UPGRADE_TOTAL_MS } from "./upgradeWatch.ts";

test("stays waiting while owut is running, without trusting the router being up", () => {
  const r = observeUpgrade(initialUpgradeWatch, { reachable: true, status: { upgrade_started: true } }, 1000, 20000);
  assert.equal(r.decision, "wait");
  assert.equal(r.state.sawDown, false);
});

test("one missed poll is a blip; two in a row mean the router went down", () => {
  const first = observeUpgrade(initialUpgradeWatch, { reachable: false }, 1000, 20000);
  assert.equal(first.decision, "wait");
  assert.equal(first.state.sawDown, false);
  const second = observeUpgrade(first.state, { reachable: false }, 3500, 20000);
  assert.equal(second.decision, "reboot");
  assert.equal(second.state.sawDown, true);
});

test("coming back after the router went down means the update is done", () => {
  const down = observeUpgrade(initialUpgradeWatch, { reachable: false }, 1000, 20000);
  const down2 = observeUpgrade(down.state, { reachable: false }, 3500, 20000);
  const back = observeUpgrade(down2.state, { reachable: true, status: { upgrade_started: false } }, 60000, 20000);
  assert.equal(back.decision, "done");
});

test("a recorded owut failure is surfaced with its reason", () => {
  const r = observeUpgrade(
    initialUpgradeWatch,
    { reachable: true, status: { upgrade_started: false, upgrade_error: "owut: exit status 1: build failed" } },
    1000,
    20000,
  );
  assert.equal(r.decision, "failed");
  assert.equal(r.error, "owut: exit status 1: build failed");
});

test("a clean exit waits for the reboot and verifies after the grace window", () => {
  const first = observeUpgrade(initialUpgradeWatch, { reachable: true, status: { upgrade_started: false } }, 1000, 20000);
  assert.equal(first.decision, "installing");
  assert.equal(first.state.exitedAt, 1000);
  const before = observeUpgrade(first.state, { reachable: true, status: { upgrade_started: false } }, 20000, 20000);
  assert.equal(before.decision, "installing");
  assert.equal(before.state.exitedAt, 1000);
  const after = observeUpgrade(before.state, { reachable: true, status: { upgrade_started: false } }, 22001, 20000);
  assert.equal(after.decision, "verify");
});

test("a recovered poll clears the failure streak", () => {
  const miss = observeUpgrade(initialUpgradeWatch, { reachable: false }, 1000, 20000);
  const seen = observeUpgrade(miss.state, { reachable: true, status: { upgrade_started: true } }, 2000, 20000);
  assert.equal(seen.state.failures, 0);
  const missAgain = observeUpgrade(seen.state, { reachable: false }, 3000, 20000);
  assert.equal(missAgain.decision, "wait");
});

// Poll sequences, one every 2.5 s, against the decision each poll gives.
// The upgrade record lives in /tmp, so a real reboot brings a clean status;
// one that still says owut is running or carries its error means the missed
// polls were a busy router (#1607).
const miss = { reachable: false };
const running = { reachable: true, status: { upgrade_started: true } };
const clean = { reachable: true, status: { upgrade_started: false } };
const broken = { reachable: true, status: { upgrade_started: false, upgrade_error: "ASU build failed: 500" } };

function decisions(events, graceMs = 20000) {
  let state = initialUpgradeWatch;
  return events.map((event, i) => {
    const r = observeUpgrade(state, event, 1000 + i * 2500, graceMs);
    state = r.state;
    return r.error ? `${r.decision}: ${r.error}` : r.decision;
  });
}

const sequences = [
  ["a real reboot: two misses, then a clean status", [miss, miss, clean], ["wait", "reboot", "done"]],
  ["a long reboot is still a reboot", [miss, miss, miss, miss, clean], ["wait", "reboot", "reboot", "reboot", "done"]],
  ["two misses with owut still running keep waiting", [miss, miss, running], ["wait", "reboot", "wait"]],
  ["two misses with owut failed surface the error", [miss, miss, broken], ["wait", "reboot", "failed: ASU build failed: 500"]],
  [
    // Two misses after owut already exited 0 are not a reboot: the record
    // reads clean before the reboot too, so it waits instead of saying done
    // (#1678).
    "a clean exit after a false alarm still waits for the reboot",
    [miss, miss, running, clean, miss, miss, clean],
    ["wait", "reboot", "wait", "installing", "wait", "reboot", "installing"],
  ],
  [
    "a failure after a false alarm is not hidden by the earlier misses",
    [miss, miss, running, running, broken],
    ["wait", "reboot", "wait", "wait", "failed: ASU build failed: 500"],
  ],
  ["no misses: running, then a clean exit", [running, running, clean, clean], ["wait", "wait", "installing", "installing"]],
  ["single misses never count as down", [miss, running, miss, clean], ["wait", "wait", "wait", "installing"]],
];

for (const [name, events, want] of sequences) {
  test(`poll sequence: ${name}`, () => {
    assert.deepEqual(decisions(events), want);
  });
}

test("a false alarm cannot wait forever: the grace window still ends in verify", () => {
  // Polls 3 and 4 are clean after the false alarm; with a 2 s grace the
  // second one is already past it.
  assert.deepEqual(decisions([miss, miss, running, clean, clean], 2000), ["wait", "reboot", "wait", "installing", "verify"]);
});

test("a false alarm clears sawDown, so the next clean poll is not taken for the reboot", () => {
  let state = initialUpgradeWatch;
  for (const event of [miss, miss, running]) state = observeUpgrade(state, event, 1000, 20000).state;
  assert.equal(state.sawDown, false);
  assert.equal(state.failures, 0);
});

// After owut exits 0 the router still answers cleanly until it really goes
// down. Two missed polls on a busy router are not the reboot: saying done
// there reported the upgrade as finished while it had not even started, and
// the step stayed on rebooting (#1678).
test("misses after a clean exit are not taken for the reboot", () => {
  const exit0 = observeUpgrade(initialUpgradeWatch, { reachable: true, status: { upgrade_started: false } }, 1000, 20000);
  assert.equal(exit0.decision, "installing");
  const miss1 = observeUpgrade(exit0.state, { reachable: false }, 3500, 20000);
  const miss2 = observeUpgrade(miss1.state, { reachable: false }, 6000, 20000);
  assert.equal(miss2.decision, "reboot");
  const back = observeUpgrade(miss2.state, { reachable: true, status: { upgrade_started: false } }, 8500, 20000);
  assert.notEqual(back.decision, "done");
  assert.equal(back.decision, "installing");
  // Once the grace window passes the outcome is verified, not guessed.
  const late = observeUpgrade(back.state, { reachable: true, status: { upgrade_started: false } }, 25000, 20000);
  assert.equal(late.decision, "verify");
});

// A router that never comes back (or never finishes) leaves the card waiting
// for ever without an overall limit (#1678).
test("the watch has an overall limit and verifies when it passes", () => {
  const early = observeUpgrade(initialUpgradeWatch, { reachable: true, status: { upgrade_started: true } }, 1000, 20000);
  assert.equal(early.decision, "wait");
  const late = observeUpgrade(early.state, { reachable: true, status: { upgrade_started: true } }, 1000 + UPGRADE_TOTAL_MS + 1, 20000);
  assert.equal(late.decision, "verify");

  const miss1 = observeUpgrade(initialUpgradeWatch, { reachable: false }, 1000, 20000);
  const miss2 = observeUpgrade(miss1.state, { reachable: false }, 3500, 20000);
  assert.equal(miss2.decision, "reboot");
  const stuck = observeUpgrade(miss2.state, { reachable: false }, 1000 + UPGRADE_TOTAL_MS + 1, 20000);
  assert.equal(stuck.decision, "verify");
});

test("the step follows the decision in both directions", () => {
  assert.equal(upgradeStep("wait"), 0);
  assert.equal(upgradeStep("installing"), 1);
  assert.equal(upgradeStep("reboot"), 2);
  assert.equal(upgradeStep("verify"), 3);
  assert.equal(upgradeStep("done"), undefined);
  assert.equal(upgradeStep("failed"), undefined);
});
