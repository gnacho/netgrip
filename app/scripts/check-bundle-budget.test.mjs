import test from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseInitialAssetRefs, assetCost, fmtKB, heaviestLocaleChunk } from "./check-bundle-budget.mjs";

test("parseInitialAssetRefs picks up src and href but not unrelated attributes", () => {
  const html = `<!doctype html><html><head>
    <link rel="icon" href="/favicon.ico">
    <link rel="modulepreload" href="/assets/ui-abc123.js">
    <link rel="stylesheet" href="/assets/index-def456.css">
  </head><body>
    <script type="module" src="/assets/index-ghi789.js"></script>
  </body></html>`;

  const refs = parseInitialAssetRefs(html);
  assert.deepEqual(
    [...refs].sort(),
    ["/assets/index-def456.css", "/assets/index-ghi789.js", "/assets/ui-abc123.js"].sort()
  );
});

test("parseInitialAssetRefs deduplicates and ignores assets outside /assets/", () => {
  const html = `<link href="/favicon.ico"><script src="/assets/index-aaa.js"></script><script src="/assets/index-aaa.js"></script>`;
  assert.deepEqual(parseInitialAssetRefs(html), ["/assets/index-aaa.js"]);
});

test("assetCost prefers the .gz sibling over the raw file", () => {
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-test-"));
  try {
    writeFileSync(join(dir, "index-aaa.js"), "x".repeat(1000));
    writeFileSync(join(dir, "index-aaa.js.gz"), "x".repeat(300));
    const cost = assetCost(dir, "/index-aaa.js");
    assert.equal(cost.size, 300);
    assert.equal(cost.label, "gzip");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("assetCost falls back to the raw file when there is no .gz", () => {
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-test-"));
  try {
    writeFileSync(join(dir, "demo-aaa.js"), "x".repeat(500));
    const cost = assetCost(dir, "/demo-aaa.js");
    assert.equal(cost.size, 500);
    assert.equal(cost.label, "raw, no .gz found");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("assetCost returns null when the asset does not exist at all", () => {
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-test-"));
  try {
    assert.equal(assetCost(dir, "/missing.js"), null);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("fmtKB renders one decimal place", () => {
  assert.equal(fmtKB(1024), "1.0");
  assert.equal(fmtKB(1536), "1.5");
  assert.equal(fmtKB(0), "0.0");
});

test("heaviestLocaleChunk charges for the heaviest language, never several", () => {
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-locales-"));
  try {
    mkdirSync(join(dir, "assets"), { recursive: true });
    writeFileSync(join(dir, "assets", "es-AAA111.js.gz"), Buffer.alloc(70000));
    writeFileSync(join(dir, "assets", "en-BBB222.js.gz"), Buffer.alloc(65000));
    // A route chunk must not be mistaken for a language bundle.
    writeFileSync(join(dir, "assets", "System-CCC333.js.gz"), Buffer.alloc(90000));

    const found = heaviestLocaleChunk(dir);
    assert.equal(found.ref, "/assets/es-AAA111.js");
    assert.equal(found.size, 70000);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("heaviestLocaleChunk sees the languages added in #1576, not just es and en", () => {
  // The regression this guards: the filter used to spell out `(es|en)`, so a
  // Russian bundle - the heaviest of the ten, Cyrillic gzips worse - would
  // have been invisible to the budget while being the one some visitors pay.
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-ten-"));
  try {
    mkdirSync(join(dir, "assets"), { recursive: true });
    writeFileSync(join(dir, "assets", "en-AAA111.js.gz"), Buffer.alloc(64000));
    writeFileSync(join(dir, "assets", "ru-BBB222.js.gz"), Buffer.alloc(78000));
    writeFileSync(join(dir, "assets", "ja-CCC333.js.gz"), Buffer.alloc(71000));

    const found = heaviestLocaleChunk(dir);
    assert.equal(found.ref, "/assets/ru-BBB222.js");
    assert.equal(found.size, 78000);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("heaviestLocaleChunk returns null when the locales are not separate chunks", () => {
  const dir = mkdtempSync(join(tmpdir(), "bundle-budget-nolocales-"));
  try {
    mkdirSync(join(dir, "assets"), { recursive: true });
    writeFileSync(join(dir, "assets", "index-AAA111.js.gz"), Buffer.alloc(1000));
    assert.equal(heaviestLocaleChunk(dir), null);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
