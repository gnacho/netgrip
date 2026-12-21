// El detector de claves muertas (#1353) da por viva cualquier clave que encaje
// con el trozo fijo de una plantilla: `help.${h}.title` deja viva a todo
// help.*.title sin que nadie nombre ninguna. Eso es correcto para su pregunta
// - afirma "nadie lee esto" y nunca lo contrario - pero deja un agujero por el
// otro lado: una clave que SOLO vive por plantilla se puede borrar de los dos
// idiomas y no falla nada. Medido con el panel entero (#1385):
//
//     borrar selfupdate.stepDownloading de es.ts y en.ts -> 105/105, pass
//     y la tarjeta de actualizacion pinta "selfupdate.stepDownloading"
//
// Ninguna de las otras pruebas puede verlo: rendered busca la clave en el
// fuente y aqui no esta escrita, parity compara los dos idiomas y borrarla de
// ambos los deja iguales, unreferenced pregunta lo contrario.
//
// El valor que la plantilla pega delante o detras sale de los datos - del
// servidor, de un estado, de un indice - asi que no hay forma de enumerarlo
// desde el fuente. Lo que si se puede es CONGELAR las que hay: si una clave
// esta en esta lista, alguien la pinta, y borrarla es una regresion hasta que
// se borre tambien su linea de aqui. Es la misma mecanica que
// unreferenced-baseline.txt y por el motivo contrario.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import es from "./es.ts";
import en from "./en.ts";
import {
  leafKeys,
  literalKeys,
  localesDir,
  sourceText,
  templateAffixes,
  variants,
  withoutPluralSuffix,
} from "./shared.mjs";

const baselinePath = join(localesDir, "templated-baseline.txt");

const { sources, panel: panelCode, go: goCode } = sourceText();
const literals = literalKeys(panelCode, goCode);
const { prefixes, suffixes } = templateAffixes(panelCode);

/** La plantilla que mantiene viva una clave, o null si la nombra alguien. Se
 *  devuelve el afijo mas largo que encaja: con `help.` y `help.lan.` en el
 *  fuente, help.lan.title cuenta en la segunda, que es la que la describe. */
function keptAliveBy(key) {
  const plain = withoutPluralSuffix(key);
  if (literals.has(key) || literals.has(plain)) return null;
  const longest = (set, matches) =>
    [...set].filter((affix) => matches(affix)).sort((a, b) => b.length - a.length)[0];
  const prefix = longest(prefixes, (p) => plain.startsWith(p));
  if (prefix) return `${prefix}\${}`;
  const suffix = longest(suffixes, (s) => plain.endsWith(s));
  return suffix ? `\${}${suffix}` : null;
}

/** Las claves vivas solo por plantilla, agrupadas por la plantilla que las
 *  salva. Sobre es.ts, que es el idioma de referencia de parity. */
function templatedKeys() {
  const groups = new Map();
  for (const key of leafKeys(es)) {
    const affix = keptAliveBy(key);
    if (!affix) continue;
    if (!groups.has(affix)) groups.set(affix, []);
    groups.get(affix).push(key);
  }
  return new Map([...groups].sort().map(([affix, keys]) => [affix, keys.sort()]));
}

const groups = templatedKeys();
const found = [...groups.values()].flat();

function baseline() {
  return readFileSync(baselinePath, "utf8")
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith("#"));
}

if (process.env.UPDATE_BASELINE === "1") {
  const header = [
    "# Claves que ningun fuente del panel nombra y que solo viven porque una",
    "# plantilla les pega algo delante o detras (#1385). Estan AQUI para que",
    "# borrarlas falle: nadie mas se entera, ni siquiera el propio panel, que",
    "# pintaria la clave cruda.",
    "#",
    "# Al añadir una cadena a una de estas familias hay que añadir su linea.",
    "# Al retirar una de verdad - cuando muere su plantilla - hay que quitarla.",
    `# Regenerar: UPDATE_BASELINE=1 node --test src/locales/templated.test.mjs`,
    "",
  ];
  const body = [...groups].map(([affix, keys]) => [`# ${affix}  (${keys.length})`, ...keys, ""].join("\n"));
  writeFileSync(baselinePath, `${header.join("\n")}${body.join("\n")}`);
  console.log(`templated-baseline.txt -> ${found.length} claves en ${groups.size} plantillas`);
}

test("the scan still reads the panel", () => {
  // Un barrido roto no puede leerse como "ninguna clave en peligro".
  assert.ok(sources.length > 100, `solo ${sources.length} fuentes de panel`);
  assert.ok(prefixes.size + suffixes.size >= 20, `solo ${prefixes.size + suffixes.size} plantillas`);
  assert.ok(groups.size >= 10, `solo ${groups.size} familias con claves propias`);
});

test("every templated string is still there, in both languages", () => {
  // El agujero: la clave esta en la lista porque alguien la pinta, pero el
  // panel no la escribe en ningun sitio, asi que esto es lo unico que la ata.
  const gone = [];
  for (const key of baseline()) {
    for (const [lang, tree] of [["es", es], ["en", en]]) {
      if (!variants(tree, key).length) gone.push(`${lang} ${key}`);
    }
  }
  assert.deepEqual(
    gone,
    [],
    `${gone.length} cadena(s) que una plantilla sigue pintando y ya no existen; el panel pintaria la clave cruda:\n${gone.join("\n")}`,
  );
});

test("the list has no stale entries", () => {
  // Una clave que ha ganado un lector literal ya la cubren rendered y
  // unreferenced, y dejarla aqui es pedir dos sitios para una misma cadena.
  const stale = baseline().filter((key) => variants(es, key).length && !keptAliveBy(key));
  assert.deepEqual(
    stale,
    [],
    `${stale.length} clave(s) que ya no dependen de una plantilla:\n${stale.join("\n")}`,
  );
});

test("the list covers every templated string", () => {
  // Una familia crece con el panel y eso esta bien; lo que no vale es que
  // crezca sin que su linea entre aqui, porque entonces la cadena nueva vuelve
  // a ser invisible y esta prueba se va quedando vacia sin avisar.
  const listed = new Set(baseline());
  const missing = found.filter((key) => !listed.has(key));
  assert.deepEqual(
    missing,
    [],
    `${missing.length} cadena(s) vivas solo por plantilla y sin linea en la lista. Regenerar con UPDATE_BASELINE=1 node --test src/locales/templated.test.mjs:\n${missing.slice(0, 20).join("\n")}`,
  );
});
