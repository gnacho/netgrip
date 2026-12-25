import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Thermometer } from "lucide-react";
import { api } from "../api";
import type { FanCurve, FanProbe, ThermalProbe } from "../types";
import { Banner, Button, Card, Field, Input, Pill, SegmentedControl, SkeletonRows, Sparkline, useToast } from "../components/ui";
import type { TFunction } from "i18next";

const SAMPLE_MS = 5000;
const MAX_SAMPLES = 120; // diez minutos a 5 s

/** Temperatura y ventilador (#1138). Lee lo que el kernel expone y dibuja la
 *  historia en vivo mientras la página está abierta: no se guarda nada, y la
 *  gráfica lo dice. */
export function ThermalPage() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<ThermalProbe>();
  const [fan, setFan] = useState<FanProbe>();
  const [samples, setSamples] = useState<number[]>([]);
  const samplesRef = useRef<number[]>([]);

  const load = useCallback(() => {
    api.fan().then(setFan).catch(() => setFan(undefined));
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
  // Stuck or faulty, never "stopped": a fan the controller turned off because
  // the board is cool is the normal state of most routers (#1439).
  const brokenFans = fanChips.filter((c) => c.fan?.state === "stuck" || c.fan?.state === "fault");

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

        {brokenFans.length > 0 && (
          <Banner tone="danger" className="mt-4">
            {brokenFans.map((c) => (c.fan?.state === "fault"
              ? t("thermal.fanFault", { chip: c.name })
              : t("thermal.fanStuck", {
                chip: c.name,
                pct: Math.round(((c.fan?.pwm ?? 0) * 100) / (c.fan?.pwm_max || 255)),
              }))).join(" ")}
          </Banner>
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
                  {/* #1439: a fan reading zero is normal on a cool board and
                      alarming when a duty is written, so the verdict is shown
                      instead of leaving the operator to compare two numbers. */}
                  {c.fan?.state && (
                    <Pill tone={c.fan.state === "ok" ? "ok" : c.fan.state === "stopped" ? "muted" : "danger"}>
                      {t(`thermal.fanState.${c.fan.state}`)}
                    </Pill>
                  )}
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
      <FanCard fan={fan} onChanged={setFan} />
    </div>
  );
}

/** pwm1_enable tiene los mismos valores en todos los drivers que siguen la
 *  interfaz hwmon (0 sin control, 1 manual, 2 automático). */
function pwmLabel(t: TFunction, value: number): string {
  if (value === 0) return t("thermal.pwmOff");
  if (value === 1) return t("thermal.pwmManual");
  if (value === 2) return t("thermal.pwmAuto");
  return t("thermal.pwmDriver");
}

/** Control del ventilador (#1138). Los modos fijos escriben una consigna y el
 *  modo automático devuelve el ventilador al kernel; la curva la mueve un
 *  bucle del panel cada 10 s, con tope a la temperatura crítica. */
function FanCard({ fan, onChanged }: { fan?: FanProbe; onChanged: (f: FanProbe) => void }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [mode, setMode] = useState<string>("auto");
  const [busy, setBusy] = useState(false);
  const [curve, setCurve] = useState<FanCurve>({ low: 55, high: 70, low_pwm: 64, mid_pwm: 160, high_pwm: 255, crit: 85 });

  useEffect(() => {
    if (!fan) return;
    setMode(fan.mode || "auto");
    if (fan.curve) setCurve(fan.curve);
  }, [fan]);

  if (!fan) return null;
  if (!fan.available) return <Card title={t("thermal.fanTitle")} icon={Thermometer}><Banner tone="info">{t("thermal.fanNoChip")}</Banner></Card>;

  const num = (key: keyof FanCurve) => ({
    value: String(curve[key]),
    onChange: (e: React.ChangeEvent<HTMLInputElement>) => {
      const v = Number.parseInt(e.target.value, 10);
      setCurve((c) => ({ ...c, [key]: Number.isNaN(v) ? 0 : v }));
    },
  });

  const save = async () => {
    setBusy(true);
    try {
      const res = await api.setFan(mode, curve);
      if (res.error) push({ tone: "danger", text: res.error });
      else {
        push({ tone: "ok", text: t("thermal.fanSaved") });
        if (res.state) onChanged(res.state);
      }
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card title={t("thermal.fanTitle")} icon={Thermometer} iconTone="muted" help="thermalFan">
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <SegmentedControl
            value={mode}
            onChange={setMode}
            options={[
              { value: "auto", label: t("thermal.fanAuto") },
              { value: "quiet", label: t("thermal.fanQuiet") },
              { value: "performance", label: t("thermal.fanPerformance") },
              { value: "custom", label: t("thermal.fanCustom") },
            ]}
          />
          {fan.pwm !== undefined && <span className="text-small text-muted">{t("thermal.fanNow", { pwm: fan.pwm, enable: fan.enable ?? 0 })}</span>}
        </div>

        {mode === "custom" && (
          <div className="grid grid-cols-2 gap-3 md:grid-cols-6">
            <Field label={t("thermal.fanLow")}><Input type="number" {...num("low")} /></Field>
            <Field label={t("thermal.fanHigh")}><Input type="number" {...num("high")} /></Field>
            <Field label={t("thermal.fanLowPwm")}><Input type="number" {...num("low_pwm")} /></Field>
            <Field label={t("thermal.fanMidPwm")}><Input type="number" {...num("mid_pwm")} /></Field>
            <Field label={t("thermal.fanHighPwm")}><Input type="number" {...num("high_pwm")} /></Field>
            <Field label={t("thermal.fanCrit")}><Input type="number" {...num("crit")} /></Field>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy} loading={busy} onClick={() => void save()}>{t("thermal.fanSave")}</Button>
          <span className="text-small text-muted">{t("thermal.fanSafety")}</span>
        </div>
      </div>
    </Card>
  );
}
