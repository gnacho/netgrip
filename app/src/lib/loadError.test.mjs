import test from "node:test";
import assert from "node:assert/strict";
import { showLoadError } from "./loadError.ts";

test("a failed first read shows the error, with nothing else to show", () => {
  assert.equal(showLoadError(true, false), true);
});

test("a failed poll keeps the list that is already on screen", () => {
  // One missed poll replaced the whole client list with the error screen
  // until the next one answered (#1607).
  assert.equal(showLoadError(true, true), false);
});

test("without an error there is no error screen, loaded or not", () => {
  assert.equal(showLoadError(false, false), false);
  assert.equal(showLoadError(false, true), false);
});
