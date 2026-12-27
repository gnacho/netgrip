// 87 cadenas interpolan {{machine}}, que i18next rellena con el nombre del rol
// detectado: router, punto de acceso, switch, o el generico de antes de que se
// sepa (#941). En ingles eso funciona porque nada concuerda. En los idiomas con
// genero gramatical, una palabra pegada al marcador SI concuerda, y entonces la
// frase solo puede estar bien con uno de los cuatro sustantivos.
//
// Medido en #1633 antes de escribir este test:
//
//   ru  роутер (m) · точка доступа (F) · коммутатор (m) · устройство (N)
//   de  Router (m) · Access Point (m)  · Switch (m)     · Gerät (N)
//   es/fr/it/pt/hi  los cuatro masculinos, nada que chocar
//   tr/id/vi/bn/zh/ja/ko  sin genero gramatical
//
// Asi que el problema vive en dos catalogos, y en ruso es el peor de los dos:
// "точка доступа" no es un respaldo, es un rol detectado, y cada punto de
// acceso de una flota leia "Этот точка доступа" de forma permanente.
//
// POR QUE SOLO LA PALABRA PEGADA: una ventana mas ancha encuentra el doble y la
// mitad son falsos. En "Этот {{machine}} не может просканировать этот диапазон"
// el segundo demostrativo concuerda con "диапазон", no con el aparato, y el
// "свой диск" de las cadenas de almacenamiento concuerda con el disco. La
// adyacencia es la parte de la que una comprobacion automatica se puede fiar.
//
// EL ALEMAN NO LLEVA TODO LO QUE PARECE: dativo y genitivo no distinguen
// masculino de neutro, asi que "auf dem {{machine}}", "zum {{machine}}" y
// "eines {{machine}}" valen para Router y para Gerät por igual, y "kein"/"ein"
// en nominativo tambien. Solo nominativo y acusativo rompen.
import test from "node:test";
import assert from "node:assert/strict";
import { catalogs, leafKeys, value } from "./shared.mjs";

/**
 * Formas que concuerdan en genero con el sustantivo al que acompañan. Si una de
 * estas toca el marcador, la frase elige un genero y los otros tres sustantivos
 * del idioma se leen mal.
 *
 * Un idioma que no esta aqui es un idioma sin genero gramatical, o uno cuyos
 * cuatro sustantivos comparten genero: en ambos casos no hay nada que medir.
 */
const AGREEING = {
  // Nominativo y acusativo. Dativo y genitivo (dem, des, einem, eines, diesem,
  // keinem, y las contracciones zum/vom/im/beim/am) son syncretic m/n y por eso
  // NO estan en la lista: prohibirlos seria prohibir frases correctas.
  de: /^(der|den|dieser|diesen|einen|keinen|jeder|jeden|welcher|welchen|ihren|seinen|unseren|deinen)$/iu,
  // Demostrativos, posesivos, el intensificador "сам" y los adjetivos cortos y
  // participios, que en ruso llevan la marca de genero.
  ru: /^(этот|эта|это|этом|этой|этого|этому|ваш|ваша|ваше|вашего|вашем|наш|наша|наше|свой|своя|сво[её]|сам|сама|само|подключ[еёЁ]н|подключена|подключено|готов|готова|готово|доступен|доступна|доступно|настроен|настроена|настроено|найден|найдена|найдено|указан|указана|указано|выбран|выбрана|выбрано|включ[еёЁ]н|включена|включено|новый|новая|новое)$/iu,
};

/**
 * Hasta donde llega la regla en cada idioma, que no es lo mismo en los dos.
 *
 * En RUSO alcanza a todo el catalogo: "точка доступа" es femenino y es un rol
 * DETECTADO, no un respaldo, asi que cada punto de acceso de una flota lo lee
 * mal mientras lo sea. No hay pantalla a salvo.
 *
 * En ALEMAN los tres roles detectados - Router, Access Point, Switch - son los
 * tres masculinos, y el unico sustantivo neutro es el generico de antes de que
 * se sepa el rol. Asi que "Der {{machine}}" es correcto en todas las pantallas
 * que solo se pintan con el rol ya conocido, y prohibirlo ahi seria obligar a
 * reescribir 16 frases correctas y, de paso, a buscarle la vuelta al aleman,
 * que no admite el sustantivo sin determinante. Donde si importa es donde el
 * generico se pinta de verdad, y eso esta medido:
 *
 *   - Shell.tsx:344 no pinta nada salvo overview hasta que modeReady, y
 *     Overview.tsx:43 tambien espera, asi que el panel entero tiene rol.
 *   - Wizard.tsx NO llama a useMode: durante TODO el asistente el rol es el de
 *     readCachedRole(), que en un equipo nuevo - el caso del asistente - no
 *     existe. Aqui el generico no es un fotograma, es la pantalla entera.
 *   - ErrorBoundary envuelve la aplicacion desde main.tsx:21 y puede pintar
 *     antes de que exista nada.
 *   - La pantalla de acceso es anterior a cualquier sondeo por definicion.
 *
 * Lo que esto NO cubre, dicho en voz alta: si alguien quita el gate de
 * modeReady o mueve una de esas claves a una pantalla sin rol, el aleman vuelve
 * a romperse y este test no se entera. El gate es como esta hoy la interfaz, no
 * una garantia. El ruso no depende de nada de esto.
 */
const SCOPE = {
  ru: () => true,
  de: (key) => /^(login|demo|wizard|error)\./.test(key),
};

const MACHINE = /\{\{machine\}\}/g;

/** La palabra pegada por delante, saltando espacios y un parentesis de apertura
 *  pero NINGUNA otra palabra. */
const before = (text, at) => (text.slice(0, at).match(/(\p{L}+)[\s(]*$/u) ?? [])[1] ?? "";

/** Y la pegada por detras. */
const after = (text, at) => (text.slice(at + "{{machine}}".length).match(/^[\s)]*(\p{L}+)/u) ?? [])[1] ?? "";

const trees = new Map(await catalogs());

/** Las cadenas de un catalogo que llevan una palabra concordante tocando el
 *  marcador, como [clave, "palabra ⟨machine⟩"]. */
function clashes(lang) {
  const tree = trees.get(lang);
  const agrees = AGREEING[lang];
  const inScope = SCOPE[lang];
  const out = [];
  for (const key of leafKeys(tree)) {
    const text = value(tree, key);
    if (typeof text !== "string" || !text.includes("{{machine}}")) continue;
    if (!inScope(key)) continue;
    for (const m of text.matchAll(MACHINE)) {
      const pre = before(text, m.index);
      const post = after(text, m.index);
      if (agrees.test(pre)) { out.push([key, `${pre} ⟨machine⟩`]); break; }
      if (agrees.test(post)) { out.push([key, `⟨machine⟩ ${post}`]); break; }
    }
  }
  return out;
}

for (const lang of Object.keys(AGREEING)) {
  test(`${lang}: nothing agrees with {{machine}}`, () => {
    const found = clashes(lang).map(([key, shape]) => `${key}: ${shape}`);
    assert.deepEqual(
      found,
      [],
      `{{machine}} resolves to one of four nouns and these sentences commit to a gender, ` +
        `so they read wrong for the others (#1633). Rephrase so nothing agrees with it:\n  ` +
        found.join("\n  "),
    );
  });
}

/**
 * La otra mitad del mismo problema (#1819): el valor llega SIEMPRE en
 * nominativo, sin declinar, asi que una posicion oblicua da la forma que no es.
 * Es independiente del genero - en aleman el genitivo falla con los cuatro
 * sustantivos, no solo con el neutro - y por eso necesita su propia lista: `des`
 * esta en la de arriba como forma SEGURA, porque para el genero lo es.
 *
 *   de  "IP-Adresse des {{machine}}" -> "des Router", y el genitivo fuerte
 *       exige -(e)s: des Routers, des Access Points, des Switches, des Gerätes.
 *   ru  ninguna preposicion rige nominativo, asi que cualquiera pegada al
 *       marcador da una forma incorrecta para algun sustantivo.
 *
 * El dativo aleman NO entra: "vom {{machine}}", "am {{machine}}", "zum
 * {{machine}}" no piden sufijo y valen para los cuatro. Es la salida que usan
 * las cuatro cadenas de lan.* desde #1819.
 */
const GOVERNS_CASE = {
  // Genitivo. Las preposiciones de genitivo van con el determinante, pero se
  // listan igual por si alguien escribe "wegen {{machine}}" sin el.
  de: /^(des|eines|dieses|jedes|welches|wegen|trotz|während|innerhalb|außerhalb)$/i,
  // Todas las preposiciones rusas rigen algo que no es el nominativo.
  ru: /^(на|в|во|к|ко|с|со|у|от|ото|для|из|изо|по|о|об|обо|при|над|под|за|до|через|про|без|между|перед|около|вместо|кроме)$/iu,
};

for (const lang of Object.keys(GOVERNS_CASE)) {
  test(`${lang}: nothing governs a case {{machine}} cannot carry`, () => {
    const tree = trees.get(lang);
    const governs = GOVERNS_CASE[lang];
    const found = [];
    for (const key of leafKeys(tree)) {
      const text = value(tree, key);
      if (typeof text !== "string" || !text.includes("{{machine}}")) continue;
      for (const m of text.matchAll(MACHINE)) {
        const pre = before(text, m.index);
        if (governs.test(pre)) { found.push(`${key}: ${pre} ⟨machine⟩`); break; }
      }
    }
    assert.deepEqual(
      found,
      [],
      `{{machine}} is interpolated in the nominative and these put it where another ` +
        `case is required (#1819), so the noun comes out undeclined:\n  ${found.join("\n  ")}`,
    );
  });
}

// Lo que ninguna de las dos reglas alcanza, dicho aqui y no descubierto por el
// siguiente que lea el fichero: el acusativo ruso SIN preposicion, el que rige
// un verbo transitivo. "Защитите {{machine}}" es correcto con роутер y
// коммутатор, porque en los inanimados masculinos el acusativo es igual al
// nominativo, y es incorrecto con "точка доступа", que pide "точку доступа".
// Reconocer esa posicion exige saber que el verbo anterior es transitivo, y eso
// no se hace con una expresion regular. Las cuatro que habia se arreglaron a
// mano en #1819 sacando el sustantivo de la posicion de objeto.

// El control. Sin esto el fichero aprueba el dia que alguien rompa el recorte de
// la palabra pegada, que es justo como paso el fallo original: comprobando la
// forma y no el contenido.
test("the detector recognises an agreeing word next to the placeholder", () => {
  const tree = { a: { b: "Этот {{machine}} не отвечает" } };
  const key = leafKeys(tree)[0];
  const text = value(tree, key);
  const at = text.indexOf("{{machine}}");
  assert.equal(before(text, at), "Этот", "el recorte por delante no lee cirilico");
  assert.ok(AGREEING.ru.test(before(text, at)), "la lista rusa no reconoce un demostrativo pegado");
  // Y por detras, que es el otro lado del que depende el test.
  const trailing = "{{machine}} станет доступен по имени";
  assert.equal(after(trailing, 0), "станет");
  assert.ok(AGREEING.ru.test("доступен"), "la lista no reconoce un adjetivo corto");
  // Lo que NO debe disparar: dativo aleman, que vale para masculino y neutro.
  for (const safe of ["dem", "zum", "einem", "eines", "diesem", "kein", "ein"]) {
    assert.equal(AGREEING.de.test(safe), false, `"${safe}" es syncretic m/n y no debe marcarse`);
  }
});

// Las dos listas alemanas se contradicen a proposito y es facil "arreglar" esa
// contradiccion por error, que es como se dejaria de ver el bug de #1819.
test("the German genitive is safe for gender and wrong for case, at the same time", () => {
  for (const gen of ["des", "eines", "dieses"]) {
    assert.equal(AGREEING.de.test(gen), false, `"${gen}" no distingue m/n: marcarlo prohibiria aleman correcto`);
    assert.ok(GOVERNS_CASE.de.test(gen), `"${gen}" pide -(e)s en el sustantivo, que el valor no trae`);
  }
  // Y el dativo es la salida: ni una cosa ni la otra.
  for (const dat of ["vom", "am", "zum", "dem", "beim"]) {
    assert.equal(AGREEING.de.test(dat), false, `"${dat}" es dativo, no marca genero`);
    assert.equal(GOVERNS_CASE.de.test(dat), false, `"${dat}" no exige sufijo: es la forma a la que migrar`);
  }
  // En ruso no hay nada que salvar: ninguna preposicion rige nominativo.
  for (const prep of ["на", "в", "у", "для", "без"]) {
    assert.ok(GOVERNS_CASE.ru.test(prep), `"${prep}" rige un caso oblicuo`);
  }
});
