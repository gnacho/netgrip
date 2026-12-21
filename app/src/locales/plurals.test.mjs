// Una clave con { count } se declara en varias formas - devices_one,
// devices_other - y ninguna prueba miraba si estaban TODAS. Las otras tres no
// pueden: rendered.test.mjs pregunta si la clave esta declarada y cualquier
// forma le sirve (`t("drift.changes", { count })` no nombra ninguna), parity
// compara los dos idiomas entre si, y unreferenced pregunta lo contrario.
//
// Borrar la mitad de una pareja en los dos idiomas pasaba la suite entera, e
// i18next pinta la clave cruda para el recuento que se quedo sin forma (#1391):
//
//     declaradas: changes_other
//     t("drift.changes", {count:1}) -> "drift.changes"
import test from "node:test";
import assert from "node:assert/strict";
import es from "./es.ts";
import en from "./en.ts";
import { leafKeys, PLURAL_SUFFIXES } from "./shared.mjs";

const TREES = [["es", es], ["en", en]];

/** Los sufijos de PLURAL_SUFFIXES, sin la forma llana. */
const SUFFIXES = PLURAL_SUFFIXES.filter((s) => s).map((s) => s.slice(1));

/** Las categorias que i18next pide a un idioma son las de Intl: para es son
 *  one, many y other; para en, one y other.
 *
 *  Se exigen one y other, no todas. "many" en espanol es el millon
 *  ("un millon de cambios"), y medido con el es.ts real:
 *
 *      t("drift.changes", {count:1000000}) -> "drift.changes"
 *
 *  Es decir, ya falla hoy en las 35 claves plurales del panel. No se arregla
 *  aqui porque ningun recuento de este panel llega a un millon - son clientes,
 *  puertos, MACs, reglas - y escribir 35 cadenas para un caso inalcanzable es
 *  el tipo de texto sin lector que #1370 lleva todo el dia retirando. Si algun
 *  dia se cuenta algo que pueda llegar ahi, esta es la linea que hay que
 *  cambiar. */
const REQUIRED = ["one", "other"];

/** Las bases plurales de un arbol: devices_one y devices_other dan
 *  { "wifi.devices": Set{one, other} }. */
function pluralBases(tree) {
  const bases = new Map();
  for (const key of leafKeys(tree)) {
    const at = key.lastIndexOf("_");
    if (at === -1) continue;
    const suffix = key.slice(at + 1);
    if (!SUFFIXES.includes(suffix)) continue;
    const base = key.slice(0, at);
    if (!bases.has(base)) bases.set(base, new Set());
    bases.get(base).add(suffix);
  }
  return bases;
}

test("the scan still finds the plural keys", () => {
  for (const [lang, tree] of TREES) {
    const found = pluralBases(tree).size;
    assert.ok(found >= 30, `${lang}: solo ${found} claves plurales, se esperaban 30+`);
  }
});

test("every plural key declares the forms its language needs", () => {
  const missing = [];
  for (const [lang, tree] of TREES) {
    for (const [base, forms] of pluralBases(tree)) {
      const absent = REQUIRED.filter((form) => !forms.has(form));
      if (absent.length) {
        missing.push(`${lang} ${base} tiene {${[...forms].sort()}} y le falta {${absent}}`);
      }
    }
  }
  assert.deepEqual(
    missing,
    [],
    `${missing.length} clave(s) plural(es) incompleta(s), que i18next pinta como la clave cruda:\n${missing.join("\n")}`,
  );
});

test("no plural key carries a form its language never selects", () => {
  // Un sufijo de mas suele ser un sufijo mal escrito: devices_oter se declara
  // igual de bien que devices_other y no lo lee nadie.
  const extra = [];
  for (const [lang, tree] of TREES) {
    const used = new Intl.PluralRules(lang).resolvedOptions().pluralCategories;
    for (const [base, forms] of pluralBases(tree)) {
      for (const form of forms) {
        if (!used.includes(form)) extra.push(`${lang} ${base}_${form} (${lang} usa ${used.join(", ")})`);
      }
    }
  }
  assert.deepEqual(extra, [], `${extra.length} forma(s) que el idioma no selecciona:\n${extra.join("\n")}`);
});

test("both languages declare the same plural forms", () => {
  // La paridad de claves ya lo cubre, pero el mensaje que da es una lista de
  // claves sueltas; aqui se lee como lo que es.
  const [esBases, enBases] = TREES.map(([, tree]) => pluralBases(tree));
  const differing = [];
  for (const [base, forms] of esBases) {
    const other = enBases.get(base);
    const a = [...forms].sort().join("+");
    const b = other ? [...other].sort().join("+") : "(no esta)";
    if (a !== b) differing.push(`${base}: es {${a}} vs en {${b}}`);
  }
  assert.deepEqual(differing, [], differing.join("\n"));
});
