import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Thermometer } from "lucide-react";
import { api } from "../api";
import type { ThermalProbe } from "../types";
import { Banner, Card, Pill, SkeletonRows, Sparkline } from "../components/ui";

const SAMPLE_MS = 5000;
const MAX_SAMPLES = 120; // diez minutos a 5 s

/** Temperatura y ventilador (#1138). Lee lo que el kernel expone y dibuja la
 *  historia en vivo mientras la página está abierta: no se guarda nada, y la
 *  gráfica lo dice. */
export function ThermalPage() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<ThermalProbe>();
  const [samples, setSamples] = useState<number[]>([]);
  const samplesRef = useRef<number[]>([]);

  const load = useCallback(() => {
    api
      .thermal()
      .then((p) => {
        setProbe(p);
        const hottest = Math.max(0, ...p.zones.map((z) => z.temp_c), ...p.chips.flatMap((c) => (c.temps ?? []).map((x) => x.temp_c)));
        if (hottest > 0) {
          const next = [...samplesRef.current, hottest].slice(-MAX_SAMPLES);
          samplesRef.current = next;
          setSamples(next);
        }
      })
      .catch(() => setProbe(undefined));
  }, []);

  useEffect(() => {
    load();
    const id = setInterval(load, SAMPLE_MS);
    return () => clearInterval(id);
  }, [load]);

  if (!probe) return <Card title={t("thermal.title")} icon={Thermometer}><SkeletonRows rows={4} /></Card>;

  const current = samples.length ? samples[samples.length - 1] : undefined;
  const fanChips = probe.chips.filter((c) => c.fan);

  return (
    <div className="flex flex-col gap-4">
      <Card title={t("thermal.title")} icon={Thermometer} iconTone="accent" help="thermal">
        {current !== undefined && (
          <div className="mb-3 flex flex-wrap items-center gap-3">
            <span className="text-2xl font-semibold">{current.toFixed(1)} °C</span>
            <Pill tone={current >= 85 ? "danger" : current >= 70 ? "warn" : "ok"}>{t("thermal.hottest")}</Pill>
            <Sparkline values={samples} width={560} height={64} />
          </div>
        )}
        <p className="text-small text-muted">{t("thermal.liveHint")}</p>

        {probe.zones.length === 0 && probe.chips.length === 0 && (
          <Banner tone="info">{t("thermal.none")}</Banner>
        )}

        {probe.zones.length > 0 && (
          <div className="mt-4">
            <p className="text-small font-medium">{t("thermal.zones")}</p>
            <ul className="mt-2 divide-y divide-border/60">
              {probe.zones.map((z) => (
                <li key={z.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                  <span className="font-mono">{z.name}</span>
                  <span className="font-medium">{z.temp_c.toFixed(1)} °C</span>
                  {z.trips?.map((trip) => (
                    <span key={`${trip.type}-${trip.temp_c}`} className="text-muted">
                      {trip.type || "trip"} {trip.temp_c.toFixed(0)} °C
                    </span>
                  ))}
                </li>
              ))}
            </ul>
          </div>
        )}

        {probe.chips.length > 0 && (
          <div className="mt-4">
            <p className="text-small font-medium">{t("thermal.sensors")}</p>
            <ul className="mt-2 divide-y divide-border/60">
              {probe.chips.map((c) => (
                <li key={c.path} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                  <span className="font-mono">{c.name}</span>
                  {(c.temps ?? []).map((sensor, i) => (
                    <span key={i} className="text-muted">
                      {sensor.label ? `${sensor.label} ` : ""}
                      <span className="text-foreground">{sensor.temp_c.toFixed(1)} °C</span>
                      {sensor.crit_c ? ` (${t("thermal.criticalAt", { temp: sensor.crit_c.toFixed(0) })})` : ""}
                    </span>
                  ))}
                </li>
              ))}
            </ul>
          </div>
        )}

        {fanChips.length > 0 && (
          <div className="mt-4">
            <p className="text-small font-medium">{t("thermal.fans")}</p>
            <ul className="mt-2 divide-y divide-border/60">
              {fanChips.map((c) => (
                <li key={`${c.path}-fan`} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                  <span className="font-mono">{c.name}</span>
                  <span className="font-medium">
                    {c.fan?.rpm !== undefined ? t("thermal.rpm", { rpm: c.fan.rpm }) : t("thermal.noTacho")}
                  </span>
                  {c.fan?.pwm !== undefined && (
                    <span className="text-muted">
                      {t("thermal.pwm", { pct: Math.round(((c.fan.pwm ?? 0) * 100) / (c.fan.pwm_max || 255)) })}
                    </span>
                  )}
                  {c.fan?.enable !== undefined && <Pill tone="muted">{pwmLabel(t, c.fan.enable)}</Pill>}
                </li>
              ))}
            </ul>
          </div>
        )}

        {probe.cooling.length > 0 && (
          <div className="mt-4">
            <p className="text-small font-medium">{t("thermal.cooling")}</p>
            <ul className="mt-2 divide-y divide-border/60">
              {probe.cooling.map((d) => (
                <li key={d.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                  <span className="font-mono">{d.name}</span>
                  <span className="text-muted">{t("thermal.coolingState", { state: d.state, max: d.max_state })}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </Card>
    </div>
  );
}

/** pwm1_enable tiene los mismos valores en todos los drivers que siguen la
 *  interfaz hwmon (0 sin control, 1 manual, 2 automático). */
function pwmLabel(t: (key: string) => string, value: number): string {
  if (value === 0) return t("thermal.pwmOff");
  if (value === 1) return t("thermal.pwmManual");
  if (value === 2) return t("thermal.pwmAuto");
  return t("thermal.pwmDriver");
}
