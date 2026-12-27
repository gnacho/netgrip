// Una clave con { count } se declara en varias formas - devices_one,
// devices_other - y ninguna prueba miraba si estaban TODAS. Las otras tres no
// pueden: rendered.test.mjs pregunta si la clave esta declarada y cualquier
// forma le sirve (`t("drift.changes", { count })` no nombra ninguna), parity
// compara los arboles entre si, y unreferenced pregunta lo contrario.
//
// Borrar la mitad de una pareja en los dos idiomas pasaba la suite entera, e
// i18next pinta la clave cruda para el recuento que se quedo sin forma (#1391):
//
//     declaradas: changes_other
//     t("drift.changes", {count:1}) -> "drift.changes"
//
// Con diez idiomas (#1576) la pregunta ya no es "estan las dos formas": es
// "estan las que ESTE idioma necesita", que son tres en ruso, dos en las
// europeas y una sola en chino, japones y coreano. Quien lo decide es
// Intl.PluralRules, no el ingles: pedirle `_one` al japones son 41 cadenas que
// no se pintan nunca, y no pedirle `_few` al ruso son 41 claves crudas.
import test from "node:test";
import assert from "node:assert/strict";
import { catalogs, pluralBases, requiredPluralCategories } from "./shared.mjs";

const trees = await catalogs();

test("the scan still finds the plural keys", () => {
  for (const [lang, tree] of trees) {
    const found = pluralBases(tree).size;
    assert.ok(found >= 30, `${lang}: solo ${found} claves plurales, se esperaban 30+`);
  }
});

test("every plural key declares the forms its language needs", () => {
  const missing = [];
  for (const [lang, tree] of trees) {
    const required = [...requiredPluralCategories(lang)].sort();
    for (const [base, forms] of pluralBases(tree)) {
      const absent = required.filter((form) => !forms.has(form));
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
  // igual de bien que devices_other y no lo lee nadie. Y en japones, un
  // `_one` copiado del ingles es una cadena que no se pinta jamas.
  const extra = [];
  for (const [lang, tree] of trees) {
    const used = new Intl.PluralRules(lang).resolvedOptions().pluralCategories;
    for (const [base, forms] of pluralBases(tree)) {
      for (const form of forms) {
        if (!used.includes(form)) extra.push(`${lang} ${base}_${form} (${lang} usa ${used.join(", ")})`);
      }
    }
  }
  assert.deepEqual(extra, [], `${extra.length} forma(s) que el idioma no selecciona:\n${extra.join("\n")}`);
});

test("every language pluralizes the same keys", () => {
  // La paridad de familias ya lo cubre, pero el mensaje que da es una lista de
  // claves sueltas; aqui se lee como lo que es.
  const english = new Set(pluralBases(trees.find(([lang]) => lang === "en")[1]).keys());
  const differing = [];
  for (const [lang, tree] of trees) {
    if (lang === "en") continue;
    const own = new Set(pluralBases(tree).keys());
    for (const base of english) if (!own.has(base)) differing.push(`${base}: en lo pluraliza y ${lang} no`);
  }
  assert.deepEqual(differing, [], differing.join("\n"));
});
