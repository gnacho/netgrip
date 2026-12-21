// Lo que las tres pruebas de locales hacen igual: recorrer el fuente y
// resolver una clave contra un arbol de traducciones, plurales incluidos.
//
// Estaba escrito dos veces y con esta prueba iban a ser tres (#1374), que es
// como una se arregla y las otras se quedan atras.
import { readdirSync, statSync } from "node:fs";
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

/** Toda ruta hoja de un arbol de traducciones, con puntos. Los arrays son
 *  hoja: i18next los devuelve enteros. */
export function leafKeys(obj, prefix = "") {
  return Object.entries(obj).flatMap(([key, val]) =>
    val && typeof val === "object" && !Array.isArray(val)
      ? leafKeys(val, `${prefix}${key}.`)
      : [`${prefix}${key}`],
  );
}
