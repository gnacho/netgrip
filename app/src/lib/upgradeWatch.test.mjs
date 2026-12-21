import test from "node:test";
import assert from "node:assert/strict";
import { initialUpgradeWatch, observeUpgrade } from "./upgradeWatch.ts";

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
