import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Gauge, Plus, Trash2, TriangleAlert } from "lucide-react";
import { api } from "../../api";
import type { ClientLimitsProbe } from "../../types";
import { Banner, Button, Card, EmptyState, Field, Input, Pill, SkeletonRows, useToast } from "../ui";

/**
 * Per-client speed limit (#1051). One device, one cap in Mbit/s, applied with
 * tc on the LAN bridge.
 *
 * Two things this card must not hide:
 *   - without tc there is no shaping at all. On OpenWrt 25.12 ip-tiny carries
 *     ip but not tc; the panel offers to install ip-full and says why.
 *   - with flow offload on, the fast path can forward before the tc hooks, so
 *     the cap may not hold. The probe measures that combination; the card says
 *     it where the operator configures the limit, not in a footnote.
 */
export function ClientLimitsCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<ClientLimitsProbe>();
  const [row, setRow] = useState({ ip: "", mbps: "10" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const load = () => { api.clientLimits().then(setProbe).catch(() => setProbe(undefined)); };
  useEffect(() => { load(); }, []);

  const limits = useMemo(() => probe?.limits ?? [], [probe]);

  const save = async (next: { ip: string; mbps: number }[]) => {
    setBusy(true);
    setError(undefined);
    try {
      const res = await api.setClientLimits(next);
      if (res?.state) setProbe(res.state);
      if (res.status === "applied") push({ tone: "ok", text: t("clientLimits.saved") });
      else setError(t("clientLimits.failed"));
    } catch (e) {
      setError(e instanceof Error ? e.message : t("clientLimits.failed"));
    } finally { setBusy(false); }
  };

  const add = () => {
    const ip = row.ip.trim();
    const mbps = Number(row.mbps);
    if (!ip || !mbps) return;
    const others = limits.filter((l) => l.ip !== ip).map((l) => ({ ip: l.ip, mbps: l.mbps }));
    void save([...others, { ip, mbps }]).then(() => setRow({ ip: "", mbps: String(mbps) }));
  };

  const remove = (ip: string) => {
    void save(limits.filter((l) => l.ip !== ip).map((l) => ({ ip: l.ip, mbps: l.mbps })));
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

  return (
    <Card index={index} icon={Gauge} title={t("clientLimits.title")} help="clientLimits"
      action={limits.length > 0 ? <Pill tone="ok">{t("clientLimits.count", { count: limits.length })}</Pill> : undefined}>
      <p className="mb-3 text-small text-muted">{t("clientLimits.intro")}</p>

      {!probe.tc_installed && (
        <Banner tone="warn" className="mb-3">
          {t("clientLimits.noTc")}
        </Banner>
      )}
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
        <ul className="mb-3 flex flex-col divide-y divide-border/60">
          {limits.map((l) => (
            <li key={l.ip} className="flex items-center justify-between gap-3 py-2 first:pt-0">
              <span className="font-mono text-small">{l.ip}</span>
              <span className="flex items-center gap-3">
                <span className="text-small" style={{ fontVariantNumeric: "tabular-nums" }}>{l.mbps} Mbit/s</span>
                <Button size="sm" variant="secondary" disabled={busy} onClick={() => remove(l.ip)}>
                  <Trash2 size={13} aria-hidden="true" />
                  {t("common.remove")}
                </Button>
              </span>
            </li>
          ))}
        </ul>
      )}

      <div className="grid gap-2 sm:grid-cols-[1fr_auto_auto] sm:items-end">
        <Field label={t("clientLimits.ip")}>
          <Input value={row.ip} onChange={(e) => setRow((r) => ({ ...r, ip: e.target.value }))}
            placeholder="192.168.1.50" aria-label={t("clientLimits.ip")} />
        </Field>
        <Field label={t("clientLimits.mbps")}>
          <Input type="number" min={1} value={row.mbps}
            onChange={(e) => setRow((r) => ({ ...r, mbps: e.target.value }))}
            aria-label={t("clientLimits.mbps")} />
        </Field>
        <Button size="sm" loading={busy} disabled={!probe.tc_installed} onClick={add}>
          <Plus size={14} aria-hidden="true" />
          {t("clientLimits.add")}
        </Button>
      </div>

      {error && <Banner tone="danger" className="mt-3">{error}</Banner>}
    </Card>
  );
}
