// La tabla de idiomas es la unica lista que hay (#1576): de ella salen el tipo
// Lang, los dos selectores, el script de index.html, el locale de Intl para
// fechas y numeros, y el presupuesto de bundle. Una entrada mal puesta no da
// error de compilacion, deja un idioma a medias.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { browserLang, isLang, LANG_CODES, LANGS, langInfo } from "./langs.ts";
import { srcRoot } from "./shared.mjs";

test("the table is well formed", () => {
  assert.equal(LANGS.length, LANG_CODES.length);
  assert.equal(new Set(LANG_CODES).size, LANG_CODES.length, "codigo repetido");
  for (const { code, name, locale } of LANGS) {
    assert.match(code, /^[a-z]{2}$/, `${code} no es un codigo de dos letras`);
    assert.ok(name.trim(), `${code} sin nombre`);
    // El nombre se pinta en el selector y se lee EN ese idioma: quien busca el
    // suyo no sabe como se dice en ingles.
    assert.ok(locale.startsWith(code), `${code} formatea como ${locale}`);
    assert.doesNotThrow(() => new Intl.DateTimeFormat(locale).format(new Date()),
      `Intl no reconoce ${locale}`);
  }
});

test("Portuguese formats as Portugal, not Brazil", () => {
  // Plain `pt` resuelve a pt-BR en Intl, y este panel esta en portugues
  // europeo: la fecha saldria con el formato equivocado para quien lo lee.
  assert.equal(langInfo("pt").locale, "pt-PT");
});

test("the browser tag picks the closest language, English otherwise", () => {
  assert.equal(browserLang("es-ES"), "es");
  assert.equal(browserLang("ja-JP"), "ja");
  assert.equal(browserLang("DE"), "de", "la etiqueta puede venir en mayusculas");
  // Variantes que no tenemos: mejor el idioma que el ingles. Un brasileno lee
  // portugues europeo y un taiwanes chino simplificado antes que nada de esto.
  assert.equal(browserLang("pt-BR"), "pt");
  assert.equal(browserLang("zh-TW"), "zh");
  // Y lo que no esta en la tabla cae en ingles, no en la clave cruda.
  assert.equal(browserLang("nb-NO"), "en");
  assert.equal(browserLang(""), "en");
});

test("isLang only accepts what the table has", () => {
  for (const code of LANG_CODES) assert.ok(isLang(code));
  for (const code of ["", "EN", "pt-PT", "ar", "nb", "nope"]) assert.equal(isLang(code), false, code);
});

// El script de index.html corre antes de que exista un modulo, asi que no puede
// importar esta tabla: la lista va copiada a mano, y lo dice en su propio
// comentario ("The list is the one in src/locales/langs.ts"). El docblock de
// arriba lleva desde #1576 afirmando que esto esta cubierto y no lo estaba:
// borrando hi, bn y vi del array de index.html pasaban las 313 pruebas, el lint
// y el build. Una copia que nadie compara es una copia que ya ha divergido, solo
// que todavia no se sabe.
test("the list copied into index.html is the table, in the same order", () => {
  const html = readFileSync(join(srcRoot, "..", "index.html"), "utf8");
  const match = html.match(/var langs = \[([^\]]*)\];/);

  assert.ok(
    match,
    "no hay un `var langs = [...]` en index.html: o se ha renombrado, o el script " +
      "de pre-pintado ya no fija documentElement.lang, y entonces este test mide otra cosa",
  );

  const copied = [...match[1].matchAll(/"([a-z]{2})"/g)].map((m) => m[1]);

  // Mismo orden, no solo el mismo juego: es una copia literal, y una copia
  // reordenada es una copia que alguien ha editado a mano.
  assert.deepEqual(
    copied,
    [...LANG_CODES],
    "la lista de index.html se ha separado de LANGS; un idioma que falte ahi sale con " +
      'lang="en" en el primer fotograma, que es justo el atributo por el que el navegador ' +
      "decide si ofrece traducir la pagina",
  );
});
