import test from "node:test";
import assert from "node:assert/strict";
import { parseChangelog, parseInline } from "./changelog.ts";

test("headings, items and paragraphs are told apart", () => {
  const blocks = parseChangelog("## Before you update\n\nSome text.\n- **MAC lists per port.** Saved deny lists start blocking.\n");
  assert.deepEqual(blocks.map((b) => b.kind), ["heading", "paragraph", "item"]);
  assert.equal(blocks[0].level, 2);
  assert.equal(blocks[0].parts[0].text, "Before you update");
  assert.equal(blocks[1].parts[0].text, "Some text.");
});

test("bold and code are parts, not markers", () => {
  const parts = parseInline("**MAC lists per port.** Saved `deny` lists.");
  assert.deepEqual(parts.map((p) => p.kind), ["bold", "text", "code", "text"]);
  assert.deepEqual(parts[0].parts, [{ kind: "text", text: "MAC lists per port." }]);
  assert.equal(parts[2].text, "deny");
});

test("code inside bold stays code", () => {
  // The 0.93.0 notes have this line in "Before you update".
  const [item] = parseChangelog("- **Files of your own in `/etc/nftables.d`.** If one has an error, firewall changes fail.").filter((b) => b.kind === "item");
  assert.equal(item.parts[0].kind, "bold");
  assert.deepEqual(item.parts[0].parts.map((p) => p.kind), ["text", "code", "text"]);
  assert.equal(item.parts[0].parts[1].text, "/etc/nftables.d");
});

test("an image line becomes a link with its alt text, not raw markdown", () => {
  const [block] = parseChangelog("![Checking the restrictions of a device](https://example.com/a.gif)");
  assert.equal(block.kind, "paragraph");
  assert.equal(block.parts.length, 1);
  assert.deepEqual(block.parts[0], { kind: "image", alt: "Checking the restrictions of a device", href: "https://example.com/a.gif" });
});

test("a link is a link and a plain asterisk stays text", () => {
  assert.deepEqual(parseInline("see [the guide](https://example.com/g)")[1], {
    kind: "link",
    parts: [{ kind: "text", text: "the guide" }],
    href: "https://example.com/g",
  });
  assert.deepEqual(parseInline("2 * 3 are not bold"), [{ kind: "text", text: "2 * 3 are not bold" }]);
});

test("trailer lines and blank lines are dropped; CRLF works", () => {
  const blocks = parseChangelog("Title line\r\nCo-authored-by: someone\r\n\r\nSigned-off-by: x\r\nReviewed-by: y\r\nEnd line\r\n");
  assert.deepEqual(blocks.map((b) => b.kind), ["paragraph", "paragraph"]);
  assert.equal(blocks[0].parts[0].text, "Title line");
  assert.equal(blocks[1].parts[0].text, "End line");
});

test("empty notes give no block", () => {
  assert.deepEqual(parseChangelog(""), []);
  assert.deepEqual(parseChangelog(undefined), []);
});
