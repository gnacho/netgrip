import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Activity, Globe, Plug, Route, Send } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { api } from "../../api";
import { checkReason } from "../../lib/selfTest";
import type { DNSResult, PingResult, SelfTestResult, TCPResult, TracerouteResult } from "../../types";
import { Banner, Button, Card, Input, Pill, StatusDot } from "../ui";
import { IconTile, type Tone } from "../ui/IconTile";

/**
 * Diagnóstico de red (issue #305): autodiagnóstico + cuatro pruebas
 * guiadas. Las cuatro viven en UNA tarjeta a ancho completo con dos
 * columnas internas (#500); cada una informa su resultado a la página vía
 * `onResult` para poder montar el resumen compartible.
 */

function ToolMissingBanner({ tool }: { tool: string }) {
  const { t } = useTranslation();
  return <Banner tone="warn" className="mt-3">{t("diagnostics.toolMissing", { tool })}</Banner>;
}

function ErrBanner({ error, onRetry }: { error?: string; onRetry: () => void }) {
  const { t } = useTranslation();
  if (!error) return null;
  return (
    <Banner tone="danger" className="mt-3"
      action={<Button variant="secondary" size="sm" onClick={onRetry}>{t("common.retry")}</Button>}>
      {error}
    </Banner>
  );
}

/** Cabecera de prueba dentro de la tarjeta única (#500). */
function TestHeader({ icon, tone = "accent", title }: { icon: LucideIcon; tone?: Tone; title: string }) {
  return (
    <div className="flex items-center gap-2.5 min-w-0">
      <IconTile icon={icon} tone={tone} size={28} />
      <h3 className="text-body font-semibold flex-1 min-w-0">{title}</h3>
    </div>
  );
}

/** Autodiagnóstico (`/api/diagnostics/selftest`): resumen verde/rojo. */
export function SelfTestCard({ onResult }: { onResult: (r: SelfTestResult) => void }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<SelfTestResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.selftest();
      setResult(r);
      onResult(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(false); }
  };

  useEffect(() => { void run(); /* eslint-disable-line react-hooks/exhaustive-deps */ }, []);

  // The checks come from the server with the reason for each one.
  const checks = result?.checks ?? [];
  const problem = checks.find((c) => c.key === result?.problem);

  // A missing binary only matters when nothing else does its job. nslookup
  // and dig are alternatives — the lookup tries nslookup and falls back to
  // dig — so listing whichever is absent announced a fault on a router
  // where DNS diagnostics work perfectly.
  const missingTools = result
    ? [
        ...(result.tools.ping ? [] : ["ping"]),
        ...(result.tools.traceroute ? [] : ["traceroute"]),
        ...(result.tools.nslookup || result.tools.dig ? [] : ["nslookup"]),
      ]
    : [];

  return (
    <Card title={t("diagnostics.selfTestTitle")} icon={Activity} iconTone="accent"
      status={result && !error && (
        <Pill tone={result.all_ok ? "ok" : "warn"}>
          {result.all_ok ? t("diagnostics.allGood") : t("diagnostics.someFail")}
        </Pill>
      )}
      action={
        <Button size="sm" onClick={run} loading={busy}>
          {busy ? t("diagnostics.selfTestRunning") : t("diagnostics.selfTestRun")}
        </Button>
      }
    >
      <ErrBanner error={error} onRetry={run} />

      {result && !error && (
        <div className="flex flex-col gap-2">
          {problem && <p className="text-body font-medium">{checkReason(t, problem)}</p>}
          {/* #500: las comprobaciones en UNA fila bien organizada. */}
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
            {checks.map((c) => (
              <div key={c.key} className="flex items-start gap-2 min-w-0">
                {/* Amber, not red, for something merely unproven. */}
                <StatusDot
                  tone={c.ok ? "ok" : c.info ? "warn" : "danger"}
                  label={c.ok ? t("diagnostics.ok") : c.info ? t("diagnostics.unknown") : t("diagnostics.fail")}
                />
                <div className="min-w-0">
                  <span className="text-small">{t(`diagnostics.${c.key}`)}</span>
                  {/* The reason, always: a dot on its own says nothing. */}
                  {c.detail && (
                    <div className="break-words text-caption text-muted">
                      {c.because ? t("diagnostics.because", { cause: t(`diagnostics.${c.because}`) }) : checkReason(t, c)}
                    </div>
                  )}
                  {c.key === "ntp" && <div className="text-caption text-faint">{t("diagnostics.ntpApprox")}</div>}
                </div>
              </div>
            ))}
          </div>
          {missingTools.length > 0 && (
            <p className="text-caption text-faint">
              {t("diagnostics.missingTools", { tools: missingTools.join(", ") })}
            </p>
          )}
        </div>
      )}
    </Card>
  );
}

/** Ping (`POST /api/diagnostics` test=ping): latencia + pérdida. */
export function PingCard({ onResult }: { onResult: (r: PingResult) => void }) {
  const { t } = useTranslation();
  const [host, setHost] = useState("9.9.9.9");
  const [count, setCount] = useState("4");
  const [result, setResult] = useState<PingResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.runDiagnostics("ping", { host: host.trim(), count: Number(count) || 4 }) as PingResult;
      setResult(r);
      onResult(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(false); }
  };

  return (
    <div className="flex flex-col gap-3 min-w-0">
      <TestHeader icon={Send} tone="teal" title={t("diagnostics.pingTitle")} />
      <div className="flex flex-wrap items-end gap-2">
        <label className="flex-1 min-w-40 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.host")}</span>
          <Input mono value={host} onChange={(e) => setHost(e.target.value)} placeholder="9.9.9.9" />
        </label>
        <label className="w-24 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.count")}</span>
          <Input mono value={count} onChange={(e) => setCount(e.target.value.replace(/\D/g, ""))} />
        </label>
        <Button onClick={run} loading={busy}>{t("diagnostics.run")}</Button>
      </div>

      <ErrBanner error={error} onRetry={run} />

      {result && !error && (
        result.missing_tool ? <ToolMissingBanner tool={result.missing_tool} /> : (
          <div className="mt-3 flex flex-col gap-2">
            <div className="flex flex-wrap gap-1.5">
              <Pill tone={result.loss_pct > 0 ? "warn" : "ok"}>
                {t("diagnostics.sentReceived")}: {result.sent}/{result.received}
              </Pill>
              <Pill tone={result.loss_pct > 0 ? "warn" : "ok"}>{t("diagnostics.loss")}: {result.loss_pct}%</Pill>
              <Pill tone="muted">
                {t("diagnostics.minMaxAvg")}: {result.min_ms}/{result.avg_ms}/{result.max_ms} ms
              </Pill>
            </div>
            {result.samples.length > 0 && (
              <table className="w-full text-small">
                <thead>
                  <tr className="text-caption text-faint">
                    <th className="text-left font-medium py-1">{t("diagnostics.seq")}</th>
                    <th className="text-right font-medium py-1">{t("diagnostics.latency")}</th>
                  </tr>
                </thead>
                <tbody>
                  {result.samples.map((s) => (
                    <tr key={s.seq} className="border-t border-border/60">
                      <td className="py-1 font-mono text-faint">{s.seq}</td>
                      <td className="py-1 text-right font-mono tabular-nums">{s.time_ms} ms</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )
      )}
    </div>
  );
}

/** Traceroute (`POST /api/diagnostics` test=traceroute): tabla de saltos. */
export function TracerouteCard({ onResult }: { onResult: (r: TracerouteResult) => void }) {
  const { t } = useTranslation();
  const [host, setHost] = useState("9.9.9.9");
  const [result, setResult] = useState<TracerouteResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.runDiagnostics("traceroute", { host: host.trim() }) as TracerouteResult;
      setResult(r);
      onResult(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(false); }
  };

  return (
    <div className="flex flex-col gap-3 min-w-0">
      <TestHeader icon={Route} tone="accent" title={t("diagnostics.tracerouteTitle")} />
      <div className="flex flex-wrap items-end gap-2">
        <label className="flex-1 min-w-40 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.host")}</span>
          <Input mono value={host} onChange={(e) => setHost(e.target.value)} placeholder="9.9.9.9" />
        </label>
        <Button onClick={run} loading={busy}>{t("diagnostics.run")}</Button>
      </div>

      <ErrBanner error={error} onRetry={run} />

      {result && !error && (
        result.missing_tool ? <ToolMissingBanner tool={result.missing_tool} /> : (
          <table className="mt-3 w-full text-small">
            <thead>
              <tr className="text-caption text-faint">
                <th className="text-left font-medium py-1">{t("diagnostics.hop")}</th>
                <th className="text-left font-medium py-1">{t("diagnostics.host")}</th>
                <th className="text-right font-medium py-1">{t("diagnostics.latency")}</th>
              </tr>
            </thead>
            <tbody>
              {result.hops.map((h) => (
                <tr key={h.hop} className="border-t border-border/60">
                  <td className="py-1 font-mono text-faint">{h.hop}</td>
                  <td className="py-1 font-mono text-faint">{h.host}</td>
                  <td className="py-1 text-right font-mono tabular-nums">
                    {h.parsed ? h.rtts.map((x) => `${x} ms`).join(" ") : t("diagnostics.unanswered")}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )
      )}
    </div>
  );
}

/** Consulta DNS (`POST /api/diagnostics` test=dns): lista de respuestas. */
export function DnsCard({ onResult }: { onResult: (r: DNSResult) => void }) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("example.com");
  const [resolver, setResolver] = useState("");
  const [result, setResult] = useState<DNSResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.runDiagnostics("dns", { query: query.trim(), resolver: resolver.trim() || undefined }) as DNSResult;
      setResult(r);
      onResult(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(false); }
  };

  return (
    <div className="flex flex-col gap-3 min-w-0">
      <TestHeader icon={Globe} tone="accent" title={t("diagnostics.dnsTitle")} />
      <div className="flex flex-wrap items-end gap-2">
        <label className="flex-1 min-w-40 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.query")}</span>
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="example.com" />
        </label>
        <label className="flex-1 min-w-40 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.resolver")}</span>
          <Input mono value={resolver} onChange={(e) => setResolver(e.target.value)} placeholder="1.1.1.1" />
        </label>
        <Button onClick={run} loading={busy}>{t("diagnostics.run")}</Button>
      </div>

      <ErrBanner error={error} onRetry={run} />

      {result && !error && (
        result.missing_tool ? <ToolMissingBanner tool={result.missing_tool} /> : (
          <div className="mt-3 flex flex-col gap-2">
            {result.answers.length === 0 ? (
              <Banner tone="info">{t("diagnostics.noAnswers")}</Banner>
            ) : (
              <table className="w-full text-small">
                <thead>
                  <tr className="text-caption text-faint">
                    <th className="text-left font-medium py-1">{t("diagnostics.query")}</th>
                    <th className="text-left font-medium py-1">{t("diagnostics.type")}</th>
                    <th className="text-right font-medium py-1">{t("diagnostics.value")}</th>
                  </tr>
                </thead>
                <tbody>
                  {result.answers.map((a, i) => (
                    <tr key={i} className="border-t border-border/60">
                      <td className="py-1 text-faint">{a.name}</td>
                      <td className="py-1 font-mono text-faint">{a.type ?? "-"}</td>
                      <td className="py-1 text-right font-mono tabular-nums">{a.value}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )
      )}
    </div>
  );
}

/** Test de puerto TCP (`POST /api/diagnostics` test=tcp): open/closed. */
export function TcpCard({ onResult }: { onResult: (r: TCPResult) => void }) {
  const { t } = useTranslation();
  const [host, setHost] = useState("");
  const [port, setPort] = useState("443");
  const [result, setResult] = useState<TCPResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.runDiagnostics("tcp", { host: host.trim(), port: Number(port) }) as TCPResult;
      setResult(r);
      onResult(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(false); }
  };

  return (
    <div className="flex flex-col gap-3 min-w-0">
      <TestHeader icon={Plug} tone="teal" title={t("diagnostics.tcpTitle")} />
      <div className="flex flex-wrap items-end gap-2">
        <label className="flex-1 min-w-40 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.host")}</span>
          <Input mono value={host} onChange={(e) => setHost(e.target.value)} placeholder="example.com" />
        </label>
        <label className="w-24 block">
          <span className="mb-1 block text-caption font-medium text-muted">{t("diagnostics.port")}</span>
          <Input mono value={port} onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))} />
        </label>
        <Button onClick={run} loading={busy}>{t("diagnostics.run")}</Button>
      </div>

      <ErrBanner error={error} onRetry={run} />

      {result && !error && (
        <div className="mt-3">
          <Pill tone={result.open ? "ok" : "danger"}>
            {result.host}:{result.port} - {result.open ? t("diagnostics.open") : t("diagnostics.closed")}
          </Pill>
          {!result.open && result.error && (
            <p className="mt-1.5 text-caption text-faint">{result.error}</p>
          )}
        </div>
      )}
    </div>
  );
}
