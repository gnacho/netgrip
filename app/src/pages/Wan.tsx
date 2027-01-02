import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { CloudOff, Globe, KeyRound, Pencil } from "lucide-react";
import { api } from "../api";
import type { PublicIP, WANConfig } from "../api";
import type { MultiWanProbe, WANPlan, WanStatus } from "../types";
import {
  Banner, Button, Card, Field, Modal, Pill, SegmentedControl, SkeletonRows, UciPath, useToast,
} from "../components/ui";
import { MultiWanCard } from "../components/wan/MultiWanCard";
import { WanAvailabilityCard } from "../components/wan/WanAvailabilityCard";
import { ModeCard } from "../components/system/ModeCard";
import { UCIChangeList } from "../components/system/UCIChangeList";
import { useRollbackConfirm } from "../components/rollback";
import { useLabs } from "../hooks/useLabs";

const PROTO = ["dhcp", "static", "pppoe"] as const;
const PROTO_KEY: Record<string, string> = {
  dhcp: "wan.protoDhcp",
  static: "wan.protoStatic",
  pppoe: "wan.protoPppoe",
};

/** Anillo de estado de conexión: verde = Internet OK, rojo = sin conexión. */
function ConnRing({ up }: { up: boolean }) {
  const { t } = useTranslation();
  const R = 42, C = 2 * Math.PI * R;
  return (
    <div role="img" aria-label={up ? t("wan.up") : t("wan.down")}
      className={`relative inline-flex items-center justify-center shrink-0 ${up ? "animate-internet" : ""}`}
      style={{ width: 104, height: 104 }}>
      <svg viewBox="0 0 104 104" className="absolute inset-0">
        <circle cx="52" cy="52" r={R} fill="none" stroke="currentColor" strokeWidth="8" className="text-faint" />
        <circle cx="52" cy="52" r={R} fill="none" stroke="currentColor" strokeWidth="8"
          strokeLinecap="round" strokeDasharray={C} strokeDashoffset={0}
          className={up ? "text-ok" : "text-danger"} />
      </svg>
      <span className={`relative ${up ? "text-ok" : "text-danger"}`}>
        {up ? <Globe size={42} /> : <CloudOff size={42} />}
      </span>
    </div>
  );
}

function fmtDur(s: number): string {
  if (!s || s <= 0) return "—";
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

/** Página WAN (#243): estado de salida a Internet + configuración (lectura con
 *  Editar; el form no abre por defecto). El port-forwarding vive en su propia
 *  página "Puertos" (#353); esta página añade el multi-WAN. */
export function WanPage({ mwan, onMwanChange, hideMode = false }: {
  mwan?: MultiWanProbe;
  onMwanChange?: (p: MultiWanProbe) => void;
  /** Dentro de la página compuesta "Internet" (#487) la tarjeta de modo no se
   *  repite: ya vive en Sistema > Modo del dispositivo. */
  hideMode?: boolean;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const { labs } = useLabs();
  const [status, setStatus] = useState<WanStatus>();
  const [cfg, setCfg] = useState<WANConfig>();
  const [form, setForm] = useState<WANConfig>({ proto: "dhcp" });
  // La clave real que escribe cada campo (#1335). El nombre de la interfaz lo
  // decide el servidor - con varios enlaces no siempre es "wan" - y viaja en
  // el propio payload, así que la ruta se construye con él y no a ojo.
  const uci = (option: string) => `network.${cfg?.iface ?? "wan"}.${option}`;
  const [editOpen, setEditOpen] = useState(false);
  // The planned diff, which is also what the review dialog being open means:
  // there is no save in flight until it is confirmed (#1351).
  const [plan, setPlan] = useState<WANPlan>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(false);
  const [publicIp, setPublicIp] = useState<PublicIP>();
  const [checking, setChecking] = useState(false);
  const rc = useRollbackConfirm();

  const load = () => {
    api.wan().then(setStatus).catch(() => setError(true));
    api.wanConfig().then((c) => { setCfg(c); setForm(c); }).catch(() => setError(true));
  };
  useEffect(load, []);

  const set = (patch: Partial<WANConfig>) => setForm((f) => ({ ...f, ...patch }));

  // Asking the outside world what address we come from is the only traffic
  // that leaves the network. It runs once when the page opens (the server
  // caches the answer for a minute) and the button forces a fresh check.
  const checkPublic = async (force = false, quiet = false) => {
    setChecking(true);
    try {
      setPublicIp(await api.checkPublicIp(force));
    } catch (e) {
      if (!quiet) push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setChecking(false);
    }
  };
  useEffect(() => { void checkPublic(false, true); /* eslint-disable-line react-hooks/exhaustive-deps */ }, []);
  const protoLabel = (p: string) => t(PROTO_KEY[p] ?? p);

  // Save asks what the save would do before doing it (#1351). The answer is
  // also the validation: a config the server would reject now says so with
  // the form still open, instead of after the apply has already started.
  const review = async () => {
    setSaving(true);
    try {
      const p = await api.planWanConfig(form);
      if (p.changes.length === 0) {
        // Nothing to write, so nothing is written: the form posts every field
        // it owns, and applying anyway would reload the network and open a
        // confirm window to end up exactly where it started.
        setEditOpen(false);
        push({ tone: "ok", text: t("wan.plan.none") });
        return;
      }
      setPlan(p);
      setEditOpen(false);
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setSaving(false);
    }
  };

  const save = async () => {
    setSaving(true);
    try {
      const res = await api.setWanConfig(form, true);
      setPlan(undefined);
      if (res.confirm) {
        rc.arm(res.confirm);
        return;
      }
      setCfg(res);
      setForm(res);
      push({ tone: "ok", text: t("wan.saved") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setSaving(false);
    }
  };

  const stats = useMemo(() => ({
    ip: status?.ipv4?.join(", ") ?? "—",
    ipv4First: status?.ipv4?.[0] ?? "",
    ipv6: status?.ipv6?.join(", ") ?? "",
    gateway: status?.gateway ?? "—",
    dns: status?.dns?.join(", ") || t("wan.dhcpDns"),
    uptime: status?.uptime ? fmtDur(status.uptime) : "—",
  }), [status, t]);

  // Which exposure paragraph applies, if any. The server classified the
  // uplink; this only picks the wording. A public address the internet
  // agrees with says nothing, and an unclassifiable one says it could not be
  // classified instead of guessing (#1222).
  const exposure = publicIp?.exposure;
  const exposureKey = (() => {
    if (!exposure) return undefined;
    if (exposure.kind === "cgnat") return "cgnat";
    if (exposure.kind === "private") return "private";
    if (exposure.kind === "public" && exposure.mismatch) return "publicMismatch";
    if (exposure.kind === "unknown" && exposure.address) return "unknown";
    return undefined;
  })();

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {!hideMode && <ModeCard index={0} />}
      <Card index={1} icon={Globe} title={t("wan.title")}
        action={cfg !== undefined ? (
          <Button variant="secondary" size="sm" icon={Pencil}
            onClick={() => { setForm(cfg); setEditOpen(true); }}>
            {t("wan.edit")}
          </Button>
        ) : undefined}>
        {error ? (
          <Banner tone="danger">{t("common.loadError")}</Banner>
        ) : !status ? (
          <SkeletonRows rows={3} />
        ) : (
          <div className="flex items-start gap-5">
            <ConnRing up={status.up} />
            <div className="flex-1 min-w-0">
              <div className="flex items-center gap-2 flex-wrap">
                <Pill tone={status.up ? "ok" : "danger"}>
                  {status.up ? t("wan.internetOk") : t("wan.down")}
                </Pill>
                {status.up && <span className="text-small text-ok font-medium">{t("wan.allGood")}</span>}
              </div>
              <p className="font-mono text-h2 mt-1.5 break-all">{stats.ip}</p>
              {stats.ipv6 && (
                <p className="font-mono text-h2 mt-0.5 break-all">{stats.ipv6}</p>
              )}
              <dl className="mt-1 grid sm:grid-cols-2 gap-x-6 gap-y-0.5 text-small">
                <div className="flex gap-3"><dt className="text-muted">{t("lan.gateway")}</dt><dd className="font-mono text-right break-all">{stats.gateway}</dd></div>
                <div className="flex gap-3"><dt className="text-muted">{t("wan.dns")}</dt><dd className="font-mono text-right break-all">{stats.dns}</dd></div>
                <div className="flex gap-3"><dt className="text-muted">{t("wan.uptimeLabel")}</dt><dd className="font-mono">{stats.uptime}</dd></div>
              </dl>

              {/* The address on the connection and the address the world
                  sees are not always the same number, and that difference
                  is what makes people think something is broken. */}
              {status.up && (
                <div className="mt-2.5 flex flex-col gap-1">
                  {/* La pregunta es la etiqueta del dato: qué dirección ven
                      las webs. Se consulta al abrir y se puede repetir. */}
                  <div className="flex items-baseline gap-2 flex-wrap">
                    <span className="text-small text-muted">{t("wan.publicCheck")}</span>
                    {publicIp ? (
                      <span className="font-mono text-body">{publicIp.ip}</span>
                    ) : (
                      <span className="text-small text-faint">{checking ? t("wan.publicChecking") : "—"}</span>
                    )}
                    <Button variant="ghost" size="sm" onClick={() => checkPublic(true)} loading={checking}>
                      {t("wan.publicAgain")}
                    </Button>
                  </div>
                  <span className="text-caption text-muted">
                    {publicIp
                      ? (publicIp.ip === stats.ip
                          ? t("wan.publicSame")
                          : t("wan.publicVia", { source: publicIp.source }))
                      : ""}
                  </span>
                  {/* What the uplink address IS, and what that breaks (#1222).
                      The classification comes from the server with the answer,
                      so CGNAT and a router in front are not confused. */}
                  {exposureKey && (
                    <Banner tone={exposureKey === "unknown" ? "info" : "warn"} className="mt-1.5">
                      {t(`wan.exposure.${exposureKey}`, {
                        local: publicIp?.exposure?.address || stats.ipv4First,
                        public: publicIp?.exposure?.public_address || "—",
                      })}
                    </Banner>
                  )}
                </div>
              )}
            </div>
          </div>
        )}
      </Card>

      {/* Lo que el guardado va a escribir, antes de escribirlo (#1351).
          Volver reabre el formulario con lo tecleado intacto: el diff es una
          parada en el camino, no un callejón que obliga a empezar de nuevo. */}
      <Modal
        open={!!plan}
        onClose={() => { setPlan(undefined); setEditOpen(true); }}
        title={t("wan.plan.title")}
        footer={
          <>
            <Button variant="ghost" onClick={() => { setPlan(undefined); setEditOpen(true); }}>
              {t("wan.plan.back")}
            </Button>
            <Button onClick={save} loading={saving}>{t("wan.plan.apply")}</Button>
          </>
        }
      >
        <p className="text-small text-muted mb-3">{t("wan.plan.hint", { iface: plan?.iface })}</p>
        <UCIChangeList changes={plan?.changes ?? []} />
        {/* Lo que una lista de opciones escritas NO puede ensenar: el
            reinicio que tira el enlace. Sale de los propios ops del plan, asi
            que un plan sin reinicio no lo anuncia (#1404). */}
        {!!plan?.reload?.length && (
          <p className="mt-3 text-caption text-warn">
            {t("wan.plan.reload", { services: plan.reload.join(", ") })}
          </p>
        )}
      </Modal>

      {/* Los ajustes de la conexión viven en un modal: la tarjeta de arriba
          ya cuenta cómo va Internet y el detalle se abre al editar (#619). */}
      <Modal
        open={editOpen}
        onClose={() => { setForm(cfg ?? { proto: "dhcp" }); setEditOpen(false); }}
        title={t("wan.configTitle")}
        footer={
          <>
            <Button variant="ghost" onClick={() => { setForm(cfg ?? { proto: "dhcp" }); setEditOpen(false); }}>
              {t("common.cancel")}
            </Button>
            <Button onClick={review} loading={saving}>{t("wan.plan.review")}</Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="flex items-center gap-1">
            <span className="text-caption text-muted">{t("wan.proto")}</span>
            <span className="ml-auto"><UciPath path={uci("proto")} /></span>
          </div>
          <SegmentedControl
            ariaLabel={t("wan.proto")}
            value={form.proto}
            onChange={(v) => set({ proto: v as WANConfig["proto"] })}
            options={PROTO.map((p) => ({ value: p, label: protoLabel(p) }))}
          />

          {form.proto === "pppoe" && (
            <div className="space-y-3">
              <Field label={t("wan.username")} mono uciPath={uci("username")} inputProps={{ value: form.username ?? "", onChange: (e) => set({ username: e.target.value }) }} />
              <Field label={t("wan.password")} icon={KeyRound} uciPath={uci("password")} inputProps={{ type: "password", value: form.password ?? "", onChange: (e) => set({ password: e.target.value }), placeholder: t("wan.passwordKeep") }} />
            </div>
          )}

          {form.proto === "static" && (
            <div className="space-y-3">
              <Field label={t("wan.ip")} mono uciPath={uci("ipaddr")} inputProps={{ value: form.ipaddr ?? "", onChange: (e) => set({ ipaddr: e.target.value }) }} />
              <Field label={t("wan.netmask")} mono uciPath={uci("netmask")} inputProps={{ value: form.netmask ?? "", onChange: (e) => set({ netmask: e.target.value }) }} />
              <Field label={t("lan.gateway")} mono uciPath={uci("gateway")} inputProps={{ value: form.gateway ?? "", onChange: (e) => set({ gateway: e.target.value }) }} />
              <Field label={t("wan.dns")} mono uciPath={uci("dns")} inputProps={{ value: form.dns ?? "", onChange: (e) => set({ dns: e.target.value }) }} />
            </div>
          )}

          <div className="grid sm:grid-cols-3 gap-3">
            <Field label="VLAN ID" hint={t("wan.vlanHint")} mono inputProps={{ value: form.vlanid ?? "", onChange: (e) => set({ vlanid: e.target.value }), inputMode: "numeric" }} />
            <Field label="MTU" mono uciPath={uci("mtu")} inputProps={{ value: form.mtu ?? "", onChange: (e) => set({ mtu: e.target.value }), inputMode: "numeric" }} />
            <Field label={t("wan.device")} mono uciPath={uci("device")} inputProps={{ value: form.device ?? "", onChange: (e) => set({ device: e.target.value }) }} />
          </div>

          <p className="text-caption text-muted">{t("wan.emptyClears")}</p>
          {cfg?.proto === "pppoe" && <p className="text-caption text-muted">{t("wan.passwordHidden")}</p>}
        </div>
      </Modal>

      {/* Dual WAN is stable now, not a lab: the card shows whenever this
          device can have an uplink (or already runs mwan3), so an owner with
          two connections finds it without turning anything on. It hides
          itself on an AP, a switch or a router with no WAN candidate, where
          there is nothing to balance or fail over. Labs stays as the switch
          that reveals it on a router that does not qualify yet. */}
      {(labs || mwan?.applicable || mwan?.installed) && (
        <MultiWanCard probe={mwan} onChange={onMwanChange} index={3} />
      )}

      {/* Outages per uplink over 31 days (#1932). It says so itself when
          the device has no uplink to track. */}
      <WanAvailabilityCard index={4} />
    </div>
  );
}
