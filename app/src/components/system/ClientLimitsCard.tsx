import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Gauge, TriangleAlert } from "lucide-react";
import { api } from "../../api";
import type { ClientLimitsProbe } from "../../types";
import { Banner, Card, EmptyState, Pill, SkeletonRows } from "../ui";

/**
 * Per-device speed limit: a read-only summary. The limit itself is set from
 * the device's own card in Clients, next to its name, MAC and live speed,
 * which is where the operator looks for it. This card stays on Ports so the
 * two bandwidth controls (per port and per device) are seen together, and it
 * points to where the per-device one is edited instead of offering a second
 * form that would drift from the device card.
 *
 * Two things it must not hide, both from the probe:
 *   - without tc there is no shaping at all (OpenWrt 25.12 ip-tiny lacks it).
 *   - with flow offload on, the fast path can bypass the cap.
 */
export function ClientLimitsCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<ClientLimitsProbe>();

  useEffect(() => { api.clientLimits().then(setProbe).catch(() => setProbe(undefined)); }, []);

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

  return (
    <Card index={index} icon={Gauge} title={t("clientLimits.title")} help="clientLimits"
      action={limits.length > 0 ? <Pill tone="ok">{t("clientLimits.count", { count: limits.length })}</Pill> : undefined}>
      <p className="mb-3 text-small text-muted">{t("clientLimits.intro")}</p>

      {!probe.tc_installed && <Banner tone="warn" className="mb-3">{t("clientLimits.noTc")}</Banner>}
      {probe.offload_bypasses && (
        <Banner tone="warn" className="mb-3">
          <span className="inline-flex items-start gap-1.5">
            <TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{t("clientLimits.offload")}</span>
          </span>
        </Banner>
      )}

      {limits.length === 0 ? (
        <p className="text-small text-muted">{t("clientLimits.empty")}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border/60">
          {limits.map((l) => (
            <li key={l.mac || l.ip} className="flex items-center justify-between gap-3 py-2 first:pt-0">
              <span className="min-w-0">
                <span className="block truncate text-small">{l.name || l.ip}</span>
                <span className="block truncate font-mono text-caption text-muted">{l.mac || l.ip}</span>
              </span>
              <span className="shrink-0 text-small text-muted" style={{ fontVariantNumeric: "tabular-nums" }}>
                {t("clientLimits.summaryPair", { down: l.down || "-", up: l.up || "-" })}
              </span>
            </li>
          ))}
        </ul>
      )}

      <p className="mt-3 text-caption text-muted">{t("clientLimits.manageInClients")}</p>
    </Card>
  );
}
