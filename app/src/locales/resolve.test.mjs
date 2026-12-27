// parity y plurals preguntan por el CONTENIDO de los catalogos: que las claves
// estan y que las formas son las que pide Intl. Lo que ninguna de las dos
// comprueba es que i18next, con ese catalogo cargado, devuelva de verdad una
// frase: entre el fichero y la pantalla hay un selector de plural, y si el
// suyo no coincide con el de Intl el panel pinta la clave cruda aunque las dos
// pruebas anteriores esten verdes. Ese es el fallo de #1313, y con diez
// idiomas - tres formas en ruso, una sola en chino, japones y coreano - es
// donde mas probable era que apareciera.
//
// Asi que esto es lo mismo que hace el panel: cargar cada catalogo en i18next
// y pedirle las 41 familias de plural con los recuentos que distinguen las
// categorias de verdad (1, 2, 5 y 21 separan one/few/many en ruso).
import test from "node:test";
import assert from "node:assert/strict";
import i18next from "i18next";
import { catalogs, langCodes, pluralBases, placeholders } from "./shared.mjs";
import en from "./en.ts";

const trees = await catalogs();
const families = [...pluralBases(en).keys()];

/** Los recuentos que separan las categorias de los diez idiomas: 1 y 2 para
 *  one/two, 5 para few/many, 21 para el one del ruso, 0 y 100 de propina. */
const COUNTS = [0, 1, 2, 5, 11, 21, 100];

const instances = new Map();
for (const [lang, tree] of trees) {
  const i = i18next.createInstance();
  await i.init({
    lng: lang,
    fallbackLng: false,
    resources: { [lang]: { translation: tree } },
    interpolation: { escapeValue: false },
  });
  instances.set(lang, i);
}

test("the suite loads every language into i18next", async () => {
  assert.deepEqual([...instances.keys()].sort(), [...(await langCodes())].sort());
  assert.ok(families.length > 30, `solo ${families.length} familias de plural`);
});

test("i18next resolves every plural family, at every count, in every language", () => {
  const raw = [];
  for (const [lang, i] of instances) {
    for (const family of families) {
      for (const count of COUNTS) {
        const text = i.t(family, { count, machine: "router" });
        // i18next devuelve la clave tal cual cuando no encuentra la forma, que
        // es justo lo que ve el usuario: "wifi.clients" en medio de la tarjeta.
        if (text === family) raw.push(`${lang}:${family} con count=${count}`);
      }
    }
  }
  assert.deepEqual(raw, [],
    `${raw.length} plural(es) que i18next no resuelve; el panel pintaria la clave cruda:\n${raw.join("\n")}`);
});

test("the count and the machine always make it into the sentence", () => {
  // Las demas variables - {{band}}, {{date}} - las pasa el componente que
  // pinta la clave y aqui no se conocen; estas dos las inyecta el panel para
  // todas, asi que si sobreviven con llaves es que no se han rellenado.
  const leftovers = [];
  for (const [lang, i] of instances) {
    for (const family of families) {
      const text = i.t(family, { count: 2, machine: "router" });
      for (const left of placeholders(text)) {
        if (left === "count" || left === "machine") leftovers.push(`${lang}:${family} deja {{${left}}} sin rellenar`);
      }
    }
  }
  assert.deepEqual(leftovers, [], leftovers.join("\n"));
});
