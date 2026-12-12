import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Globe, Network, Pencil } from "lucide-react";
import { api } from "../../api";
import { useUnsavedWhen } from "../../lib/unsaved";
import { useRollbackConfirm } from "../rollback";
import type { IPv6Probe, LANConfig, LANRiskReport } from "../../types";
import { RiskNotice } from "../risk/RiskNotice";
import {
  ActionBanner, Button, Card, ConfirmDialog,
  Field, Input, Pill, SegmentedControl, SettingRow, Toggle,
} from "../ui";
import { useActionCycle } from "../wifi/action";
import { maskPrefix } from "../../lib/lanMask";

const IP_RE = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/;

export function isValidIp(s: string): boolean {
  const m = IP_RE.exec(s.trim());
  return !!m && m.slice(1).every((o) => Number(o) <= 255);
}

const MASKS: Record<string, string> = { "24": "255.255.255.0", "16": "255.255.0.0" };



/** Segundos de concesión DHCP (lease_time viene en segundos, estilo dnsmasq). */
const LEASES = [
  { value: "3600", labelKey: "lan.lease1h" },
  { value: "43200", labelKey: "lan.lease12h" },
  { value: "86400", labelKey: "lan.lease24h" },
  { value: "604800", labelKey: "lan.lease7d" },
];

function fmtLease(t: TFunction, secs: number): string {
  const hit = LEASES.find((l) => l.value === String(secs));
  if (hit) return t(hit.labelKey);
  const h = Math.round(secs / 3600);
  return `${h} h`;
}

/** Card "Las direcciones de tu casa" (lan.md §2): héroe IP + LAN + DHCP en un solo guardado. */
/** URL del panel en la IP nueva, con el esquema y el puerto actuales. */
function addressFor(host: string): string {
  const port = window.location.port ? `:${window.location.port}` : "";
  return `${window.location.protocol}//${host}${port}`;
}

export function LanConfigCard({ cfg, ipv6, onChange, onIpv6Change, index = 0 }: {
  cfg: LANConfig;
  /** IPv6 vive aquí desde #635: su tarjeta propia desapareció. */
  ipv6?: IPv6Probe;
  onChange: (c: LANConfig) => void;
  onIpv6Change: (p: IPv6Probe) => void;
  index?: number;
}) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();

  const [ipaddr, setIpaddr] = useState(cfg.ipaddr);
  // Pending apply-rollback window (change of the router IP). The server auto-
  // reverts unless we confirm we can still reach the panel before the timer.
  const rc = useRollbackConfirm();
  const [maskMode, setMaskMode] = useState<"24" | "16" | "custom">("24");
  const [customMask, setCustomMask] = useState(cfg.netmask);
  const [dhcpOn, setDhcpOn] = useState(cfg.dhcp.enabled);
  const [start, setStart] = useState(String(cfg.dhcp.start));
  const [end, setEnd] = useState(String(cfg.dhcp.start + cfg.dhcp.limit - 1));
  const [lease, setLease] = useState(String(cfg.dhcp.lease_time));
  const [dns1, setDns1] = useState(cfg.dhcp.dns1 ?? "");
  const [dns2, setDns2] = useState(cfg.dhcp.dns2 ?? "");
  const [confirmIp, setConfirmIp] = useState(false);
  const [risk, setRisk] = useState<LANRiskReport>();
  const [ipv6Busy, setIpv6Busy] = useState(false);
  const [ipv6Pass, setIpv6Pass] = useState<import("../../types").IPv6PassthroughProbe>();
  const [passBusy, setPassBusy] = useState(false);
  const [editingIp, setEditingIp] = useState(false);

  // Passthrough IPv6 (#1103): vive con el interruptor de IPv6, en la misma
  // tarjeta, y solo cuando IPv6 está encendido.
  useEffect(() => {
    if (ipv6?.state !== "enabled") { setIpv6Pass(undefined); return; }
    api.ipv6Passthrough().then(setIpv6Pass).catch(() => setIpv6Pass(undefined));
  }, [ipv6?.state]);

  const togglePassthrough = (enabled: boolean) => {
    setPassBusy(true);
    void run(() => api.setIPv6Passthrough(enabled))
      .then((res) => {
        if (res?.state) setIpv6Pass(res.state);
      })
      .finally(() => setPassBusy(false));
  };

  // Re-sincroniza el formulario cuando el padre recarga la config.
  useEffect(() => {
    setIpaddr(cfg.ipaddr);
    const known = Object.entries(MASKS).find(([, v]) => v === cfg.netmask);
    setMaskMode((known?.[0] as "24" | "16" | undefined) ?? "custom");
    setCustomMask(cfg.netmask);
    setDhcpOn(cfg.dhcp.enabled);
    setStart(String(cfg.dhcp.start));
    setEnd(String(cfg.dhcp.start + cfg.dhcp.limit - 1));
    setLease(String(cfg.dhcp.lease_time));
    setDns1(cfg.dhcp.dns1 ?? "");
    setDns2(cfg.dhcp.dns2 ?? "");
  }, [cfg]);

  const netmask = maskMode === "custom" ? customMask.trim() : MASKS[maskMode];
  const startN = Number(start);
  const endN = Number(end);

  const errors = useMemo(() => {
    const e: { ip?: string; mask?: string; range?: string } = {};
    if (!isValidIp(ipaddr)) e.ip = t("lan.invalidIp");
    if (maskMode === "custom" && !isValidIp(customMask)) e.mask = t("lan.invalidMask");
    if (dhcpOn && (!start || !end || !(endN > startN) || startN < 1 || endN > 254)) e.range = t("lan.invalidRange");
    return e;
  }, [ipaddr, maskMode, customMask, dhcpOn, start, end, startN, endN, t]);

  const lanDirty = ipaddr.trim() !== cfg.ipaddr || netmask !== cfg.netmask;
  const dhcpDirty = dhcpOn !== cfg.dhcp.enabled
    || startN !== cfg.dhcp.start
    || (endN - startN + 1) !== cfg.dhcp.limit
    || Number(lease) !== cfg.dhcp.lease_time
    || dns1.trim() !== (cfg.dhcp.dns1 ?? "")
    || dns2.trim() !== (cfg.dhcp.dns2 ?? "");
  const dirty = lanDirty || dhcpDirty;
  useUnsavedWhen("lan", dirty);
  const hasErrors = Object.keys(errors).length > 0;
  const ipChanged = ipaddr.trim() !== cfg.ipaddr;

  const save = () => {
    void run(async () => {
      let last: Awaited<ReturnType<typeof api.setLan>> | undefined;
      if (lanDirty) {
        last = await api.setLan({ ipaddr: ipaddr.trim(), netmask, confirm: ipChanged });
        if (last.status !== "applied") return last;
        // An IP change arms the revert timer; defer DHCP so it can be applied
        // on the new address once the change is confirmed.
        if (last.confirm) return last;
      }
      if (dhcpDirty) {
        last = await api.setDhcp({
          enabled: dhcpOn,
          start: startN,
          limit: endN - startN + 1,
          lease_time: Number(lease),
          gateway: cfg.dhcp.gateway ?? "",
          dns1: dns1.trim(),
          dns2: dns2.trim(),
        });
      }
      if (!last) throw new Error("nothing to save");
      return last;
    }).then((res) => {
      if (!res || res.status !== "applied") return;
      if (res.confirm) {
        // La ventana la pinta la cinta global; aquí solo se le dice a qué
        // dirección se ha movido el panel.
        rc.arm(res.confirm, { address: addressFor(ipaddr.trim()) });
      } else {
        onChange(res.state);
      }
    });
  };

  // Al abrir el diálogo, el servidor calcula qué pasa con este cambio exacto
  // (#1158): subred, URL nueva y reparto DHCP. No aplica nada.
  const askRisk = () => {
    setRisk(undefined);
    setConfirmIp(true);
    void api.assessLan({
      prev_ip: cfg.ipaddr,
      prev_mask: cfg.netmask,
      next_ip: ipaddr.trim(),
      next_mask: netmask,
      prev_dhcp: cfg.dhcp.enabled,
      next_dhcp: dhcpOn,
      start: startN,
      end: endN,
    }).then(setRisk).catch(() => setRisk(undefined));
  };

  const leaseKnown = LEASES.some((l) => l.value === lease);

  const toggleIpv6 = async (enabled: boolean) => {
    setIpv6Busy(true);
    try {
      const res = await api.setIpv6(enabled);
      onIpv6Change(res.state);
    } catch { /* el probe del padre refresca */ }
    finally { setIpv6Busy(false); }
  };

  return (
    <Card index={index} icon={Network} iconTone="teal" title={t("lan.homeTitle")} help="lan">
      {/* #707: IP, lápiz de edición, reparto y caducidad en la misma fila. */}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="flex items-center gap-2 shrink-0">
          {/* #823: la subred se lee de un vistazo, con su máscara. */}
          <p className="stat-lg font-mono" title={`${cfg.ipaddr}/${cfg.netmask}`}>
            {cfg.ipaddr}<span className="text-muted">{maskPrefix(cfg.netmask)}</span>
          </p>
          {!editingIp && (
            <button
              type="button"
              onClick={() => setEditingIp(true)}
              aria-label={t("lan.changeIp")}
              title={t("lan.changeIp")}
              className="text-faint hover:text-accent transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm p-1"
            >
              <Pencil size={16} />
            </button>
          )}
        </div>

        <div className="min-w-0 w-full sm:w-auto sm:flex-1">
          <SettingRow
            title={t("lan.dhcpRow")}
            help={t("help.dhcp.body")}
            helpTitle={t("help.dhcp.title")}
            checked={dhcpOn}
            onChange={setDhcpOn}
          />
        </div>

        {dhcpOn && (
          <>
            {/* Caducidad pegada al reparto, antes del rango (#644). */}
            <div className="flex items-center gap-2 shrink-0">
              <span className="text-small text-muted">{t("lan.lease")}</span>
              <SegmentedControl
                size="sm"
                ariaLabel={t("lan.lease")}
                value={lease}
                onChange={setLease}
                options={leaseKnown
                  ? LEASES.map((l) => ({ value: l.value, label: t(l.labelKey) }))
                  : [...LEASES.map((l) => ({ value: l.value, label: t(l.labelKey) })),
                     { value: lease, label: fmtLease(t, Number(lease)) }]}
              />
            </div>
            <div className="flex items-center gap-2 shrink-0">
              <span className="text-small text-muted">{t("lan.rangeFrom")}</span>
              <span className="text-small text-muted font-mono">.</span>
              <Input mono className="!w-16" inputMode="numeric" value={start}
                onChange={(e) => setStart(e.target.value)} aria-label={t("lan.dhcpStart")} />
              <span className="text-small text-muted">{t("lan.rangeTo")}</span>
              <span className="text-small text-muted font-mono">.</span>
              <Input mono className="!w-16" inputMode="numeric" value={end}
                onChange={(e) => setEnd(e.target.value)} aria-label={t("lan.dhcpEnd")} />
              {errors.range && <span className="text-caption text-danger">{errors.range}</span>}
            </div>
          </>
        )}
      </div>

      {editingIp && (
        <div className="mt-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("lan.ip")} mono icon={Network} hint={t("lan.ipChangeHint")} error={errors.ip}
              inputProps={{ value: ipaddr, onChange: (e) => setIpaddr(e.target.value), inputMode: "decimal" }} />
            {/* #823: la máscara se edita al lado de la IP, no escondida. */}
            <Field label={t("lan.netmask")} mono error={errors.mask}
              hint={maskPrefix(netmask) ? t("lan.netmaskPreview", { prefix: maskPrefix(netmask) }) : undefined}>
              <SegmentedControl
                size="sm"
                ariaLabel={t("lan.netmask")}
                value={maskMode}
                onChange={(v) => setMaskMode(v)}
                options={[
                  { value: "24", label: `/24` },
                  { value: "16", label: `/16` },
                  { value: "custom", label: t("lan.netmaskCustom") },
                ]}
              />
            </Field>
          </div>
          {maskMode === "custom" && (
            <div className="mt-2">
              <Field label={t("lan.netmaskValue")} mono
                inputProps={{ value: customMask, onChange: (e) => setCustomMask(e.target.value), inputMode: "decimal" }} />
            </div>
          )}
          <div className="flex gap-2 mt-2">
            <Button variant="ghost" size="sm" onClick={() => { setEditingIp(false); setIpaddr(cfg.ipaddr); }}>
              {t("common.cancel")}
            </Button>
          </div>
        </div>
      )}

      <div className="mt-1">
        {/* IPv6 (#635): activación aquí, sin tarjeta propia. */}
        <div>
          <div className="flex items-center gap-3 flex-wrap py-2.5">
            <SettingRow
              icon={Globe}
              title="IPv6"
              help={t("help.ipv6.body")}
              helpTitle={t("help.ipv6.title")}
              checked={ipv6?.state === "enabled"}
              busy={busy || ipv6Busy}
              control={
                <span className="flex items-center gap-2">
                  {ipv6 && (
                    <span className="text-caption text-muted">{t(`ipv6.${ipv6.state}`)}</span>
                  )}
                  <Toggle
                    checked={ipv6?.state === "enabled"}
                    busy={busy || ipv6Busy}
                    onChange={toggleIpv6}
                    label="IPv6"
                  />
                </span>
              }
            />
            {ipv6?.state === "enabled" && ipv6Pass?.available && (
              <div className="w-full border-t border-border/60 pt-2.5 mt-1">
                <div className="flex items-start gap-3">
                  <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-accent-soft text-accent" aria-hidden="true">
                    <Globe size={16} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-body font-medium">{t("lan.ipv6Passthrough")}</span>
                      <Pill tone={!ipv6Pass.enabled ? "muted" : ipv6Pass.prefix ? "ok" : "warn"}>
                        {ipv6Pass.enabled
                          ? (ipv6Pass.prefix ? t("lan.passChipOn", { upstream: ipv6Pass.upstream ?? "" }) : t("lan.passChipNoPrefix", { upstream: ipv6Pass.upstream ?? "" }))
                          : t("lan.passChipOff")}
                      </Pill>
                    </div>
                    <p className="text-caption text-muted">{t("lan.ipv6PassthroughDesc", { upstream: ipv6Pass.upstream ?? "" })}</p>
                  </div>
                  <span className="flex shrink-0 items-center gap-2">
                    {/* Applies on change, no Save. The note says it so the
                        card's Save button below is not mistaken for it. */}
                    <span className="hidden text-caption text-muted sm:inline">{t("lan.appliesNow")}</span>
                    <Toggle checked={ipv6Pass.enabled} busy={passBusy} onChange={togglePassthrough} label={t("lan.ipv6Passthrough")} />
                  </span>
                </div>
                {ipv6Pass.enabled && !ipv6Pass.prefix && (
                  <p className="mt-1 pl-11 text-caption text-warn">{t("lan.ipv6PassthroughNoPrefix", { upstream: ipv6Pass.upstream ?? "" })}</p>
                )}
              </div>
            )}
            <Button
              className="ml-auto shrink-0"
              onClick={() => (ipChanged ? askRisk() : save())}
              disabled={!dirty || hasErrors}
              loading={busy}
            >
              {t("lan.save")}
            </Button>
          </div>
        </div>
      </div>

      {phase && (
        <div className="mt-3">
          <ActionBanner
            phase={phase}
            text={phase === "done" ? t("lan.saved") : phase === "failed" ? t("lan.rolledBack") : undefined}
            detail={detail}
            onDone={clear}
          />
        </div>
      )}

      <ConfirmDialog
        open={confirmIp}
        onClose={() => setConfirmIp(false)}
        onConfirm={() => { setConfirmIp(false); save(); }}
        title={t("lan.ipConfirmTitle")}
        consequence={t("lan.ipConfirmConsequence")}
        confirmLabel={t("lan.ipConfirmLabel")}
        details={risk ? <RiskNotice warnings={risk.warnings} newUrl={risk.new_url} /> : undefined}
      />

    </Card>
  );
}
