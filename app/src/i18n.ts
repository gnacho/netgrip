import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import es from "./locales/es";
import en from "./locales/en";
import { readCachedRole, type DeviceRole } from "./lib/roleCache";

const stored = localStorage.getItem("netgrip-lang");
const browser = navigator.language.startsWith("es") ? "es" : "en";

void i18n.use(initReactI18next).init({
  resources: { es: { translation: es }, en: { translation: en } },
  lng: stored || browser,
  fallbackLng: "en",
  interpolation: { escapeValue: false },
});

// The document's lang has to follow the active language. Served as a static
// "es" it told every browser the page was Spanish, so an English UI was
// offered for translation on every load - and accepting that runs the page
// through a translator, which rewrites the data too: interface names,
// hostnames and SSIDs are not words to translate.
const applyDocLang = (lng?: string) => {
  const l = (lng ?? i18n.language ?? "en").slice(0, 2).toLowerCase();
  document.documentElement.lang = l === "es" ? "es" : "en";
};
applyDocLang();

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
applyDeviceNoun();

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
