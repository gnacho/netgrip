import test from "node:test";
import assert from "node:assert/strict";
import { macAclPayload } from "./macAcl.ts";

const saved = { port: "lan2", mode: "allow", macs: ["aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"], pending: false };

test("changing only the mode sends the saved addresses", () => {
  assert.deepEqual(macAclPayload(saved, { mode: "deny" }), { mode: "deny", macs: saved.macs });
});

test("confirming without editing sends the list as it is", () => {
  assert.deepEqual(macAclPayload({ ...saved, pending: true }, {}), { mode: "allow", macs: saved.macs });
});

test("the edited text replaces the saved addresses, also when it is emptied", () => {
  assert.deepEqual(macAclPayload(saved, { text: " aa:bb:cc:dd:ee:03 \n\n" }), { mode: "allow", macs: ["aa:bb:cc:dd:ee:03"] });
  assert.deepEqual(macAclPayload(saved, { text: "" }), { mode: "allow", macs: [] });
});

test("off sends no addresses", () => {
  assert.deepEqual(macAclPayload(saved, { mode: "off" }), { mode: "off", macs: [] });
});
