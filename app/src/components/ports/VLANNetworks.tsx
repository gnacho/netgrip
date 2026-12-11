import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Network, Pencil, Plus, Trash2 } from "lucide-react";
import { api } from "../../api";
import type { SNMPVLAN, SNMPVLANProbe, TrunkSuggestion, VLANCapabilities, VLANNetwork, VLANProbe } from "../../types";
import { Banner, Button, Card, ConfirmDialog, EmptyState, Field, Input, Modal, Pill, SkeletonRows, Toggle } from "../ui";
import { VLANTable } from "./VLANTable";

type Mode = "simple" | "advanced";

const EMPTY: VLANNetwork = {
  vid: 0, name: "", gateway: "192.168.20.1", netmask: "255.255.255.0",
  dhcp: true, dhcp_start: 100, dhcp_limit: 100, internet: true,
  ports: [], trunks: [], managed: true,
};

type PortRole = "none" | "access" | "trunk";

/**
 * #956: Puertos > VLANs con dos modos. "Redes" crea la VLAN completa
 * (interfaz, DHCP y zona de firewall) y "Avanzado" mantiene la matriz.
 */
export function VLANSection() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<Mode>("simple");
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-1 rounded-lg border border-border bg-surface p-1 self-start">
        {(["simple", "advanced"] as Mode[]).map((m) => (
          <Button
            key={m}
            size="sm"
            variant={mode === m ? "secondary" : "ghost"}
            onClick={() => setMode(m)}
          >
            {t(m === "simple" ? "ports.vlanMode.simple" : "ports.vlanMode.advanced")}
          </Button>
        ))}
      </div>
      {mode === "simple" ? <VLANNetworks /> : <VLANTable />}
      <SNMPSwitchCard />
    </div>
  );
}

export function VLANNetworks() {
  const { t } = useTranslation();
  const [networks, setNetworks] = useState<VLANNetwork[]>();
  const [vlans, setVlans] = useState<VLANProbe>();
  const [caps, setCaps] = useState<VLANCapabilities>();
  const [suggestion, setSuggestion] = useState<TrunkSuggestion>();
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState<VLANNetwork>();
  const [saving, setSaving] = useState(false);
  const [toDelete, setToDelete] = useState<VLANNetwork>();
  const [deleting, setDeleting] = useState(false);

  const load = useCallback(async () => {
    setError(undefined);
    try {
      const [n, v, c, ts] = await Promise.all([
        api.vlanNetworks(), api.vlans(), api.vlanCapabilities(),
        api.vlanTrunkSuggestion().catch(() => undefined),
      ]);
      setNetworks(n);
      setVlans(v);
      setCaps(c);
      setSuggestion(ts);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const save = async (n: VLANNetwork) => {
    setSaving(true);
    setError(undefined);
    try {
      const fresh = await api.saveVlanNetwork(n);
      setNetworks(fresh);
      setEditing(undefined);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!toDelete) return;
    setDeleting(true);
    setError(undefined);
    try {
      const fresh = await api.deleteVlanNetwork(toDelete.vid);
      setNetworks(fresh);
      setToDelete(undefined);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setDeleting(false);
    }
  };

  if (vlans && !vlans.applicable) return null;

  return (
    <Card index={0} icon={Network} title={t("ports.vlanMode.networksTitle")}>
      <div className="flex items-start justify-between gap-3">
        <p className="text-small text-muted max-w-[70ch]">{t("ports.vlanMode.networksHelp")}</p>
        <Button
          size="sm"
          icon={Plus}
          onClick={() => setEditing({
            ...EMPTY,
            ports: [],
            trunks: suggestion?.port ? [suggestion.port] : [],
          })}
        >
          {t("ports.vlanMode.create")}
        </Button>
      </div>

      {error && <div className="mt-3"><Banner tone="danger">{error}</Banner></div>}

      <div className="mt-4">
        {!networks ? (
          <SkeletonRows rows={2} />
        ) : networks.length === 0 ? (
          <EmptyState
            small
            illustration={<Network size={24} />}
            title={t("ports.vlanMode.empty")}
            body={t("ports.vlanMode.emptyBody")}
          />
        ) : (
          <div className="flex flex-col gap-2">
            {networks.map((n) => (
              <div key={n.vid} className="rounded-lg border border-border bg-surface p-3">
                <div className="flex items-start gap-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2 flex-wrap">
                      <p className="text-body font-medium">{n.name || `VLAN ${n.vid}`}</p>
                      <span className="font-mono text-caption text-faint">VLAN {n.vid}</span>
                      {caps?.routing && !n.managed && <Pill tone="muted">{t("ports.vlanMode.switchOnly")}</Pill>}
                      {caps?.routing && n.managed && <Pill tone={n.dhcp ? "ok" : "muted"}>{n.dhcp ? "DHCP" : t("ports.vlanMode.noDhcp")}</Pill>}
                      {!caps?.routing && <Pill tone="muted">{n.ports.length + n.trunks.length} {t("ports.vlanMode.ports")}</Pill>}
                    </div>
                    {n.managed && caps?.routing ? (
                      <p className="mt-0.5 text-caption text-muted font-mono">
                        {n.gateway || "?"}/{n.netmask} · {n.ports.length + n.trunks.length} {t("ports.vlanMode.ports")}
                        {!n.internet && ` · ${t("ports.vlanMode.noInternet")}`}
                      </p>
                    ) : (
                      <p className="mt-0.5 text-caption text-muted">
                        {caps?.routing ? n.problem : `${n.ports.join(", ")}${n.trunks.length ? ` · ${n.trunks.join(", ")}` : ""}`}
                      </p>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    <Button size="sm" variant="ghost" icon={Pencil} onClick={() => setEditing({ ...n })}>
                      {n.managed || !caps?.routing ? t("common.edit") : t("ports.vlanMode.giveNetwork")}
                    </Button>
                    {n.managed && (
                      <Button size="sm" variant="ghost" icon={Trash2} onClick={() => setToDelete(n)}>
                        {t("common.delete")}
                      </Button>
                    )}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {editing && (
        <NetworkEditor
          initial={editing}
          suggestion={editing.vid === 0 ? suggestion : undefined}
          routing={!!caps?.routing}
          ports={vlans?.ports ?? []}
          saving={saving}
          onCancel={() => setEditing(undefined)}
          onSave={save}
        />
      )}

      <ConfirmDialog
        open={!!toDelete}
        onClose={() => setToDelete(undefined)}
        onConfirm={remove}
        busy={deleting}
        title={t("ports.vlanMode.deleteTitle", { name: toDelete?.name || toDelete?.vid })}
        consequence={t("ports.vlanMode.deleteBody")}
        confirmLabel={t("common.delete")}
      />
    </Card>
  );
}

/** Starting points, the way a segment is usually described: a name, a VLAN and
 *  whether it reaches the internet. Picking one fills the form; every value
 *  stays editable, the preset is a shortcut, not a lock. */
const SEGMENT_PRESETS: { key: string; vid: number; gateway: string; internet: boolean }[] = [
  { key: "guest", vid: 20, gateway: "192.168.20.1", internet: true },
  { key: "iot", vid: 30, gateway: "192.168.30.1", internet: false },
  { key: "kids", vid: 40, gateway: "192.168.40.1", internet: true },
  { key: "servers", vid: 50, gateway: "192.168.50.1", internet: false },
];

function NetworkEditor({ initial, routing, suggestion, ports, saving, onCancel, onSave }: {
  initial: VLANNetwork;
  routing: boolean;
  suggestion?: TrunkSuggestion;
  ports: string[];
  saving: boolean;
  onCancel: () => void;
  onSave: (n: VLANNetwork) => void;
}) {
  const { t } = useTranslation();
  const [form, setForm] = useState<VLANNetwork>(initial);
  const set = <K extends keyof VLANNetwork>(key: K, value: VLANNetwork[K]) =>
    setForm((cur) => ({ ...cur, [key]: value }));

  const role = (port: string): PortRole =>
    form.ports.includes(port) ? "access" : form.trunks.includes(port) ? "trunk" : "none";
  const setRole = (port: string, value: PortRole) => {
    setForm((cur) => ({
      ...cur,
      ports: value === "access" ? [...cur.ports.filter((p) => p !== port), port] : cur.ports.filter((p) => p !== port),
      trunks: value === "trunk" ? [...cur.trunks.filter((p) => p !== port), port] : cur.trunks.filter((p) => p !== port),
    }));
  };

  const editingExisting = initial.vid > 0;

  return (
    <Modal
      open
      onClose={onCancel}
      title={editingExisting ? t("ports.vlanMode.editTitle") : t("ports.vlanMode.createTitle")}
      footer={
        <>
          <Button variant="ghost" onClick={onCancel}>{t("common.cancel")}</Button>
          <Button
            loading={saving}
            onClick={() => onSave(routing ? form : {
              ...form, gateway: "", netmask: "", dhcp: false, dhcp_start: 0, dhcp_limit: 0, internet: false,
            })}
          >
            {t("common.save")}
          </Button>
        </>
      }
    >
      {!editingExisting && (
        <div className="mb-3">
          <p className="mb-1.5 text-caption text-muted">{t("ports.vlanMode.presetLabel")}</p>
          <div className="flex flex-wrap gap-1.5">
            {SEGMENT_PRESETS.map((preset) => (
              <button
                key={preset.key}
                type="button"
                onClick={() => setForm((cur) => ({
                  ...cur,
                  name: t(`ports.vlanMode.preset.${preset.key}`),
                  vid: preset.vid,
                  gateway: preset.gateway,
                  netmask: "255.255.255.0",
                  dhcp: true,
                  dhcp_start: 100,
                  dhcp_limit: 100,
                  internet: preset.internet,
                }))}
                className="rounded-full border border-border px-3 py-1 text-small ring-focus transition-colors hover:bg-surface-2"
              >
                {t(`ports.vlanMode.preset.${preset.key}`)}
                <span className="ml-1.5 font-mono text-caption text-muted">VLAN {preset.vid}</span>
              </button>
            ))}
          </div>
        </div>
      )}

      <div className="grid grid-cols-2 gap-3">
        <Field label={t("ports.vlanMode.name")}>
          <Input value={form.name} onChange={(e) => set("name", e.target.value)} />
        </Field>
        <Field label={t("ports.vlanMode.vid")}>
          <Input
            mono
            inputMode="numeric"
            value={String(form.vid || "")}
            disabled={editingExisting}
            onChange={(e) => set("vid", Number(e.target.value))}
          />
        </Field>
        {routing && (
          <>
            <Field label={t("ports.vlanMode.gateway")}>
              <Input mono value={form.gateway} onChange={(e) => set("gateway", e.target.value)} />
            </Field>
            <Field label={t("ports.vlanMode.netmask")}>
              <select
                className="w-full rounded-[10px] bg-fill px-3 py-2 text-small ring-focus"
                value={form.netmask}
                onChange={(e) => set("netmask", e.target.value)}
              >
                <option value="255.255.255.0">255.255.255.0</option>
                <option value="255.255.0.0">255.255.0.0</option>
              </select>
            </Field>
          </>
        )}
      </div>

      {routing && (
        <>
          <div className="mt-3 flex items-center justify-between gap-3">
            <div>
              <p className="text-body font-medium">{t("ports.vlanMode.dhcp")}</p>
              <p className="text-caption text-muted">{t("ports.vlanMode.dhcpHint")}</p>
            </div>
            <Toggle checked={form.dhcp} onChange={(v) => set("dhcp", v)} label={t("ports.vlanMode.dhcp")} />
          </div>
          {form.dhcp && (
            <div className="mt-2 grid grid-cols-2 gap-3">
              <Field label={t("ports.vlanMode.dhcpStart")}>
                <Input mono inputMode="numeric" value={String(form.dhcp_start)} onChange={(e) => set("dhcp_start", Number(e.target.value))} />
              </Field>
              <Field label={t("ports.vlanMode.dhcpLimit")}>
                <Input mono inputMode="numeric" value={String(form.dhcp_limit)} onChange={(e) => set("dhcp_limit", Number(e.target.value))} />
              </Field>
            </div>
          )}

          <div className="mt-3 flex items-center justify-between gap-3">
            <div>
              <p className="text-body font-medium">{t("ports.vlanMode.internet")}</p>
              <p className="text-caption text-muted">{t("ports.vlanMode.internetHint")}</p>
            </div>
            <Toggle checked={form.internet} onChange={(v) => set("internet", v)} label={t("ports.vlanMode.internet")} />
          </div>
        </>
      )}

      <div className="mt-3">
        <p className="text-body font-medium">{t("ports.vlanMode.portsTitle")}</p>
        <p className="text-caption text-muted">{t("ports.vlanMode.portsHint")}</p>
        {suggestion?.port && (
          <p className="mt-1 text-caption text-accent">
            {t("ports.vlanMode.trunkSuggested", { port: suggestion.port, count: suggestion.neighbors })}
          </p>
        )}
        <div className="mt-2 flex flex-col gap-1.5">
          {ports.map((p) => (
            <label key={p} className="flex items-center gap-2">
              <span className="w-16 font-mono text-small">{p}</span>
              <select
                className="rounded-[10px] bg-fill px-2 py-1 text-small ring-focus"
                value={role(p)}
                onChange={(e) => setRole(p, e.target.value as PortRole)}
              >
                <option value="none">{t("ports.vlanMode.portNone")}</option>
                <option value="access">{t("ports.vlanMode.portAccess")}</option>
                <option value="trunk">{t("ports.vlanMode.portTrunk")}</option>
              </select>
            </label>
          ))}
        </div>
      </div>
    </Modal>
  );
}

/**
 * Switch de terceros por SNMP (#956). Lee siempre; escribe solo tras una
 * comprobacion que no cambia nada (SET del valor que ya hay) y solo la
 * membresia de VLANs existentes, con lectura de verificacion y vuelta atras.
 * No crea ni borra VLANs: un PVID mal puesto corta un puerto.
 */
function SNMPSwitchCard() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<SNMPVLANProbe>();
  const [host, setHost] = useState("");
  const [community, setCommunity] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [editVID, setEditVID] = useState<number>();
  const [editUntagged, setEditUntagged] = useState("");
  const [editTagged, setEditTagged] = useState("");
  const [plan, setPlan] = useState<{ oid: string; value: string; prev?: string }[]>();

  const load = useCallback(() => {
    api.vlansSnmp().then((p) => {
      setProbe(p);
      setHost(p.host ?? "");
    }).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const confirmWrites = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const res = await api.confirmVlansSnmpWrites();
      if (res.error) setError(res.error);
      if (res.state) setProbe(res.state);
      else load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      setBusy(false);
    }
  };

  const preview = async (vid: number) => {
    setError(undefined);
    setPlan(undefined);
    const list = (raw: string) => raw.split(",").map((x) => x.trim()).filter(Boolean);
    try {
      const res = await api.planVlansSnmpMembership(vid, list(editUntagged), list(editTagged));
      if (res.error) setError(res.error);
      else setPlan(res.plan ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    }
  };

  const startEdit = (v: SNMPVLAN) => {
    setPlan(undefined);
    setEditVID(v.vid);
    setEditUntagged((v.untagged ?? []).join(", "));
    setEditTagged((v.tagged ?? []).join(", "));
    setError(undefined);
  };

  const saveMembership = async (vid: number) => {
    setBusy(true);
    setError(undefined);
    const list = (raw: string) => raw.split(",").map((x) => x.trim()).filter(Boolean);
    try {
      const res = await api.setVlansSnmpMembership(vid, list(editUntagged), list(editTagged));
      if (res.error) setError(res.error);
      else setEditVID(undefined);
      if (res.state) setProbe(res.state);
      else load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      setBusy(false);
    }
  };

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const p = await api.setVlansSnmp({ host, community });
      setProbe(p);
      setCommunity("");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card index={9} icon={Network} title={t("ports.snmp.title")} help={t("ports.snmp.help")}>
      <form onSubmit={save} className="flex flex-col gap-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("ports.snmp.host")}>
            <Input value={host} onChange={(e) => setHost(e.target.value)} placeholder="192.168.1.217" />
          </Field>
          <Field label={t("ports.snmp.community")}>
            <Input
              type="password"
              value={community}
              onChange={(e) => setCommunity(e.target.value)}
              placeholder={probe?.community_set ? t("ports.snmp.communityStored") : "public"}
              autoComplete="new-password"
            />
          </Field>
        </div>
        {error ? <p className="text-sm text-danger break-words">{error}</p> : null}
        <div className="flex justify-end">
          <Button type="submit" disabled={busy}>{t("ports.snmp.save")}</Button>
        </div>
      </form>

      {probe?.reason ? (
        <p className="mt-3 text-small text-muted">{probe.reason}</p>
      ) : null}

      {probe?.vlans && probe.vlans.length > 0 ? (
        <div className="mt-3 flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Pill tone={probe.writable ? "ok" : "muted"}>
              {probe.writable ? t("ports.snmp.editable") : t("ports.snmp.readOnly")}
            </Pill>
            <span className="text-small text-muted">{probe.host}</span>
            {!probe.writable && probe.write_available && (
              <Button size="sm" variant="secondary" disabled={busy} onClick={() => void confirmWrites()}>
                {t("ports.snmp.confirmWrites")}
              </Button>
            )}
          </div>
          <ul className="flex flex-col divide-y divide-border">
            {probe.vlans.map((v) => (
              <li key={v.vid} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 first:pt-0 last:pb-0">
                <span className="font-mono text-small font-medium">{v.vid}</span>
                <span className="text-small">{v.name || t("ports.snmp.untitled")}</span>
                {v.untagged?.length ? (
                  <span className="text-caption text-muted">
                    {t("ports.snmp.untagged")}: <span className="font-mono">{v.untagged.join(", ")}</span>
                  </span>
                ) : null}
                {v.tagged?.length ? (
                  <span className="text-caption text-muted">
                    {t("ports.snmp.tagged")}: <span className="font-mono">{v.tagged.join(", ")}</span>
                  </span>
                ) : null}
                {probe.writable && (
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => startEdit(v)}>
                    {t("ports.snmp.edit")}
                  </Button>
                )}
                {editVID === v.vid && (
                  <form
                    className="mt-2 grid w-full grid-cols-1 gap-2 border-t border-border/60 pt-2 md:grid-cols-3"
                    onSubmit={(e) => { e.preventDefault(); void saveMembership(v.vid); }}
                  >
                    <Field label={t("ports.snmp.untaggedList")}>
                      <Input value={editUntagged} onChange={(e) => setEditUntagged(e.target.value)} placeholder={t("ports.snmp.listHint")} />
                    </Field>
                    <Field label={t("ports.snmp.taggedList")}>
                      <Input value={editTagged} onChange={(e) => setEditTagged(e.target.value)} placeholder={t("ports.snmp.listHint")} />
                    </Field>
                    <div className="flex items-end gap-2">
                      <Button type="button" variant="secondary" disabled={busy} onClick={() => void preview(v.vid)}>
                        {t("ports.snmp.preview")}
                      </Button>
                      <Button type="submit" disabled={busy}>{t("ports.snmp.saveEdit")}</Button>
                    </div>
                    {plan && (
                      <div className="w-full md:col-span-3">
                        <p className="text-caption text-muted">{t("ports.snmp.previewHint")}</p>
                        {plan.length === 0 ? (
                          <p className="text-small text-muted">{t("ports.snmp.noChanges")}</p>
                        ) : (
                          <ul className="mt-1 flex flex-col gap-1 font-mono text-xs">
                            {plan.map((op) => (
                              <li key={op.oid} className="break-all">
                                {op.oid} = {op.value}
                                {op.prev ? ` (antes ${op.prev})` : ""}
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>
                    )}
                  </form>
                )}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </Card>
  );
}
