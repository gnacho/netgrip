import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { URL } from "node:url";
import { checkReason } from "./selfTest.ts";
import en from "../locales/en.ts";
import es from "../locales/es.ts";

test("an older node without a code shows its own text", () => {
  const t = () => assert.fail("must not translate");
  assert.equal(checkReason(t, { key: "wan", ok: false, detail: "link down" }), "link down");
});

test("every code the server sends has a text in both languages", () => {
  const go = readFileSync(new URL("../../../internal/modules/diagnostics.go", import.meta.url), "utf8");
  const codes = new Set(go.match(/"(internet|gateway|wan|dns|ntp|fleet|country|address)_[a-z]+"/g).map((s) => s.slice(1, -1)));
  codes.delete("fleet_roaming"); // a check key, not a reason
  assert.deepEqual(Object.keys(en.diagnostics.reason).sort(), [...codes].sort());
  assert.deepEqual(Object.keys(es.diagnostics.reason).sort(), [...codes].sort());
});
