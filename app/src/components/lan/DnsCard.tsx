import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { BookText, CloudOff, Lock, Router, Server, ShieldCheck, Trash2 } from "lucide-react";
import { api } from "../../api";
import type { Client, DNSConfig } from "../../types";
import {
  ActionBanner, Banner, Button, Card, EmptyState, Field, SettingRow, SkeletonRows, useToast,
} from "../ui";
import { useActionCycle } from "../wifi/action";
import { isValidIp } from "./LanConfigCard";

// La lectura devuelve el nombre real de la opción de dnsmasq
// (`dns_vpn_local`); el POST usa `dns_vpn` porque es lo que acepta el handler.
type DnsKey = "rebind_protection" | "override_dns" | "dns_vpn_local" | "force_dns";

const WRITE_KEY: Record<DnsKey, string> = {
  rebind_protection: "rebind_protection",
  override_dns: "override_dns",
  dns_vpn_local: "dns_vpn",
  force_dns: "force_dns",
};

/** Card "DNS: la agenda de nombres" (lan.md §3). */
export function DnsCard({ index = 1 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [cfg, setCfg] = useState<DNSConfig>();
  const [lan, setLan] = useState<import("../../types").LANConfig>();
  const [dns1, setDns1] = useState("");
  const [dns2, setDns2] = useState("");
  const [error, setError] = useState(false);
  const [vpnActive, setVpnActive] = useState<boolean>();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [hHost, setHHost] = useState("");
  const [hIp, setHIp] = useState("");
  // Equipos de la red para autocompletar la IP (#646). Solo IPv4: es el
  // rango con el que trabaja dnsmasq aquí y lo que valida el formulario.
  const [devices, setDevices] = useState<Client[]>([]);
  // Último nombre rellenado por nosotros: si el usuario lo cambia a mano, no
  // se vuelve a pisar al elegir otra IP (#648).
  const autoName = useRef("");

  const devicesByIp = useMemo(() => {
    const m = new Map<string, string>();
    for (const c of devices) {
      if (c.ip && c.name) m.set(c.ip, c.name);
    }
    return m;
  }, [devices]);

  const changeIp = (value: string) => {
    setHIp(value);
    const name = devicesByIp.get(value.trim());
    if (!name) return;
    if (!hHost.trim() || hHost === autoName.current) {
      setHHost(name);
      autoName.current = name;
    }
  };

  const load = useCallback(async () => {
    setError(false);
    try {
      setCfg(await api.dns());
      api.lan().then((l) => {
        setLan(l);
        setDns1(l.dhcp.dns1 ?? "");
        setDns2(l.dhcp.dns2 ?? "");
      }).catch(() => {});
    } catch {
      setError(true);
    }
  }, []);

  useEffect(() => {
    api.clients().then((r) => setDevices(r.clients.filter((c) => !!c.ip))).catch(() => {});
  }, []);

  useEffect(() => {
    void load();
    api.wireguard().then((w) => setVpnActive(w.active)).catch(() => {});
  }, [load]);

  const toggle = (key: DnsKey, value: boolean) => {
    void run(() => api.setDns({ [WRITE_KEY[key]]: value })).then((res) => {
      if (res?.status === "applied") setCfg(res.state);
    });
  };

  const saveDns = async () => {
    if (!lan) return;
    const res = await run(() => api.setDhcp({ ...lan.dhcp, dns1: dns1.trim(), dns2: dns2.trim() }));
    if (res?.status === "applied") {
      setLan(res.state);
      push({ tone: "ok", text: t("dns.dnsSaved") });
    }
  };

  const host = (remove: boolean) => {
    void run(() => api.setDnsHost(hIp.trim(), hHost.trim(), remove)).then((res) => {
      if (res?.status === "applied") {
        setCfg(res.state);
        if (!remove) { setHHost(""); setHIp(""); }
      }
    });
  };

  const removeHost = (ip: string, hostname: string) => {
    void run(() => api.setDnsHost(ip, hostname, true)).then((res) => {
      if (res?.status === "applied") setCfg(res.state);
    });
  };

  const rows: { key: DnsKey; icon: typeof Server; title: string; desc: string; disabled?: boolean; reason?: string }[] = [
    { key: "rebind_protection", icon: ShieldCheck, title: t("dns.rebindShort"), desc: t("dns.rebindDesc") },
    { key: "override_dns", icon: Server, title: t("dns.overrideShort"), desc: t("dns.overrideDesc") },
    {
      key: "dns_vpn_local", icon: Lock, title: t("dns.dnsVpnShort"), desc: t("dns.dnsVpnDesc"),
      disabled: vpnActive === false, reason: t("dns.vpnInactive"),
    },
    {
      key: "force_dns", icon: Router, title: t("dns.forceShort"),
      desc: cfg?.adguard_protection ? `${t("dns.forceDesc")} ${t("dns.forceAdGuardHint")}` : t("dns.forceDesc"),
    },
  ];

  return (
    <Card index={index} icon={BookText} title={t("dns.agenda")} help="dns">
      {error ? (
        <EmptyState
          small
          illustration={<CloudOff size={24} />}
          title={t("common.loadError")}
          action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retry")}</Button>}
        />
      ) : !cfg ? (
        <SkeletonRows rows={4} />
      ) : (
        <>
          {cfg.adguard_active && (
            <Banner tone="info" className="mb-1"
              action={
                <a href="#/protection"
                  className="shrink-0 inline-flex items-center gap-1 rounded-md border border-border bg-surface px-2 py-1 text-small hover:border-accent hover:text-accent ring-focus transition-colors">
                  {t("dns.adguardOpen")} →
                </a>
              }>
              {t("dns.adguardNote")}
            </Banner>
          )}

          {cfg.adguard_fallback?.engaged && (
            <Banner tone="warn" className="mb-1">
              {t("dns.fallbackNote", {
                servers: (cfg.adguard_fallback.servers ?? []).join(", ") || "—",
              })}
            </Banner>
          )}

          {cfg.adguard_fallback?.protected && cfg.adguard_fallback?.no_upstreams && (
            <Banner tone="warn" className="mb-1">
              {t("dns.fallbackNoUpstreams")}
            </Banner>
          )}

          {/* Con AdGuard Home al mando, estos ajustes no se aplican: se
              ocultan en vez de mostrarlos desactivados (#623). */}
          {!cfg.adguard_active && (
            <>
              <div className="divide-y divide-border/60">
                {rows.map((r) => (
                  <SettingRow
                    key={r.key}
                    icon={r.icon}
                    title={r.title}
                    description={r.desc}
                    checked={cfg[r.key]}
                    busy={busy}
                    disabled={r.disabled}
                    disabledReason={r.reason}
                    onChange={(v) => toggle(r.key, v)}
                  />
                ))}
              </div>

              {cfg.override_dns && (
                <div className="mt-3 grid gap-2 sm:grid-cols-[1fr_1fr_auto] items-end">
                  <Field label={t("lan.dns1")} mono uciPath="dhcp.lan.dhcp_option"
                    inputProps={{ value: dns1, onChange: (e) => setDns1(e.target.value), placeholder: t("lan.optional") }} />
                  <Field label={t("lan.dns2")} mono uciPath="dhcp.lan.dhcp_option"
                    inputProps={{ value: dns2, onChange: (e) => setDns2(e.target.value), placeholder: t("lan.optional") }} />
                  <Button size="sm" onClick={saveDns} loading={busy}>{t("lan.save")}</Button>
                </div>
              )}
            </>
          )}

          {/* Con AdGuard instalado, sus entradas de nombres no se usan (#709). */}
          {!cfg.adguard_installed && (
          <div className="mt-2 border-t border-border/60 pt-4">
            <p className="text-body font-medium">{t("dns.hostsTitle")}</p>
            <p className="text-caption text-muted mt-0.5">{t("dns.hostsHint")}</p>

            {cfg.hosts.length > 0 && (
              <div className="mt-3 divide-y divide-border/50">
                {cfg.hosts.map((h) => (
                  <div key={h.ip + h.hostname} className="flex items-center gap-2 py-1.5 animate-fade-up">
                    <span title={h.hostname} className="text-body font-medium flex-1 min-w-0 truncate">{h.hostname}</span>
                    <span className="font-mono text-small text-muted">{h.ip}</span>
                    <button
                      type="button"
                      onClick={() => removeHost(h.ip, h.hostname)}
                      disabled={busy}
                      aria-label={`${t("dns.remove")} ${h.hostname}`}
                      className="text-faint hover:text-danger transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm p-1"
                    >
                      <Trash2 size={16} />
                    </button>
                  </div>
                ))}
              </div>
            )}

            <div className="mt-3 grid gap-2 grid-cols-[1fr_1fr_auto] items-end">
              <Field label={t("dns.hostName")}
                inputProps={{ value: hHost, onChange: (e) => setHHost(e.target.value), placeholder: "nas" }} />
              <Field label={t("dns.hostIp")} mono error={hIp && !isValidIp(hIp) ? t("lan.invalidIp") : undefined}
                inputProps={{
                  value: hIp,
                  onChange: (e) => changeIp(e.target.value),
                  placeholder: "192.168.8.10",
                  list: "dns-host-ips",
                  autoComplete: "off",
                }} />
              <datalist id="dns-host-ips">
                {devices
                  .filter((c) => /^(\d{1,3}\.){3}\d{1,3}$/.test(c.ip ?? ""))
                  .map((c) => (
                    <option key={c.mac} value={c.ip} label={c.name || c.mac} />
                  ))}
              </datalist>
              <Button size="sm" onClick={() => host(false)}
                disabled={busy || !hHost || !isValidIp(hIp)} loading={busy}>
                {t("guest.add")}
              </Button>
            </div>
          </div>
          )}

          {phase && (
            <div className="mt-3">
              <ActionBanner phase={phase} detail={detail} onDone={clear} />
            </div>
          )}
        </>
      )}
    </Card>
  );
}
