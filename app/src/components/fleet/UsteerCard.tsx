import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, RefreshCw, Wifi } from "lucide-react";
import { api } from "../../api";
import type { UsteerApplyReport, UsteerFleetReport, UsteerProfile, UsteerSettings } from "../../types";
import { Button, Card, ConfirmDialog, Field, HelpTip, Input, Pill, Skeleton, useToast } from "../ui";

type Form = {
  aggressiveness: string;
  band_steering_threshold: string;
  band_steering_interval: string;
  band_steering_min_snr: string;
  signal_diff_threshold: string;
  roam_scan_snr: string;
  ssid_list: string;
  mac_list: string;
};

const EMPTY_FORM: Form = {
  aggressiveness: "",
  band_steering_threshold: "",
  band_steering_interval: "",
  band_steering_min_snr: "",
  signal_diff_threshold: "",
  roam_scan_snr: "",
  ssid_list: "",
  mac_list: "",
};

function formFromProfile(p: UsteerProfile): Form {
  return {
    aggressiveness: String(p.aggressiveness),
    band_steering_threshold: String(p.band_steering_threshold),
    band_steering_interval: String(p.band_steering_interval),
    band_steering_min_snr: String(p.band_steering_min_snr),
    signal_diff_threshold: String(p.signal_diff_threshold),
    roam_scan_snr: String(p.roam_scan_snr),
    ssid_list: p.ssid_list.join(", "),
    mac_list: p.aggressiveness_mac_list.join("\n"),
  };
}

function numberOrUndefined(v: string): number | undefined {
  const n = Number(v.trim());
  return v.trim() === "" || Number.isNaN(n) ? undefined : n;
}

function splitLines(v: string): string[] {
  return v.split(/\n+/).map((s) => s.trim()).filter(Boolean);
}

/** #935: estado de usteer en la flota y ajustes comunes con rollback. */
export function UsteerCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [report, setReport] = useState<UsteerFleetReport>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState<string[]>([]);
  const [form, setForm] = useState<Form>(EMPTY_FORM);
  const touched = useRef(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [applying, setApplying] = useState(false);
  const [results, setResults] = useState<UsteerApplyReport>();

  const load = useCallback(async () => {
    setLoading(true);
    setError(undefined);
    try {
      const r = await api.fleetUsteerPreflight();
      setReport(r);
      setSelected((cur) => (cur.length > 0 ? cur : r.nodes.map((n) => n.id)));
      setForm((cur) => {
        if (touched.current) return cur;
        const source = r.nodes.find((n) => n.local) ?? r.nodes[0];
        return source?.profile ? formFromProfile(source.profile) : cur;
      });
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const update = (key: keyof Form) => (value: string) => {
    touched.current = true;
    setForm((cur) => ({ ...cur, [key]: value }));
  };

  const toggleNode = (id: string) =>
    setSelected((cur) => (cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]));

  const settings = (): UsteerSettings => ({
    aggressiveness: numberOrUndefined(form.aggressiveness),
    band_steering_threshold: numberOrUndefined(form.band_steering_threshold),
    band_steering_interval: numberOrUndefined(form.band_steering_interval),
    band_steering_min_snr: numberOrUndefined(form.band_steering_min_snr),
    signal_diff_threshold: numberOrUndefined(form.signal_diff_threshold),
    roam_scan_snr: numberOrUndefined(form.roam_scan_snr),
    ssid_list: form.ssid_list.split(",").map((s) => s.trim()).filter(Boolean),
    aggressiveness_mac_list: splitLines(form.mac_list),
  });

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

  const issuesFor = (nodeID: string) => report?.issues.filter((i) => !i.node_id || i.node_id === nodeID) ?? [];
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
              const bad = nodeIssues.some((i) => i.severity === "error");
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
                    {node.error && <p className="mt-0.5 text-caption text-danger break-all">{node.error}</p>}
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

          <div className="mt-4 border-t border-border/60 pt-3">
            <p className="text-small font-medium">{t("fleet.usteerSettings")}</p>
            <div className="mt-2 grid grid-cols-2 gap-2">
              <Field label={t("fleet.usteerAggressiveness")}>
                <Input mono inputMode="numeric" value={form.aggressiveness} onChange={(e) => update("aggressiveness")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerSignalDiff")}>
                <Input mono inputMode="numeric" value={form.signal_diff_threshold} onChange={(e) => update("signal_diff_threshold")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerRoamScan")}>
                <Input mono inputMode="numeric" value={form.roam_scan_snr} onChange={(e) => update("roam_scan_snr")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerBandThreshold")}>
                <Input mono inputMode="numeric" value={form.band_steering_threshold} onChange={(e) => update("band_steering_threshold")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerBandMinSnr")}>
                <Input mono inputMode="numeric" value={form.band_steering_min_snr} onChange={(e) => update("band_steering_min_snr")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerBandInterval")}>
                <Input mono inputMode="numeric" value={form.band_steering_interval} onChange={(e) => update("band_steering_interval")(e.target.value)} />
              </Field>
            </div>
            <div className="mt-2 grid gap-2">
              <Field label={t("fleet.usteerSsidList")} hint={t("fleet.usteerSsidHint")}>
                <Input mono value={form.ssid_list} onChange={(e) => update("ssid_list")(e.target.value)} />
              </Field>
              <Field label={t("fleet.usteerMacList")} hint={t("fleet.usteerMacHint")}>
                <textarea
                  rows={3}
                  className="w-full rounded-[10px] bg-fill px-3 py-2 font-mono text-small text-text ring-focus"
                  value={form.mac_list}
                  onChange={(e) => update("mac_list")(e.target.value)}
                />
              </Field>
            </div>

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
