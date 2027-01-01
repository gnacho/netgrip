// Checks that the website speaks the same fifteen languages everywhere:
// every catalog has the keys of `en` in the same order, keeps its HTML tags
// and {TOKENS}, uses no em or en dash, and index.html offers each language in
// the picker and in hreflang. Run with: node landing/check-i18n.mjs
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ["en", "de", "es", "fr", "id", "it", "pt", "tr", "vi", "ru", "zh", "ja", "ko", "hi", "bn"];
const errors = [];

// es and en live inside app.js, the rest in i18n/<code>.json.
const app = readFileSync(join(here, "app.js"), "utf8");
const start = app.indexOf("const I18N = {");
const end = app.indexOf("\n};", start);
const inline = new Function(`return ${app.slice(start + "const I18N = ".length, end + 2)}`)();
const catalogs = { es: inline.es, en: inline.en };
for (const f of readdirSync(join(here, "i18n"))) {
  if (f.endsWith(".json")) catalogs[f.slice(0, -5)] = JSON.parse(readFileSync(join(here, "i18n", f), "utf8"));
}

const extra = Object.keys(catalogs).filter((l) => !LANGS.includes(l));
if (extra.length) errors.push(`catalogs for unknown languages: ${extra.join(", ")}`);

// Tags and tokens, without the translatable attributes.
const shape = (s) => (s.match(/<[^>]+>|\{[A-Z_]+\}/g) || [])
  .map((t) => t.replace(/(alt|title|aria-label)="[^"]*"/g, ""))
  .sort()
  .join("|");

const ref = Object.keys(catalogs.en);
for (const lang of LANGS) {
  const dict = catalogs[lang];
  if (!dict) { errors.push(`${lang}: no catalog`); continue; }
  const keys = Object.keys(dict);
  const missing = ref.filter((k) => !(k in dict));
  const unknown = keys.filter((k) => !ref.includes(k));
  if (missing.length) errors.push(`${lang}: missing ${missing.join(", ")}`);
  if (unknown.length) errors.push(`${lang}: not in en ${unknown.join(", ")}`);
  if (!missing.length && !unknown.length && keys.some((k, i) => k !== ref[i])) errors.push(`${lang}: keys out of order`);
  for (const k of keys) {
    const v = dict[k];
    if (typeof v !== "string" || !v.trim()) { errors.push(`${lang}.${k}: empty`); continue; }
    if (/[\u2013\u2014]/.test(v)) errors.push(`${lang}.${k}: em or en dash`);
    if (k in catalogs.en && shape(v) !== shape(catalogs.en[k])) errors.push(`${lang}.${k}: tags or tokens differ from en`);
  }
}

const html = readFileSync(join(here, "index.html"), "utf8");
for (const lang of LANGS) {
  if (!html.includes(`<option value="${lang}"`)) errors.push(`index.html: ${lang} missing from the picker`);
  if (!html.includes(`hreflang="${lang}" href="https://netgrip.cloudless.club/?lang=${lang}"`)) errors.push(`index.html: no hreflang for ${lang}`);
}
for (const [, key] of html.matchAll(/data-i18n(?:-alt|-aria)?="([^"]+)"/g)) {
  if (!(key in catalogs.en)) errors.push(`index.html: data-i18n key ${key} is not in the catalogs`);
}

if (errors.length) {
  console.error(errors.join("\n"));
  process.exit(1);
}
console.log(`landing i18n: ${LANGS.length} languages, ${ref.length} keys each, OK`);
