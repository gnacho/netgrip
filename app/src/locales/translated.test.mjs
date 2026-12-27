// Un catalogo copiado de en.ts como andamio pasa TODAS las demas pruebas: sus
// claves son perfectas, sus formas plurales tambien, sus marcadores tambien.
// Lo unico que tiene mal es lo unico que importa, que es estar en ingles, y eso
// no lo miraba nadie. Con quince idiomas (#1576) es un fallo facil de cometer:
// se anade el idioma a la tabla, se deja el catalogo para luego, y "luego" sale
// publicado.
//
// La medida es cuantas cadenas hoja coinciden LITERALMENTE con el ingles. No
// puede ser cero: "NetGrip", "DHCP", "MQTT" o "Wi-Fi" son iguales en todos los
// idiomas, y hay lenguas que toman mas prestamos que otras. Medido sobre los
// catalogos del panel, el recorrido real va del 3,6% del ruso al 7,8% del
// aleman, asi que el tope esta en el 15%: deja sitio de sobra a un idioma que
// tome mas prestado y sigue cazando un andamio, que marca 100%.
import test from "node:test";
import assert from "node:assert/strict";
import { catalogs, leafKeys } from "./shared.mjs";

const TOPE_PORCENTAJE = 15;

const trees = await catalogs();
const byLang = new Map(trees);

/** Las hojas de un arbol como mapa clave -> cadena. */
function leaves(tree) {
  const out = new Map();
  for (const key of leafKeys(tree)) {
    const value = key.split(".").reduce((node, part) => node?.[part], tree);
    if (typeof value === "string") out.set(key, value);
  }
  return out;
}

const en = leaves(byLang.get("en"));

/** Cuantas hojas de este idioma son identicas a la inglesa, de las que comparte
 *  con el ingles: las formas plurales que un idioma no usa no cuentan. */
function identicalToEnglish(lang) {
  const tree = leaves(byLang.get(lang));
  const shared = [...en.keys()].filter((k) => tree.has(k));
  const same = shared.filter((k) => tree.get(k) === en.get(k));
  return { same: same.length, total: shared.length, keys: same };
}

test("ningun catalogo se queda en ingles", () => {
  const informe = [];
  for (const [lang] of trees) {
    if (lang === "en") continue;
    const { same, total, keys } = identicalToEnglish(lang);
    const pct = (100 * same) / total;
    informe.push(`${lang}: ${pct.toFixed(1)}% (${same}/${total})`);
    assert.ok(
      pct <= TOPE_PORCENTAJE,
      `${lang}: ${pct.toFixed(1)}% de las cadenas son identicas al ingles y el tope es ${TOPE_PORCENTAJE}%. ` +
        `Los catalogos traducidos van del 3,6% al 7,8%, y un andamio sin traducir marca 100%. ` +
        `Sin traducir, por ejemplo: ${keys.slice(0, 10).join(", ")}`,
    );
  }
  // Util cuando falla: se ve de un vistazo donde esta cada idioma.
  console.log(`   idiomas vs ingles -> ${informe.join("  ")}`);
});

test("ningun catalogo es el ingles entero", () => {
  for (const [lang] of trees) {
    if (lang === "en") continue;
    const { same, total } = identicalToEnglish(lang);
    assert.notEqual(same, total, `${lang} es una copia de en.ts`);
  }
});
