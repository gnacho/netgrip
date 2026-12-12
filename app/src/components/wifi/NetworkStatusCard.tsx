import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2, RefreshCw, Users, XCircle } from "lucide-react";
import { api } from "../../api";
import type { UsteerFleetNode, UsteerFleetReport, UsteerProfile } from "../../types";
import { Button, Card, Pill, SkeletonRows, useToast } from "../ui";

/**
 * Estado de la red de itinerancia entre los equipos de la flota: si cada nodo
 * ve a los demás por L2, tiene usteer corriendo y comparte los mismos ajustes.
 * El preflight hace las comprobaciones (reachable, usteer instalado/corriendo,
 * nodo visto por los demás, mismo SSID, k/v/r y mobility domain); aquí se
 * muestran y, cuando un nodo se ha desviado del perfil del gateway, se iguala
 * con un clic reusando el apply de flota.
 *
 * El "gateway" es el nodo local: su perfil es la referencia. Con un solo nodo
 * (o sin flota configurada) la tarjeta lo dice y no inventa comparaciones.
 */
const DRIFT_FIELDS: { key: keyof UsteerProfile; labelKey: string }[] = [
  { key: "aggressiveness", labelKey: "aps.fieldAggressiveness" },
  { key: "band_steering_min_snr", labelKey: "aps.fieldBandSnr" },
  { key: "roam_scan_snr", labelKey: "aps.fieldRoamScan" },
  { key: "signal_diff_threshold", labelKey: "aps.fieldSignalDiff" },
];

function drifts(ref: UsteerProfile | undefined, node: UsteerProfile | undefined): string[] {
  if (!ref || !node) return [];
  const out: string[] = [];
  for (const f of DRIFT_FIELDS) {
    if (ref[f.key] !== node[f.key]) out.push(f.labelKey);
  }
  const a = [...(ref.ssid_list ?? [])].sort().join(",");
  const b = [...(node.ssid_list ?? [])].sort().join(",");
  if (a !== b) out.push("aps.fieldSsids");
  return out;
}

export function NetworkStatusCard({ index = 1 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [report, setReport] = useState<UsteerFleetReport>();
  const [loading, setLoading] = useState(false);
  const [applying, setApplying] = useState<string>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setReport(await api.fleetUsteerPreflight());
    } catch {
      setReport(undefined);
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => { void load(); }, [load]);

  const reference = report?.nodes.find((n) => n.local)?.profile;

  // A node is adopted by pushing this router's profile to it. It is the same
  // fleet apply the Fleet page uses; here it is scoped to one node.
  const adopt = async (node: UsteerFleetNode) => {
    if (!reference) return;
    setApplying(node.id);
    try {
      const res = await api.fleetUsteerApply([node.id], {
        aggressiveness: reference.aggressiveness,
        band_steering_threshold: reference.band_steering_threshold,
        band_steering_interval: reference.band_steering_interval,
        band_steering_min_snr: reference.band_steering_min_snr,
        signal_diff_threshold: reference.signal_diff_threshold,
        roam_scan_snr: reference.roam_scan_snr,
        ssid_list: reference.ssid_list,
        aggressiveness_mac_list: reference.aggressiveness_mac_list,
      });
      const ok = res.results.find((r) => r.id === node.id)?.ok;
      push({
        tone: ok ? "ok" : "danger",
        text: ok ? t("aps.adopted", { name: node.name || node.address }) : t("aps.adoptFailed"),
      });
      await load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : t("aps.adoptFailed") });
    } finally {
      setApplying(undefined);
    }
  };

  if (!report) {
    return <Card index={index} icon={Users} title={t("aps.statusTitle")}><SkeletonRows rows={2} /></Card>;
  }

  const others = report.nodes.filter((n) => !n.local);
  if (others.length === 0) {
    return (
      <Card index={index} icon={Users} title={t("aps.statusTitle")}
        action={<Button size="sm" variant="ghost" loading={loading} onClick={() => void load()}>{t("aps.check")}</Button>}>
        <p className="text-small text-muted">{t("aps.singleNode")}</p>
      </Card>
    );
  }

  // The backend's ok only covers its own findings; a node drifting from the
  // reference is ours, so the headline counts it too.
  const anyDrift = others.some((n) => drifts(reference, n.profile).length > 0);
  const allOk = report.ok && !anyDrift;

  return (
    <Card index={index} icon={Users} title={t("aps.statusTitle")} help="apsStatus"
      action={
        <span className="flex items-center gap-2">
          <Pill tone={allOk ? "ok" : "danger"}>{allOk ? t("aps.ok") : t("aps.issues")}</Pill>
          <Button size="sm" variant="ghost" loading={loading} onClick={() => void load()}>
            <RefreshCw size={14} aria-hidden="true" />{t("aps.check")}
          </Button>
        </span>
      }>
      <p className="mb-3 text-small text-muted">{t("aps.statusBody")}</p>

      <div className="flex flex-col divide-y divide-border/60">
        {report.nodes.map((node) => {
          const nodeIssues = report.issues.filter((i) => i.node_id === node.id);
          const globalIssues = report.issues.filter((i) => !i.node_id);
          const nodeDrift = node.local ? [] : drifts(reference, node.profile);
          const ok = node.reachable && nodeIssues.length === 0 && nodeDrift.length === 0 && globalIssues.length === 0;
          return (
            <div key={node.id} className="flex flex-wrap items-start gap-2 py-2.5 first:pt-0 last:pb-0">
              {ok
                ? <CheckCircle2 size={16} className="mt-0.5 shrink-0 text-ok" aria-hidden="true" />
                : <XCircle size={16} className="mt-0.5 shrink-0 text-danger" aria-hidden="true" />}
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-small font-medium">{node.name || node.address}</span>
                  {node.local && <Pill tone="muted">{t("aps.thisNode")}</Pill>}
                  {!node.local && !node.reachable && <Pill tone="danger">{t("aps.unreachable")}</Pill>}
                </div>
                {node.error && <p className="text-caption text-danger break-all">{node.error}</p>}
                {[...nodeIssues, ...globalIssues].map((i, k) => (
                  <p key={k} className={`text-caption break-all ${i.severity === "error" ? "text-danger" : "text-warn"}`}>
                    {i.detail}
                  </p>
                ))}
                {nodeDrift.length > 0 && (
                  <p className="text-caption text-warn">
                    {t("aps.drift", { fields: nodeDrift.map((k) => t(k)).join(", ") })}
                  </p>
                )}
                {ok && <p className="text-caption text-muted">{t("aps.matches")}</p>}
              </div>
              {nodeDrift.length > 0 && reference && (
                <Button size="sm" variant="secondary" loading={applying === node.id} onClick={() => void adopt(node)}>
                  {t("aps.adopt")}
                </Button>
              )}
            </div>
          );
        })}
      </div>
    </Card>
  );
}
