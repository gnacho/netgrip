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
function renderedKeys() {
  const keys = new Map();
  for (const file of panelSources()) {
    const src = readFileSync(file, "utf8");
    for (const m of src.matchAll(/\bt\(\s*["'`]([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)+)["'`]/g)) {
      if (!keys.has(m[1])) keys.set(m[1], file.slice(srcRoot.length + 1));
    }
  }
  return keys;
}

// Sin este suelo, una regex que deje de casar convierte la prueba de abajo en
// una prueba de nada: cero claves, cero fallos.
test("the walk still finds the render sites", () => {
  const keys = renderedKeys();
  assert.ok(keys.size > 2000, `solo ${keys.size} claves pintadas, se esperaban ~2900`);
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
