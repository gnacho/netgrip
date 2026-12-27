/**
 * Los idiomas del panel, en un solo sitio (#1576).
 *
 * Estaban escritos como `"es" | "en"` en el tipo `Lang`, otra vez en el
 * ternario que importa el catálogo, otra en la detección del navegador, dos
 * veces más en los dos selectores de idioma y una sexta en el script que fija
 * `documentElement.lang` antes del primer pintado. Añadir un idioma era
 * acordarse de los seis sitios, y el que se olvidaba no daba error: dejaba un
 * idioma a medio enchufar.
 *
 * Aquí viven el código, el nombre que se enseña en el selector (escrito en el
 * propio idioma, que es lo que busca quien no entiende el actual) y el locale
 * con el que se formatean fechas y números, que no siempre es el código: `pt`
 * a secas formatea como Brasil y este panel está traducido a portugués
 * europeo.
 *
 * `locales/parity.test.mjs` comprueba esta tabla contra los catálogos que hay
 * en `src/locales`: un idioma sin catálogo, o un catálogo sin idioma, falla.
 */
export interface LangInfo {
  /** Código ISO 639-1, que es el nombre del fichero del catálogo. */
  code: string;
  /** El nombre del idioma en ese idioma. */
  name: string;
  /** Lo que se pinta en el selector compacto. */
  short: string;
  /** Locale para `Intl` / `toLocaleString`: fechas, horas y números. */
  locale: string;
};

export const LANGS = [
  { code: "en", name: "English", short: "EN", locale: "en-GB" },
  { code: "de", name: "Deutsch", short: "DE", locale: "de-DE" },
  { code: "es", name: "Español", short: "ES", locale: "es-ES" },
  { code: "fr", name: "Français", short: "FR", locale: "fr-FR" },
  { code: "id", name: "Bahasa Indonesia", short: "ID", locale: "id-ID" },
  { code: "it", name: "Italiano", short: "IT", locale: "it-IT" },
  { code: "pt", name: "Português", short: "PT", locale: "pt-PT" },
  { code: "tr", name: "Türkçe", short: "TR", locale: "tr-TR" },
  { code: "vi", name: "Tiếng Việt", short: "VI", locale: "vi-VN" },
  { code: "ru", name: "Русский", short: "RU", locale: "ru-RU" },
  { code: "zh", name: "中文", short: "中文", locale: "zh-CN" },
  { code: "ja", name: "日本語", short: "日本語", locale: "ja-JP" },
  { code: "ko", name: "한국어", short: "한국어", locale: "ko-KR" },
  { code: "hi", name: "हिन्दी", short: "हिन्दी", locale: "hi-IN" },
  { code: "bn", name: "বাংলা", short: "বাংলা", locale: "bn-BD" },
] as const satisfies readonly LangInfo[];

export type Lang = (typeof LANGS)[number]["code"];

/** Los códigos, en el orden del selector. */
export const LANG_CODES = LANGS.map((l) => l.code) as readonly Lang[];

export const isLang = (value: unknown): value is Lang =>
  typeof value === "string" && (LANG_CODES as readonly string[]).includes(value);

/** La entrada de un idioma, con el inglés como red de seguridad. */
export const langInfo = (code: string): LangInfo =>
  LANGS.find((l) => l.code === code) ?? LANGS[0];

/** El idioma del navegador si lo hablamos, y si no, inglés. `navigator.language`
 *  llega como "pt-BR" o "zh-Hans-CN", así que solo cuenta la raíz. */
export function browserLang(tag: string = navigator.language): Lang {
  const root = tag.slice(0, 2).toLowerCase();
  return isLang(root) ? root : "en";
}
