import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, RefreshCw, Wifi } from "lucide-react";
import { api } from "../../api";
import type { UsteerApplyReport, UsteerFleetNode, UsteerFleetReport, UsteerSettings } from "../../types";
import { fleetProblemKey } from "../../lib/fleetProblem";
import { Button, Card, ConfirmDialog, HelpTip, Pill, Skeleton, useToast } from "../ui";

/** #935: estado de usteer en la flota y ajustes comunes con rollback. */
export function UsteerCard({ index = 0, canManage = true }: { index?: number; canManage?: boolean }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [report, setReport] = useState<UsteerFleetReport>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState<string[]>([]);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [applying, setApplying] = useState(false);
  const [fixingAddress, setFixingAddress] = useState<string>();
  const [results, setResults] = useState<UsteerApplyReport>();

  const load = useCallback(async () => {
    setLoading(true);
    setError(undefined);
    try {
      const r = await api.fleetUsteerPreflight();
      setReport(r);
      setSelected((cur) => (cur.length > 0 ? cur : r.nodes.map((n) => n.id)));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const toggleNode = (id: string) =>
    setSelected((cur) => (cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]));

  // What gets pushed to the other nodes is this router's own steering setup,
  // read from the preflight. Editing happens once, in Wi-Fi > Multiple APs;
  // here it is only copied to the rest, so there is one source of truth.
  const localProfile = report?.nodes.find((n) => n.local)?.profile ?? report?.nodes[0]?.profile;
  const settings = (): UsteerSettings => localProfile ? ({
    aggressiveness: localProfile.aggressiveness,
    band_steering_threshold: localProfile.band_steering_threshold,
    band_steering_interval: localProfile.band_steering_interval,
    band_steering_min_snr: localProfile.band_steering_min_snr,
    signal_diff_threshold: localProfile.signal_diff_threshold,
    roam_scan_snr: localProfile.roam_scan_snr,
    ssid_list: localProfile.ssid_list,
    aggressiveness_mac_list: localProfile.aggressiveness_mac_list,
  }) : {};

  const apply = async () => {
    setApplying(true);
    setError(undefined);
    try {
      const res = await api.fleetUsteerApply(selected, settings());
      setResults(res);
      if (res.ok) toast.push({ tone: "ok", text: t("fleet.usteerApplied", { count: res.results.length }) });
      else toast.push({ tone: "danger", text: t("fleet.usteerApplyFailed") });
      setConfirmOpen(false);
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setConfirmOpen(false);
    } finally {
      setApplying(false);
    }
  };

  const updateAddress = async (node: UsteerFleetNode) => {
    if (!node.suggested_address) return;
    setFixingAddress(node.id);
    try {
      await api.setFleetAddress(node.id, node.suggested_address);
      toast.push({ tone: "ok", text: t("fleet.addressUpdatedOk", { name: node.name || node.address }) });
      await load();
    } catch (e) {
      toast.push({
        tone: "danger",
        text: t("fleet.addressUpdateFailed", { name: node.name || node.address }),
        detail: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setFixingAddress(undefined);
    }
  };

  const issuesFor = (nodeID: string) => report?.issues.filter((i) => (!i.node_id || i.node_id === nodeID) && i.code !== "node-unreachable") ?? [];
  const globalIssues = report?.issues.filter((i) => !i.node_id) ?? [];

  return (
    <Card
      index={index}
      icon={Wifi}
      title={t("fleet.usteerTitle")}
      action={
        <div className="flex items-center gap-2">
          {report && <Pill tone={report.ok ? "ok" : "danger"}>{report.ok ? t("fleet.usteerOk") : t("fleet.usteerIssues")}</Pill>}
          <Button size="sm" variant="ghost" loading={loading} onClick={load}>
            <RefreshCw size={14} /> {t("fleet.usteerCheck")}
          </Button>
        </div>
      }
    >
      <div className="flex items-center gap-1.5 -mt-1 mb-3">
        <HelpTip title={t("fleet.usteerTitle")} body={t("fleet.usteerHelp")} />
      </div>

      {error && (
        <p className="mb-3 flex items-start gap-2 text-small text-danger">
          <AlertTriangle size={16} className="mt-0.5 shrink-0" /> {error}
        </p>
      )}

      {loading && !report ? (
        <Skeleton className="h-24" />
      ) : (
        <>
          <div className="divide-y divide-border/60">
            {(report?.nodes ?? []).map((node) => {
              const nodeIssues = issuesFor(node.id);
              const unreachable = !node.local && !node.reachable;
              const bad = nodeIssues.some((i) => i.severity === "error") || unreachable;
              return (
                <label key={node.id} className="flex items-start gap-3 py-2.5 first:pt-0">
                  <input
                    type="checkbox"
                    className="mt-1 accent-accent"
                    checked={selected.includes(node.id)}
                    onChange={() => toggleNode(node.id)}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2 flex-wrap">
                      <p className="text-body font-medium">{node.name || node.address}</p>
                      {node.local && <Pill tone="muted">{t("fleet.usteerThisNode")}</Pill>}
                      <Pill tone={bad ? "danger" : node.reachable ? "ok" : "muted"}>
                        {node.reachable ? `${node.profile?.remote_hosts.length ?? 0} ${t("fleet.usteerPeers")}` : t("fleet.usteerUnreachable")}
                      </Pill>
                    </div>
                    {unreachable && (
                      <div className="mt-1">
                        <p className="text-caption text-danger">
                          {t(fleetProblemKey(node.problem), {
                            name: node.name || node.address,
                            address: node.address,
                            suggested: node.suggested_address ?? "",
                          })}
                        </p>
                        {canManage && node.suggested_address && (
                          <Button
                            size="sm"
                            variant="secondary"
                            className="mt-1.5"
                            loading={fixingAddress === node.id}
                            onClick={(e) => { e.preventDefault(); void updateAddress(node); }}
                          >
                            {t("fleet.useSuggestedAddress")}
                          </Button>
                        )}
                      </div>
                    )}
                    {nodeIssues.map((issue, i) => (
                      <p key={i} className="mt-0.5 text-caption text-muted break-all">
                        {issue.severity === "error" ? "✕ " : "! "}{issue.detail}
                      </p>
                    ))}
                  </div>
                </label>
              );
            })}
          </div>

          {globalIssues.length > 0 && (
            <div className="mt-3 rounded-md border border-warn/30 bg-warn/5 p-2">
              {globalIssues.map((issue, i) => (
                <p key={i} className="text-caption text-muted break-all">{issue.detail}</p>
              ))}
            </div>
          )}

          {canManage && (
          <div className="mt-4 border-t border-border/60 pt-3">
            <p className="text-small text-muted">{t("fleet.usteerEditElsewhere")}</p>
            <a href="#/wifi" className="mt-1 inline-flex items-center gap-1 text-small text-accent ring-focus hover:underline">
              {t("fleet.usteerOpenWifi")}
            </a>
            <div className="mt-3 flex items-center justify-between gap-2">
              <p className="text-caption text-faint">{t("fleet.usteerSelected", { count: selected.length })}</p>
              <Button size="sm" disabled={selected.length === 0 || applying} onClick={() => setConfirmOpen(true)}>
                {t("fleet.usteerApply")}
              </Button>
            </div>

            {results && (
              <div className="mt-3">
                {results.results.map((r) => (
                  <p key={r.id} className={`text-caption ${r.ok ? "text-ok" : "text-danger"}`}>
                    {r.name || r.address}: {r.ok ? t("fleet.usteerAppliedNode") : r.error}
                  </p>
                ))}
              </div>
            )}
          </div>
          )}
        </>
      )}

      <ConfirmDialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={apply}
        busy={applying}
        title={t("fleet.usteerConfirmTitle")}
        consequence={t("fleet.usteerConfirmBody", { count: selected.length })}
        confirmLabel={t("fleet.usteerApply")}
      />
    </Card>
  );
}
