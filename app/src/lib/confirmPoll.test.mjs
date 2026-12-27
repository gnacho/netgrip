import test from "node:test";
import assert from "node:assert/strict";
import { closesWindow, createPollGuard } from "./confirmPoll.ts";

test("an old poll does not overwrite a newer one", () => {
  const guard = createPollGuard();
  const old = guard.start();
  const recent = guard.start();
  assert.equal(recent(), true);
  assert.equal(old(), false);
  assert.equal(recent(), true);
});

test("polls that answer in order all count", () => {
  const guard = createPollGuard();
  const first = guard.start();
  const second = guard.start();
  assert.equal(first(), true);
  assert.equal(second(), true);
});

test("a poll sent before the user acted does not count", () => {
  const guard = createPollGuard();
  const before = guard.start();
  guard.invalidate();
  assert.equal(before(), false);
  assert.equal(guard.start()(), true);
});

test("only the source of a window can close it", () => {
  assert.equal(closesWindow("config", { status: true, access: false }), true);
  assert.equal(closesWindow("config", { status: false, access: true }), false);
  assert.equal(closesWindow("port", { status: true, access: false }), false);
  assert.equal(closesWindow("port", { status: false, access: true }), true);
  assert.equal(closesWindow(undefined, { status: true, access: true }), false);
});
