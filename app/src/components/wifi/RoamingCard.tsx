import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Radar, Power, TriangleAlert } from "lucide-react";
import { api } from "../../api";
import type { UsteerProfile, UsteerSettings } from "../../types";
import { AdvancedDisclosure, Banner, Button, Card, Input, Pill, SkeletonRows, Toggle, useToast } from "../ui";

/**
 * Roaming (usteer): how clients move between the APs of the network. It is the
 * daemon OpenWrt ships for this, and it works over a wired backhaul between
 * the routers, which is the home case; nothing here needs a mesh link.
 *
 * Three things people mean by "better Wi-Fi movement", each a usteer knob:
 *   - Seamless roaming: hand a client to the nearest node when a better one is
 *     meaningfully stronger (signal_diff_threshold). 802.11k/v/r make it fast
 *     and silent; the preflight in Fleet checks the radios advertise them.
 *   - Band steering: nudge a dual-band client to 5 GHz, which is faster and
 *     quieter (band_steering_*). Only acts on clients that can do 5 GHz.
 *   - Roaming assistant: ask a client below a signal to look for a closer AP
 *     (roam_scan_snr).
 *
 * The numbers are thresholds in dBm (negative: closer to 0 is stronger), which
 * is why the plain-language blocks exist and the raw fields sit in Advanced.
 */
export function RoamingCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<UsteerProfile>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [form, setForm] = useState<{ band: string; roam: string; diff: string; agg: string }>();

  const load = () => {
    api.usteerProfile().then((p) => {
      setProbe(p);
      setForm({
        band: String(p.band_steering_min_snr),
        roam: String(p.roam_scan_snr),
        diff: String(p.signal_diff_threshold),
        agg: String(p.aggressiveness),
      });
    }).catch(() => setProbe(undefined));
  };
  useEffect(() => { load(); }, []);

  const save = async (partial: UsteerSettings, okKey: string) => {
    setBusy(true); setError(undefined);
    try {
      const res = await api.setUsteerConfig(partial);
      if (res?.state) setProbe(res.state);
      if (res.status === "applied") {
        push({ tone: "ok", text: t(okKey) });
        load();
      } else {
        setError(t("roaming.saveFailed"));
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t("roaming.saveFailed"));
    } finally {
      setBusy(false);
    }
  };

  const start = async () => {
    setBusy(true); setError(undefined);
    try {
      const p = await api.startUsteer();
      setProbe(p);
      push({ tone: p.running ? "ok" : "danger", text: p.running ? t("roaming.started") : t("roaming.startFailed") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("roaming.startFailed"));
    } finally {
      setBusy(false);
    }
  };

  if (!probe) {
    return <Card index={index} icon={Radar} title={t("roaming.title")}><SkeletonRows rows={3} /></Card>;
  }
  if (!probe.installed) {
    return (
      <Card index={index} icon={Radar} title={t("roaming.title")}>
        <p className="text-small text-muted">{t("roaming.notInstalled")}</p>
      </Card>
    );
  }

  const num = (v: string) => {
    const n = Number(v);
    return Number.isFinite(n) ? n : undefined;
  };

  // Toggles are derived from the stored thresholds: steering on means the
  // threshold is not the "off" value (0). Turning it off writes 0, which is
  // exactly what usteer treats as disabled, so there is no second truth.
  const bandOn = probe.band_steering_min_snr !== 0;
  const roamOn = probe.roam_scan_snr !== 0;

  return (
    <Card index={index} icon={Radar} title={t("roaming.title")} help="roaming"
      action={
        probe.running
          ? <Pill tone="ok">{t("roaming.running")}</Pill>
          : <Pill tone="danger">{t("roaming.stopped")}</Pill>
      }>
      <p className="mb-4 text-small text-muted">{t("roaming.intro")}</p>

      {!probe.running && (
        <Banner tone="warn" className="mb-4">
          <span className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-start gap-1.5">
              <TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
              <span>{t("roaming.stoppedBody")}</span>
            </span>
            <Button size="sm" icon={Power} loading={busy} onClick={() => void start()}>{t("roaming.start")}</Button>
          </span>
        </Banner>
      )}

      {/* Seamless roaming: handoff to the nearest node. No single switch in
          usteer; it is always steering, tuned by how much stronger the other
          node must be. Shown as the plain-language action it is. */}
      <div className="mb-4 rounded-md border border-border/60 p-3">
        <p className="text-small font-medium">{t("roaming.seamlessTitle")}</p>
        <p className="mb-2 text-caption text-muted">{t("roaming.seamlessBody")}</p>
        <div className="flex items-center gap-3">
          <span className="text-caption text-muted">{t("roaming.diffLabel")}</span>
          <div className="w-24">
            <Input mono inputMode="numeric" value={form?.diff ?? ""} disabled={busy}
              onChange={(e) => setForm((f) => (f ? { ...f, diff: e.target.value } : f))}
              aria-label={t("roaming.diffLabel")} />
          </div>
          <span className="text-caption text-muted">{t("roaming.db")}</span>
          <Button size="sm" variant="secondary" className="ml-auto" loading={busy}
            onClick={() => void save({ signal_diff_threshold: num(form?.diff ?? "") }, "roaming.saved")}>
            {t("common.save")}
          </Button>
        </div>
      </div>

      {/* Band steering */}
      <div className="mb-4 rounded-md border border-border/60 p-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-small font-medium">{t("roaming.bandTitle")}</p>
            <p className="text-caption text-muted">{t("roaming.bandBody")}</p>
          </div>
          <Toggle checked={bandOn} busy={busy}
            onChange={(v) => void save({ band_steering_min_snr: v ? -55 : 0, band_steering_interval: v ? 30000 : 0 }, "roaming.saved")}
            label={t("roaming.bandTitle")} />
        </div>
        {bandOn && (
          <div className="mt-2 flex items-center gap-3">
            <span className="text-caption text-muted">{t("roaming.bandMinSnr")}</span>
            <div className="w-24">
              <Input mono inputMode="numeric" value={form?.band ?? ""} disabled={busy}
                onChange={(e) => setForm((f) => (f ? { ...f, band: e.target.value } : f))}
                aria-label={t("roaming.bandMinSnr")} />
            </div>
            <span className="text-caption text-muted">{t("roaming.dbm")}</span>
            <Button size="sm" variant="secondary" className="ml-auto" loading={busy}
              onClick={() => void save({ band_steering_min_snr: num(form?.band ?? "") }, "roaming.saved")}>
              {t("common.save")}
            </Button>
          </div>
        )}
      </div>

      {/* Roaming assistant */}
      <div className="mb-2 rounded-md border border-border/60 p-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-small font-medium">{t("roaming.assistantTitle")}</p>
            <p className="text-caption text-muted">{t("roaming.assistantBody")}</p>
          </div>
          <Toggle checked={roamOn} busy={busy}
            onChange={(v) => void save({ roam_scan_snr: v ? -65 : 0 }, "roaming.saved")}
            label={t("roaming.assistantTitle")} />
        </div>
        {roamOn && (
          <div className="mt-2 flex items-center gap-3">
            <span className="text-caption text-muted">{t("roaming.roamScanSnr")}</span>
            <div className="w-24">
              <Input mono inputMode="numeric" value={form?.roam ?? ""} disabled={busy}
                onChange={(e) => setForm((f) => (f ? { ...f, roam: e.target.value } : f))}
                aria-label={t("roaming.roamScanSnr")} />
            </div>
            <span className="text-caption text-muted">{t("roaming.dbm")}</span>
            <Button size="sm" variant="secondary" className="ml-auto" loading={busy}
              onClick={() => void save({ roam_scan_snr: num(form?.roam ?? "") }, "roaming.saved")}>
              {t("common.save")}
            </Button>
          </div>
        )}
      </div>

      {error && <Banner tone="danger" className="mt-3">{error}</Banner>}

      <AdvancedDisclosure label={t("roaming.advanced")}>
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-3">
            <span className="text-caption text-muted">{t("roaming.aggressiveness")}</span>
            <div className="w-20">
              <Input mono inputMode="numeric" value={form?.agg ?? ""} disabled={busy}
                onChange={(e) => setForm((f) => (f ? { ...f, agg: e.target.value } : f))}
                aria-label={t("roaming.aggressiveness")} />
            </div>
            <span className="text-caption text-muted">{t("roaming.aggRange")}</span>
            <Button size="sm" variant="secondary" className="ml-auto" loading={busy}
              onClick={() => void save({ aggressiveness: num(form?.agg ?? "") }, "roaming.saved")}>
              {t("common.save")}
            </Button>
          </div>
          <p className="text-caption text-muted">
            {t("roaming.networks")}: {probe.network.join(", ") || "-"}
          </p>
        </div>
      </AdvancedDisclosure>
    </Card>
  );
}
