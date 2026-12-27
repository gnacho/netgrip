import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { URL } from "node:url";
import { checkReason } from "./selfTest.ts";
import { catalogs } from "../locales/shared.mjs";

const trees = await catalogs();

test("an older node without a code shows its own text", () => {
  const t = () => assert.fail("must not translate");
  assert.equal(checkReason(t, { key: "wan", ok: false, detail: "link down" }), "link down");
});

test("every code the server sends has a text in every language", () => {
  const go = readFileSync(new URL("../../../internal/modules/diagnostics.go", import.meta.url), "utf8");
  const codes = new Set(go.match(/"(internet|gateway|wan|dns|ntp|fleet|country|address)_[a-z]+"/g).map((s) => s.slice(1, -1)));
  codes.delete("fleet_roaming"); // a check key, not a reason
  for (const [lang, tree] of trees) {
    assert.deepEqual(Object.keys(tree.diagnostics.reason).sort(), [...codes].sort(), `${lang}: diagnostics.reason does not match the codes in diagnostics.go`);
  }
});
