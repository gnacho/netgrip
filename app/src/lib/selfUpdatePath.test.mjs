import test from "node:test";
import assert from "node:assert/strict";
import { selfUpdatePath } from "./selfUpdatePath.ts";

test("the manual check asks the server to bypass its cache", () => {
  assert.equal(selfUpdatePath(true), "/api/selfupdate?refresh=1");
});

test("the background check stays on the cached answer", () => {
  assert.equal(selfUpdatePath(), "/api/selfupdate");
  assert.equal(selfUpdatePath(false), "/api/selfupdate");
});
