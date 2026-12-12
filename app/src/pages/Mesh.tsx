import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Radio, Share2, Signal } from "lucide-react";
import { api } from "../api";
import type { MeshProbe } from "../types";
import { AdvancedDisclosure, Banner, Card, EmptyState, Field, Input, Pill, SettingRow, SkeletonRows, Toggle, useToast } from "../components/ui";
import { RoamingCard } from "../components/wifi/RoamingCard";
import { NetworkStatusCard } from "../components/wifi/NetworkStatusCard";

/**
 * Mesh 802.11s: this router joins a wireless mesh as one node. Unlike the
 * repeater (one uplink, one client side) or usteer (steering clients between
 * APs), here the nodes forward each other's traffic over a mesh link.
 *
 * The config is one wifi-iface per radio with mode=mesh sharing a mesh_id, in
 * the lan network. The key is write-only: the server never sends it back, so
 * an empty field on save means "keep the one it has".
 */
export function MeshPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<MeshProbe>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [radio, setRadio] = useState("");
  const [meshID, setMeshID] = useState("");
  const [key, setKey] = useState("");
  const [network, setNetwork] = useState("lan");

  const load = useCallback(() => {
    api.mesh().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  // Seed the form from what the router has, once.
  useEffect(() => {
    if (!probe) return;
    if (!radio && probe.radios.length > 0) setRadio(probe.radios[0]);
    if (!meshID && probe.mesh_id) setMeshID(probe.mesh_id);
  }, [probe, radio, meshID]);

  const enable = async (on: boolean) => {
    if (!radio) { setError(t("mesh.needRadio")); return; }
    if (on && meshID.trim() === "") { setError(t("mesh.needId")); return; }
    setBusy(true);
    setError(undefined);
    try {
      const res = await api.setMesh({ enabled: on, radio, mesh_id: meshID.trim(), key, network });
      if (res?.state) setProbe(res.state);
      if (res.status === "applied") {
        setKey("");
        push({ tone: "ok", text: on ? t("mesh.joined") : t("mesh.left") });
      } else {
        setError(t("mesh.failed"));
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t("mesh.failed"));
    } finally {
      setBusy(false);
    }
  };

  if (!probe) {
    return <Card index={0} icon={Share2} title={t("mesh.title")}><SkeletonRows rows={3} /></Card>;
  }


  const enabled = probe.enabled;

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {/* Roaming first: it is what most multi-AP setups need, and it works
          over a wired backhaul. The 802.11s link is the advanced option. */}
      <RoamingCard index={0} />
      <NetworkStatusCard index={1} />

      <Card index={1} icon={Share2} title={t("mesh.nodewaysTitle")} help="mesh">
        <p className="mb-2 text-small text-muted">{t("mesh.nodewaysBody")}</p>
        {!probe.applicable ? (
          <EmptyState small title={t("mesh.notApplicableTitle")}
            body={t(`mesh.note.${probe.note}`, { defaultValue: t("mesh.note.default") })} />
        ) : (
        <AdvancedDisclosure label={t("mesh.advancedLabel")}>
      <Card index={0} icon={Share2} title={t("mesh.title")} help="mesh"
        action={enabled ? <Pill tone="ok">{t("mesh.on")}</Pill> : <Pill tone="muted">{t("mesh.off")}</Pill>}>
        <p className="mb-4 text-small text-muted">{t("mesh.intro")}</p>

        <SettingRow
          icon={Radio}
          title={t("mesh.enable")}
          description={t("mesh.enableDesc")}
          checked={enabled}
          busy={busy}
          control={
            <Toggle checked={enabled} busy={busy} onChange={(v) => void enable(v)} label={t("mesh.enable")} />
          }
        />

        <div className="mt-3 grid gap-3 sm:grid-cols-2">
          <Field label={t("mesh.radio")}>
            <select
              value={radio}
              onChange={(e) => setRadio(e.target.value)}
              disabled={busy || enabled}
              className="h-9 w-full rounded-md border border-border bg-surface px-2 text-small ring-focus"
              aria-label={t("mesh.radio")}
            >
              {probe.radios.map((r) => <option key={r} value={r}>{r}</option>)}
            </select>
          </Field>
          <Field label={t("mesh.network")}>
            <Input value={network} onChange={(e) => setNetwork(e.target.value)} disabled={busy || enabled} aria-label={t("mesh.network")} />
          </Field>
          <Field label={t("mesh.id")}>
            <Input value={meshID} onChange={(e) => setMeshID(e.target.value)} disabled={busy || enabled}
              placeholder={t("mesh.idPlaceholder")} maxLength={32} aria-label={t("mesh.id")} />
          </Field>
          <Field label={t("mesh.key")}>
            <Input type="password" value={key} onChange={(e) => setKey(e.target.value)} disabled={busy || enabled}
              placeholder={enabled ? t("mesh.keyKeep") : t("mesh.keyOptional")} aria-label={t("mesh.key")} />
          </Field>
        </div>
        <p className="mt-2 text-caption text-muted">{t("mesh.editHint")}</p>

        {error && <Banner tone="danger" className="mt-3">{error}</Banner>}
      </Card>

      <Card index={1} icon={Signal} title={t("mesh.nodes")}
        action={enabled ? <Pill tone="muted">{t("mesh.nodeCount", { count: probe.nodes })}</Pill> : undefined}>
        {!enabled ? (
          <EmptyState small title={t("mesh.offTitle")} body={t("mesh.offBody")} />
        ) : probe.interfaces.length === 0 ? (
          <EmptyState small title={t("mesh.startingTitle")} body={t("mesh.startingBody")} />
        ) : (
          <div className="flex flex-col divide-y divide-border/60">
            {probe.interfaces.map((iface) => (
              <div key={iface.ifname} className="py-3 first:pt-0 last:pb-0">
                <div className="mb-2 flex flex-wrap items-center gap-2">
                  <span className="font-mono text-small">{iface.ifname}</span>
                  {iface.mesh_id && <Pill tone="accent">{iface.mesh_id}</Pill>}
                  <span className="text-caption text-muted">{t("mesh.linkCount", { count: iface.links.length })}</span>
                </div>
                {iface.links.length === 0 ? (
                  <p className="text-small text-muted">{t("mesh.noLinks")}</p>
                ) : (
                  <table className="w-full text-small">
                    <thead>
                      <tr className="text-caption text-muted">
                        <th className="pb-1 text-left font-medium">{t("mesh.peer")}</th>
                        <th className="pb-1 text-right font-medium">{t("mesh.signal")}</th>
                        <th className="pb-1 text-right font-medium">{t("mesh.rate")}</th>
                        <th className="pb-1 text-right font-medium">{t("mesh.last")}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {iface.links.map((l) => (
                        <tr key={l.mac} className="border-t border-border/40">
                          <td className="py-1 font-mono text-caption">{l.mac}</td>
                          <td className="py-1 text-right" style={{ fontVariantNumeric: "tabular-nums" }}>
                            {l.signal !== 0 ? `${l.signal} dBm` : "—"}
                          </td>
                          <td className="py-1 text-right" style={{ fontVariantNumeric: "tabular-nums" }}>
                            {(l.rx_rate / 100).toFixed(1)} / {(l.tx_rate / 100).toFixed(1)} Mbps
                          </td>
                          <td className="py-1 text-right text-muted" style={{ fontVariantNumeric: "tabular-nums" }}>
                            {l.inactive_ms > 0 ? `${Math.round(l.inactive_ms / 1000)} s` : t("mesh.now")}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            ))}
          </div>
        )}
      </Card>
        </AdvancedDisclosure>
        )}
      </Card>
    </div>
  );
}
