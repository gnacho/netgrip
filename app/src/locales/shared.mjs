// Lo que las tres pruebas de locales hacen igual: recorrer el fuente y
// resolver una clave contra un arbol de traducciones, plurales incluidos.
//
// Estaba escrito dos veces y con esta prueba iban a ser tres (#1374), que es
// como una se arregla y las otras se quedan atras.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const localesDir = dirname(fileURLToPath(import.meta.url));
export const srcRoot = join(localesDir, "..");
export const repoRoot = join(srcRoot, "..", "..");

/** Ficheros bajo dir que cumplen matches(ruta), sin node_modules. */
export function filesUnder(dir, matches) {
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
export function panelSources(exts = /\.(ts|tsx|mjs)$/) {
  return filesUnder(srcRoot, (p) => exts.test(p) && !p.startsWith(localesDir));
}

/** Las formas que puede tener una clave: la llana y las de plural, que es
 *  como se declaran las que se pintan con { count } ("wifi.devices" vive en
 *  el fichero como devices_one / devices_other). */
export const PLURAL_SUFFIXES = ["", "_zero", "_one", "_two", "_few", "_many", "_other"];

export const value = (tree, key) => key.split(".").reduce((node, part) => node?.[part], tree);

/** Los textos declarados para una clave, en todas sus formas. Solo cadenas:
 *  quien mide longitudes no puede recibir un array y medirle los elementos. */
export function variants(tree, key) {
  return PLURAL_SUFFIXES
    .map((suffix) => value(tree, key + suffix))
    .filter((text) => typeof text === "string");
}

/** Si el arbol declara algo para la clave. Aqui los arrays SI cuentan:
 *  i18next los devuelve enteros y la pantalla pinta la lista. */
export function isDeclared(tree, key) {
  return PLURAL_SUFFIXES.some((suffix) => {
    const text = value(tree, key + suffix);
    return typeof text === "string" || Array.isArray(text);
  });
}

/** El fuente del panel y el del servidor, como un solo texto cada uno. Los
 *  dos barridos que buscan quien lee una clave los necesitan enteros. */
export function sourceText() {
  const sources = panelSources();
  return {
    sources,
    panel: sources.map((f) => readFileSync(f, "utf8")).join("\n"),
    go: filesUnder(join(repoRoot, "internal"), (p) => p.endsWith(".go"))
      .map((f) => readFileSync(f, "utf8"))
      .join("\n"),
  };
}

/** Las claves citadas literalmente. Del servidor solo los valores de I18nKey:
 *  cualquier otra cadena con puntos de Go suele ser una ruta uci
 *  ("network.wan.proto"), indistinguible de una clave. */
export function literalKeys(panel, go) {
  const literals = new Set();
  for (const m of panel.matchAll(/["'`]([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)+)["'`]/g)) literals.add(m[1]);
  for (const m of go.matchAll(/I18nKey:\s*"([a-zA-Z0-9_.]+)"/g)) literals.add(m[1]);
  return literals;
}

/** Los trozos fijos de las claves compuestas: `help.${h}.title` deja el
 *  prefijo "help." y el sufijo ".title". Una cadena que acaba en punto tambien
 *  es un prefijo: solo se escribe asi para pegarle algo detras. */
export function templateAffixes(panel) {
  const prefixes = new Set();
  const suffixes = new Set();
  for (const m of panel.matchAll(/`([a-zA-Z0-9_.]*)\$\{[^}]*\}([a-zA-Z0-9_.]*)`/g)) {
    if (m[1].includes(".")) prefixes.add(m[1]);
    if (m[2].includes(".")) suffixes.add(m[2]);
  }
  for (const m of panel.matchAll(/["']([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)*\.)["']/g)) prefixes.add(m[1]);
  return { prefixes, suffixes };
}

/** Quien puede pintar una clave, barriendo el fuente una sola vez. Lo usan
 *  unreferenced.test.mjs y templated.test.mjs, que preguntan lo contrario la
 *  una de la otra y tienen que estar de acuerdo en la respuesta. */
export function keyReaders() {
  const { sources, panel, go } = sourceText();
  const literals = literalKeys(panel, go);
  const { prefixes, suffixes } = templateAffixes(panel);
  const longest = (affixes, matches) =>
    [...affixes].filter(matches).sort((a, b) => b.length - a.length)[0];

  /** null si nadie la alcanza, "literal" si el fuente la nombra, y si no la
   *  plantilla que la compone, con el afijo mas largo de los que encajan: con
   *  `help.` y `help.lan.` en el fuente, help.lan.title cuenta en la segunda,
   *  que es la que la describe. */
  const readerOf = (key) => {
    const plain = withoutPluralSuffix(key);
    if (literals.has(key) || literals.has(plain)) return "literal";
    const prefix = longest(prefixes, (p) => plain.startsWith(p));
    if (prefix) return `${prefix}\${}`;
    // Un sufijo suelto - `${p.i18n_key}.title` - no dice nada del tronco, y
    // aceptar cualquiera daba por vivas 20 cadenas que ninguna plantilla puede
    // componer (#1394). El tronco tiene que ser una clave que el fuente
    // conozca: wizard.packages.adguard.title la compone el catalogo, que
    // declara wizard.packages.adguard; dns.title no la compone nadie, porque
    // "dns" no es clave de nada.
    const suffix = longest(
      suffixes,
      (s) => plain.endsWith(s) && literals.has(plain.slice(0, -s.length)),
    );
    return suffix ? `\${}${suffix}` : null;
  };

  return { sources, panel, go, literals, prefixes, suffixes, readerOf };
}

/** La clave sin su sufijo de plural, que es como se cita en el fuente. */
export function withoutPluralSuffix(key) {
  for (const suffix of PLURAL_SUFFIXES.filter(Boolean)) {
    if (key.endsWith(suffix)) return key.slice(0, -suffix.length);
  }
  return key;
}

/** Toda ruta hoja de un arbol de traducciones, con puntos. Los arrays son
 *  hoja: i18next los devuelve enteros. */
export function leafKeys(obj, prefix = "") {
  return Object.entries(obj).flatMap(([key, val]) =>
    val && typeof val === "object" && !Array.isArray(val)
      ? leafKeys(val, `${prefix}${key}.`)
      : [`${prefix}${key}`],
  );
}

/** Los idiomas del panel, leidos de la unica lista que hay (#1576). Las
 *  pruebas no pueden llevar su propia copia: una lista que se queda corta es
 *  justo el fallo que la lista unica evita. */
export async function langCodes() {
  return (await import("./langs.ts")).LANG_CODES;
}

/** Los catalogos de todos los idiomas: [codigo, arbol]. Node les quita los
 *  tipos al importarlos, asi que la prueba lee los mismos objetos que la app. */
export async function catalogs() {
  const codes = await langCodes();
  return Promise.all(codes.map(async (code) => [code, (await import(`./${code}.ts`)).default]));
}

/** Los ficheros de catalogo que hay en el directorio: todo .ts menos la propia
 *  lista de idiomas, que no es un catalogo. */
export function catalogFiles() {
  return readdirSync(localesDir)
    .filter((f) => f.endsWith(".ts") && f !== "langs.ts")
    .map((f) => f.slice(0, -3))
    .sort();
}

/** Las familias de plural de un arbol: devices_one y devices_other dan
 *  { "wifi.devices": Set{one, other} }. */
export function pluralBases(tree) {
  const bases = new Map();
  for (const key of leafKeys(tree)) {
    const at = key.lastIndexOf("_");
    if (at === -1) continue;
    const form = key.slice(at + 1);
    if (!PLURAL_SUFFIXES.includes(`_${form}`)) continue;
    const base = key.slice(0, at);
    if (!bases.has(base)) bases.set(base, new Set());
    bases.get(base).add(form);
  }
  return bases;
}

/** Las categorias de plural que la gramatica de un idioma necesita, medidas
 *  sobre 0..200 enteros.
 *
 *  Es lo que i18next puede llegar a pedir en este panel: lo que se cuenta aqui
 *  son clientes, puertos, MAC, reglas y vecinos. "many" en espanol es el millon
 *  ("un millon de cambios") y no hay pantalla que llegue ahi, asi que exigir esa
 *  forma serian 41 cadenas sin lector. En ruso, en cambio, las tres formas
 *  (one/few/many) salen con 1, 2 y 5, asi que se exigen las tres. */
export function requiredPluralCategories(lang) {
  const rules = new Intl.PluralRules(lang);
  const out = new Set();
  for (let n = 0; n <= 200; n++) out.add(rules.select(n));
  return out;
}

/** Los `{{placeholders}}` de una cadena, ordenados y con repeticiones: lo que
 *  tiene que sobrevivir a una traduccion. */
export function placeholders(value) {
  if (typeof value !== "string") return [];
  return [...value.matchAll(/\{\{([^}]+)\}\}/g)].map((m) => m[1].trim()).sort();
}
