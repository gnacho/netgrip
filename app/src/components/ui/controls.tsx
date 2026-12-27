import { useCallback, useState } from "react";
import { Eye, EyeOff, Moon, Rows2, Rows3, Sun } from "lucide-react";
import { useTranslation } from "react-i18next";
import { loadLanguage, type Lang } from "../../i18n";
import { browserLang, isLang, LANGS } from "../../locales/langs";
import { useTheme } from "../../hooks/useTheme";
import { Select } from "./Field";
import { PRIVACY_KEY, attributeFor } from "../../lib/privacy";

/**
 * Botón único de tema (#158): alterna claro/oscuro en un clic. La elección
 * triple (claro/sistema/oscuro) vive en Sistema > Opciones.
 */
export function ThemeToggle({ className = "" }: { className?: string }) {
  const { isDark, toggle } = useTheme();
  const { t } = useTranslation();
  const label = t("theme.toggle");
  return (
    <button
      type="button"
      onClick={toggle}
      title={label}
      aria-label={label}
      aria-pressed={isDark}
      className={`inline-flex h-9 w-9 items-center justify-center rounded-md text-muted hover:text-text hover:bg-surface-2 ring-focus transition-colors ${className}`}
    >
      {isDark ? <Sun size={18} /> : <Moon size={18} />}
    </button>
  );
}

type Density = "comfortable" | "compact";
const DENSITY_KEY = "netgrip:density";

function currentDensity(): Density {
  return document.documentElement.dataset.density === "compact" ? "compact" : "comfortable";
}

/**
 * Densidad (design-rev2 §2): comfortable por defecto; aplica
 * data-density en <html> y persiste en localStorage("netgrip:density").
 */
export function useDensity() {
  const [density, setDensityState] = useState<Density>(currentDensity);
  const setDensity = useCallback((next: Density) => {
    document.documentElement.dataset.density = next;
    try {
      localStorage.setItem(DENSITY_KEY, next);
    } catch { /* sin persistencia */ }
    setDensityState(next);
  }, []);
  return { density, setDensity };
}

export function DensityToggle({ className = "" }: { className?: string }) {
  const { t } = useTranslation();
  const { density, setDensity } = useDensity();
  const toggle = () => setDensity(density === "compact" ? "comfortable" : "compact");
  const label = t(density === "compact" ? "density.comfortable" : "density.compact");
  return (
    <button
      type="button"
      onClick={toggle}
      title={label}
      aria-label={label}
      className={`inline-flex h-9 w-9 items-center justify-center rounded-md text-muted hover:text-text hover:bg-surface-2 ring-focus transition-colors ${className}`}
    >
      {density === "compact" ? <Rows2 size={18} /> : <Rows3 size={18} />}
    </button>
  );
}

/**
 * Privacy mode (#1278): blurs every value marked as identifying, for
 * screenshots. Applies data-privacy on <html> and persists in
 * localStorage("netgrip:privacy"); index.html reads the same key before the
 * first paint so a reload never shows the addresses for a frame.
 */
export function usePrivacy() {
  const [on, setOn] = useState(() => document.documentElement.dataset.privacy === "on");
  const toggle = useCallback(() => {
    setOn((prev) => {
      const next = !prev;
      if (next) {
        document.documentElement.dataset.privacy = attributeFor("on");
      } else {
        delete document.documentElement.dataset.privacy;
      }
      try {
        localStorage.setItem(PRIVACY_KEY, next ? "on" : "off");
      } catch { /* sin persistencia */ }
      return next;
    });
  }, []);
  return { privacy: on, togglePrivacy: toggle };
}

export function PrivacyToggle({ className = "" }: { className?: string }) {
  const { t } = useTranslation();
  const { privacy, togglePrivacy } = usePrivacy();
  const label = t(privacy ? "privacy.off" : "privacy.on");
  return (
    <button
      type="button"
      onClick={togglePrivacy}
      title={label}
      aria-label={label}
      aria-pressed={privacy}
      className={`inline-flex h-9 w-9 items-center justify-center rounded-md ring-focus transition-colors ${privacy ? "text-accent hover:bg-surface-2" : "text-muted hover:text-text hover:bg-surface-2"} ${className}`}
    >
      {privacy ? <EyeOff size={18} /> : <Eye size={18} />}
    </button>
  );
}

export type LangChoice = "auto" | Lang;
const LANG_KEY = "netgrip:lang";

function storedLang(): LangChoice {
  try {
    const v = localStorage.getItem(LANG_KEY);
    if (isLang(v)) return v;
  } catch { /* sin persistencia */ }
  return "auto";
}

export function useLang() {
  const { i18n } = useTranslation();
  const [choice, setChoice] = useState<LangChoice>(storedLang);

  const apply = useCallback((v: LangChoice) => {
    setChoice(v);
    try { localStorage.setItem(LANG_KEY, v); } catch { /* sin persistencia */ }
    const target: Lang = v === "auto" ? browserLang() : v;
    // The target bundle is only in the build as a lazy chunk (#1312), so it
    // has to arrive before the switch; changing first would repaint the whole
    // UI as raw keys for as long as the fetch takes.
    void loadLanguage(target).then(() => i18n.changeLanguage(target));
  }, [i18n]);

  return { lang: choice, setLang: apply };
}

/**
 * El idioma en la pantalla de entrada. Con dos idiomas eran dos botones y un
 * "Auto"; con diez (#1576) no cabe un control segmentado, y menos en el movil,
 * asi que es una lista. Cada idioma se escribe en el suyo, que es lo que busca
 * quien no entiende el que esta puesto.
 *
 * El rotulo va en los dos idiomas de siempre a proposito: esto se lee ANTES de
 * elegir idioma, asi que no puede depender del catalogo activo.
 */
export function LangToggle({ className = "" }: { className?: string }) {
  const { lang, setLang } = useLang();
  return (
    <Select
      className={className}
      aria-label="Idioma / Language"
      value={lang}
      onChange={(e) => setLang(e.target.value as LangChoice)}
    >
      <option value="auto">Auto</option>
      {LANGS.map((l) => (
        <option key={l.code} value={l.code}>
          {l.name}
        </option>
      ))}
    </Select>
  );
}
