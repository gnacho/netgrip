import { useTranslation } from "react-i18next";
import { SlidersHorizontal } from "lucide-react";
import { useCapabilities } from "../../hooks/useCapabilities";
import { AdvancedDisclosure, Card, Pill, SkeletonRows } from "../ui";

/** Lo que puede hacer este router (#1157). Una sola sonda compone lo que ya
 *  comprueban las tarjetas por su cuenta; aquí se ve de un vistazo qué falta
 *  y por qué una acción aparece deshabilitada. */
export function CapabilitiesCard({ index }: { index: number }) {
  const { t } = useTranslation();
  const caps = useCapabilities();

  if (!caps) {
    return (
      <Card index={index} title={t("system.capabilities.title")} icon={SlidersHorizontal}>
        <SkeletonRows rows={2} />
      </Card>
    );
  }

  const binaries = Object.entries(caps.binaries ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const files = Object.entries(caps.files ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const features = Object.entries(caps.features ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const present = binaries.filter(([, ok]) => ok).length;

  return (
    <Card
      index={index}
      title={t("system.capabilities.title")}
      icon={SlidersHorizontal}
      iconTone="muted"
      help="capabilities"
    >
      <div className="flex flex-wrap items-center gap-2">
        <Pill tone={caps.pm ? "ok" : "muted"}>
          {caps.pm ? t("system.capabilities.pmValue", { pm: caps.pm }) : t("system.capabilities.pmUnknown")}
        </Pill>
        <span className="text-small text-muted">
          {t("system.capabilities.binariesPresent", { present, total: binaries.length })}
        </span>
      </div>

      <AdvancedDisclosure label={t("system.capabilities.show")}>
        <div className="flex flex-col gap-3">
          <section>
            <p className="text-small font-medium">{t("system.capabilities.binaries")}</p>
            <ul className="mt-1 flex flex-wrap gap-1.5">
              {binaries.map(([name, ok]) => (
                <li key={name}>
                  <Pill tone={ok ? "ok" : "muted"}>{ok ? name : `${name} · ${t("system.capabilities.missing")}`}</Pill>
                </li>
              ))}
            </ul>
          </section>

          <section>
            <p className="text-small font-medium">{t("system.capabilities.files")}</p>
            <ul className="mt-1 flex flex-col gap-1 text-small">
              {files.map(([path, ok]) => (
                <li key={path} className="flex items-center gap-2">
                  <Pill tone={ok ? "ok" : "muted"}>{ok ? t("system.capabilities.present") : t("system.capabilities.absent")}</Pill>
                  <span className="break-all font-mono text-xs">{path}</span>
                </li>
              ))}
            </ul>
          </section>

          <section>
            <p className="text-small font-medium">{t("system.capabilities.features")}</p>
            <ul className="mt-1 flex flex-wrap gap-1.5">
              {features.map(([name, ok]) => (
                <li key={name}>
                  <Pill tone={ok ? "ok" : "muted"}>{name}</Pill>
                </li>
              ))}
            </ul>
          </section>
        </div>
      </AdvancedDisclosure>
    </Card>
  );
}
