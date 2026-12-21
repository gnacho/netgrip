// Una clave que se pinta y no existe sale cruda en pantalla, y nada lo
// cazaba (#1374).
//
// Cada prueba de locales miraba a otro lado: parity solo pide que los dos
// idiomas declaren lo mismo, y borrar una clave de los dos a la vez los deja
// de acuerdo; unreferenced (#1369) solo afirma "esto no lo lee nadie", nunca
// lo contrario; e inline mide la longitud de lo que encuentra, y una clave sin
// texto no da nada que medir, asi que pasa sin decir nada. TypeScript tampoco
// ayuda: t("una.clave") es una cadena.
//
// Resultado: el panel estaba protegido contra una cadena que nadie lee y no
// contra un lector sin cadena, que es justo el fallo que se ve. #1313 fue eso
// - cuatro claves dpi.* ausentes de ingles, pintadas crudas - y el arreglo de
// entonces, parity, solo cubre que los dos idiomas discrepen.
//
// Esta prueba mira solo las claves literales: t("wifi.title"). Las compuestas
// en ejecucion - `help.${help}.title`, t("vlan." + estado) - no las puede
// resolver un recorrido estatico, asi que se quedan fuera en vez de adivinar.
// Es la misma asimetria de #1369, apuntando al otro lado.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import es from "./es.ts";
import en from "./en.ts";
import { isDeclared, panelSources, srcRoot } from "./shared.mjs";

/** Toda clave literal que pasa por el traductor, con el primer fichero donde
 *  aparece. Cubre t("x.y"), i18n.t("x.y") y tt("x.y") de la misma forma: lo
 *  que importa es la llamada, no quien la hace. */
const KEY_LITERAL = /["'`]([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)+)["'`]/g;

/** El primer argumento de la llamada que empieza en `from` (el indice del
 *  parentesis), tal cual, o "" si no cierra. Para por la coma de ese nivel,
 *  asi que t("a.b", { x: "c.d" }) devuelve solo la clave y no el valor; y
 *  cuenta parentesis, corchetes y llaves para que una llamada anidada o un
 *  objeto con comas dentro no la corten antes de tiempo.
 *
 *  Las cadenas se saltan enteras: una coma o un parentesis dentro de un texto
 *  traducible no es sintaxis. Los backticks se saltan igual, lo que deja los
 *  ${} fuera sin tener que entenderlos. */
function firstArgument(src, from) {
  let depth = 0;
  for (let i = from; i < src.length; i++) {
    const c = src[i];
    if (c === '"' || c === "'" || c === "`") {
      const quote = c;
      for (i++; i < src.length; i++) {
        if (src[i] === "\\") i++;
        else if (src[i] === quote) break;
      }
      continue;
    }
    if (c === "(" || c === "[" || c === "{") depth++;
    else if (c === ")" || c === "]" || c === "}") {
      depth--;
      if (depth === 0) return src.slice(from + 1, i);
    } else if (c === "," && depth === 1) return src.slice(from + 1, i);
  }
  return "";
}

/** Toda clave literal del PRIMER ARGUMENTO de una llamada al traductor.
 *
 *  Mirar solo el token pegado al parentesis dejaba fuera la clave elegida
 *  dentro de la llamada - t(roto ? "a.caido" : "a.ok") - que es tan literal
 *  como la otra y la resuelve igual un recorrido estatico. Eran 32 claves sin
 *  cubrir, entre ellas la del dialogo que confirma pasar el router a punto de
 *  acceso (#1399). El primer argumento es la frontera: lo de despues son
 *  valores de interpolacion, y ahi "1.2.3" o un nombre con punto no es ninguna
 *  clave. */
function keysInSource(src) {
  const out = [];
  for (const m of src.matchAll(/\bt\(/g)) {
    const arg = firstArgument(src, m.index + m[0].length - 1);
    for (const k of arg.matchAll(KEY_LITERAL)) out.push(k[1]);
  }
  return out;
}

function renderedKeys() {
  const keys = new Map();
  for (const file of panelSources()) {
    for (const key of keysInSource(readFileSync(file, "utf8"))) {
      if (!keys.has(key)) keys.set(key, file.slice(srcRoot.length + 1));
    }
  }
  return keys;
}

// Sin este suelo, una regex que deje de casar convierte la prueba de abajo en
// una prueba de nada: cero claves, cero fallos.
test("the walk still finds the render sites", () => {
  const keys = renderedKeys();
  assert.ok(keys.size > 2000, `solo ${keys.size} claves pintadas, se esperaban ~2920`);
});

// El suelo de arriba cuenta claves, y 2900 de 2920 tambien pasan: una regex
// que deje de ver la clave elegida DENTRO de la llamada se lleva 35 por
// delante sin bajar del suelo. Esto fija la forma, no la cantidad.
test("a key chosen inside the call counts as rendered", () => {
  const found = keysInSource;
  assert.deepEqual(found('t("wifi.title")'), ["wifi.title"]);
  assert.deepEqual(found('t(off ? "mode.off" : "mode.on")'), ["mode.off", "mode.on"]);
  assert.deepEqual(found('t(name ?? "common.unknown")'), ["common.unknown"]);
  assert.deepEqual(found('t(ready && "access.ownCertReady")'), ["access.ownCertReady"]);
  assert.deepEqual(found('t(label(row) ? "a.one" : "a.two")'), ["a.one", "a.two"]);

  // Lo de despues de la clave son valores, y ahi un punto no hace una clave.
  assert.deepEqual(found('t("wan.ip", { value: "192.168.1.1" })'), ["wan.ip"]);
  assert.deepEqual(found('t("pkg.name", { pkg: "luci.app.x", v: "1.2.3" })'), ["pkg.name"]);
  // Una coma dentro del texto no es la coma del argumento.
  assert.deepEqual(found('t(x ? "a.si, claro" : "a.no")'), ["a.no"]);

  // Lo compuesto en ejecucion se queda fuera, como siempre: no hay cadena
  // literal que recoger y adivinarla seria inventar.
  assert.deepEqual(found("t(`help.${section}.title`)"), []);
  assert.deepEqual(found('t("vlan." + state)'), []);
});

test("every rendered key has a string in both languages", () => {
  const missing = [];
  for (const [key, where] of renderedKeys()) {
    const absent = [["es", es], ["en", en]]
      .filter(([, tree]) => !isDeclared(tree, key))
      .map(([lang]) => lang);
    if (absent.length) missing.push(`${where} ${key} (falta en ${absent.join(" y ")})`);
  }
  assert.deepEqual(
    missing,
    [],
    `${missing.length} clave(s) se pintan sin texto y saldran crudas en pantalla:\n${missing.join("\n")}`,
  );
});
