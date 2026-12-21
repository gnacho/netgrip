// Lo que se lee junto a un control cabe en una línea; lo que necesita tres
// frases vive en la ayuda (#1335).
//
// La regla no es una lista de excepciones: sale del sitio donde se pinta cada
// cadena. Un <p> dentro de una tarjeta, un Banner o las props description /
// hint / disabledReason se leen siempre, estén o no a cuento, así que van
// acotados. El cuerpo de un HelpTip, de un modal o de un ConfirmDialog es
// justo el destino del detalle y no lleva tope: ahí la prosa es la función.
//
// De esa forma una cadena larga nueva no se puede colar en una tarjeta sin que
// esto falle, y moverla a la ayuda es la manera de arreglarlo.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import es from "./es.ts";
import en from "./en.ts";

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), "..");

/** Límite en caracteres de una cadena que se lee pegada a un control. */
const INLINE_MAX = 220;

function tsxFiles(dir) {
  return readdirSync(dir).flatMap((entry) => {
    const path = join(dir, entry);
    if (statSync(path).isDirectory()) return entry === "locales" ? [] : tsxFiles(path);
    return entry.endsWith(".tsx") ? [path] : [];
  });
}

/** Componentes cuyo contenido es el destino del detalle: lo que hay dentro no
 *  se lee de pasada, se abre a proposito. Un <p> dentro de uno de estos no es
 *  prosa pegada a un control aunque lo parezca por la etiqueta. */
const EXEMPT_CONTAINERS = ["Modal", "ConfirmDialog", "Dialog", "Sheet"];

/** Rangos [inicio, fin) del fuente ocupados por esos componentes, emparejando
 *  apertura y cierre con una pila para que un modal dentro de otro cuente. */
function exemptRanges(src) {
  const ranges = [];
  for (const name of EXEMPT_CONTAINERS) {
    const marks = [
      ...src.matchAll(new RegExp(`<${name}(?=[\\s>])`, "g")) ,
    ].map((m) => ({ at: m.index, open: true }))
      .concat([...src.matchAll(new RegExp(`</${name}>`, "g"))].map((m) => ({ at: m.index + m[0].length, open: false })))
      .sort((a, b) => a.at - b.at);
    const stack = [];
    for (const mark of marks) {
      if (mark.open) stack.push(mark.at);
      else if (stack.length) {
        const from = stack.pop();
        if (stack.length === 0) ranges.push([from, mark.at]);
      }
    }
  }
  return ranges;
}

const inside = (ranges, at) => ranges.some(([from, to]) => at >= from && at < to);

/** Sitios de render que se leen siempre, con la clave que pintan.
 *
 *  `exempt` marca los que dejan de contar dentro de un Modal: un párrafo
 *  suelto ahí es el cuerpo del modal, que es justo donde el detalle debe
 *  estar. Las props NO se eximen: un `hint` cuelga de su campo lo mismo en
 *  una tarjeta que en un modal de edición, y la mitad de los formularios del
 *  panel viven dentro de uno. */
const INLINE_SITES = [
  // <p className="text-small text-muted">{t("…")}</p>
  { re: /<p[^>]*>\{t\(\s*"([\w.-]+)"/g, exempt: true },
  // <Banner tone="info">{t("…")}</Banner>
  { re: /<Banner[^>]*>\s*\{t\(\s*"([\w.-]+)"/g, exempt: true },
  // description={t("…")} / hint={…} / disabledReason={…}
  { re: /\b(?:description|hint|disabledReason)=\{t\(\s*"([\w.-]+)"/g, exempt: false },
];

function inlineKeys() {
  const keys = new Map();
  for (const file of tsxFiles(srcRoot)) {
    const src = readFileSync(file, "utf8");
    const exempt = exemptRanges(src);
    for (const site of INLINE_SITES) {
      for (const m of src.matchAll(site.re)) {
        if (site.exempt && inside(exempt, m.index)) continue;
        if (!keys.has(m[1])) keys.set(m[1], file.slice(srcRoot.length + 1));
      }
    }
  }
  return keys;
}

const value = (tree, key) => key.split(".").reduce((node, part) => node?.[part], tree);

/** Las formas que puede tener una clave: la llana y las de plural, que es
 *  como se declaran las que se pintan con { count } ("wifi.devices" vive en
 *  el fichero como devices_one / devices_other). */
const PLURAL_SUFFIXES = ["", "_zero", "_one", "_two", "_few", "_many", "_other"];

function variants(tree, key) {
  return PLURAL_SUFFIXES
    .map((suffix) => value(tree, key + suffix))
    .filter((text) => typeof text === "string");
}

test("the regexes still find the render sites", () => {
  const keys = inlineKeys();
  // Sin este suelo, un cambio de estilo en los componentes convertiría la
  // prueba de abajo en una prueba de nada: cero claves, cero fallos.
  assert.ok(keys.size > 300, `solo ${keys.size} claves inline, se esperaban ~390`);
});

test("no inline string is a paragraph", () => {
  const over = [];
  for (const [key, where] of inlineKeys()) {
    for (const [lang, tree] of [["es", es], ["en", en]]) {
      for (const text of variants(tree, key)) {
        if (text.length > INLINE_MAX) {
          over.push(`${where} ${lang}:${key} (${text.length} > ${INLINE_MAX})`);
        }
      }
    }
  }
  assert.deepEqual(over, [],
    `prosa pegada a un control; el detalle va a un HelpTip:\n${over.join("\n")}`);
});

test("every key rendered inline exists in both languages", () => {
  // Un fallo de esto es la clave cruda pintada en la tarjeta, que es como se
  // vio que ports.isoDesc seguía referenciada tras quitarla.
  const missing = [];
  for (const [key, where] of inlineKeys()) {
    for (const [lang, tree] of [["es", es], ["en", en]]) {
      if (variants(tree, key).length === 0) missing.push(`${where} ${lang}:${key}`);
    }
  }
  assert.deepEqual(missing, []);
});
