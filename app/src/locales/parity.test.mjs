// The two key trees have to match exactly.
//
// Once only the active language is loaded (#1312), there is no cross-language
// fallback left: a key missing from the language in use renders as the literal
// key. That is what #1313 was, four `dpi.*` keys absent from English showing
// up raw in the Websites card.
//
// Node strips the types off these .ts modules on import, so the test reads the
// same objects the app does instead of parsing the files.
import test from "node:test";
import assert from "node:assert/strict";
import es from "./es.ts";
import en from "./en.ts";

/** Every leaf path of a nested translation object, dotted. Arrays count as
 * leaves: i18next returns them whole. */
function leafKeys(obj, prefix = "") {
  return Object.entries(obj).flatMap(([k, v]) =>
    v && typeof v === "object" && !Array.isArray(v)
      ? leafKeys(v, `${prefix}${k}.`)
      : [`${prefix}${k}`],
  );
}

test("es and en declare exactly the same keys", () => {
  const spanish = new Set(leafKeys(es));
  const english = new Set(leafKeys(en));

  const onlyES = [...spanish].filter((k) => !english.has(k)).sort();
  const onlyEN = [...english].filter((k) => !spanish.has(k)).sort();

  assert.deepEqual(onlyES, [], `keys missing from en.ts: ${onlyES.join(", ")}`);
  assert.deepEqual(onlyEN, [], `keys missing from es.ts: ${onlyEN.join(", ")}`);
  assert.equal(spanish.size, english.size);
});

test("no key is left empty in either language", () => {
  const empties = (obj, lang) =>
    leafKeys(obj).filter((path) => {
      const value = path.split(".").reduce((o, k) => o?.[k], obj);
      return typeof value === "string" && value.trim() === "";
    }).map((p) => `${lang}:${p}`);

  assert.deepEqual([...empties(es, "es"), ...empties(en, "en")], []);
});
