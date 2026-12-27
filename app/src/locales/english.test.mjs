// en.ts shipped two help cards written in Spanish (#1654), and every gate the
// catalogs have passed them: the key sets matched, the plural forms matched,
// the placeholders matched, the strings were referenced and inside the length
// cap. Each of those checks the shape of a catalog. None of them checked that
// the English is English.
//
// This is not a language detector and should not pretend to be one. It catches
// the shape the mistake actually takes, which is a whole paragraph pasted into
// the wrong file: a string in en.ts carrying three or more distinct Spanish
// function words that English does not use as whole words. Measured on the
// tree where this was written, the detector hits 0 of the 3950 strings in
// en.ts - 0 even with the threshold at two - against 356 in es.ts, which is
// the control below: a detector that found nothing in Spanish either would be
// passing by looking the other way.
//
// What it misses, deliberately: help.apsStatus.title and help.cron.title were
// also Spanish and are too short to carry three function words. Titles are two
// or three words and no heuristic of this kind reaches them. The paragraph
// underneath is what gives the mistake away.
import test from "node:test";
import assert from "node:assert/strict";
import en from "./en.ts";
import es from "./es.ts";
import { leafKeys, value } from "./shared.mjs";

/**
 * Spanish function words that are not also English words. "no" is the obvious
 * exclusion: it is spelled the same in both and appears all over an English
 * panel ("no scheduled tasks", "no port"). Same reasoning keeps out "a", "me"
 * and "son".
 */
const SPANISH_FUNCTION_WORDS = [
  "que", "los", "las", "para", "con", "por", "una", "como", "cuando", "donde",
  "esta", "este", "esto", "desde", "hasta", "sobre", "pero", "porque", "del",
  "sus", "hay", "tiene", "tienen", "puedes", "aqui", "aquí", "está", "están",
  "cada", "otro", "otra", "todos", "todas", "entre", "sin", "muy", "más",
  "mismo", "misma",
];

const WORDS = new RegExp(`\\b(${SPANISH_FUNCTION_WORDS.join("|")})\\b`, "gi");

/** How many DISTINCT Spanish function words a string carries. Distinct, so a
 *  sentence repeating "para" five times still scores one. */
export function spanishScore(text) {
  return new Set(String(text).toLowerCase().match(WORDS) ?? []).size;
}

const THRESHOLD = 3;

/** Every leaf string of a catalog, as [key, text] pairs. */
function strings(tree) {
  return leafKeys(tree)
    .map((key) => [key, value(tree, key)])
    .filter(([, text]) => typeof text === "string");
}

test("no string in en.ts is written in Spanish", () => {
  const offenders = strings(en)
    .filter(([, text]) => spanishScore(text) >= THRESHOLD)
    .map(([key, text]) => `${key}: ${text.slice(0, 80)}`);

  assert.deepEqual(
    offenders,
    [],
    `en.ts carries ${offenders.length} string(s) that read as Spanish, which is what #1654 was:\n  ${offenders.join("\n  ")}`,
  );
});

test("the detector finds Spanish in es.ts, so it is looking at the right thing", () => {
  // The control. Without it this file passes by never matching anything, which
  // is exactly how the bug it guards against got through in the first place.
  const spanish = strings(es).filter(([, text]) => spanishScore(text) >= THRESHOLD);

  assert.ok(
    spanish.length > 100,
    `the detector only recognised ${spanish.length} Spanish strings in es.ts out of ${strings(es).length}; ` +
      `it found 356 when written, so something has broken it and the en.ts check above is now worthless`,
  );
});
