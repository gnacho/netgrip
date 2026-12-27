import test from "node:test";
import assert from "node:assert/strict";
import { oneRowPerBlock } from "./firewallBlocks.ts";

test("a client block is one row, and nothing else is hidden", () => {
  const list = (...sections) => oneRowPerBlock(sections.map((section) => ({ section }))).map((r) => r.section);
  assert.deepEqual(
    list("netgrip_block_aa", "netgrip_block_aa_fwd", "netgrip_parental_aa", "netgrip_parental_aa_fwd", "netgrip_vlan20", "netgrip_vlan20_fwd"),
    ["netgrip_block_aa", "netgrip_parental_aa", "netgrip_vlan20", "netgrip_vlan20_fwd"],
  );
  // A second rule on its own still blocks something: it has to be visible.
  assert.deepEqual(list("netgrip_block_aa_fwd"), ["netgrip_block_aa_fwd"]);
});
