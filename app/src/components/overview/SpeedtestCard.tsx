import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Gauge } from "lucide-react";
import { api } from "../../api";
import type { SpeedTestProbe } from "../../types";
import { Banner, Button, Card, Pill, SkeletonRows } from "../ui";
import { fmtDate } from "../../lib/format";

/** Estado de la línea medida, compartido por la tarjeta suelta del AP y por
 *  la tarjeta unificada del enlace del gateway (#927). */
export interface SpeedtestState {
  probe?: SpeedTestProbe;
  starting: boolean;
  actionError?: string;
  run: () => Promise<void>;
}

/** Carga la última medida y la refresca cada 2 s mientras hay una en marcha. */
export function useSpeedtest(): SpeedtestState {
  const [probe, setProbe] = useState<SpeedTestProbe>();
  const [starting, setStarting] = useState(false);
  const [actionError, setActionError] = useState<string>();

  const load = useCallback(() => {
    api.speedtest().then(setProbe).catch(() => {});
  }, []);

  useEffect(() => { load(); }, [load]);

  // Mientras mide, se pregunta cada 2 s: la tarjeta enseña en qué fase está.
  useEffect(() => {
    if (!probe?.running) return;
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [probe?.running, load]);

  const run = async () => {
    setStarting(true);
    setActionError(undefined);
    try {
      setProbe(await api.startSpeedtest());
    } catch (e) {
      // 409 = ya hay uno en marcha o no hay WAN: se dice tal cual.
      setActionError(e instanceof Error ? e.message : String(e));
      load();
    } finally {
      setStarting(false);
    }
  };

  return { probe, starting, actionError, run };
}

/**
 * Cuerpo de la medida: la última cifra con su hora y su origen, la
 * contratada como referencia, el estado mientras mide y el botón. No pinta
 * cabecera ni tarjeta: el contenedor decide dónde vive (#927).
 */
export function SpeedtestBody({ state }: { state: SpeedtestState }) {
  const { t } = useTranslation();
  const { probe, starting, actionError, run } = state;
  const last = probe && probe.finished_at ? probe : undefined;
  const mbps = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));

  if (!probe) return <SkeletonRows rows={2} />;
  if (!probe.applicable) return <p className="text-small text-muted">{t("speedtest.noWan")}</p>;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <p className="mb-1 flex flex-wrap items-center gap-2 text-eyebrow text-faint">
            {t("speedtest.last")}
            {last && (
              <Pill tone={probe.state === "error" ? "warn" : "ok"}>
                {fmtDate(last.finished_at!)} {t(last.origin === "scheduled" ? "speedtest.bySchedule" : "speedtest.byHand")}
              </Pill>
            )}
          </p>
          {last ? (
            <p className="flex flex-wrap items-center gap-x-5 gap-y-1">
              <span className="inline-flex items-center gap-1.5">
                <ArrowDown size={16} aria-hidden="true" className="text-ok" />
                <span className="stat-md">{mbps(last.down_mbps)}</span>
                <span className="text-small text-muted">Mb/s</span>
              </span>
              <span className="inline-flex items-center gap-1.5">
                <ArrowUp size={16} aria-hidden="true" className="text-accent" />
                <span className="stat-md">{mbps(last.up_mbps)}</span>
                <span className="text-small text-muted">Mb/s</span>
              </span>
              {last.ping_ms ? (
                <span className="text-small text-muted">{t("speedtest.ping")} {last.ping_ms.toFixed(1)} ms</span>
              ) : null}
            </p>
          ) : (
            <p className="text-body text-muted">{t("speedtest.never")}</p>
          )}
          {/* La contratada, como referencia del KPI (no es un formulario):
              así se ve de un vistazo si la medida está a la altura. */}
          <p className="mt-1 text-caption text-muted">
            {t("speedtest.contracted")}:{" "}
            {probe.config.down_mbps > 0 || probe.config.up_mbps > 0
              ? `${probe.config.down_mbps}↓ / ${probe.config.up_mbps}↑ Mb/s`
              : t("speedtest.undeclared")}
          </p>
          {probe.running && (
            <p className="mt-1 text-small text-muted" role="status">
              {probe.phase === "upload" ? t("speedtest.uploading") : t("speedtest.downloading")}
            </p>
          )}
        </div>
        <div className="flex flex-col items-end gap-1">
          <Button size="sm" icon={Gauge} loading={starting || probe.running}
            disabled={starting || probe.running} onClick={run}>
            {probe.running ? t("speedtest.running") : t("speedtest.runNow")}
          </Button>
          <span className="text-caption text-faint">{t("speedtest.dataCost", { mb: probe.data_usage_mb })}</span>
        </div>
      </div>

      {probe.state === "error" && probe.last_error && (
        <Banner tone="danger">
          {last
            ? t("speedtest.failedKeepsLast", { time: fmtDate(probe.last_error_at ?? 0), error: probe.last_error })
            : t("speedtest.failedNoNumber", { error: probe.last_error })}
        </Banner>
      )}
      {actionError && <Banner tone="danger">{actionError}</Banner>}
    </div>
  );
}

/**
 * Velocidad de la línea (#919), como tarjeta suelta en el Resumen del AP.
 *
 * En el gateway la medida ya no vive sola: comparte tarjeta con el enlace
 * (#927), porque las dos describen lo mismo. Aquí se conserva para el AP, que
 * no tiene WAN y solo puede decir que no hay línea que medir.
 */
export function SpeedtestCard({ index = 2, className = "md:col-span-8" }: { index?: number; className?: string }) {
  const { t } = useTranslation();
  const state = useSpeedtest();
  return (
    <Card index={index} className={className} id="velocidad" title={t("speedtest.title")} icon={Gauge}
      action={state.probe?.running ? <Pill tone="warn" live>{t("speedtest.running")}</Pill> : undefined}>
      <SpeedtestBody state={state} />
    </Card>
  );
}
