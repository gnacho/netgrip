// El catálogo de paquetes opcionales vive en el servidor y reparte claves de
// traducción por su nombre (`I18nKey: "wizard.packages.X"`), así que no hay
// nada en el frontend que las mencione: `parity` comprueba que es.ts y en.ts
// dicen lo mismo, y `unreferenced` comprueba que alguien las lee, pero una
// entrada nueva del catálogo sin su texto pasa las dos y el usuario ve la
// clave cruda. Esto cierra el círculo por el otro lado: del Go a los textos
// (#1565, entradas usbwan y usbmodem).
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { catalogs } from "./shared.mjs";

const trees = await catalogs();

const goSource = readFileSync(new URL("../../../internal/modules/packages.go", import.meta.url), "utf8");
const keys = [...goSource.matchAll(/I18nKey:\s*"([^"]+)"/g)].map((m) => m[1]);

const lookUp = (tree, key) => key.split(".").reduce((node, part) => (node == null ? undefined : node[part]), tree);

test("el detector sigue viendo el catálogo del servidor", () => {
  assert.ok(keys.length > 10, `solo ${keys.length} claves leídas de packages.go`);
});

test("cada entrada del catálogo tiene título y descripción en los dos idiomas", () => {
  const missing = [];
  for (const key of keys) {
    for (const [lang, tree] of trees) {
      const entry = lookUp(tree, key);
      if (entry == null) {
        missing.push(`${lang}: ${key}`);
        continue;
      }
      if (typeof entry.title !== "string" || entry.title === "") missing.push(`${lang}: ${key}.title`);
      if (typeof entry.desc !== "string" || entry.desc === "") missing.push(`${lang}: ${key}.desc`);
    }
  }
  assert.deepEqual(missing, [], `el catálogo reparte claves sin texto: ${missing.join(", ")}`);
});
