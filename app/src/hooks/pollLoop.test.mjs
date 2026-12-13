import test from "node:test";
import assert from "node:assert/strict";
import { setTimeout as delay } from "node:timers/promises";
import { startPollLoop } from "./pollLoop.ts";

/** A manual clock: `advance()` runs every timer whose deadline has passed,
 * one at a time, so a callback that schedules a new timer during a tick is
 * picked up on a later `advance()` rather than lost. */
function manualClock() {
  let now = 0;
  let nextId = 1;
  const pending = [];

  const clock = {
    setTimeout: (cb, ms) => {
      const id = nextId++;
      pending.push({ id, due: now + ms, cb });
      return id;
    },
    clearTimeout: (handle) => {
      const i = pending.findIndex((e) => e.id === handle);
      if (i >= 0) pending.splice(i, 1);
    },
  };

  return {
    clock,
    /** Moves the clock forward by `ms`, firing any timer due in that span. */
    advance(ms) {
      const target = now + ms;
      for (;;) {
        pending.sort((a, b) => a.due - b.due);
        const next = pending[0];
        if (!next || next.due > target) break;
        now = next.due;
        pending.shift();
        next.cb();
      }
      now = target;
    },
  };
}

/** A router call that only resolves when the test says so. */
function deferred() {
  let resolve;
  const promise = new Promise((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

// `tick()` chains Promise.resolve(result).catch().finally(), which is a
// handful of microtask hops. A real (0ms) macrotask only runs after every
// pending microtask has drained, so it is a reliable way to wait for that
// chain without hardcoding how many `.then` hops it has today.
const flush = () => delay(0);

test("startPollLoop never starts a second call while the first is still in flight (#1227)", async () => {
  const { clock, advance } = manualClock();
  const calls = [];
  const fn = () => {
    const d = deferred();
    calls.push(d);
    return d.promise;
  };

  // Router answers in 8s, panel polls every 5s: with setInterval this
  // overlapped. Here the second call must not start before the first
  // settles, however much wall-clock time passes.
  const loop = startPollLoop(fn, 5000, clock);

  assert.equal(calls.length, 1); // the immediate call on mount

  advance(5000);
  advance(5000);
  advance(5000);
  assert.equal(calls.length, 1); // still just the one in flight, 15s later

  calls[0].resolve();
  await flush();

  // Settling only schedules the next call `ms` from now; it never fires
  // immediately just because the previous one overran. That is the point:
  // the gap between two calls is always >= ms, so they cannot overlap.
  assert.equal(calls.length, 1);

  advance(4999);
  assert.equal(calls.length, 1);

  advance(1);
  assert.equal(calls.length, 2);

  loop.stop();
});

test("pause stops scheduling but lets an in-flight call finish without starting another", async () => {
  const { clock, advance } = manualClock();
  const calls = [];
  const fn = () => {
    const d = deferred();
    calls.push(d);
    return d.promise;
  };

  const loop = startPollLoop(fn, 1000, clock);
  assert.equal(calls.length, 1);

  loop.pause();
  calls[0].resolve();
  await flush();

  advance(10000);
  assert.equal(calls.length, 1); // paused: no new call, no matter how long we wait

  loop.resume();
  assert.equal(calls.length, 2); // resume ticks immediately, nothing was in flight

  loop.stop();
});

test("resume while a call is still in flight does not start a duplicate", async () => {
  const { clock, advance } = manualClock();
  const calls = [];
  const fn = () => {
    const d = deferred();
    calls.push(d);
    return d.promise;
  };

  const loop = startPollLoop(fn, 1000, clock);
  assert.equal(calls.length, 1);

  loop.pause();
  loop.resume(); // the first call is still unsettled
  assert.equal(calls.length, 1);

  calls[0].resolve();
  await flush();
  advance(1000);
  assert.equal(calls.length, 2);

  loop.stop();
});

test("stop prevents any further call even if something is already scheduled", async () => {
  const { clock, advance } = manualClock();
  const calls = [];
  const fn = () => {
    const d = deferred();
    calls.push(d);
    return d.promise;
  };

  const loop = startPollLoop(fn, 1000, clock);
  calls[0].resolve();
  await flush();
  advance(1000);
  assert.equal(calls.length, 2);

  loop.stop();
  calls[1].resolve();
  await flush();
  advance(10000);
  assert.equal(calls.length, 2);
});

test("a synchronous fn (no promise returned) is also serialised, not just async ones", () => {
  const { clock, advance } = manualClock();
  let running = 0;
  let maxConcurrent = 0;
  const fn = () => {
    running++;
    maxConcurrent = Math.max(maxConcurrent, running);
    running--;
  };

  const loop = startPollLoop(fn, 1000, clock);
  advance(1000);
  advance(1000);
  advance(1000);
  assert.equal(maxConcurrent, 1);

  loop.stop();
});
