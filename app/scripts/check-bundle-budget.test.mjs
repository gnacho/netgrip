import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseInitialAssetRefs, assetCost, fmtKB } from "./check-bundle-budget.mjs";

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
