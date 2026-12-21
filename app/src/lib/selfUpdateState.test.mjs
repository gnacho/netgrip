// #1440: the Settings card kept offering an update that was already running.
// The two pieces that fix it are tested here without React: the pending
// decision (which the ribbon had and the card did not) and the shared copy of
// the check (so every consumer learns about the new version at once).
import test from "node:test";
import assert from "node:assert/strict";

import { createSelfUpdateStore, selfUpdatePending } from "./selfUpdateState.ts";

const check = (over = {}) => ({
  current: "v0.91.1",
  latest: "v0.92.0",
  available: true,
  notes: "",
  ...over,
});

test("an update is pending only while the running version is not the latest", () => {
  assert.equal(selfUpdatePending(undefined), false);
  assert.equal(selfUpdatePending(check()), true);
  assert.equal(selfUpdatePending(check({ available: false })), false);
  assert.equal(selfUpdatePending(check({ latest: "" })), false);
});

test("a check taken before the update is not an offer once the new version runs", () => {
  // Exactly the stale answer the card used to paint: available from the check
  // that preceded the install, with the panel already serving the new build.
  assert.equal(selfUpdatePending(check({ current: "v0.92.0" })), false);
  // The tag carries the v, the build string does not.
  assert.equal(selfUpdatePending(check({ current: "0.92.0" })), false);
  assert.equal(selfUpdatePending(check({ current: "0.92.0", latest: "0.92.0" })), false);
});

test("the burst of a page load asks the server once", async () => {
  let calls = 0;
  let clock = 1000;
  const store = createSelfUpdateStore({
    fetchCheck: () => {
      calls += 1;
      return Promise.resolve(check());
    },
    now: () => clock,
  });

  await Promise.all([store.refresh(), store.refresh(), store.refresh()]);
  assert.equal(calls, 1);

  clock += 1000;
  await store.refresh();
  assert.equal(calls, 1, "a second read inside the window reuses the answer");

  clock += 60_000;
  await store.refresh();
  assert.equal(calls, 2);
});

test("every subscriber stops offering the update once the new version answers", async () => {
  let current = "v0.91.1";
  let forced;
  const store = createSelfUpdateStore({
    fetchCheck: (refresh) => {
      forced = refresh;
      return Promise.resolve(check({ current }));
    },
    coalesceMs: 0,
  });

  const seen = [];
  const ribbon = store.subscribe(() => seen.push(["ribbon", selfUpdatePending(store.getCheck())]));
  const card = store.subscribe(() => seen.push(["card", selfUpdatePending(store.getCheck())]));

  await store.refresh();
  assert.deepEqual(seen, [["ribbon", true], ["card", true]]);

  // The update is applied outside this tab and the panel comes back on the new
  // version: one forced read, and both consumers agree it is done.
  current = "v0.92.0";
  seen.length = 0;
  await store.refresh({ force: true });
  assert.equal(forced, true, "the check now button bypasses the server cache");
  assert.deepEqual(seen, [["ribbon", false], ["card", false]]);
  assert.equal(selfUpdatePending(store.getCheck()), false);

  ribbon();
  card();
  seen.length = 0;
  await store.refresh({ force: true });
  assert.deepEqual(seen, [], "unsubscribed consumers stop being notified");
});

test("a failed check keeps the last answer instead of clearing the card", async () => {
  let fail = false;
  const store = createSelfUpdateStore({
    fetchCheck: () => (fail ? Promise.reject(new Error("offline")) : Promise.resolve(check())),
    coalesceMs: 0,
  });

  await store.refresh();
  fail = true;
  await store.refresh();
  assert.equal(store.getCheck()?.latest, "v0.92.0");
});
