import i18n, { type ResourceKey } from "i18next";
import { initReactI18next } from "react-i18next";
import { readCachedRole, type DeviceRole } from "./lib/roleCache";
import { browserLang, isLang, langInfo, type Lang } from "./locales/langs";

export type { Lang };

const stored = localStorage.getItem("netgrip-lang");
const initialLang: Lang = isLang(stored) ? stored : browserLang();

// Each language is a ~200 KB module and two of them were 73% of the chunk the
// entry preloaded, so a visitor downloaded the language they were not using
// (#1312). With ten of them (#1576) that arithmetic is not a nicety: they are
// imported on demand, the active one before the first paint and any other only
// if somebody switches.
//
// The imports are written out one by one rather than built from a template so
// the bundler sees ten static targets and splits them into their own chunks. A
// `import(`./locales/${lng}`)` would make it bundle every catalog into one
// chunk, or inline them all, which is the regression this shape prevents.
const CATALOGS: Record<Lang, () => Promise<{ default: ResourceKey }>> = {
  en: () => import("./locales/en"),
  de: () => import("./locales/de"),
  es: () => import("./locales/es"),
  fr: () => import("./locales/fr"),
  id: () => import("./locales/id"),
  it: () => import("./locales/it"),
  pt: () => import("./locales/pt"),
  tr: () => import("./locales/tr"),
  vi: () => import("./locales/vi"),
  ru: () => import("./locales/ru"),
  zh: () => import("./locales/zh"),
  ja: () => import("./locales/ja"),
  ko: () => import("./locales/ko"),
  hi: () => import("./locales/hi"),
  bn: () => import("./locales/bn"),
};

const importLocale = (lng: Lang) => CATALOGS[lng]().then((m) => m.default);

const loaded = new Set<Lang>();

/** Loads a language bundle, once, and registers it with i18next. */
export async function loadLanguage(lng: Lang): Promise<void> {
  if (loaded.has(lng)) return;
  i18n.addResourceBundle(lng, "translation", await importLocale(lng), true, true);
  loaded.add(lng);
}

/** Boots i18next with the active language already in hand. Awaited before the
 * app mounts, so nothing renders against an empty resource store. */
export async function initI18n(): Promise<void> {
  // A failed fetch must not leave i18next uninitialised: react-i18next throws
  // without an initialised instance, which would be a blank panel. Starting
  // with no resources renders the keys, which is ugly but usable, and the
  // language switcher can still pull a bundle in afterwards.
  let translation: ResourceKey = {};
  try {
    translation = await importLocale(initialLang);
    loaded.add(initialLang);
  } catch (err) {
    console.error(`i18n: ${initialLang} bundle failed to load`, err);
  }
  await i18n.use(initReactI18next).init({
    resources: { [initialLang]: { translation } },
    lng: initialLang,
    // No cross-language fallback: the other language is not loaded, so there
    // is nothing to fall back to. Parity between the two key trees is what
    // makes that safe, and locales/parity.test.mjs is what keeps it true.
    fallbackLng: false,
    interpolation: { escapeValue: false },
  });
  applyDocLang();
  applyDeviceNoun();
}

// The document's lang has to follow the active language. Served as a static
// "es" it told every browser the page was Spanish, so an English UI was
// offered for translation on every load - and accepting that runs the page
// through a translator, which rewrites the data too: interface names,
// hostnames and SSIDs are not words to translate.
const applyDocLang = (lng?: string) => {
  const l = (lng ?? i18n.language ?? "en").slice(0, 2).toLowerCase();
  document.documentElement.lang = isLang(l) ? l : "en";
};

/** El locale con el que se formatean fechas, horas y números: el del idioma
 *  activo, que no es su código (el panel habla portugués europeo, y `pt` a
 *  secas formatea como Brasil). */
export const appLocale = (): string => langInfo(i18n.language || "en").locale;

// #941: los textos que nombran al equipo usan {{machine}}, resuelto desde el
// rol detectado (router, punto de acceso, switch). Se inyecta como variable
// por defecto de interpolación para no pasar el rol en cada t(): cualquier
// clave que lleve {{machine}} lo recibe sola. Sin rol todavía (primer login
// en un equipo sin caché) el nombre es neutro, nunca "router".
let deviceRole: DeviceRole | undefined = readCachedRole();

const applyDeviceNoun = () => {
  const interpolation = i18n.options.interpolation as
    | { defaultVariables?: Record<string, unknown> }
    | undefined;
  if (!interpolation) return;
  interpolation.defaultVariables = {
    ...(interpolation.defaultVariables ?? {}),
    machine: i18n.t(`device.noun.${deviceRole ?? "unknown"}`),
  };
};

/** Actualiza el nombre del equipo y repinta: useTranslation escucha
 *  languageChanged, así que el cambio de rol llega a la UI sin recargar. */
export function setDeviceRole(role: DeviceRole | undefined) {
  if (role === deviceRole) return;
  deviceRole = role;
  applyDeviceNoun();
  i18n.emit("languageChanged", i18n.language);
}

i18n.on("languageChanged", (lng) => {
  localStorage.setItem("netgrip-lang", lng);
  applyDocLang(lng);
  applyDeviceNoun();
});

export default i18n;
