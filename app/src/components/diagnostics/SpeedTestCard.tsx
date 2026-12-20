import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Gauge } from "lucide-react";
import { api } from "../../api";
import type { SpeedTestConfig, SpeedTestProbe, SpeedTestResult } from "../../types";
import { Button, Field, HelpTip, Pill, SkeletonRows, Toggle } from "../ui";
import { fmtDate } from "../../lib/format";

/**
 * Test de velocidad (#637, #919): el router mide la línea del operador, no el
 * WiFi del móvil que abre el panel, con el runner HTTP que ya usa NetPulse
 * (endpoints de Cloudflare).
 *
 * Aquí vive la CONFIGURACIÓN de la línea (proveedor, velocidad contratada y
 * periodicidad), porque el Resumen es un tablero y no lleva formularios (#919).
 * El botón avisa del gasto de datos antes de lanzar y el resultado lleva su
 * hora, también cuando falla.
 */
export function SpeedTestCard() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<SpeedTestProbe>();
  const [draft, setDraft] = useState<SpeedTestConfig>();
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [startError, setStartError] = useState<string>();
  const [saveError, setSaveError] = useState<string>();

  const load = useCallback(() => {
    api.speedtest().then((p) => {
      setProbe(p);
      setDraft((cur) => cur ?? p.config);
    }).catch(() => setProbe(undefined));
  }, []);

  useEffect(() => { load(); }, [load]);

  // Mientras corre, se pregunta cada 2 s hasta que termina.
  useEffect(() => {
    if (!probe?.running) return;
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [probe?.running, load]);

  const start = async () => {
    setStartError(undefined);
    try {
      setProbe(await api.startSpeedtest());
    } catch (e) {
      // 409 = ya hay uno midiendo o no hay WAN: se dice el motivo, sin ceros.
      setStartError(e instanceof Error ? e.message : String(e));
      load();
    }
  };

  const save = async () => {
    if (!draft) return;
    setSaving(true);
    setSaveError(undefined);
    setSaved(false);
    try {
      const fresh = await api.speedtestConfig(draft);
      setProbe(fresh);
      setDraft(fresh.config);
      setSaved(true);
    } catch (e) {
      setSaveError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const running = probe?.running || probe?.state === "running";
  const mbps = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));
  const last = probe && probe.finished_at ? probe : undefined;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span className="text-small font-medium">{t("diagnostics.speedTitle")}</span>
        <Button size="sm" icon={Gauge} loading={running} disabled={running} onClick={start}>
          {running ? t("diagnostics.speedRunning") : t("diagnostics.speedStart")}
        </Button>
      </div>

      {!probe ? (
        <SkeletonRows rows={1} />
      ) : probe.state === "running" ? (
        <p className="text-small text-muted" role="status">
          {probe.phase === "upload" ? t("diagnostics.speedUploading") : t("diagnostics.speedDownloading")}
        </p>
      ) : last ? (
        <>
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <span className="inline-flex items-center gap-1.5 text-ok">
              <ArrowDown size={16} aria-hidden="true" />
              <span className="text-h2 font-semibold" style={{ fontVariantNumeric: "tabular-nums" }}>{mbps(last.down_mbps)}</span>
              <span className="text-small">Mbps</span>
            </span>
            <span className="inline-flex items-center gap-1.5 text-accent">
              <ArrowUp size={16} aria-hidden="true" />
              <span className="text-h2 font-semibold" style={{ fontVariantNumeric: "tabular-nums" }}>{mbps(last.up_mbps)}</span>
              <span className="text-small">Mbps</span>
            </span>
            {last.ping_ms ? (
              <span className="inline-flex items-center gap-1.5 text-small text-muted">
                {t("diagnostics.speedPing")}
                <span className="font-mono text-body text-text">{last.ping_ms.toFixed(1)} ms</span>
              </span>
            ) : null}
            <Pill tone="muted">{last.server || "speed.cloudflare.com"}</Pill>
            <Pill tone="muted">
              {fmtDate(last.finished_at!)} {t(last.origin === "scheduled" ? "speedtest.bySchedule" : "speedtest.byHand")}
            </Pill>
          </div>
          {probe.state === "error" && (
            <p className="text-caption text-warn">
              {t("diagnostics.speedFailedAt", { when: fmtDate(Math.floor((probe.last_error_at ?? 0))) })}{" "}
              <HelpTip
                title={t("diagnostics.speedFailedTitle")}
                body={`${probe.last_error || probe.error || t("diagnostics.speedFailed")}\n\n${t("diagnostics.speedFailedRetried")}`}
              />
            </p>
          )}
          {/* La nota dice de dónde sale el número; el porqué de cada
              sentido (flujos en paralelo, subida limitada por la CPU) vive
              en la ayuda, no en un párrafo de cuatro frases (#1335). */}
          <p className="flex items-center gap-1 text-caption text-faint">
            {t("diagnostics.speedNote")}
            <HelpTip title={t("help.speedtest.title")} body={t("help.speedtest.body")} />
          </p>
          <SpeedHistoryChart history={probe?.history ?? []} />
        </>
      ) : probe.state === "error" ? (
        <p className="text-small text-danger">
          {probe.last_error || probe.error || t("diagnostics.speedFailed")}
        </p>
      ) : (
        <p className="text-small text-muted">{t("diagnostics.speedIdle")}</p>
      )}
      {startError && <p className="text-small text-danger">{startError}</p>}

      {/* Línea declarada y programación (#919): esto es configuración, así que
          vive aquí y no en el Resumen. En un AP no hay enlace que configurar. */}
      {probe?.applicable && draft && (
        <div className="mt-1 flex flex-col gap-3 border-t border-border pt-3">
          <p className="text-eyebrow text-faint">{t("speedtest.contracted")}</p>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field label={t("speedtest.isp")}>
              <input
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 text-body outline-none"
                value={draft.isp}
                maxLength={64}
                placeholder={t("speedtest.ispPlaceholder")}
                onChange={(e) => { setDraft({ ...draft, isp: e.target.value }); setSaved(false); }}
              />
            </Field>
            <Field label={t("speedtest.downContracted")}>
              <input
                type="number" min={0} max={100000} step={1}
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 font-mono text-body outline-none"
                value={draft.down_mbps || ""}
                placeholder="0"
                onChange={(e) => { setDraft({ ...draft, down_mbps: Number(e.target.value) || 0 }); setSaved(false); }}
              />
            </Field>
            <Field label={t("speedtest.upContracted")}>
              <input
                type="number" min={0} max={100000} step={1}
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 font-mono text-body outline-none"
                value={draft.up_mbps || ""}
                placeholder="0"
                onChange={(e) => { setDraft({ ...draft, up_mbps: Number(e.target.value) || 0 }); setSaved(false); }}
              />
            </Field>
            <Field label={t("speedtest.interval")} hint={t("speedtest.intervalHint")}>
              <select
                className="h-[var(--input-h)] w-full rounded-[10px] border bg-fill px-3 text-body outline-none"
                value={draft.interval_hours}
                onChange={(e) => { setDraft({ ...draft, interval_hours: Number(e.target.value) }); setSaved(false); }}
              >
                <option value={6}>{t("speedtest.every6h")}</option>
                <option value={12}>{t("speedtest.every12h")}</option>
                <option value={24}>{t("speedtest.every24h")}</option>
                <option value={168}>{t("speedtest.every168h")}</option>
              </select>
            </Field>
          </div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Toggle checked={draft.enabled} label={t("speedtest.periodic")}
              onChange={(v) => { setDraft({ ...draft, enabled: v }); setSaved(false); }} />
            <span className="text-small">{t("speedtest.periodic")}</span>
            <span className="text-small text-muted">{t("speedtest.periodicHint", { mb: probe.data_usage_mb })}</span>
            <span className="text-small text-muted">
              {t("speedtest.next")}: {!probe.config.enabled
                ? t("speedtest.periodicOff")
                : probe.next_run ? fmtDate(probe.next_run) : t("speedtest.never")}
            </span>
            <span className="ml-auto inline-flex items-center gap-2">
              <span className="text-small text-muted">{t("speedtest.engine")}: Cloudflare</span>
              {saved && <Pill tone="ok">{t("speedtest.saved")}</Pill>}
              <Button size="sm" loading={saving} onClick={save}>{t("common.save")}</Button>
            </span>
          </div>
          {saveError && <p className="text-small text-danger">{saveError}</p>}
        </div>
      )}
    </div>
  );
}

/**
 * Speed over time: the recent good runs as paired bars, download and upload,
 * oldest on the left. Pure SVG like the rest of the panel; the value of each
 * point is in the <title> so hovering says the number and the hour. With fewer
 * than two points there is no line to draw, so nothing is shown: a single bar
 * would read as a spike that does not exist.
 */
function SpeedHistoryChart({ history }: { history: SpeedTestResult[] }) {
  const { t } = useTranslation();
  if (history.length < 2) return null;
  const pts = history.slice(-16);
  const peak = Math.max(1, ...pts.map((p) => Math.max(p.down_mbps, p.up_mbps)));
  const W = 640;
  const H = 130;
  const pad = 4;
  const slot = (W - pad * 2) / pts.length;
  const barW = Math.max(3, slot / 2 - 1.5);
  const y = (v: number) => H - pad - (v / peak) * (H - pad * 2);
  return (
    <div className="mt-3">
      <p className="mb-1 text-eyebrow text-faint">{t("diagnostics.speedHistory")}</p>
      <svg viewBox={`0 0 ${W} ${H}`} className="h-[130px] w-full" role="img"
        aria-label={t("diagnostics.speedHistory")} preserveAspectRatio="none">
        {pts.map((p, i) => {
          const x = pad + i * slot;
          return (
            <g key={p.finished_at ?? i}>
              <rect x={x} y={y(p.down_mbps)} width={barW} height={H - pad - y(p.down_mbps)}
                rx={1.5} fill="var(--color-ok)">
                <title>{`${fmtDate(p.finished_at!)} · ↓ ${p.down_mbps.toFixed(1)} Mbps`}</title>
              </rect>
              <rect x={x + barW + 1.5} y={y(p.up_mbps)} width={barW} height={H - pad - y(p.up_mbps)}
                rx={1.5} fill="var(--color-accent)">
                <title>{`${fmtDate(p.finished_at!)} · ↑ ${p.up_mbps.toFixed(1)} Mbps`}</title>
              </rect>
            </g>
          );
        })}
      </svg>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption text-muted">
        <span className="inline-flex items-center gap-1.5"><i className="h-2.5 w-2.5 rounded-sm" style={{ background: "var(--color-ok)" }} aria-hidden="true" />{t("diagnostics.speedDown")}</span>
        <span className="inline-flex items-center gap-1.5"><i className="h-2.5 w-2.5 rounded-sm" style={{ background: "var(--color-accent)" }} aria-hidden="true" />{t("diagnostics.speedUp")}</span>
        <span className="ml-auto">{t("diagnostics.speedHistoryPeak", { peak: Math.round(peak) })}</span>
      </div>
    </div>
  );
}
