// Una cadena traducida sin nadie que la pinte se sigue traduciendo, revisando
// y midiendo para siempre (#1353). El momento de verla es cuando pierde su
// ultimo lector, que es el unico momento en que alguien sabe por que estaba.
//
// El barrido ingenuo - toda clave de es.ts sin un t("clave") en src - no vale:
// reporta cientos de claves vivas. Este detector resuelve las cuatro formas en
// que una clave se usa sin aparecer literal, medidas sobre el panel, y SOLO
// reporta lo que sobrevive a las cuatro:
//
//   1. Plurales. t("wifi.devices", { count }) vive como devices_one /
//      devices_other y ninguno de los dos literales existe en el fuente.
//   2. Plantillas con prefijo. `help.${help}.title` en Card, `nav.${page}` en
//      la paleta de comandos, `wizard.${kind}.title` en el asistente.
//   3. Plantillas con sufijo. `${p.i18n_key}.title`, donde el prefijo lo pone
//      el servidor: cualquier clave acabada en .title puede ser esa.
//   4. Concatenacion. t("vlan." + estado) en VLANTable mantiene vivas
//      vlan.tagged, vlan.untagged, vlan.pvid y vlan.empty, y fue el falso
//      positivo que obligo a añadir esta regla.
//
// Tres de ellas son reglas de PREFIJO o SUFIJO, no de clave: rescatan de mas.
// Eso es deliberado. Un falso positivo borra una cadena viva y deja la clave
// cruda en pantalla; un falso negativo solo deja una cadena de mas. El
// detector afirma "esto no lo lee nadie", nunca "esto si lo lee alguien".
//
// Como el panel ya arrastra una lista larga de claves asi, la prueba es un
// trinquete: la lista esta congelada en unreferenced-baseline.txt y no puede
// crecer, y tampoco puede quedarse rancia. Se regenera con
// UPDATE_BASELINE=1 node --test src/locales/unreferenced.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import es from "./es.ts";

const localesDir = dirname(fileURLToPath(import.meta.url));
const srcRoot = join(localesDir, "..");
const repoRoot = join(srcRoot, "..", "..");
const baselinePath = join(localesDir, "unreferenced-baseline.txt");

/** Toda ruta hoja del arbol de traducciones, con puntos. Los arrays son hoja:
 *  i18next los devuelve enteros. */
function leafKeys(obj, prefix = "") {
  return Object.entries(obj).flatMap(([key, value]) =>
    value && typeof value === "object" && !Array.isArray(value)
      ? leafKeys(value, `${prefix}${key}.`)
      : [`${prefix}${key}`],
  );
}

function filesUnder(dir, matches) {
  return readdirSync(dir).flatMap((entry) => {
    const path = join(dir, entry);
    if (statSync(path).isDirectory()) {
      return entry === "node_modules" ? [] : filesUnder(path, matches);
    }
    return matches(path) ? [path] : [];
  });
}

/** El fuente que puede pintar una clave: todo src menos los propios locales,
 *  porque una clave citada solo en es.ts o en estas pruebas no tiene lector. */
const panelSources = filesUnder(srcRoot, (p) => /\.(ts|tsx|mjs)$/.test(p) && !p.startsWith(localesDir));
const panelCode = panelSources.map((f) => readFileSync(f, "utf8")).join("\n");

/** El servidor reparte claves suyas: el catalogo de paquetes opcionales lleva
 *  un i18n_key que el asistente traduce. Solo cuentan esos literales y no
 *  cualquier cadena con puntos de Go, que casi siempre es una ruta uci
 *  ("network.wan.proto") indistinguible de una clave. */
const goCode = filesUnder(join(repoRoot, "internal"), (p) => p.endsWith(".go"))
  .map((f) => readFileSync(f, "utf8"))
  .join("\n");

const literals = new Set();
for (const m of panelCode.matchAll(/["'`]([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)+)["'`]/g)) literals.add(m[1]);
for (const m of goCode.matchAll(/I18nKey:\s*"([a-zA-Z0-9_.]+)"/g)) literals.add(m[1]);

const prefixes = new Set();
const suffixes = new Set();
for (const m of panelCode.matchAll(/`([a-zA-Z0-9_.]*)\$\{[^}]*\}([a-zA-Z0-9_.]*)`/g)) {
  if (m[1].includes(".")) prefixes.add(m[1]);
  if (m[2].includes(".")) suffixes.add(m[2]);
}
// Una cadena que acaba en punto solo se escribe para pegarle algo detras.
for (const m of panelCode.matchAll(/["']([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)*\.)["']/g)) prefixes.add(m[1]);

const PLURAL_SUFFIXES = ["_zero", "_one", "_two", "_few", "_many", "_other"];
function withoutPluralSuffix(key) {
  for (const suffix of PLURAL_SUFFIXES) {
    if (key.endsWith(suffix)) return key.slice(0, -suffix.length);
  }
  return key;
}

function hasReader(key) {
  const plain = withoutPluralSuffix(key);
  if (literals.has(key) || literals.has(plain)) return true;
  for (const prefix of prefixes) if (plain.startsWith(prefix)) return true;
  for (const suffix of suffixes) if (plain.endsWith(suffix)) return true;
  return false;
}

const unreferenced = leafKeys(es).filter((key) => !hasReader(key)).sort();

function baseline() {
  return readFileSync(baselinePath, "utf8")
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith("#"));
}

if (process.env.UPDATE_BASELINE === "1") {
  const header = [
    "# Claves de es.ts/en.ts que ningun fuente del panel lee, detectadas por",
    "# unreferenced.test.mjs (#1353). La lista esta congelada: no puede crecer",
    "# y no puede quedarse rancia. Al retirar una de estas cadenas de los dos",
    "# idiomas hay que quitar tambien su linea de aqui.",
    `# Regenerar: UPDATE_BASELINE=1 node --test src/locales/unreferenced.test.mjs`,
    "",
  ].join("\n");
  writeFileSync(baselinePath, `${header}${unreferenced.join("\n")}\n`);
}

// Sin este suelo la prueba de abajo se convierte en una prueba de nada: si una
// regex deja de casar, todo pasa a estar "referenciado" y no falla nadie.
test("the detector still sees the panel", () => {
  assert.ok(panelSources.length > 150, `solo ${panelSources.length} fuentes recorridos`);
  assert.ok(literals.size > 2000, `solo ${literals.size} literales con forma de clave`);
  assert.ok(prefixes.size > 20, `solo ${prefixes.size} prefijos compuestos`);
  assert.ok(suffixes.size > 5, `solo ${suffixes.size} sufijos compuestos`);
  assert.ok(goCode.includes("I18nKey:"), "el catalogo del servidor ya no reparte claves");
});

// Las cuatro formas compuestas, ancladas en el sitio real que las produce: si
// una deja de resolverse, el detector empieza a reportar claves vivas.
test("the composed keys are not called dead", () => {
  const live = [
    "wifi.devices_one", // plural
    "help.leds.title", // `help.${help}.title` en Card
    "nav.overview", // `nav.${page}` en la paleta
    "vlan.tagged", // t("vlan." + estado) en VLANTable
    "wizard.packages.wireguard", // i18n_key del catalogo del servidor
  ].filter((key) => !hasReader(key));
  assert.deepEqual(live, [], `claves vivas reportadas como muertas: ${live.join(", ")}`);
});

test("no translated string has lost its last reader", () => {
  const known = new Set(baseline());
  const added = unreferenced.filter((key) => !known.has(key));
  assert.deepEqual(
    added,
    [],
    `nadie lee ya ${added.length} cadena(s): ${added.join(", ")}.\n` +
      "Quita la clave de es.ts y en.ts, o pintala donde haga falta. Si de " +
      "verdad hay que conservarla, añadela a unreferenced-baseline.txt con el " +
      "motivo en el commit.",
  );
});

test("the baseline has no stale entries", () => {
  const current = new Set(unreferenced);
  const stale = baseline().filter((key) => !current.has(key));
  assert.deepEqual(
    stale,
    [],
    `${stale.length} clave(s) de la lista ya no estan sin lector: ${stale.join(", ")}.\n` +
      "Quita sus lineas de unreferenced-baseline.txt para que la lista solo mengue.",
  );
});
