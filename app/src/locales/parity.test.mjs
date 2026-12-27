// Los diez arboles de claves tienen que coincidir con el ingles.
//
// Una vez que solo se carga el idioma activo (#1312) no queda ningun respaldo
// entre idiomas: una clave que le falte al idioma en uso se pinta como la clave
// cruda. Eso fue #1313, cuatro claves `dpi.*` ausentes del ingles saliendo tal
// cual en la tarjeta de Webs.
//
// Con dos idiomas esto era un diff entre dos listas. Con diez (#1576) es la
// puerta que decide si una release puede salir: una cadena nueva en ingles
// falla aqui hasta que los otros nueve la tienen, y el fallo nombra la clave
// exacta, que es lo unico accionable cuando faltan veinte.
//
// Node quita los tipos de estos modulos .ts al importarlos, asi que la prueba
// lee los mismos objetos que la app.
import test from "node:test";
import assert from "node:assert/strict";
import {
  catalogFiles,
  catalogs,
  langCodes,
  leafKeys,
  placeholders,
  pluralBases,
  requiredPluralCategories,
} from "./shared.mjs";

const BASE = "en";
const codes = await langCodes();
const trees = new Map(await catalogs());
const base = trees.get(BASE);

/** Las claves que no son de plural, que son las que tienen que estar en todos
 *  los idiomas con el mismo nombre. */
const plainKeys = (tree) => {
  const bases = pluralBases(tree);
  return new Set(leafKeys(tree).filter((k) => !bases.has(k.slice(0, k.lastIndexOf("_")))));
};

const at = (tree, key) => key.split(".").reduce((node, part) => node?.[part], tree);

test("the language list and the catalogs on disk are the same set", () => {
  // Un catalogo sin entrada en LANGS no se puede elegir y nadie lo ve; una
  // entrada sin catalogo rompe el import dinamico al cambiar de idioma. Las
  // dos mitades de "un idioma a medio anadir".
  assert.deepEqual(catalogFiles(), [...codes].sort());
});

test("every language declares the same keys as English", () => {
  const english = plainKeys(base);
  const problems = [];
  for (const [lang, tree] of trees) {
    if (lang === BASE) continue;
    const own = plainKeys(tree);
    const missing = [...english].filter((k) => !own.has(k)).sort();
    const extra = [...own].filter((k) => !english.has(k)).sort();
    for (const k of missing) problems.push(`${lang}: falta ${k}`);
    for (const k of extra) problems.push(`${lang}: sobra ${k} (ya no existe en en.ts)`);
  }
  assert.deepEqual(problems, [], `${problems.length} clave(s) sin pareja:\n${problems.join("\n")}`);
});

test("every language declares the same plural families as English", () => {
  // Las FORMAS son cosa de cada gramatica (plurals.test.mjs), pero la familia
  // tiene que existir: si el ingles pluraliza "clients", el ruso tambien lo
  // cuenta, aunque lo resuelva con tres cadenas y el japones con una.
  const english = new Set(pluralBases(base).keys());
  const problems = [];
  for (const [lang, tree] of trees) {
    if (lang === BASE) continue;
    const own = new Set(pluralBases(tree).keys());
    for (const k of english) if (!own.has(k)) problems.push(`${lang}: falta la familia ${k}_*`);
    // Que un idioma pluralice algo que el ingles resuelve con una sola cadena
    // es legitimo, pero entonces el ingles tiene que declarar esa clave llana.
    for (const k of own) {
      if (!english.has(k) && at(base, k) === undefined) {
        problems.push(`${lang}: la familia ${k}_* no existe en en.ts ni como clave llana`);
      }
    }
  }
  assert.deepEqual(problems, [], `${problems.length} familia(s) descuadrada(s):\n${problems.join("\n")}`);
});

test("no key is left empty in any language", () => {
  const empties = [];
  for (const [lang, tree] of trees) {
    for (const key of leafKeys(tree)) {
      const value = at(tree, key);
      if (typeof value === "string" && value.trim() === "") empties.push(`${lang}:${key}`);
    }
  }
  assert.deepEqual(empties, []);
});

/** Variables que i18next inyecta en TODA clave, se pidan o no: `machine` sale
 *  del rol detectado del equipo (#941, "Contraseña del router"). Una traduccion
 *  puede usarlas aunque el ingles no lo haga, porque la frase natural en ese
 *  idioma nombre al aparato donde la inglesa no lo necesita: en.ts dice "Admin
 *  password" y es.ts "Contraseña del {{machine}}". Lo que no vale es inventar
 *  una variable que nadie pasa, que se pinta literal. */
const GLOBAL_VARS = ["machine"];

test("no translation loses a placeholder of the original", () => {
  // Un {{count}} que se pierde en la traduccion no falla: pinta la frase sin el
  // numero, que es peor que la clave cruda porque parece correcta. Al reves -
  // una variable de mas - solo se acepta si es una de las globales.
  const problems = [];
  for (const [lang, tree] of trees) {
    if (lang === BASE) continue;
    for (const key of leafKeys(tree)) {
      const want = at(base, key);
      const got = at(tree, key);
      if (typeof want !== "string" || typeof got !== "string") continue;
      const original = placeholders(want);
      const translated = placeholders(got);
      const lost = original.filter((v) => !translated.includes(v));
      const invented = translated.filter((v) => !original.includes(v) && !GLOBAL_VARS.includes(v));
      for (const v of lost) problems.push(`${lang}:${key} ha perdido {{${v}}}`);
      for (const v of invented) problems.push(`${lang}:${key} usa {{${v}}}, que nadie le pasa`);
    }
  }
  assert.deepEqual(problems, [], `${problems.length} placeholder(s) descuadrados:\n${problems.join("\n")}`);
});

test("a plural form carries the placeholders of the English form it stands for", () => {
  // Las formas no se comparan una a una: el ruso tiene tres donde el ingles
  // tiene dos. La referencia es la forma del MISMO nombre si el ingles la
  // declara, y si no la `other`, que es la que lleva el recuento.
  //
  // El matiz importa en el singular: "1 image ahead" escribe el numero en
  // letra y no interpola nada, asi que exigirle {{count}} al `_one` de los
  // otros idiomas seria pedirles que digan "{{count}} imagen", que es peor
  // castellano por una prueba mal planteada.
  const problems = [];
  const englishBases = pluralBases(base);
  for (const [lang, tree] of trees) {
    if (lang === BASE) continue;
    for (const [familyBase, forms] of pluralBases(tree)) {
      if (!englishBases.has(familyBase)) continue;
      for (const form of forms) {
        const reference = at(base, `${familyBase}_${form}`) ?? at(base, `${familyBase}_other`);
        const want = placeholders(reference);
        const got = placeholders(at(tree, `${familyBase}_${form}`));
        const lost = want.filter((v) => !got.includes(v));
        const invented = got.filter((v) => !want.includes(v) && !GLOBAL_VARS.includes(v));
        for (const v of lost) problems.push(`${lang}:${familyBase}_${form} ha perdido {{${v}}}`);
        for (const v of invented) problems.push(`${lang}:${familyBase}_${form} usa {{${v}}}, que nadie le pasa`);
      }
    }
  }
  assert.deepEqual(problems, [], problems.join("\n"));
});

test("Intl agrees that each language needs the forms this suite asks for", () => {
  // El suelo de la prueba de plurales: si una version de Node cambiara las
  // categorias de un idioma, lo mejor es enterarse aqui y no por un panel que
  // pinta claves crudas en ruso.
  assert.deepEqual([...requiredPluralCategories("en")].sort(), ["one", "other"]);
  assert.deepEqual([...requiredPluralCategories("ru")].sort(), ["few", "many", "one"]);
  assert.deepEqual([...requiredPluralCategories("ja")].sort(), ["other"]);
});
