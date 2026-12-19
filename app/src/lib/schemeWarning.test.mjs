import test from "node:test";
import assert from "node:assert/strict";
import { classifySchemeChange, schemeWarningKey } from "./schemeWarning.ts";

test("dropping HTTPS is told apart from turning it on", () => {
  assert.equal(
    classifySchemeChange({ from: true, to: false, certChanged: false }),
    "drop-https",
  );
  assert.equal(
    classifySchemeChange({ from: false, to: true, certChanged: false }),
    "enable-https",
  );
});

test("the direction wins over a certificate change made in the same save", () => {
  // Both warnings cannot be shown at once, and the one that can cost the
  // operator their session is the scheme, not the certificate.
  assert.equal(
    classifySchemeChange({ from: true, to: false, certChanged: true }),
    "drop-https",
  );
  assert.equal(
    classifySchemeChange({ from: false, to: true, certChanged: true }),
    "enable-https",
  );
});

test("a certificate swap on its own keeps its own case", () => {
  assert.equal(
    classifySchemeChange({ from: true, to: true, certChanged: true }),
    "certificate",
  );
});

test("saving without touching either is not a change", () => {
  assert.equal(classifySchemeChange({ from: true, to: true, certChanged: false }), "none");
  assert.equal(classifySchemeChange({ from: false, to: false, certChanged: false }), "none");
});

test("each case maps to a key, and the two risky ones do not share text", () => {
  const drop = schemeWarningKey("drop-https");
  const enable = schemeWarningKey("enable-https");
  assert.equal(drop, "access.panelHttpsConfirmDrop");
  assert.equal(enable, "access.panelHttpsConfirmEnable");
  assert.notEqual(drop, enable);
  assert.equal(schemeWarningKey("certificate"), "access.panelHttpsConfirm");
  assert.equal(schemeWarningKey("none"), "access.panelHttpsConfirm");
});
