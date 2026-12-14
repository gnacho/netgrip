import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Gauge } from "lucide-react";
import { api } from "../../api";
import type { SpeedTestProbe } from "../../types";
import { Button, Card, HelpTip, Pill, SkeletonRows } from "../ui";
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
    // Una sola fila (#927): etiqueta, última medida y botón. Lo secundario
    // (contratada, consumo) queda en texto corto o en el tooltip del botón,
    // que es lo que pedía el usuario: "quita texto si hace falta".
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
      <span className="text-small font-medium text-muted shrink-0">{t("speedtest.title")}</span>
      {last ? (
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 min-w-0">
          <span className="inline-flex items-center gap-1">
            <ArrowDown size={15} aria-hidden="true" className="text-ok" />
            <span className="stat-md">{mbps(last.down_mbps)}</span>
          </span>
          <span className="inline-flex items-center gap-1">
            <ArrowUp size={15} aria-hidden="true" className="text-accent" />
            <span className="stat-md">{mbps(last.up_mbps)}</span>
          </span>
          <span className="text-small text-muted">Mb/s</span>
          {last.ping_ms ? (
            <span className="text-caption text-faint">{last.ping_ms.toFixed(0)} ms</span>
          ) : null}
          <span className="text-caption text-muted">{fmtDate(last.finished_at!)}</span>
          {(probe.config.down_mbps > 0 || probe.config.up_mbps > 0) && (
            <span className="text-caption text-faint">
              {probe.config.down_mbps}/{probe.config.up_mbps} {t("speedtest.contractedShort")}
            </span>
          )}
        </span>
      ) : (
        <span className="text-small text-muted">{t("speedtest.never")}</span>
      )}
      {/* One line, not the raw Go error: with a previous good measurement the
          failure is a note next to it (the detail lives in the chip); the raw
          text only shows when nothing was ever measured. */}
      {actionError && (
        <span className="text-caption text-danger min-w-0 break-words" role="alert">{actionError}</span>
      )}
      {!actionError && probe.state === "error" && (
        last ? (
          <span className="inline-flex items-center gap-1 text-caption text-warn" role="status">
            {t("speedtest.failedAt", { when: fmtDate(probe.last_error_at ?? 0) })}
            <HelpTip title={t("speedtest.failedTitle")} body={probe.error || probe.last_error || t("speedtest.failedUnknown")} />
          </span>
        ) : (
          <span className="text-caption text-danger min-w-0 break-words" role="alert">{probe.error || probe.last_error}</span>
        )
      )}
      {probe.running && (
        <span className="text-caption text-muted" role="status">
          {probe.phase === "upload" ? t("speedtest.uploading") : t("speedtest.downloading")}
        </span>
      )}
      <Button size="sm" icon={Gauge} loading={starting || probe.running} className="ml-auto"
        disabled={starting || probe.running} onClick={run}
        title={t("speedtest.dataCost", { mb: probe.data_usage_mb })}>
        {probe.running ? t("speedtest.running") : t("speedtest.runNow")}
      </Button>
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
