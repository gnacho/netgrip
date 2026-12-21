// Una ruta UCI mal puesta es peor que ninguna: se enseña para copiarla y
// comprobar el cambio por SSH, así que `uci get <ruta>` tiene que ser un
// comando válido y apuntar a donde el panel escribe de verdad (#1335).
//
// Esto fija lo que se puede fijar sin un router delante: la forma de la clave,
// con el mismo patrón que valida el executor antes de ejecutar nada, y que el
// paquete sea uno de los que el panel toca. Que el valor exista se comprobó en
// un equipo real y queda en la descripción del PR; aquí lo que se persigue es
// la errata.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), "..");

/** El mismo patrón que internal/executor/executor.go aplica a una clave uci
 *  (reUCIKey), incluida la forma indexada `network.@device[0]`. */
const UCI_KEY = /^[a-z][a-z0-9_]*(\.(@[a-zA-Z0-9_-]+\[\d+\]|[a-zA-Z0-9_@:-]+))+$/;

/** Paquetes que el panel escribe. Uno fuera de esta lista es casi seguro una
 *  errata: el control enseñaría una ruta que no existe en el equipo. */
const PACKAGES = new Set([
  "network", "wireless", "dhcp", "firewall", "system", "sqm", "ddns",
  "dropbear", "uhttpd", "upnpd", "banip", "adguardhome", "netgrip", "acme",
  "openvpn", "wireguard", "mwan3", "usteer", "dawn", "snmpd",
]);

function tsxFiles(dir) {
  return readdirSync(dir).flatMap((entry) => {
    const path = join(dir, entry);
    if (statSync(path).isDirectory()) return tsxFiles(path);
    return entry.endsWith(".tsx") ? [path] : [];
  });
}

/** Rutas escritas como literal: uciPath="network.lan.ipaddr". Las que se
 *  construyen con el nombre de sección que manda el servidor no se pueden
 *  leer del fuente, y por eso la plantilla se comprueba aparte. */
function literalPaths() {
  const found = [];
  for (const file of tsxFiles(srcRoot)) {
    const src = readFileSync(file, "utf8");
    for (const m of src.matchAll(/uciPath="([^"]+)"/g)) {
      found.push({ path: m[1], where: file.slice(srcRoot.length + 1) });
    }
  }
  return found;
}

/** Rutas construidas. Dos formas, las dos acotadas a su sitio para no barrer
 *  cualquier template literal del fuente:
 *   - uciPath={`wireless.${g.section}.ssid`}, con la sección del payload;
 *   - el helper `uci("option")` de una página, definido como una plantilla que
 *     termina en ${option}, del que se comprueba el paquete. */
function templatePaths() {
  const found = [];
  for (const file of tsxFiles(srcRoot)) {
    const src = readFileSync(file, "utf8");
    const where = file.slice(srcRoot.length + 1);
    for (const m of src.matchAll(/uciPath=\{`([a-z][a-z0-9_]*)\.\$\{[^`]+\}\.([a-zA-Z0-9_:-]+)`\}/g)) {
      found.push({ path: `${m[1]}.seccion.${m[2]}`, where });
    }
    for (const m of src.matchAll(/`([a-z][a-z0-9_]*)\.\$\{[^`]*\}\.\$\{option\}`/g)) {
      found.push({ path: `${m[1]}.seccion.opcion`, where });
    }
  }
  return found;
}

test("the controls do declare uci paths", () => {
  // Suelo: sin esto, borrar el prop dejaría los dos tests de abajo pasando
  // sobre una lista vacía. Se cuentan los usos del prop, no las rutas
  // distintas: varios campos comparten plantilla a través del helper.
  const uses = tsxFiles(srcRoot)
    .map((file) => [...readFileSync(file, "utf8").matchAll(/uciPath=/g)].length)
    .reduce((a, b) => a + b, 0);
  assert.ok(uses >= 20, `solo ${uses} controles declaran su clave uci`);
  assert.ok(literalPaths().length + templatePaths().length >= 10,
    "ninguna ruta se pudo leer del fuente: ¿cambió la forma de declararlas?");
});

test("every declared path is something uci can read", () => {
  const bad = [];
  for (const { path, where } of [...literalPaths(), ...templatePaths()]) {
    if (!UCI_KEY.test(path)) bad.push(`${where}: ${path} no es una clave uci`);
    const pkg = path.split(".")[0];
    if (!PACKAGES.has(pkg)) bad.push(`${where}: ${path} apunta al paquete ${pkg}, que el panel no escribe`);
  }
  assert.deepEqual(bad, []);
});

test("no path points at a section instead of an option", () => {
  // network.lan tiene dos partes y uci lo lee como la sección entera: al lado
  // de un campo es una ruta que no devuelve el valor que se está editando.
  const short = literalPaths()
    .filter(({ path }) => path.split(".").length < 3)
    .map(({ path, where }) => `${where}: ${path}`);
  assert.deepEqual(short, []);
});
