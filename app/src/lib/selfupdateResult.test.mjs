import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import es from "../locales/es.ts";
import en from "../locales/en.ts";
import { filesUnder, isDeclared, repoRoot } from "../locales/shared.mjs";
import { parseLastResult } from "./selfupdateResult.ts";

test("parseLastResult separates the state from its detail", () => {
  assert.deepEqual(parseLastResult("up-to-date"), { key: "selfupdate.result_up-to-date", detail: "" });
  assert.deepEqual(parseLastResult("applied 1.2.3"), { key: "selfupdate.result_applied", detail: "1.2.3" });
  assert.deepEqual(parseLastResult("error: check failed"), { key: "selfupdate.result_error", detail: "check failed" });
  assert.deepEqual(parseLastResult("blocked: missing packages"), { key: "selfupdate.result_blocked", detail: "missing packages" });
});

test("parseLastResult keeps the colon out of the key", () => {
  // El fallo de #1382: con un corte por espacios la clave salia
  // "selfupdate.result_error:" y los dos puntos son el separador de namespace
  // de i18next, que devuelve "" en vez de la clave.
  for (const text of ["error: boom", "error:boom", "error: "]) {
    assert.ok(!parseLastResult(text).key.includes(":"), `${text} -> ${parseLastResult(text).key}`);
  }
});

test("parseLastResult has nothing to say about an empty state", () => {
  assert.equal(parseLastResult(""), undefined);
  assert.equal(parseLastResult("   "), undefined);
});

/** Los valores que el backend puede escribir en el LastResult QUE SE PINTA,
 *  leidos del Go en vez de copiados aqui: un estado nuevo sin su cadena debe
 *  fallar esta prueba, que es justo lo que no paso con "error:".
 *
 *  Solo selfupdate_schedule.go. sysupdate_schedule.go lleva su propio
 *  LastResult, con un estado mas ("blocked: missing packages"), y hoy no lo
 *  pinta nadie: SelfUpdateCard es el unico sitio del panel que lee una clave
 *  result_*. Exigir aqui una cadena para ese estado seria escribir texto sin
 *  lector, que es lo contrario de lo que hace falta; el dia que la tarjeta de
 *  firmware enseñe su resultado, este scan tendra que incluir su fichero. */
function backendResults() {
  const dir = join(repoRoot, "internal", "modules");
  const files = filesUnder(dir, (p) => p.endsWith("selfupdate_schedule.go"));
  const found = new Map();
  for (const file of files) {
    const src = readFileSync(file, "utf8");
    for (const m of src.matchAll(/LastResult\s*=\s*"([^"]*)"/g)) {
      if (m[1].trim()) found.set(m[1], file.slice(repoRoot.length + 1));
    }
  }
  return found;
}

test("the scan still finds the backend's states", () => {
  assert.ok(backendResults().size >= 3, `solo ${backendResults().size} estados, se esperaban 3+`);
});

test("every state the scheduler writes resolves to a string", () => {
  const missing = [];
  for (const [value, where] of backendResults()) {
    const parsed = parseLastResult(value);
    const absent = [["es", es], ["en", en]]
      .filter(([, tree]) => !isDeclared(tree, parsed.key))
      .map(([lang]) => lang);
    if (absent.length) missing.push(`${where} ${JSON.stringify(value)} -> ${parsed.key} (falta en ${absent.join(" y ")})`);
  }
  assert.deepEqual(
    missing,
    [],
    `${missing.length} estado(s) se pintan sin texto:\n${missing.join("\n")}`,
  );
});
