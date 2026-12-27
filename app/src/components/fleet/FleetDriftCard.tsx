import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { RefreshCw, ShieldCheck } from "lucide-react";
import { api } from "../../api";
import type { FleetDriftNode, FleetDriftReport } from "../../types";
import { fmtDate } from "../../lib/format";
import { Button, Card, Modal, Pill, useToast } from "../ui";

/**
 * #1408: drift de configuracion de la flota. Compara network, dhcp y firewall
 * de cada nodo con su ultima copia, para que un cambio hecho fuera de NetGrip
 * (LuCI, CLI) se vea desde el gateway.
 */
export function FleetDriftCard({ index = 0, canManage = true }: { index?: number; canManage?: boolean }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [report, setReport] = useState<FleetDriftReport>();
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string>();
  const [diffNode, setDiffNode] = useState<FleetDriftNode | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setReport(await api.fleetDrift());
    } catch {
      setReport(undefined);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const takeBaseline = async (node: FleetDriftNode) => {
    setBusyId(node.id);
    try {
      if (node.local) {
        await api.createSnapshot();
      } else {
        await api.fleetDriftBaseline(node.id);
      }
      push({ tone: "ok", text: t("fleet.driftBaselineTaken", { name: node.name || node.id }) });
      await load();
    } catch (err) {
      push({
        tone: "danger",
        text: t("fleet.driftBaselineFailed", { name: node.name || node.id }),
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyId(undefined);
    }
  };

  const status = report ? (
    report.drifted > 0 ? (
      <Pill tone="warn">{t("fleet.driftPillDrifted", { count: report.drifted })}</Pill>
    ) : report.unreachable > 0 ? (
      <Pill tone="warn">{t("fleet.driftPillUnreachable", { count: report.unreachable })}</Pill>
    ) : report.no_baseline > 0 ? (
      <Pill tone="warn">{t("fleet.driftPillNoBaseline", { count: report.no_baseline })}</Pill>
    ) : (
      <Pill tone="ok">{t("fleet.driftPillClean")}</Pill>
    )
  ) : undefined;

  return (
    <>
      <Card
        index={index}
        icon={ShieldCheck}
        title={t("fleet.driftTitle")}
        help={t("fleet.driftHint")}
        status={status}
        action={
          <Button size="sm" variant="ghost" loading={loading} onClick={load} aria-label={t("common.retry")}>
            <RefreshCw size={14} />
          </Button>
        }
      >
        {report && report.nodes.length > 0 && (
          <>
            {report.drifted === 0 && report.unreachable === 0 && report.no_baseline === 0 && (
              <p className="text-small text-muted">{t("fleet.driftClean")}</p>
            )}
            <ul className="mt-1 flex flex-col divide-y divide-border">
              {report.nodes.map((node) => (
                <li key={node.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 first:pt-0 last:pb-0">
                  <div className="min-w-0 flex-1">
                    <span className="text-sm font-medium">{node.name || node.id}</span>
                    {node.local && (
                      <span className="ml-2 text-caption text-faint">{t("fleet.driftThisNode")}</span>
                    )}
                    {!node.reachable ? (
                      <p className="text-caption text-muted break-words">
                        {t("fleet.driftUnknown")}{node.error ? `: ${node.error}` : ""}
                      </p>
                    ) : !node.has_baseline ? (
                      <p className="text-caption text-muted">{t("fleet.driftNoBaseline")}</p>
                    ) : node.changes > 0 ? (
                      <p className="text-caption text-muted">
                        {t("fleet.driftChanged", { configs: node.configs.map((c) => c.config).join(", ") })}
                      </p>
                    ) : (
                      <p className="text-caption text-muted">
                        {t("fleet.driftUpToDate")}
                        {node.snapshot_ts ? ` · ${t("drift.sinceDate", { date: fmtDate(node.snapshot_ts) })}` : ""}
                      </p>
                    )}
                  </div>
                  {node.reachable && node.changes > 0 && (
                    <Button size="sm" variant="secondary" onClick={() => setDiffNode(node)}>
                      {t("fleet.driftViewDiff")}
                    </Button>
                  )}
                  {canManage && node.reachable && (
                    <Button
                      size="sm"
                      variant="ghost"
                      loading={busyId === node.id}
                      onClick={() => void takeBaseline(node)}
                    >
                      {t("fleet.driftTakeBaseline")}
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </>
        )}
      </Card>

      <Modal
        open={diffNode !== null}
        onClose={() => setDiffNode(null)}
        title={t("fleet.driftDiffTitle", { name: diffNode?.name || diffNode?.id || "" })}
        wide
      >
        {(diffNode?.configs ?? []).map((cfg) => (
          <div key={cfg.config} className="mb-3 last:mb-0">
            <p className="text-small font-semibold mb-1">{cfg.config}</p>
            {cfg.order_changed ? (
              <p className="text-small text-muted">{t("drift.orderChanged")}</p>
            ) : (
              <div className="rounded-sm border border-border bg-surface-2 p-2 font-mono text-caption max-h-56 overflow-y-auto">
                {cfg.lines.map((line, i) => (
                  <div key={i} className={line.kind === "added" ? "text-ok" : "text-danger"}>
                    {line.kind === "added" ? "+" : "-"} {line.text}
                  </div>
                ))}
              </div>
            )}
          </div>
        ))}
      </Modal>
    </>
  );
}
