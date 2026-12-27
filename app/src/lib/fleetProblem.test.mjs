import test from "node:test";
import assert from "node:assert/strict";
import { fleetProblemKey } from "./fleetProblem.ts";

test("a changed certificate has its own text", () => {
  assert.equal(fleetProblemKey("certificate_changed"), "fleet.problemCertificateChanged");
});

test("a member without HTTPS has its own text", () => {
  assert.equal(fleetProblemKey("no_https"), "fleet.problemNoHttps");
});

test("an unknown code reads as not responding", () => {
  assert.equal(fleetProblemKey("something_new"), "fleet.problemUnreachable");
  assert.equal(fleetProblemKey(), "fleet.problemUnreachable");
});
