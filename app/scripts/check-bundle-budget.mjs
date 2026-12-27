#!/usr/bin/env node
// Fails the build if the assets `index.html` references directly (the
// entry script, any eagerly modulepreloaded chunk, the stylesheet) exceed a
// gzip budget. Lazy, route-level page chunks (code-split in #1190) are not
// counted: a visitor on a slow link only pays for the ones they open.
//
// netgrip ships its assets pre-gzipped and serves them with
// Content-Encoding: gzip (see internal/server), so the real cost a browser
// pays is the `.gz` size sitting next to each asset, not the raw one. This
// reads that file directly instead of gzipping anything itself (#1221).
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { LANG_CODES } from "../src/locales/langs.ts";

/**
 * Asset paths (e.g. "/assets/index-abc123.js") that `index.html` references
 * directly via a `src=` or `href=` attribute: the entry script, any
 * modulepreload link, the stylesheet. Lazy route chunks are only reached
 * through a dynamic `import()` inside the entry script, so they never show
 * up as a literal attribute in the HTML and are correctly excluded.
 */
export function parseInitialAssetRefs(html) {
  const refs = new Set();
  for (const m of html.matchAll(/(?:src|href)="(\/assets\/[^"]+\.(?:js|css))"/g)) {
    refs.add(m[1]);
  }
  return [...refs];
}

export const fmtKB = (bytes) => (bytes / 1024).toFixed(1);

/** Resolves the on-disk size to charge for one referenced asset. Prefers
 * the sibling `.gz` (what the server actually sends); falls back to the raw
 * file, which can only overstate the real cost, when no `.gz` exists (e.g.
 * a VITE_DEMO=1 build, which skips the gzip plugin). */
export function assetCost(distDir, ref) {
  const assetPath = join(distDir, ref.replace(/^\//, ""));
  const gzPath = `${assetPath}.gz`;
  if (existsSync(gzPath)) return { size: statSync(gzPath).size, label: "gzip" };
  if (existsSync(assetPath)) return { size: statSync(assetPath).size, label: "raw, no .gz found" };
  return null;
}

/**
 * The language bundles are emitted as `assets/<code>-<hash>.js`, one per
 * catalog in `src/locales`. Only one is ever loaded, so the honest charge is
 * the heaviest of them. Returns null when none is there, which is itself a
 * finding: it means they are no longer separate chunks.
 *
 * The codes come from the one list there is (#1576) instead of being spelled
 * out here: a hardcoded `(es|en)` was already blind to the eight languages
 * added in that issue, and would have let the heaviest one in for free.
 */
export function heaviestLocaleChunk(distDir, names = null) {
  const files = names ?? (existsSync(join(distDir, "assets")) ? readdirSync(join(distDir, "assets")) : []);
  const codes = LANG_CODES.join("|");
  const chunk = new RegExp(`^(${codes})-[A-Za-z0-9_-]+\\.js(\\.gz)?$`);
  const locales = files
    .filter((f) => chunk.test(f))
    .map((f) => f.replace(/\.gz$/, ""));
  let best = null;
  for (const f of new Set(locales)) {
    const cost = assetCost(distDir, `/assets/${f}`);
    if (cost && (!best || cost.size > best.size)) best = { ref: `/assets/${f}`, ...cost };
  }
  return best;
}

function runMain() {
  const here = dirname(fileURLToPath(import.meta.url));
  const distDir = join(here, "..", "..", "internal", "server", "dist");
  const budgetKB = Number(process.env.BUNDLE_BUDGET_KB ?? 310);

  const indexHtmlPath = join(distDir, "index.html");
  if (!existsSync(indexHtmlPath)) {
    console.error(`check-bundle-budget: ${indexHtmlPath} does not exist, run the build first`);
    process.exit(1);
  }
  const html = readFileSync(indexHtmlPath, "utf8");

  const assetRefs = parseInitialAssetRefs(html);
  if (assetRefs.length === 0) {
    console.error(`check-bundle-budget: no asset references found in ${indexHtmlPath}`);
    process.exit(1);
  }

  let totalBytes = 0;
  const rows = [];
  for (const ref of assetRefs) {
    const cost = assetCost(distDir, ref);
    if (!cost) {
      console.error(`check-bundle-budget: referenced asset missing on disk: ${ref}`);
      process.exit(1);
    }
    totalBytes += cost.size;
    rows.push({ ref, ...cost });
  }

  // The active language is fetched by the entry before the app mounts
  // (#1312), so it is not in index.html yet nobody sees a panel without it.
  // Leaving it out would let 60+ KB in for free, which is the opposite of
  // what the budget is for: charge the heaviest of them.
  const locale = heaviestLocaleChunk(distDir);
  if (!locale) {
    console.error(
      "check-bundle-budget: no locale chunk found in dist/assets. If the " +
        "locales stopped being their own lazy chunks, they are back in the " +
        "initial load and this check would silently stop charging for them. " +
        `Looked for ${LANG_CODES.join(", ")}.`
    );
    process.exit(1);
  }
  totalBytes += locale.size;
  rows.push({ ref: `${locale.ref}  (active language, awaited before mount)`, ...locale });

  rows.sort((a, b) => b.size - a.size);
  console.log("Before first paint (index.html references, plus the active language):");
  for (const r of rows) console.log(`  ${fmtKB(r.size).padStart(8)} KB  ${r.ref}  (${r.label})`);
  console.log(`  ${"-".repeat(10)}`);
  console.log(`  ${fmtKB(totalBytes).padStart(8)} KB  total`);
  console.log(`  budget: ${budgetKB} KB`);

  if (totalBytes / 1024 > budgetKB) {
    console.error(
      `\nInitial bundle is ${fmtKB(totalBytes)} KB, over the ${budgetKB} KB budget. ` +
        "Route pages are already lazy (#1190); check whether something new leaked " +
        "into the eager index/ui chunk instead of its own route chunk."
    );
    process.exit(1);
  }
  console.log(`\nOK, ${fmtKB(budgetKB * 1024 - totalBytes)} KB under budget.`);
}

const isMain = process.argv[1] && import.meta.url === `file://${process.argv[1]}`;
if (isMain) runMain();
