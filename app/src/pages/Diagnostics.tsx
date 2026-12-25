import { useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Copy, ListChecks, Wrench } from "lucide-react";
import { DnsCard, PingCard, SelfTestCard, TcpCard, TracerouteCard } from "../components/diagnostics/cards";
import { SpeedTestCard } from "../components/diagnostics/SpeedTestCard";
import { buildShareText } from "../components/diagnostics/share";
import { CableTestTool, BounceTool, LoopsTool } from "../components/tools/diagnostics";
import { Button, Card, Modal, useToast } from "../components/ui";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { LogsView } from "../components/diagnostics/LogsView";
import { copyText } from "../lib/clipboard";
import type { EthPort } from "../types";
import type { DNSResult, PingResult, SelfTestResult, TCPResult, TracerouteResult } from "../types";

type DiagTab = "health" | "tools" | "logs";

/**
 * Diagnóstico (#500): dos pestañas.
 *
 *   - Salud: el autodiagnóstico con su resumen arriba (lo que falla y lo que
 *     no se puede probar), en el tono de un panel de salud de la red.
 *   - Herramientas: las pruebas de red, la velocidad y las físicas de puertos.
 *
 * El resumen sale de las mismas comprobaciones que el autodiagnóstico ya
 * devuelve con su motivo; no se inventa un score que no se pueda explicar.
 */
export function DiagnosticsPage({ ethports = [] }: { ethports?: EthPort[] }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [tab, setTab] = useState<DiagTab>("health");
  const [selftest, setSelfTest] = useState<SelfTestResult>();
  const [ping, setPing] = useState<PingResult>();
  const [traceroute, setTraceroute] = useState<TracerouteResult>();
  const [dns, setDns] = useState<DNSResult>();
  const [tcp, setTcp] = useState<TCPResult>();

  const hasResults = !!(selftest || ping || traceroute || dns || tcp);

  const summary = useMemo(
    () => buildShareText({ selftest, ping, traceroute, dns, tcp }, t),
    [selftest, ping, traceroute, dns, tcp, t],
  );

  const [manual, setManual] = useState(false);
  const manualRef = useRef<HTMLTextAreaElement>(null);
  const copy = async () => {
    if (await copyText(summary)) {
      toast.push({ tone: "ok", text: t("diagnostics.copied") });
      return;
    }
    setManual(true);
  };

  // Tiles de salud a partir de las comprobaciones: una crítica es un check
  // que falla sin ser "info" (lo que no se pudo probar no es un fallo), y un
  // aviso es una comprobación "info" o un fallo de herramienta opcional.
  const checks = selftest?.checks ?? [];
  const critical = checks.filter((c) => !c.ok && !c.info && !c.because).length;
  const warnings = checks.filter((c) => !c.ok && c.info && !c.because).length;

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <div className="flex flex-wrap items-center gap-2">
        <SegmentedControl<DiagTab>
          ariaLabel={t("diagnostics.tabsAria")}
          value={tab}
          onChange={setTab}
          options={[
            { value: "health", label: t("diagnostics.tabHealth") },
            { value: "tools", label: t("diagnostics.tabTools") },
            { value: "logs", label: t("diagnostics.tabLogs") },
          ]}
        />
        <Button variant="secondary" icon={Copy} disabled={!hasResults} onClick={copy} className="ml-auto">
          {t("diagnostics.share")}
        </Button>
      </div>

      {tab === "logs" ? (
        <LogsView />
      ) : tab === "health" ? (
        <>
          {selftest && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <HealthTile label={t("diagnostics.healthChecks")} value={checks.length} tone="muted" />
              <HealthTile label={t("diagnostics.healthCritical")} value={critical} tone={critical > 0 ? "danger" : "ok"} />
              <HealthTile label={t("diagnostics.healthWarnings")} value={warnings} tone={warnings > 0 ? "warn" : "ok"} />
            </div>
          )}
          <SelfTestCard onResult={setSelfTest} />
        </>
      ) : (
        <>
          <Card title={t("diagnostics.testsTitle")} icon={ListChecks} help="diagnostics">
            <div className="grid grid-cols-1 gap-6 md:grid-cols-2 md:gap-5">
              <PingCard onResult={setPing} />
              <TracerouteCard onResult={setTraceroute} />
              <DnsCard onResult={setDns} />
              <TcpCard onResult={setTcp} />
              <div className="md:col-span-2">
                <SpeedTestCard />
              </div>
            </div>
          </Card>

          <Card title={t("tools.physTitle")} icon={Wrench}>
            <div className="grid grid-cols-1 gap-6 md:grid-cols-3 md:gap-5">
              <CableTestTool />
              <LoopsTool />
              <BounceTool ethports={ethports} />
            </div>
          </Card>
        </>
      )}

      <Modal
        open={manual}
        onClose={() => setManual(false)}
        title={t("diagnostics.copyManualTitle")}
        footer={<Button onClick={() => setManual(false)}>{t("common.close")}</Button>}
      >
        <p className="text-small text-muted mb-2">{t("diagnostics.copyManualBody")}</p>
        <textarea
          ref={manualRef}
          readOnly
          value={summary}
          rows={12}
          autoFocus
          onFocus={() => manualRef.current?.select()}
          className="w-full resize-y rounded-md border border-border bg-surface-2 p-2 font-mono text-caption"
        />
      </Modal>
    </div>
  );
}

function HealthTile({ label, value, tone }: {
  label: string;
  value: number;
  tone: "ok" | "warn" | "danger" | "muted";
}) {
  const color = tone === "danger" ? "text-danger" : tone === "warn" ? "text-warn" : tone === "ok" ? "text-ok" : "text-text";
  return (
    <div className="rounded-lg border border-border/60 bg-surface p-3">
      <p className="text-caption text-muted">{label}</p>
      <p className={`mt-1 text-h1 font-semibold ${color}`} style={{ fontVariantNumeric: "tabular-nums" }}>{value}</p>
    </div>
  );
}
