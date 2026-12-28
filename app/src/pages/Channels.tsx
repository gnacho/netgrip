import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { History, Radar, Radio, WifiOff } from "lucide-react";
import { api, HttpError } from "../api";
import type { ChannelScore, UsteerAP, WifiChanMove, WifiChanRadio } from "../types";
import { Banner, Button, Card, EmptyState, Pill, Skeleton } from "../components/ui";
import { fmtTime, signalColor } from "../lib/format";
import type { TFunction } from "i18next";

/**
 * Canales (#846): el motor de NetPulse portado. Se puntúa cada canal de la
 * banda (no solo los candidatos), el vecino se pesa en dominio de potencia y
 * solo se sugiere cambiar si el bloque nuevo está un 30 % más limpio.
 *
 * La fila de arriba es lo único que queda de la antigua página de Cobertura:
 * los nodos de la malla, compactos. Si no hay malla, no ocupa sitio.
 *
 * #903: el sondeo se lanza al entrar y se puede repetir con un botón. Antes
 * se pedía una sola vez y cualquier fallo acababa en el mismo "no hay radios"
 * que un router sin radios, sin forma de reintentar.
 */

/** El sondeo lo hace el router con dos órdenes `iw` por radio (estudio y
 *  escaneo) e iwRead corta cada una a 25 s, así que cuatro radios pueden
 *  tardar 200 s. Pasado ese techo el driver está colgado y hay que decirlo. */
const SCAN_TIMEOUT_MS = 240_000;

type ScanError = { code: "http" | "network" | "timeout"; status?: number };

/** Escala visual: el score puede ir de 0 a decenas de miles. Se pinta en
 *  raíz cuadrada para que un canal limpio no desaparezca al lado de uno
 *  saturado, y el máximo lo fija el propio conjunto de datos. */
function barPct(score: number, max: number): number {
  if (max <= 0) return 0;
  return Math.round((Math.sqrt(score) / Math.sqrt(max)) * 100);
}

/** Un canal es "libre" si su carga relativa es baja de verdad. */
function scoreTone(score: number, max: number): "ok" | "warn" | "danger" {
  const pct = max > 0 ? score / max : 0;
  if (pct < 0.25) return "ok";
  if (pct < 0.6) return "warn";
  return "danger";
}

const TONE_COLOR: Record<string, string> = {
  ok: "var(--color-ok)",
  warn: "var(--color-warn)",
  danger: "var(--color-danger)",
};

function bandLabelKey(band: string): string {
  if (band === "2g") return "wifi.band24";
  if (band === "6g") return "channels.band6";
  if (band === "60g") return "wifi.band60g";
  return "wifi.band5";
}

export function ChannelsPage({ aps, onOpenWifi }: { aps?: UsteerAP[]; onOpenWifi?: () => void }) {
  const { t } = useTranslation();
  const [selected, setSelected] = useState<string>(); // bssid, para la fila de malla
  const [radios, setRadios] = useState<WifiChanRadio[]>();
  const [history, setHistory] = useState<WifiChanMove[]>([]);
  const [downRadios, setDownRadios] = useState<string[]>([]);
  const [scanning, setScanning] = useState(false);
  const [error, setError] = useState<ScanError>();
  const [lastScan, setLastScan] = useState<number>();
  const [elapsed, setElapsed] = useState(0);
  // Un escaneo a la vez: dos montajes seguidos (StrictMode en desarrollo) o
  // un doble clic lanzarían dos `iw scan` por radio en paralelo.
  const inflight = useRef(false);

  const nodes = useMemo(() => {
    const byHost = new Map<string, { hostname: string; local: boolean; aps: UsteerAP[] }>();
    for (const ap of aps ?? []) {
      const key = ap.hostname || ap.bssid;
      const n = byHost.get(key) ?? { hostname: key, local: false, aps: [] };
      n.local = n.local || ap.local;
      n.aps.push(ap);
      byHost.set(key, n);
    }
    return [...byHost.values()].sort((a, b) => (a.local === b.local ? 0 : a.local ? -1 : 1));
  }, [aps]);

  const scan = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    setScanning(true);
    setError(undefined);
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), SCAN_TIMEOUT_MS);
    try {
      const r = await api.wifiChan(ctrl.signal);
      setRadios(r.radios ?? []);
      setHistory(r.history ?? []);
      setDownRadios(r.down_radios ?? []);
      setLastScan(Date.now());
    } catch (e) {
      // Un fallo de red, un 502 o un escaneo que se pasa de tiempo no dicen
      // nada de las radios: se pintan como fallo del sondeo, no como "no hay
      // radios". Los datos anteriores (si los hay) se quedan a la vista.
      if (e instanceof HttpError) setError({ code: "http", status: e.status });
      else if (e instanceof Error && e.name === "AbortError") setError({ code: "timeout" });
      else setError({ code: "network" });
    } finally {
      clearTimeout(timer);
      inflight.current = false;
      setScanning(false);
      setElapsed(0);
    }
  }, []);

  useEffect(() => {
    void scan();
  }, [scan]);

  // Progreso: el escaneo tarda segundos y sin un contador parece colgado.
  useEffect(() => {
    if (!scanning) return;
    const started = Date.now();
    const id = setInterval(() => setElapsed(Math.round((Date.now() - started) / 1000)), 1000);
    return () => clearInterval(id);
  }, [scanning]);

  const active = (radios ?? []).filter((r) => r.plan);
  const withoutPlan = (radios ?? []).filter((r) => !r.plan);
  const scanButton = (
    <Button variant="secondary" size="sm" icon={Radar} loading={scanning} onClick={() => void scan()}>
      {scanning ? t("channels.scanning", { seconds: elapsed }) : t("channels.scanNow")}
    </Button>
  );

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <p className="text-caption text-muted">
          {lastScan
            ? t("channels.lastScan", { time: fmtTime(Math.floor(lastScan / 1000)) })
            : t("channels.scanHint")}
        </p>
        <div className="ml-auto">{scanButton}</div>
      </div>

      {error && (
        <Banner tone="danger" action={
          <Button variant="secondary" size="sm" onClick={() => void scan()}>{t("channels.scanRetry")}</Button>
        }>
          <span className="font-medium">{t("channels.scanFailed")}.</span>{" "}
          {error.code === "timeout"
            ? t("channels.scanTimeout")
            : error.code === "http"
              ? t("channels.scanHttp", { status: error.status ?? 0 })
              : t("channels.scanUnreachable")}
          {lastScan !== undefined && <> {t("channels.scanStale", { time: fmtTime(Math.floor(lastScan / 1000)) })}</>}
        </Banner>
      )}

      {nodes.length > 1 && (
        <Card index={0} title={t("channels.meshTitle")} icon={Radio} iconTone="teal">
          <div className="flex flex-wrap items-center gap-2">
            {nodes.map((n) => {
              const stations = n.aps.reduce((sum, a) => sum + a.num_sta, 0);
              const worst = n.aps.reduce((min, a) => Math.min(min, a.util), 100);
              return (
                <button
                  key={n.hostname}
                  type="button"
                  onClick={() => setSelected(n.hostname)}
                  aria-pressed={selected === n.hostname}
                  className={`flex min-w-0 items-center gap-2 rounded-lg border px-3 py-1.5 text-left ring-focus transition-colors
                    ${selected === n.hostname ? "border-accent bg-accent-soft" : "border-border bg-surface hover:bg-surface-2"}`}
                >
                  <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: TONE_COLOR[scoreTone(worst, 100)] }} />
                  <span className="min-w-0">
                    <span className="block truncate text-small font-medium">
                      {n.hostname}{n.local ? ` · ${t("channels.this")}` : ""}
                    </span>
                    <span className="block text-caption text-muted">
                      {t("channels.meshNode", { radios: n.aps.length, stations })}
                    </span>
                  </span>
                </button>
              );
            })}
          </div>
        </Card>
      )}

      {radios === undefined ? (
        error ? null : (
          <Card index={1} title={t("channels.title")} icon={Radio}>
            <Skeleton className="h-48" />
          </Card>
        )
      ) : active.length === 0 && withoutPlan.length === 0 ? (
        <Card index={1} title={t("channels.title")} icon={Radio} action={scanButton}>
          <EmptyState
            small
            illustration={<WifiOff size={40} />}
            title={t("channels.noRadiosTitle")}
            body={downRadios.length > 0
              ? t("channels.noRadiosDown", { radios: downRadios.join(", ") })
              : t("channels.noRadiosBody")}
            action={onOpenWifi && downRadios.length > 0
              ? <Button variant="secondary" size="sm" onClick={onOpenWifi}>{t("channels.openWifi")}</Button>
              : undefined}
          />
        </Card>
      ) : (
        <>
          {history.length > 0 && <HistoryCard moves={history} index={active.length + withoutPlan.length + 1} />}
          {active.map((r, i) => <RadioPlanCard key={r.radio} radio={r} index={i + 1} />)}
          {withoutPlan.map((r, i) => (
            <Card
              key={r.radio}
              index={active.length + i + 1}
              icon={Radio}
              iconTone="muted"
              title={`${r.radio}${r.band ? ` · ${t(bandLabelKey(r.band))}` : ""}`}
            >
              <p className="text-small text-muted">{t("channels.radioUnreadable")}</p>
            </Card>
          ))}
        </>
      )}
    </div>
  );
}


/** Últimos cambios de canal (#1110): qué se movió, cuándo y si cuajó. Sin
 *  esto, un salto a las 3 de la mañana solo dejaba un renglón en el log. */
function HistoryCard({ moves, index }: { moves: WifiChanMove[]; index: number }) {
  const { t } = useTranslation();
  return (
    <Card index={index} title={t("channels.historyTitle")} icon={History} iconTone="muted">
      <ul className="divide-y divide-border/60">
        {moves.slice(0, 10).map((m, i) => (
          <li key={`${m.radio}-${m.at}-${i}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
            <span className="font-medium">{m.radio}</span>
            <span className="font-mono">
              {m.from_channel ? `ch${m.from_channel} → ` : ""}ch{m.to_channel}
            </span>
            {m.to_width ? <span className="text-muted">{m.to_width} MHz</span> : null}
            {m.reason ? <span className="text-muted">{t(`channels.historyReason_${m.reason}`, { defaultValue: m.reason })}</span> : null}
            {!m.rolled_back && m.actual_channel && m.to_channel && m.actual_channel !== m.to_channel && (
              <Pill tone="warn">{t("channels.historyLandedElsewhere", { ch: m.actual_channel })}</Pill>
            )}
            {m.rolled_back && <Pill tone="warn">{t("channels.historyRolledBack")}</Pill>}
            <span className="ml-auto text-muted">{new Date(m.at * 1000).toLocaleString()}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function RadioPlanCard({ radio, index }: { radio: WifiChanRadio; index: number }) {
  const { t } = useTranslation();
  const plan = radio.plan!;
  const max = Math.max(...plan.scores.map((s) => s.score), 1);
  const currentBlock = plan.scores.find((s) => coversChannel(s, plan.channel, plan.band, plan.width));
  const verdict =
    plan.recommended === 0 ? "channels.verdictNoData"
    : plan.recommended === plan.channel ? "channels.verdictKeep"
    : "channels.verdictMove";

  return (
    <Card
      index={index}
      icon={Radio}
      iconTone={plan.recommended === plan.channel || plan.recommended === 0 ? "teal" : "warn"}
      title={`${t(bandLabelKey(plan.band))} · ${t("channels.channelWidth", { channel: plan.channel, width: plan.width })}`}
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Pill tone={plan.recommended === plan.channel ? "ok" : plan.recommended === 0 ? "muted" : "warn"}>
          {plan.recommended === 0
            ? t("channels.keepNoData")
            : plan.recommended === plan.channel
              ? t("channels.keep")
              : t("channels.moveTo", { channel: plan.recommended })}
        </Pill>
        <span className="text-small text-muted">{t(verdict)}</span>
        <span className="ml-auto text-caption text-muted tabular-nums">
          {t("channels.scores", {
            // 0 es un score válido (banda vacía), no un "sin datos": solo se
            // pinta el guion cuando no hay con qué comparar.
            current: plan.current_score > 0 || plan.recommended === 0 ? String(plan.current_score) : "—",
            best: plan.best_score > 0 || plan.recommended > 0 ? String(plan.best_score) : "—",
          })}
        </span>
      </div>

      {plan.scan_error && (
        <p className="mt-2 text-caption text-warn">{t("channels.scanError")}</p>
      )}

      {/* Tira de la banda: cada canal o bloque, con su barra y su marca. */}
      <div className="mt-4 overflow-x-auto">
        <div className="flex min-w-max items-end gap-1" role="img"
          aria-label={t("channels.bandAria", { band: t(bandLabelKey(plan.band)) })}>
          {plan.scores.map((s) => (
            <ChannelBar
              key={`${s.channel}-${s.dfs ? "d" : ""}`}
              s={s}
              max={max}
              height={72}
              current={s === currentBlock || (currentBlock === undefined && s.channel === plan.channel)}
              recommended={s.channel === plan.recommended && plan.recommended !== plan.channel}
              t={t}
            />
          ))}
        </div>
      </div>

      <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-caption text-muted">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2 w-2 rounded-full" style={{ background: TONE_COLOR.ok }} />{t("channels.legendFree")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2 w-2 rounded-full" style={{ background: TONE_COLOR.warn }} />{t("channels.legendBusy")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2 w-2 rounded-full" style={{ background: TONE_COLOR.danger }} />{t("channels.legendSaturated")}
        </span>
        {plan.scores.some((s) => s.dfs) && (
          <span>{t("channels.legendDfs")}</span>
        )}
        {plan.utilization > 0 && (
          <span className="ml-auto">{t("channels.utilCurrent", { pct: Math.round(plan.utilization) })}</span>
        )}
      </div>

      {currentBlock && currentBlock.neighbors > 0 && (
        <p className="mt-2 text-caption text-muted">
          {t("channels.currentNeighbors", { count: currentBlock.neighbors })}
          {currentBlock.strongest !== 0 && (
            <>
              {" · "}
              <span style={{ color: signalColor(currentBlock.strongest) }}>
                {t("channels.strongest", { dbm: currentBlock.strongest })}
              </span>
            </>
          )}
        </p>
      )}
    </Card>
  );
}

function coversChannel(s: ChannelScore, channel: number, band: string, width: number): boolean {
  if (band === "2g") return s.channel === channel;
  const span = Math.max(Math.floor(width / 20) - 1, 0);
  return channel >= s.channel && channel <= s.channel + span * 4;
}

function ChannelBar({ s, max, height, current, recommended, t }: {
  s: ChannelScore;
  max: number;
  height: number;
  current: boolean;
  recommended: boolean;
  t: TFunction;
}) {
  const pct = barPct(s.score, max);
  const tone = scoreTone(s.score, max);
  const barHeight = Math.max(4, Math.round((pct / 100) * height));
  const title = t("channels.barTitle", {
    channel: s.channel,
    score: s.score,
    neighbors: s.neighbors,
  }) + (s.dfs ? ` · ${t("channels.dfsShort")}` : "");

  return (
    <div className="flex w-9 flex-col items-center gap-1">
      <div className="flex flex-col justify-end" style={{ height }}>
        <div
          className="w-6 rounded-t-sm transition-[height] duration-300"
          style={{ height: barHeight, background: TONE_COLOR[tone] }}
          title={title}
          aria-hidden="true"
        />
      </div>
      <span
        className={`text-caption tabular-nums ${current ? "font-semibold text-accent" : recommended ? "font-semibold text-text" : "text-muted"}`}
      >
        {s.channel}
        {s.dfs ? "*" : ""}
      </span>
      {current && <span className="h-1 w-6 rounded-full bg-accent" aria-hidden="true" />}
      {recommended && <span className="h-1 w-6 rounded-full bg-text/60" aria-hidden="true" />}
      {!current && !recommended && <span className="h-1 w-6" aria-hidden="true" />}
    </div>
  );
}
