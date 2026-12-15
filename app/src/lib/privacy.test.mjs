import test from "node:test";
import assert from "node:assert/strict";

import { normalizeStored, attributeFor, PII, PRIVACY_KEY } from "./privacy.ts";

test("only an explicit on turns privacy mode on", () => {
  assert.equal(normalizeStored("on"), "on");
  assert.equal(normalizeStored("off"), "off");
  assert.equal(normalizeStored(null), "off");
  assert.equal(normalizeStored(""), "off");
  // Anything a different build or a hand-edited value could leave behind
  // reads as off: the panel never starts blurred by accident.
  assert.equal(normalizeStored("true"), "off");
  assert.equal(normalizeStored("1"), "off");
});

test("off is the absence of the attribute, so nothing has to be reset", () => {
  assert.equal(attributeFor("on"), "on");
  assert.equal(attributeFor("off"), undefined);
});

test("the names the stylesheet and the boot script depend on are fixed", () => {
  // Both are duplicated outside TypeScript: the class in index.css and the
  // key in the boot script of index.html. Renaming either without the
  // other silently stops the blur, so they are pinned here.
  assert.equal(PII, "pii");
  assert.equal(PRIVACY_KEY, "netgrip:privacy");
});
