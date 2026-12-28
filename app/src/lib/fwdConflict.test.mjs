import test from "node:test";
import assert from "node:assert/strict";
import { fwdConflict, fwdFailureKey, fwdProblemKey } from "./fwdConflict.ts";

const rule = (proto, extra) => ({
  section: "netgrip_fwd_8080_192_168_1_10", name: "", src_dport: "8080", dest_ip: "192.168.1.10",
  dest_port: "80", proto, kind: "forward", managed: true, ...extra,
});
const check = (rules, proto, destIP, extra) =>
  fwdConflict(rules, { srcDport: "8080", destIP, proto, ...extra });

// The same table as TestFwdConflict in internal/modules.
test("the dialog refuses what the router refuses", () => {
  const same = "192.168.1.10", other = "192.168.1.20";
  for (const [existing, proto, destIP, want] of [
    ["tcp", "tcp", same, "duplicate"], ["tcp", "udp", same, "sameHost"], ["tcp", "tcpudp", same, "sameHost"],
    ["tcp", "tcp", other, "duplicate"], ["tcp", "udp", other, undefined], ["tcp", "tcpudp", other, "duplicate"],
    ["udp", "tcp", same, "sameHost"], ["udp", "udp", same, "duplicate"], ["udp", "tcp", other, undefined],
    ["tcp udp", "tcp", same, "duplicate"], ["tcp udp", "udp", other, "duplicate"], ["tcp udp", "tcpudp", same, "duplicate"],
    // No protocol option means TCP and UDP, as firewall4 reads it (#1870).
    ["", "tcp", same, "duplicate"], ["", "udp", same, "duplicate"], ["", "tcpudp", same, "duplicate"],
    ["", "tcp", other, "duplicate"], ["", "udp", other, "duplicate"], ["", "tcpudp", other, "duplicate"],
    ["tcp", "", same, "sameHost"], ["tcp", "", other, "duplicate"],
    ["udp", "", same, "sameHost"], ["udp", "", other, "duplicate"],
    ["tcp udp", "", same, "duplicate"], ["tcp udp", "", other, "duplicate"],
  ]) {
    assert.equal(check([rule(existing)], proto, destIP), want, `${proto} to ${destIP} next to ${existing}`);
  }
});

test("another port, or the rule being edited, does not conflict", () => {
  assert.equal(check([rule("tcp")], "tcp", "192.168.1.10", { srcDport: "9090" }), undefined);
  assert.equal(check([rule("tcp")], "tcpudp", "192.168.1.10", { section: rule("tcp").section }), undefined);
});

test("a rule made elsewhere for that device keeps its own section", () => {
  assert.equal(check([rule("tcp", { section: "mine", managed: false })], "udp", "192.168.1.10"), undefined);
});

// The server's problem codes, translated by the web, including the one for a
// section already taken and the difference between a rollback and a rejected
// write (#1675).
for (const [problem, want] of [
  ["duplicate", "fwd.duplicate"],
  ["same_host", "fwd.duplicateHost"],
  ["section_in_use", "fwd.sectionInUse"],
  [undefined, undefined],
  ["something_else", undefined],
]) {
  test(`problem ${problem} maps to ${want}`, () => {
    assert.equal(fwdProblemKey(problem), want);
  });
}

for (const [problem, rolledBack, want] of [
  ["duplicate", false, "fwd.duplicate"],
  ["same_host", true, "fwd.duplicateHost"],
  ["section_in_use", false, "fwd.sectionInUse"],
  [undefined, false, "fwd.failed"],
  [undefined, true, "fwd.rolledBack"],
  ["unknown", false, "fwd.failed"],
]) {
  test(`failure text for ${problem} rolledBack=${rolledBack} is ${want}`, () => {
    assert.equal(fwdFailureKey(problem, rolledBack), want);
  });
}
