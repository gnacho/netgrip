import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Gauge } from "lucide-react";
import { api } from "../../api";
import type { ClientLimitsProbe } from "../../types";
import { unappliedLimits } from "../../lib/clientLimit";
import { Banner, Button, Card, EmptyState, HelpTip, Pill, SkeletonRows, useToast } from "../ui";
import { InstallProgress, useInstallJob } from "../wizard/common";

/**
 * Per-device speed limit: a read-only summary. The limit itself is set from
 * the device's own card in Clients, next to its name, MAC and live speed,
 * which is where the operator looks for it. This card stays on Ports so the
 * two bandwidth controls (per port and per device) are seen together, and it
 * points to where the per-device one is edited instead of offering a second
 * form that would drift from the device card.
 *
 * Three things it must not hide, all from the probe - but said in one line,
 * with the technical detail behind a help chip and a button that fixes it
 * instead of a paragraph telling the operator to go and install something:
 *   - without tc there is no shaping at all (OpenWrt 25.12 ip-tiny lacks it).
 *   - with flow offload on, the fast path can bypass the cap.
 *   - a limit is saved before tc runs, so it can be there and not be in place.
 */
export function ClientLimitsCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<ClientLimitsProbe>();
  const [busyAccel, setBusyAccel] = useState(false);
  const { job, running: installing, begin } = useInstallJob();

  const load = useCallback(() => {
    api.clientLimits().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const installShaping = async () => {
    try {
      const res = await begin(() => api.clientLimitsInstall());
      if (res.phase === "error") {
        push({ tone: "danger", text: res.error || t("clientLimits.installFailed") });
        return;
      }
      push({ tone: "ok", text: t("clientLimits.installDone") });
      load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    }
  };

  const disableAccel = async () => {
    setBusyAccel(true);
    try {
      await api.setOffload(false);
      load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusyAccel(false);
    }
  };

  if (!probe) {
    return <Card index={index} icon={Gauge} title={t("clientLimits.title")}><SkeletonRows rows={2} /></Card>;
  }
  if (!probe.applicable) {
    return (
      <Card index={index} icon={Gauge} title={t("clientLimits.title")}>
        <EmptyState small title={t("clientLimits.notApplicableTitle")} body={t("clientLimits.notApplicableBody")} />
      </Card>
    );
  }

  const limits = probe.limits;
  const unapplied = unappliedLimits(probe);

  return (
    <Card index={index} icon={Gauge} title={t("clientLimits.title")} help="clientLimits"
      action={limits.length > 0 ? <Pill tone={unapplied.length > 0 ? "warn" : "ok"}>{t("clientLimits.count", { count: limits.length })}</Pill> : undefined}>
      <p className="mb-3 text-small text-muted">{t("clientLimits.intro")}</p>

      {!probe.tc_installed && (
        <>
          <Banner
            tone="warn"
            className="mb-3"
            action={
              <div className="flex shrink-0 items-center gap-2">
                <HelpTip title={t("clientLimits.noTcTitle")} body={t("clientLimits.noTcHelp")} />
                <Button size="sm" loading={installing} onClick={() => void installShaping()}>
                  {t("clientLimits.installShaping")}
                </Button>
              </div>
            }
          >
            {t("clientLimits.noTcShort")}
          </Banner>
          {installing && <div className="mb-3"><InstallProgress job={job} /></div>}
        </>
      )}

      {unapplied.length > 0 && <Banner tone="warn" className="mb-3">{t("clientLimits.notAppliedShort")}</Banner>}

      {probe.offload_bypasses && (
        <Banner
          tone="warn"
          className="mb-3"
          action={
            <div className="flex shrink-0 items-center gap-2">
              <HelpTip title={t("clientLimits.offloadTitle")} body={t("clientLimits.offloadHelp")} />
              <Button size="sm" variant="secondary" loading={busyAccel} onClick={() => void disableAccel()}>
                {t("clientLimits.accelOff")}
              </Button>
            </div>
          }
        >
          {t("clientLimits.offloadShort")}
        </Banner>
      )}

      {limits.length === 0 ? (
        <p className="text-small text-muted">{t("clientLimits.empty")}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border/60">
          {limits.map((l) => (
            <li key={l.mac || l.ip} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2 first:pt-0">
              {/* The figures go below a name that would end up too narrow (#1761). */}
              <span className="min-w-[9rem] flex-1">
                <span className="block truncate text-small">{l.name || l.ip || l.mac}</span>
                <span className="block truncate font-mono text-caption text-muted">{l.mac || l.ip}</span>
              </span>
              <span className="flex max-w-full flex-wrap items-center gap-2">
                {unapplied.includes(l) && <Pill tone="warn">{t("clientLimits.notApplied")}</Pill>}
                <span className="text-small text-muted" style={{ fontVariantNumeric: "tabular-nums" }}>
                  {t("clientLimits.summaryPair", { down: l.down || "-", up: l.up || "-" })}
                </span>
              </span>
            </li>
          ))}
        </ul>
      )}

      <p className="mt-3 text-caption text-muted">{t("clientLimits.manageInClients")}</p>
    </Card>
  );
}
