import { FlaskConical, Languages, Monitor, Moon, Rows3, Settings2, Sun } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { ReactNode } from "react";
import { useTheme, type ThemeChoice } from "../../hooks/useTheme";
import { useLabs } from "../../hooks/useLabs";
import { Card, HelpTip, SegmentedControl, Toggle } from "../ui";
import { useDensity, useLang, type LangChoice } from "../ui/controls";
import { Select } from "../ui/Field";
import { LANGS } from "../../locales/langs";

function Row({ icon, label, control }: { icon: ReactNode; label: ReactNode; control: ReactNode }) {
  return (
    <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
      <span className="flex items-center gap-2 text-body font-medium text-text">
        <span className="text-muted">{icon}</span>
        {label}
      </span>
      <div className="sm:shrink-0">{control}</div>
    </div>
  );
}

/**
 * Preferencias de la interfaz (#158): idioma, densidad y tema. Las tres
 * elecciones viven aquí; en la barra superior solo queda el toggle
 * rápido claro/oscuro.
 */
export function OptionsCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { lang, setLang } = useLang();
  const { density, setDensity } = useDensity();
  const { theme, setTheme } = useTheme();
  const { labs, setLabs } = useLabs();

  return (
    <Card index={index} title={t("options.title")} icon={Settings2}>
      {/* #500: las cuatro preferencias en dos columnas. */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Row
          icon={<Languages size={16} aria-hidden="true" />}
          label={t("options.language")}
          control={
            // Diez idiomas (#1576) no caben en un control segmentado: lista.
            <Select
              aria-label={t("options.language")}
              value={lang}
              onChange={(e) => setLang(e.target.value as LangChoice)}
            >
              <option value="auto">{t("options.langAuto")}</option>
              {LANGS.map((l) => (
                <option key={l.code} value={l.code}>
                  {l.name}
                </option>
              ))}
            </Select>
          }
        />
        <Row
          icon={<Rows3 size={16} aria-hidden="true" />}
          label={t("options.density")}
          control={
            <SegmentedControl<"comfortable" | "compact">
              ariaLabel={t("options.density")}
              value={density}
              onChange={setDensity}
              size="lg"
              options={[
                { value: "comfortable", label: t("options.comfortable") },
                { value: "compact", label: t("options.compact") },
              ]}
            />
          }
        />
        <Row
          icon={theme === "dark" ? <Moon size={16} aria-hidden="true" /> : theme === "light" ? <Sun size={16} aria-hidden="true" /> : <Monitor size={16} aria-hidden="true" />}
          label={t("options.theme")}
          control={
            <SegmentedControl<ThemeChoice>
              ariaLabel={t("options.theme")}
              value={theme}
              onChange={setTheme}
              size="lg"
              options={[
                { value: "light", label: t("theme.light") },
                { value: "auto", label: t("theme.system") },
                { value: "dark", label: t("theme.dark") },
              ]}
            />
          }
        />
        <Row
          icon={<FlaskConical size={16} aria-hidden="true" />}
          label={
            <span className="flex items-center gap-1.5">
              {t("options.labs")}
              <HelpTip title={t("options.labs")} body={t("options.labsHint")} />
            </span>
          }
          control={<Toggle checked={labs} onChange={setLabs} label={t("options.labs")} />}
        />
      </div>
    </Card>
  );
}
