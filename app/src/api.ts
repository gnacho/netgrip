import { noteServerDate } from "./lib/routerClock";
import { selfUpdatePath } from "./lib/selfUpdatePath";
import type { PublicIP, WANConfig } from "./types";

export type { PublicIP, WANConfig };

export class UnauthorizedError extends Error {}

/** Too many failed logins from this address. retryAfter is in seconds, from
 *  the server's Retry-After header: the login form shows the wait instead of
 *  claiming the panel is unreachable. */
export class RateLimitedError extends Error {
  constructor(readonly retryAfter: number) {
    super("rate limited");
  }
}

/** Respuesta del panel con un status que no es 401 ni 429. Se conserva el
 *  código porque hay fallos que el usuario arregla de forma distinta: un 502
 *  en el login es rpcd sin responder, no un panel caído (#813). */
export class HttpError extends Error {
  constructor(readonly status: number, message: string, readonly problem?: string) {
    super(message);
  }
}

/** Callback instalado por App: cualquier 401 autenticado manda la app al
 *  login (sesión muerta en caliente tras un reinicio/sysupgrade). */
let onUnauthorized: (() => void) | null = null;

export function setUnauthorizedHandler(fn: (() => void) | null) {
  onUnauthorized = fn;
}

export type InstallPhase = "idle" | "updating" | "installing" | "done" | "error";

export interface InstallJob {
  phase: InstallPhase;
  total: number;
  done: number;
  current?: string;
  installed?: string[];
  error?: string;
}

/**
 * Modo demo §9: activo con `?demo=1` en la URL, localStorage
 * "netgrip:demo"="1" o build con VITE_DEMO=1. Cuando está activo, cada
 * método de `api` delega en `src/demo` (escenario García).
 */
export function isDemo(): boolean {
  try {
    if (import.meta.env.VITE_DEMO === "1") return true;
    if (new URLSearchParams(window.location.search).get("demo") === "1") {
      localStorage.setItem("netgrip:demo", "1");
      return true;
    }
    return localStorage.getItem("netgrip:demo") === "1";
  } catch {
    return false;
  }
}

export function enableDemo() {
  try {
    localStorage.setItem("netgrip:demo", "1");
  } catch { /* sin persistencia */ }
}

export function disableDemo() {
  try {
    localStorage.removeItem("netgrip:demo");
  } catch { /* sin persistencia */ }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init);
  noteServerDate(res.headers.get("Date"));
  if (res.status === 401) {
    // Sesión muerta en caliente (p.ej. el router reinició tras un
    // sysupgrade y las sesiones viven en memoria): avisar para volver al
    // login en vez de quedarse cargando. El boot check (/api/me) y el
    // propio login ya gestionan su 401; no se redirige desde aquí.
    if (onUnauthorized && path !== "/api/me" && path !== "/api/login") onUnauthorized();
    throw new UnauthorizedError();
  }
  if (res.status === 429) {
    throw new RateLimitedError(Number(res.headers.get("Retry-After")) || 30);
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({})) as { error?: string; problem?: string };
    throw new HttpError(res.status, body.error || `HTTP ${res.status}`, body.problem);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

const realApi = {
  login: (password: string) =>
    request<void>("/api/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ password }),
    }),
  logout: () => request<void>("/api/logout", { method: "POST" }),
  me: () => request<void>("/api/me"),
  announcement: () =>
    request<{ active: boolean; announcement?: import("./types").Announcement }>("/api/announcement"),
  board: () => request<import("./types").Board>("/api/board"),
  // Vacío vuelve al hostname (#1496).
  setDisplayName: (displayName: string) =>
    request<import("./types").DisplayNameState>("/api/system/display-name", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ display_name: displayName }),
    }),
  system: () => request<import("./types").SystemInfo>("/api/system"),
  wan: () => request<import("./types").WanStatus>("/api/wan"),
  wanConfig: () => request<WANConfig>("/api/wan/config"),
  checkPublicIp: (force = false) =>
    request<PublicIP>("/api/wan/public-ip", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ force }),
    }),
  // What a save would write, without writing it (#1351). Same body as the
  // apply below, so the diff describes the request that is about to be sent
  // and not an approximation of it.
  planWanConfig: (cfg: WANConfig) =>
    request<import("./types").WANPlan>("/api/wan/config/plan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  setWanConfig: (cfg: WANConfig, confirm?: boolean) =>
    request<WANConfig & { confirm?: { id: string; expires: number; watched?: boolean } }>("/api/wan/config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...cfg, confirm }),
    }),
  wireless: () => request<import("./types").WirelessRadio[]>("/api/wireless"),
  leases: () => request<import("./types").Lease[]>("/api/leases"),
  clients: () => request<{ clients: import("./types").Client[]; bands: string[]; ts: number }>("/api/clients"),
  blockedClients: () => request<{ blocked: import("./types").BlockedClient[]; ts: number }>("/api/clients/blocked"),
  reserveClient: (mac: string, ip: string, reserved: boolean) =>
    request<{ status: string }>("/api/clients/reserve", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac, ip, reserved }),
    }),
  blockClient: (mac: string, type: string, blocked: boolean, band?: string) =>
    request<{ status: string }>("/api/clients/block", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac, type, blocked, band }),
    }),
  kickClient: (mac: string, iface?: string) =>
    request<{ status: string }>("/api/clients/kick", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac, iface }),
    }),
  clientMeta: () => request<{ meta: Record<string, { name: string; device_type: string }> }>("/api/clients/meta"),
  setClientMeta: (mac: string, name: string, device_type: string) =>
    request<{ meta: Record<string, { name: string; device_type: string }> }>("/api/clients/meta", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac, name, device_type }),
    }),
  ipv6: () => request<import("./types").IPv6Probe>("/api/ipv6"),
  repeaterUplinkDelete: (section: string) =>
    request<import("./types").ModuleResult<import("./types").RepeaterProbe>>(`/api/repeater/uplink?section=${encodeURIComponent(section)}`, {
      method: "DELETE",
    }),
  setRepeaterUplinkEnabled: (section: string, enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").RepeaterProbe>>("/api/repeater/uplink/enabled", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section, enabled }),
    }),
  repeaterScan: () =>
    request<{ scan?: import("./types").RepeaterScan[] }>("/api/repeater/scan", { method: "POST" }),
  repeater: (signal?: AbortSignal) =>
    request<import("./types").RepeaterProbe>("/api/repeater", { signal }),
  setRepeaterUplink: (uplink: { ssid: string; key: string; radio: string; encryption: string; enabled: boolean; random_mac: boolean }) =>
    request<import("./types").ModuleResult<import("./types").RepeaterProbe>>("/api/repeater/uplink", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(uplink),
    }),
  setRepeaterEnabled: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").RepeaterProbe>>("/api/repeater/enabled", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  vpnOut: () => request<import("./types").VPNOutProbe>("/api/vpnout"),
  importVpnOut: (config: string) =>
    request<import("./types").ModuleResult<import("./types").VPNOutProbe>>("/api/vpnout", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ config }),
    }),
  deleteVpnOut: () =>
    request<import("./types").ModuleResult<import("./types").VPNOutProbe>>("/api/vpnout", { method: "DELETE" }),
  setVpnOutEnabled: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").VPNOutProbe>>("/api/vpnout/enabled", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  setVpnOutDirect: (direct: string[]) =>
    request<import("./types").ModuleResult<import("./types").VPNOutProbe>>("/api/vpnout/networks", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ direct }),
    }),
  openVpnOut: (open: boolean) =>
    request<import("./types").ModuleResult<import("./types").VPNOutProbe>>("/api/vpnout/open", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ open }),
    }),
  fan: (signal?: AbortSignal) =>
    request<import("./types").FanProbe>("/api/fan", { signal }),
  setFan: (mode: string, curve: import("./types").FanCurve) =>
    request<import("./types").ModuleResult<import("./types").FanProbe>>("/api/fan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode, curve }),
    }),
  thermal: (signal?: AbortSignal) =>
    request<import("./types").ThermalProbe>("/api/thermal", { signal }),
  wwan: (signal?: AbortSignal) =>
    request<import("./types").WwanProbe>("/api/wan/usb", { signal }),
  wwanCreate: (iface: string) =>
    request<import("./types").ModuleResult<import("./types").WwanProbe>>("/api/wan/usb", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ iface }),
    }),
  wwanModem: (req: { iface: string; apn: string; username?: string; password?: string; auth?: string; pdntype?: string; control?: string; protocol?: string; allow_roaming?: boolean; serial?: string; pincode?: string; service?: string }) =>
    request<import("./types").ModuleResult<import("./types").WwanProbe>>("/api/wan/modem", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  wwanDelete: (section: string) =>
    request<import("./types").ModuleResult<import("./types").WwanProbe>>(`/api/wan/usb?section=${encodeURIComponent(section)}`, {
      method: "DELETE",
    }),
  tls: (signal?: AbortSignal) =>
    request<import("./types").TLSCertsProbe>("/api/tls", { signal }),
  acme: (signal?: AbortSignal) =>
    request<import("./types").AcmeProbe>("/api/acme", { signal }),
  acmeIssue: (req: { domain: string; email: string; staging: boolean; method?: string; dns_provider?: string; credentials?: string[] }) =>
    request<import("./types").ModuleResult<import("./types").AcmeProbe>>("/api/acme/issue", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  acmeRenew: () =>
    request<import("./types").ModuleResult<import("./types").AcmeProbe>>("/api/acme/renew", { method: "POST" }),
  acmeAdopt: (domain: string) =>
    request<import("./types").ModuleResult<import("./types").AcmeProbe>>("/api/acme/adopt", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ domain }),
    }),
  importTLS: (cert: string, key: string) =>
    request<{ status?: string; state?: import("./types").TLSCertInfo; error?: string }>("/api/tls/import", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ cert, key }),
    }),
  exportTLS: () =>
    request<{ cert?: string; key?: string }>("/api/tls/export"),
  terminal: (signal?: AbortSignal) =>
    request<import("./types").TerminalProbe>("/api/terminal", { signal }),
  setTerminal: (enabled: boolean) =>
    request<{ status?: string; state?: import("./types").TerminalProbe; error?: string }>("/api/terminal", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  ipv6Passthrough: (signal?: AbortSignal) =>
    request<import("./types").IPv6PassthroughProbe>("/api/ipv6/passthrough", { signal }),
  setIPv6Passthrough: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").IPv6PassthroughProbe>>("/api/ipv6/passthrough", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),

  setIpv6: (enabled: boolean) =>
    request<import("./types").IPv6SetResult>("/api/ipv6", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  setPassword: (current: string, next: string) =>
    request<void>("/api/password", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ current, next }),
    }),
  updateCheck: () => request<import("./types").UpdateCheck>("/api/update"),
  updateStatus: () => request<import("./types").UpgradeStatus>("/api/update/status"),
  sysUpdateSchedule: () => request<import("./types").SysUpdateSchedule>("/api/update/schedule"),
  sysUpdateScheduleSave: (patch: { enabled?: boolean; intervalHours?: number; windowStart?: number; windowEnd?: number }) =>
    request<import("./types").SysUpdateSchedule>("/api/update/schedule", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch),
    }),
  startUpdate: () =>
    request<{ started: boolean; reboot_pending: boolean }>("/api/update", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  wireguard: () => request<import("./types").WGProbe>("/api/wireguard"),
  setWireguard: (action: "enable" | "disable") =>
    request<import("./types").ModuleResult<import("./types").WGProbe>>("/api/wireguard", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    }),
  addWgPeer: (name: string, publicKey: string, admin: boolean, routing?: string, allowedIPs?: string[]) =>
    request<import("./types").ModuleResult<import("./types").WGProbe>>("/api/wireguard/peers", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, public_key: publicKey, admin, routing, allowed_ips: allowedIPs }),
    }),
  setWgPeerRouting: (public_key: string, routing: string, networks?: string[]) =>
    request<import("./types").ModuleResult<import("./types").WGProbe>>("/api/wireguard/peers/routing", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ public_key, routing, networks }),
    }),
  setWgEndpoint: (endpoint: string) =>
    request<import("./types").WGProbe>("/api/wireguard/endpoint", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ endpoint }),
    }),
  wgPeerConfig: (public_key: string) =>
    request<{ config: string }>("/api/wireguard/peers/config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ public_key }),
    }),
  wgRenamePeer: (public_key: string, name: string) =>
    request<import("./types").ModuleResult<import("./types").WGProbe>>("/api/wireguard/peers/rename", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ public_key, name }),
    }),
  wgRotatePeer: (public_key: string) =>
    request<{ config: string; state: import("./types").WGProbe }>("/api/wireguard/peers/rotate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ public_key }),
    }),
  addWgPeerQr: (name: string, admin: boolean, routing?: string, networks?: string[]) =>
    request<{ config: string; state: import("./types").WGProbe }>("/api/wireguard/peers/qr", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, admin, routing, networks }),
    }),
  deleteWgPeer: (publicKey: string) =>
    request<import("./types").ModuleResult<import("./types").WGProbe>>(
      "/api/wireguard/peers/delete",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ public_key: publicKey }),
      },
    ),
  ddns: () => request<import("./types").DDNSProbe>("/api/ddns"),
  forceDdns: (section: string) =>
    request<import("./types").ModuleResult<import("./types").DDNSProbe>>("/api/ddns/force", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section }),
    }),
  netdev: () => request<{ counters: import("./types").IfaceCounters[]; ts: number }>("/api/netdev"),
  time: () => request<import("./types").TimeProbe>("/api/time"),
  setTime: (patch: { zone?: string; ntp_server?: string }) =>
    request<import("./types").ModuleResult<import("./types").TimeProbe>>("/api/time", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch),
    }),
  setWebDAV: (cfg: { paths: string[]; port: number; user: string; password?: string; read_only: boolean }) =>
    request<import("./types").ModuleResult<import("./types").WebDAVProbe>>("/api/storage/webdav", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  webdavPassword: () =>
    request<{ password: string }>("/api/storage/webdav/password", {
      method: "POST",
    }),
  dmz: () => request<import("./types").DMZProbe>("/api/firewall/dmz"),
  setDMZ: (host: string, confirm: boolean) =>
    request<import("./types").ModuleResult<import("./types").DMZProbe>>("/api/firewall/dmz", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ host, confirm }),
    }),
  mode: () => request<import("./types").ModeProbe>("/api/mode"),
  // Answers 202 before the network restarts; poll modeApply() for the result.
  modeApply: (target: "router" | "ap") =>
    request<import("./types").ModeApplyState>("/api/mode/apply", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target, confirm: true }),
    }),
  modeApplyState: () => request<import("./types").ModeApplyState>("/api/mode/apply"),
  setMode: (target: "router" | "ap") =>
    request<
      import("./types").ModuleResult<import("./types").ModeProbe> & {
        confirm?: { id: string; expires: number };
      }
    >("/api/mode", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target, confirm: true }),
    }),
  access: () => request<import("./types").AccessProbe>("/api/access"),
  setWebAccess: (web: import("./types").WebAccess, confirm = false) =>
    request<import("./types").ModuleResult<import("./types").AccessProbe>>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "web", web, confirm }),
    }),
  setSshAccess: (ssh: import("./types").SSHAccess, confirm = false) =>
    request<import("./types").ModuleResult<import("./types").AccessProbe>>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "ssh", ssh, confirm }),
    }),
  setPanelSessionTtl: (minutes: number) =>
    request<{ status: string; panel: import("./types").PanelAccess }>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "panel_session", session_ttl_minutes: minutes }),
    }),
  keepPanelPort: (id: string) =>
    request<{ status: string; panel: import("./types").PanelAccess }>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "panel_keep", panel_id: id }),
    }),
  revertPanelPort: (id: string) =>
    request<{ status: string; restarting: boolean }>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "panel_revert", panel_id: id }),
    }),
  setPanelPort: (port: number) =>
    request<{ status: string; restarting: boolean; port: number }>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "panel", panel_port: port }),
    }),
  setSecureAccess: (secure: boolean) =>
    request<{ status: string; secure: boolean; restarting: boolean; port?: number; https?: boolean }>("/api/access", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: "secure", secure }),
    }),
  remoteAccess: () => request<import("./types").RemoteAccess>("/api/remoteaccess"),
  setRemoteAccess: (opts: { ping_wan?: boolean; remote_https?: boolean; remote_ssh?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").RemoteAccess>>("/api/remoteaccess", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(opts),
    }),
  remoteTunnel: () => request<import("./types").RemoteTunnelProbe>("/api/remote-tunnel"),
  setRemoteTunnel: (cfg: { enabled: boolean; server: string; port: number; token: string; url: string }) =>
    request<import("./types").RemoteTunnelProbe>("/api/remote-tunnel", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cfg),
    }),
  deleteRemoteTunnel: () =>
    request<import("./types").RemoteTunnelProbe>("/api/remote-tunnel", { method: "DELETE" }),
  remoteTunnelInstall: () =>
    request<{ job: InstallJob }>("/api/remote-tunnel/install", { method: "POST" }),
  processes: (signal?: AbortSignal) =>
    request<import("./types").ProcessesProbe>("/api/processes", { signal }),
  startup: (signal?: AbortSignal) =>
    request<import("./types").StartupProbe>("/api/startup", { signal }),
  setStartup: (edit: { name: string; enabled: boolean }) =>
    request<import("./types").ModuleResult<import("./types").StartupProbe>>("/api/startup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  cron: () => request<import("./types").CronProbe>("/api/cron"),
  addCronTask: (task: { schedule: string; command: string; description?: string }) =>
    request<import("./types").CronProbe>("/api/cron", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(task),
    }),
  removeCronTask: (id: string) =>
    request<import("./types").CronProbe>("/api/cron/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  offload: () => request<import("./types").OffloadProbe>("/api/offload"),
  apkTrust: (signal?: AbortSignal) =>
    request<import("./types").ApkTrustProbe>("/api/apk/trust", { signal }),
  setApkPin: (pin: { name: string; version: string }) =>
    request<import("./types").ModuleResult<import("./types").ApkTrustProbe>>("/api/apk/pin", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(pin),
    }),
  adguardJail: (signal?: AbortSignal) =>
    request<import("./types").AdGuardJailProbe>("/api/dns/adguard/jail", { signal }),

  setOffload: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").OffloadProbe>>("/api/offload", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  mdns: () => request<import("./types").MDNSProbe>("/api/mdns"),
  setMdns: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").MDNSProbe>>("/api/mdns", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  wifi: () => request<{ interfaces: import("./types").WifiUI[] }>("/api/wifi"),
  wifiKey: (section: string) => request<{ key: string }>(`/api/wifi/key?section=${encodeURIComponent(section)}`),
  setWifi: (edit: { section: string; sections?: string[]; ssid?: string; key?: string; encryption?: string; hidden?: boolean; disabled?: boolean; mac?: string; confirm?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").WifiUI>>("/api/wifi", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  setWifiRadio: (edit: { radio: string; channel?: string; htmode?: string; txpower?: number; country?: string; confirm?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").WirelessRadio>>("/api/wifi/radio", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  wifiSchedule: () =>
    request<{ schedules: import("./types").WifiScheduleState[] }>("/api/wifischedule"),
  setWifiSchedule: (sched: import("./types").WifiSchedule) =>
    request<import("./types").ModuleResult<{ schedules: import("./types").WifiScheduleState[] }>>("/api/wifischedule", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(sched),
    }),
  wifiChan: (signal?: AbortSignal) =>
    request<import("./types").WifiChanProbe>("/api/wifichan", { signal }),
  wifiRadar: (signal?: AbortSignal) =>
    request<import("./types").RadarReport>("/api/wifi/radar", { signal }),
  setWifiChan: (edit: { radio: string; channel: number; width: number }) =>
    request<import("./types").ModuleResult<import("./types").WirelessRadio>>("/api/wifichan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  lan: () => request<import("./types").LANConfig>("/api/lan"),
  // Per-change history with undo (#1223). The journal is what the panel
  // itself changed, with the state it overwrote; undo re-applies that state
  // through the same confirm window as a normal save.
  changes: () => request<import("./types").ChangeJournal>("/api/changes"),
  undoChange: (id: string) =>
    request<{ status: string; configs: string[]; confirm?: { id: string; expires: number } }>("/api/changes/undo", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  assessLan: (req: {
    prev_ip: string; prev_mask: string; next_ip: string; next_mask: string;
    prev_dhcp: boolean; next_dhcp: boolean; start: number; end: number;
  }) =>
    request<import("./types").LANRiskReport>("/api/lan/assess", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  assessMode: (req: { from: string; to: string; lan_ip?: string; lan_mask?: string }) =>
    request<import("./types").ModeRiskReport>("/api/mode/assess", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  // Whether the WiFi edit about to be saved drops this browser's own link
  // (#1226). The server resolves the client address from the connection.
  assessWifi: (req: { sections: string[]; next_ssid?: string; security_changes?: boolean; disables?: boolean }) =>
    request<import("./types").WifiImpactReport>("/api/wifi/assess", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  setLan: (opts: { ipaddr?: string; netmask?: string; ap_isolation?: boolean; confirm?: boolean; dhcp?: import("./types").DHCPConfig }) =>
    request<import("./types").ModuleResult<import("./types").LANConfig>>("/api/lan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(opts),
    }),
  setDhcp: (cfg: import("./types").DHCPConfig) =>
    request<import("./types").ModuleResult<import("./types").LANConfig>>("/api/lan/dhcp", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  setReservation: (mac: string, ip: string, name: string, reserved: boolean) =>
    request<import("./types").ModuleResult<import("./types").LANConfig>>("/api/lan/reservation", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac, ip, name, reserved }),
    }),
  updateReservation: (old_mac: string, mac: string, ip: string, name: string) =>
    request<import("./types").ModuleResult<import("./types").LANConfig>>("/api/lan/reservation/update", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ old_mac, mac, ip, name }),
    }),
  clearReservations: () =>
    request<import("./types").ModuleResult<import("./types").LANConfig>>("/api/lan/reservations/clear", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({}),
    }),
  dns: () =>
    request<import("./types").DNSConfig>("/api/dns"),
  adguardAction: (action: "start" | "stop") =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/adguard/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    }),
  adguardCredentials: () =>
    request<import("./types").AdGuardCredentials>("/api/dns/adguard/credentials"),
  adguardRegeneratePassword: () =>
    request<import("./types").AdGuardCredentials>("/api/dns/adguard/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action: "regenerate-password" }),
    }),
  adguardProtection: (enable: boolean) =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/adguard/protection", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enable, confirm: true }),
    }),
  adguardForwarders: () =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/adguard/forwarders", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  adguardClients: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/adguard/clients", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled, confirm: true }),
    }),
  adguardDoh: (action: "enable" | "disable", upstreams: string[]) =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/doh/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action, upstreams }),
    }),
  setDns: (opts: { rebind_protection?: boolean; override_dns?: boolean; dns_vpn?: boolean; force_dns?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(opts),
    }),
  setDnsHost: (ip: string, hostname: string, remove: boolean) =>
    request<import("./types").ModuleResult<import("./types").DNSConfig>>("/api/dns/hosts", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ip, hostname, remove }),
    }),
  ethports: () => request<{ ports: import("./types").EthPort[] }>("/api/ethports"),
  /** `at` is router local time (YYYY-MM-DDTHH:MM); empty means now. */
  clientRestrictions: (mac: string, at: string) =>
    request<import("./types").ClientRestrictions>(`/api/clients/restrictions?${new URLSearchParams(at ? { mac, at } : { mac })}`),
  l2clients: () => request<import("./types").L2Probe>("/api/l2clients"),
  usteer: () => request<{ aps: import("./types").UsteerAP[] }>("/api/usteer"),
  guestwifi: () => request<import("./types").GuestProbe>("/api/guestwifi"),
  setGuestwifi: (cfg: { enabled: boolean; ssid?: string; key?: string; band?: string; subnet?: string; isolate?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").GuestProbe>>("/api/guestwifi", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  mesh: () => request<import("./types").MeshProbe>("/api/mesh"),
  setMesh: (cfg: { enabled: boolean; radio: string; mesh_id: string; key?: string; network?: string }) =>
    request<import("./types").ModuleResult<import("./types").MeshProbe>>("/api/mesh", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  ledsEdit: () => request<import("./types").LEDEditProbe>("/api/leds/edit"),
  setLeds: (body: { patches: Array<Record<string, unknown>>; off?: boolean }) =>
    request<import("./types").ModuleResult<import("./types").LEDEditProbe>>("/api/leds/edit", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  addLed: (body: { name: string; sysfs: string; trigger: string }) =>
    request<import("./types").LEDEditProbe>("/api/leds/add", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  deleteLed: (section: string) =>
    request<import("./types").LEDEditProbe>("/api/leds/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section }),
    }),
  captiveportal: () => request<import("./types").CaptivePortalProbe>("/api/captiveportal"),
  setCaptiveportal: (cfg: {
    enabled: boolean;
    title?: string;
    message?: string;
    access_code?: string;
    clear_access_code?: boolean;
    session_minutes?: number;
    custom_html?: string;
    clear_custom_html?: boolean;
  }) =>
    request<import("./types").ModuleResult<import("./types").CaptivePortalProbe>>("/api/captiveportal", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  uploadCaptivePortalImage: (imageBase64: string, imageExt: string) =>
    request<import("./types").ModuleResult<import("./types").CaptivePortalProbe>>("/api/captiveportal/image", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ image_base64: imageBase64, image_ext: imageExt }),
    }),
  tailscale: () => request<import("./types").TSProbe>("/api/tailscale"),
  setTailscale: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").TSProbe>>("/api/tailscale", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  setTailscaleServer: (login_server: string, auth_key: string, lan_access: boolean) =>
    request<import("./types").ModuleResult<import("./types").TSProbe>>("/api/tailscale/server", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ login_server, auth_key, lan_access }),
    }),
  multiwan: () => request<import("./types").MultiWanProbe>("/api/multiwan"),
  wanAvailability: () => request<import("./types").WanAvailability>("/api/wan/availability"),
  setMultiwan: (req: import("./types").MultiWanRequest) =>
    request<import("./types").ModuleResult<import("./types").MultiWanProbe>>("/api/multiwan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  setMultiwanPrimary: (iface: string) =>
    request<import("./types").ModuleResult<import("./types").MultiWanProbe>>("/api/multiwan/primary", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ iface }),
    }),
  portforward: () => request<import("./types").FwdProbe>("/api/portforward"),
  addFwdRule: (src_dport: string, dest_ip: string, dest_port: string, proto: string) =>
    request<import("./types").ModuleResult<import("./types").FwdProbe>>("/api/portforward", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ src_dport, dest_ip, dest_port, proto }),
    }),
  updateFwdRule: (section: string, name: string, src_dport: string, dest_ip: string, dest_port: string, proto: string) =>
    request<import("./types").ModuleResult<import("./types").FwdProbe>>("/api/portforward/update", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section, name, src_dport, dest_ip, dest_port, proto }),
    }),
  deleteFwdRule: (section: string) =>
    request<import("./types").ModuleResult<import("./types").FwdProbe>>("/api/portforward/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section }),
    }),
  iotwifi: () => request<import("./types").IoTProbe>("/api/iotwifi"),
  setIotwifi: (cfg: { enabled: boolean; ssid?: string; key?: string; band?: string }) =>
    request<import("./types").ModuleResult<import("./types").IoTProbe>>("/api/iotwifi", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  packages: () => request<{ upgradable: import("./types").PkgUpgrade[] }>("/api/packages"),
  searchPackages: (q: string) =>
    request<import("./types").PkgSearch>(`/api/packages/all?q=${encodeURIComponent(q)}`),
  installAnyPackage: (name: string) =>
    request<import("./types").PkgSearch>("/api/packages/all/install", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }),
    }),
  removeAnyPackage: (name: string) =>
    request<import("./types").PkgSearch>("/api/packages/all/remove", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }),
    }),
  optionalPackages: () =>
    request<{ packages: import("./types").OptionalPackage[] }>("/api/packages/optional"),
  wizardPackages: (ids: string[]) =>
    request<{ job: InstallJob }>("/api/wizard/packages", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids }),
    }),
  removePackages: (ids: string[]) =>
    request<{ status: string; removed: string[]; packages: import("./types").OptionalPackage[]; error?: string }>("/api/packages/remove", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids }),
    }),
  upgradePackage: (name: string) =>
    request<{ upgradable: import("./types").PkgUpgrade[] }>("/api/packages/upgrade", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  sqm: () => request<import("./types").SQMProbe>("/api/sqm"),
  openvpn: () => request<import("./types").OVPNProbe>("/api/openvpn"),
  setOpenvpn: (action: "enable" | "disable") =>
    request<import("./types").ModuleResult<import("./types").OVPNProbe>>("/api/openvpn", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    }),
  addOvpnClient: (name: string) =>
    request<{ config: string; state: import("./types").OVPNProbe }>("/api/openvpn/clients", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  deleteOvpnClient: (name: string) =>
    request<{ state: import("./types").OVPNProbe }>("/api/openvpn/clients/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  setOvpnPublicHost: (host: string) =>
    request<import("./types").OVPNProbe>("/api/openvpn/host", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ host }),
    }),
  setSqm: (cfg: { enabled: boolean; download?: string; upload?: string; profile?: string }) =>
    request<import("./types").ModuleResult<import("./types").SQMProbe>>("/api/sqm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  runBufferbloatTest: () =>
    request<import("./types").BufferbloatResult>("/api/sqm/test", { method: "POST" }),
  bufferbloatHistory: () =>
    request<{ entries: import("./types").BufferbloatResult[] }>("/api/sqm/history"),
  setDdns: (cfg: {
    enabled: boolean;
    service_name?: string;
    domain?: string;
    lookup_host?: string;
    username?: string;
    password?: string;
    use_ipv6?: boolean;
  }) =>
    request<import("./types").ModuleResult<import("./types").DDNSProbe>>("/api/ddns", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  updateDdns: (section: string, cfg: {
    enabled: boolean; service_name?: string; domain?: string; lookup_host?: string;
    username?: string; password?: string; use_ipv6?: boolean;
  }) =>
    request<import("./types").ModuleResult<import("./types").DDNSProbe>>("/api/ddns", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section, ...cfg }),
    }),
  deleteDdns: (section: string) =>
    request<import("./types").ModuleResult<import("./types").DDNSProbe>>("/api/ddns", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section }),
    }),
  snapshots: () =>
    request<{ snapshots: import("./types").ConfigSnapshot[] }>("/api/config/snapshots"),
  createSnapshot: () =>
    request<import("./types").ConfigSnapshot>("/api/config/snapshot", { method: "POST" }),
  deleteSnapshot: (id: string) =>
    request<void>(`/api/config/snapshot?id=${encodeURIComponent(id)}`, { method: "DELETE" }),
  snapshotDiff: (from: string, to: string) =>
    request<{ diffs: import("./types").ConfigDiff[] }>(`/api/config/diff?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`),
  rollbackSnapshot: (id: string) =>
    request<{ status: string }>("/api/config/rollback", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  confirmStatus: () =>
    request<{ pending: boolean; id?: string; expires?: number; remaining?: number }>("/api/config/confirm"),
  confirmKeep: (id: string) =>
    request<{ status: string }>("/api/config/confirm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  confirmRevert: (id: string) =>
    request<{ status: string }>("/api/config/confirm/rollback", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  uciChanges: () =>
    request<import("./types").UCIChangesProbe>("/api/uci/changes"),
  bouncePort: (iface: string) =>
    request<{ iface: string; ok: boolean }>("/api/ports/bounce", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ iface }),
    }),
  blockPort: (iface: string, blocked: boolean) =>
    request<{ iface: string; ok: boolean }>("/api/ports/block", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ iface, blocked }),
    }),
  portRoles: () => request<import("./types").PortRolesProbe>("/api/ports/roles"),
  setPortRole: (port: string, role: "lan" | "wan") =>
    request<import("./types").ModuleResult<import("./types").PortRolesProbe>>("/api/ports/role", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, role, confirm: true }),
    }),
  setPortMac: (port: string, mac: string) =>
    request<import("./types").ModuleResult<import("./types").PortRolesProbe>>("/api/ports/mac", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, mac, confirm: true }),
    }),
  igmp: () => request<import("./types").IGMPProbe>("/api/igmp"),
  setIgmp: (enabled: boolean) =>
    request<import("./types").IGMPProbe>("/api/igmp", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  loops: () => request<import("./types").LoopResult>("/api/loops"),
  /** Version of the process answering right now (#891): an open tab compares
   *  it with the one it loaded with and reloads when the binary changed. */
  version: () => request<{ version: string }>("/api/version"),
  logs: (kind: "syslog" | "kernel", lines: number, filter: string, level: string) =>
    request<import("./types").DeviceLogs>(`/api/logs?kind=${kind}&lines=${lines}&filter=${encodeURIComponent(filter)}&level=${encodeURIComponent(level)}`),
  releaseSupport: () => request<import("./types").ReleaseSupportProbe>("/api/release-support"),
  /** Known kernel CVEs the running kernel is exposed to (#1042). The endpoint
   *  has answered correctly since #1117 and nothing asked it until #1426. */
  kernelCve: () => request<import("./types").KernelCVEProbe>("/api/kernel-cve"),
  restrictions: () => request<import("./types").RestrictionsState>("/api/restrictions"),
  resumeRestrictions: () =>
    request<import("./types").RestrictionsState>("/api/restrictions/resume", { method: "POST" }),
  clientLimits: () => request<import("./types").ClientLimitsProbe>("/api/client-limits"),
  clientLimitsInstall: () =>
    request<{ job: InstallJob }>("/api/client-limits/install", { method: "POST" }),
  setClientLimits: (limits: { mac?: string; ip: string; down: number; up: number; name?: string }[]) =>
    request<import("./types").ModuleResult<import("./types").ClientLimitsProbe>>("/api/client-limits", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ limits }),
    }),
  selfUpdateCheck: (refresh = false) =>
    request<import("./types").SelfUpdateCheck>(selfUpdatePath(refresh)),
  selfUpdateApply: () =>
    request<{ status: string; restarting: boolean }>("/api/selfupdate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  selfUpdateStatus: () =>
    request<import("./types").SelfUpdateStatus>("/api/selfupdate/status"),
  selfUpdateSchedule: () =>
    request<import("./types").SelfUpdateSchedule>("/api/selfupdate/schedule"),
  selfUpdateScheduleSave: (cfg: {
    enabled?: boolean;
    intervalHours?: number;
    windowStart?: number;
    windowEnd?: number;
  }) =>
    request<import("./types").SelfUpdateConfig>("/api/selfupdate/schedule", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  wizardState: () =>
    request<import("./types").WizardState>("/api/wizard"),
  wizardSetup: () =>
    request<import("./types").WizardSetupProbe>("/api/wizard/setup"),
  installWizardSetup: (mode: string, groups?: string[]) =>
    request<{ job: InstallJob }>("/api/wizard/setup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode, groups }),
    }),
  installJob: () => request<{ job: InstallJob }>("/api/wizard/job"),
  wizardComplete: () =>
    request<{ status: string }>("/api/wizard/complete", { method: "POST" }),
  wizardReset: () =>
    request<import("./types").WizardState>("/api/wizard/reset", { method: "POST" }),
  snmp: () =>
    request<import("./types").SNMPProbe>("/api/snmp"),
  setSnmp: (cfg: Omit<import("./types").SNMPProbe, "installed" | "running" | "enabled" | "managed"> & { enabled: boolean }) =>
    request<import("./types").ModuleResult<import("./types").SNMPProbe>>("/api/snmp", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  drift: () =>
    request<import("./types").DriftProbe>("/api/drift"),
  vlans: () =>
    request<import("./types").VLANProbe>("/api/vlans"),
  vlanNetworks: () =>
    request<import("./types").VLANNetwork[]>("/api/vlans/networks"),
  capabilities: (signal?: AbortSignal) =>
    request<import("./types").Capabilities>("/api/capabilities", { signal }),
  vlanCapabilities: () =>
    request<import("./types").VLANCapabilities>("/api/vlans/capabilities"),
  vlansSnmp: () =>
    request<import("./types").SNMPVLANProbe>("/api/vlans/snmp"),
  confirmVlansSnmpWrites: () =>
    request<import("./types").ModuleResult<import("./types").SNMPVLANProbe>>("/api/vlans/snmp/confirm", { method: "POST" }),
  planVlansSnmpMembership: (vid: number, untagged: string[], tagged: string[]) =>
    request<{ status?: string; plan?: { oid: string; value: string; prev?: string }[]; error?: string }>("/api/vlans/snmp/plan", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ vid, untagged, tagged }),
    }),
  setVlansSnmpMembership: (vid: number, untagged: string[], tagged: string[]) =>
    request<import("./types").ModuleResult<import("./types").SNMPVLANProbe>>("/api/vlans/snmp/membership", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ vid, untagged, tagged }),
    }),
  setVlansSnmp: (cfg: { host: string; community: string }) =>
    request<import("./types").SNMPVLANProbe>("/api/vlans/snmp", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  vlanTrunkSuggestion: () =>
    request<import("./types").TrunkSuggestion>("/api/vlans/trunk-suggestion"),
  saveVlanNetwork: (n: import("./types").VLANNetwork) =>
    request<import("./types").VLANNetwork[]>("/api/vlans/network", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(n),
    }),
  deleteVlanNetwork: (vid: number) =>
    request<import("./types").VLANNetwork[]>("/api/vlans/network", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ vid }),
    }),

  setVlan: (edit: import("./types").VLANEdit) =>
    request<import("./types").ModuleResult<import("./types").VLANProbe>>("/api/vlans", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  deleteVlan: (vid: number) =>
    request<import("./types").ModuleResult<import("./types").VLANProbe>>("/api/vlans", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ vid }),
    }),
  lag: () => request<import("./types").LAGProbe>("/api/lag"),
  setLag: (cfg: import("./types").LAGConfig) =>
    request<import("./types").ModuleResult<import("./types").LAGProbe>>("/api/lag", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  deleteLag: (name: string) =>
    request<import("./types").ModuleResult<import("./types").LAGProbe>>("/api/lag", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  // window: 1h | 24h | 7d | 30d. Without it the answer is the fine ring
  // (24h), which is what this client always asked for (#1283).
  history: (window?: string) =>
    request<{ entries: import("./types").HistoryEntry[]; window?: string; step_seconds?: number }>(
      window ? `/api/history?window=${encodeURIComponent(window)}` : "/api/history"),
  httpsState: () =>
    request<{
      has_cert: boolean; enabled: boolean; serving: boolean;
      cert: "panel" | "router" | "custom"; router_cert: boolean;
      serving_cert: string; serving_source: "" | "panel" | "router" | "custom";
    }>("/api/https"),
  setPanelHttps: (enabled: boolean, cert?: "panel" | "router" | "custom", port?: number) =>
    request<{ status: string; https: boolean; restarting: boolean }>("/api/https", {
      method: "POST",
      body: JSON.stringify({ enabled, cert, port }),
    }),
  wakeOnLan: (mac: string) =>
    request<{ status: string }>("/api/wol", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mac }),
    }),
  telegramGet: () =>
    request<{ botToken: string; chatId: string; enabled: boolean }>("/api/telegram"),
  telegramSet: (botToken: string, chatId: string, enabled: boolean) =>
    request<{ ok: boolean; botName: string; chatName: string }>("/api/telegram", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ botToken, chatId, enabled }),
    }),
  telegramTest: () =>
    request<{ ok: boolean }>("/api/telegram/test", { method: "POST" }),
  pushKey: () => request<{ publicKey: string }>("/api/push"),
  pushSubscribe: (subscription: PushSubscriptionJSON) =>
    request<{ ok: boolean }>("/api/push/subscribe", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(subscription),
    }),
  pushUnsubscribe: (endpoint: string) =>
    request<{ ok: boolean }>("/api/push/unsubscribe", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ endpoint }),
    }),
  pushTest: () => request<{ ok: boolean }>("/api/push/test", { method: "POST" }),
  ntfyGet: () =>
    request<{ server: string; topic: string; tokenSet: boolean; enabled: boolean }>("/api/ntfy"),
  ntfySet: (server: string, topic: string, token: string, enabled: boolean) =>
    request<{ ok: boolean }>("/api/ntfy", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ server, topic, token, enabled }),
    }),
  ntfyTest: () =>
    request<{ ok: boolean }>("/api/ntfy/test", { method: "POST" }),
  cpu: () =>
    request<import("./types").CPUProbe>("/api/cpu"),
  nlbwmon: () =>
    request<import("./types").NlbwmonProbe>("/api/nlbwmon"),
  nlbwmonTop: () =>
    request<import("./types").NlbwmonTop>("/api/nlbwmon/top"),
  setNlbwmon: (cfg: import("./types").NlbwmonConfig) =>
    request<import("./types").ModuleResult<import("./types").NlbwmonProbe>>("/api/nlbwmon", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  firewall: () =>
    request<import("./types").FirewallProbe>("/api/firewall"),
  addFirewallRule: (rule: import("./types").FirewallRuleAdd, confirm?: boolean) =>
    request<import("./types").ModuleResult<import("./types").FirewallProbe>>("/api/firewall", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...rule, confirm }),
    }),
  updateFirewallRule: (section: string, rule: import("./types").FirewallRuleAdd, confirm?: boolean) =>
    request<import("./types").ModuleResult<import("./types").FirewallProbe>>("/api/firewall/update", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section, ...rule, confirm }),
    }),
  deleteFirewallRule: (section: string, confirm?: boolean) =>
    request<import("./types").ModuleResult<import("./types").FirewallProbe>>("/api/firewall", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section, confirm }),
    }),
  switchPorts: () =>
    request<import("./types").SwitchProbe>("/api/switch"),
  setSwitchPort: (edit: import("./types").SwitchPortEdit) =>
    request<import("./types").ModuleResult<import("./types").SwitchProbe>>("/api/switch", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  stp: () =>
    request<import("./types").STPProbe>("/api/stp"),
  setSTPBridge: (edit: import("./types").STPBridgeEdit) =>
    request<{ status: string }>("/api/stp/bridge", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  setSTPPort: (edit: import("./types").STPPortEdit) =>
    request<{ status: string }>("/api/stp/port", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  physPorts: () =>
    request<import("./types").PhysPortsProbe>("/api/physports"),
  setPhysPort: (edit: import("./types").PhysPortEdit) =>
    request<{ status: string }>("/api/physports/port", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(edit),
    }),
  portStats: () =>
    request<import("./types").PortStatsProbe>("/api/port-stats"),
  switchModes: () =>
    request<{ modes: import("./types").SwitchMode[] }>("/api/switch/modes"),
  applySwitchMode: (id: string, uplinkPort: string, confirm: boolean) =>
    request<{ status: string }>("/api/switch/modes", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, uplink_port: uplinkPort, confirm }),
    }),
  poe: () =>
    request<import("./types").PoEProbe>("/api/poe"),
  setPoESchedule: (sched: import("./types").PoESchedule) =>
    request<{ status: string; state: import("./types").PoEProbe }>("/api/poe/schedule", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(sched),
    }),
  poeWatchdogs: () =>
    request<{ watchdogs: import("./types").PoEWatchdogState[] }>("/api/poe/watchdog"),
  setPoEWatchdog: (cfg: import("./types").PoEWatchdogConfig) =>
    request<{ status: string; watchdogs: import("./types").PoEWatchdogState[] }>("/api/poe/watchdog", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  portTemplates: () =>
    request<{ templates: import("./types").PortTemplate[] }>("/api/port-templates"),
  savePortTemplate: (tpl: import("./types").PortTemplateSave) =>
    request<{ status: string }>("/api/port-templates", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(tpl),
    }),
  deletePortTemplate: (name: string) =>
    request<{ status: string }>("/api/port-templates", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  applyPortTemplate: (template: string, ports: string[]) =>
    request<{ status: string }>("/api/port-templates/apply", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ template, ports }),
    }),
  roleProfiles: () =>
    request<{ roles: import("./types").RoleProfile[] }>("/api/roles"),
  applyRoleProfile: (roleId: string, port: string) =>
    request<{ status: string }>("/api/roles", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ role_id: roleId, port }),
    }),
  speedtest: () => request<import("./types").SpeedTestProbe>("/api/speedtest"),
  startSpeedtest: () =>
    request<import("./types").SpeedTestProbe>("/api/speedtest", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({}),
    }),
  speedtestConfig: (patch: Partial<import("./types").SpeedTestConfig>) =>
    request<import("./types").SpeedTestProbe>("/api/speedtest/config", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch),
    }),
  dpi: () =>
    request<import("./types").DPIProbe>("/api/dpi"),
  netifyd: () =>
    request<import("./types").NetifydProbe>("/api/netifyd"),
  setNetifyd: (enabled: boolean) =>
    request<import("./types").ModuleResult<import("./types").NetifydProbe>>("/api/netifyd", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  dpiApps: () =>
    request<{ apps: import("./types").NetifydApp[] }>("/api/dpi/apps"),
  dpiDomains: () =>
    request<{ domains: import("./types").NetifydDomain[] }>("/api/dpi/domains"),
  dpiTimeline: () =>
    request<import("./types").NetifydTimeline>("/api/dpi/timeline"),
  usteerProfile: () =>
    request<import("./types").UsteerProfile>("/api/usteer/profile"),
  setUsteerConfig: (settings: import("./types").UsteerSettings) =>
    request<import("./types").ModuleResult<import("./types").UsteerProfile>>("/api/usteer/config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(settings),
    }),
  startUsteer: () =>
    request<import("./types").UsteerProfile>("/api/usteer/start", { method: "POST" }),
  fleetUsteerPreflight: () =>
    request<import("./types").UsteerFleetReport>("/api/fleet/usteer/preflight"),
  fleetTopology: () =>
    request<import("./types").FleetTopologyReport>("/api/fleet/topology"),
  fleetUsteerApply: (nodes: string[], settings: import("./types").UsteerSettings) =>
    request<import("./types").UsteerApplyReport>("/api/fleet/usteer", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ nodes, settings }),
    }),
  fleet: () =>
    request<import("./types").FleetOverview>("/api/fleet"),
  fleetClaim: (fromAddress: string) =>
    request<import("./types").FleetClaim>("/api/fleet/claim", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ from_address: fromAddress }),
    }),
  fleetClaimConfirm: (code: string) =>
    request<{ status: string }>("/api/fleet/claim/confirm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code }),
    }),
  fleetHandover: (req: { to_address: string; to_id?: string; code: string; self_password?: string }) =>
    request<{ status: string; manager: import("./types").FleetManagerRef; imported: number }>("/api/fleet/handover", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  addFleetNode: (node: { id: string; name: string; address: string; password: string }) =>
    request<{ status: string }>("/api/fleet", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(node),
    }),
  deleteFleetNode: (id: string) =>
    request<{ status: string }>("/api/fleet", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  setFleetAddress: (id: string, address: string) =>
    request<{ status: string }>("/api/fleet/address", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, address }),
    }),
  /** Acepta el certificado nuevo de un miembro, el de la huella mostrada (#1737). */
  acceptFleetCertificate: (id: string, fingerprint: string) =>
    request<{ status: string }>("/api/fleet/certificate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, fingerprint }),
    }),
  /** Toma un miembro con su contraseña root o token owner (#1494). */
  authorizeFleetNode: (id: string, address: string, password: string) =>
    request<{ status: string }>("/api/fleet/address", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, address, password }),
    }),
  fleetTakeover: (code: string, confirm: string) =>
    request<import("./types").FleetTakeoverResult>("/api/fleet/takeover", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code, confirm }),
    }),
  fleetLeave: () =>
    request<{ status: "member" | "detached"; managed_by?: string }>("/api/fleet/leave", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
    }),
  checkFleetNode: (id: string) =>
    request<import("./types").FleetNodeStatus>("/api/fleet/check", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  checkAllFleet: () =>
    request<{ nodes: import("./types").FleetNodeStatus[] }>("/api/fleet/check-all", {
      method: "POST",
    }),
  discoveredFleet: () =>
    request<{ peers: import("./types").DiscoveredFleetPeer[] }>("/api/fleet/discovered"),
  adoptFleetPeer: (peer: { id: string; name: string; address: string; password: string }) =>
    request<{ status: string }>("/api/fleet/adopt", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(peer),
    }),
  updateFleetNode: (id: string) =>
    request<{ status: string }>("/api/fleet/update", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  fleetReboot: (ids: string[], all = false) =>
    request<{ results: import("./types").FleetActionRow[] }>("/api/fleet/reboot", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids, all }),
    }),
  fleetSqm: (ids: string[], all: boolean, config: { enabled: boolean; download: string; upload: string; profile?: string }) =>
    request<{ results: import("./types").FleetActionRow[] }>("/api/fleet/sqm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids, all, config }),
    }),
  fleetWifiDrift: () =>
    request<import("./types").FleetWifiDrift>("/api/fleet/wifi-drift"),
  fleetDrift: () =>
    request<import("./types").FleetDriftReport>("/api/fleet/drift"),
  fleetDriftBaseline: (id: string) =>
    request<import("./types").FleetDriftNode>("/api/fleet/drift/baseline", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  fleetWifi: (ids: string[], all: boolean, config: import("./types").FleetWifiConfig) =>
    request<{ results: import("./types").FleetActionRow[] }>("/api/fleet/wifi", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids, all, config }),
    }),
  fleetMonitor: () =>
    request<import("./types").FleetMonitorState>("/api/fleet/monitor"),
  audit: (limit = 50) =>
    request<{ entries: import("./types").AuditEntry[] }>(`/api/audit?limit=${limit}`),
  email: () =>
    request<import("./types").EmailSettings>("/api/email"),
  setEmail: (cfg: import("./types").EmailSettings) =>
    request<import("./types").EmailSettings>("/api/email", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  testEmail: (lang: string, signal?: AbortSignal) =>
    request<{ ok: boolean }>("/api/email/test", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ lang }),
      signal,
    }),
  fleetDiscoveryConfig: () =>
    request<{ enabled: boolean }>("/api/fleet/discovery-config"),
  setFleetDiscoveryConfig: (enabled: boolean) =>
    request<{ enabled: boolean }>("/api/fleet/discovery-config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  cableTest: () =>
    request<import("./types").CableTestProbe>("/api/cable-test", { method: "POST" }),
  selftest: () =>
    request<import("./types").SelfTestResult>("/api/diagnostics/selftest"),
  runDiagnostics: (test: "ping" | "traceroute" | "dns" | "tcp", params: { host?: string; count?: number; query?: string; resolver?: string; port?: number }) =>
    request<import("./types").DiagnosticsResult>("/api/diagnostics", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ test, ...params }),
    }),
  stormControl: () =>
    request<import("./types").StormProbe>("/api/storm"),
  setStormControl: (port: string, percent: number) =>
    request<{ status: string }>("/api/storm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, percent }),
    }),
  setStormControlAll: (percent: number) =>
    request<{ status: string }>("/api/storm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ all: true, percent }),
    }),
  mirror: () =>
    request<import("./types").MirrorProbe>("/api/mirror"),
  managementPort: () =>
    request<import("./types").ManagementPortProbe>("/api/management-port"),
  setMirror: (monitor: string, sources: string[]) =>
    request<{ status: string }>("/api/mirror", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ monitor, sources }),
    }),
  rateLimit: () =>
    request<import("./types").RateProbe>("/api/ratelimit"),
  setRateLimit: (port: string, ingress: number, egress: number) =>
    request<{ status: string }>("/api/ratelimit", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, ingress_percent: ingress, egress_percent: egress }),
    }),
  setRateLimitAll: (ingress: number, egress: number) =>
    request<{ status: string }>("/api/ratelimit", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ all: true, ingress_percent: ingress, egress_percent: egress }),
    }),
  portIsolation: () =>
    request<import("./types").PortIsolationProbe>("/api/port-isolation"),
  setPortIsolation: (port: string, isolated: boolean) =>
    request<{ status: string }>("/api/port-isolation", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, isolated }),
    }),
  portSecurity: () =>
    request<import("./types").PortSecurityProbe>("/api/port-security"),
  setPortLearning: (port: string, learning: boolean) =>
    request<{ status: string }>("/api/port-security/learning", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, learning }),
    }),
  setPortStaticMac: (port: string, mac: string, add: boolean) =>
    request<{ status: string }>("/api/port-security/fdb", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, mac, add }),
    }),
  storage: () =>
    request<import("./types").StorageProbe>("/api/storage"),
  setStorageService: (name: string, action: "enable" | "disable") =>
    request<{ status: string }>("/api/storage", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, action }),
    }),
  mountStorage: (req: { device: string; target: string; read_only: boolean }) =>
    request<import("./types").StorageProbe>("/api/storage/mount", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    }),
  unmountStorage: (target: string) =>
    request<import("./types").StorageProbe>("/api/storage/unmount", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target }),
    }),
  setStoragePaths: (service: string, paths: string[]) =>
    request<import("./types").StorageProbe>("/api/storage/paths", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ service, paths }),
    }),
  installStorageService: (name: string) =>
    request<{ job?: InstallJob; status?: string }>("/api/storage/install", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    }),
  disk: () =>
    request<import("./types").DiskSpaceProbe>("/api/disk"),
  cleanDisk: (id: string) =>
    request<import("./types").DiskSpaceProbe>("/api/disk/clean", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    }),
  macAcl: () =>
    request<import("./types").MACACLProbe>("/api/mac-acl"),
  setMacAcl: (port: string, mode: string, macs: string[], acceptLockout = false) =>
    request<{ status: string }>("/api/mac-acl", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port, mode, macs, accept_lockout: acceptLockout }),
    }),
  netpulse: () =>
    request<import("./types").NetPulseState>("/api/netpulse"),
  setNetPulse: (cfg: import("./types").NetPulseSet) =>
    request<import("./types").NetPulseState>("/api/netpulse", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  setNetPulseDiscovery: (enabled: boolean) =>
    request<import("./types").NetPulseState>("/api/netpulse/discovery", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  confirmNetPulse: (server: string) =>
    request<import("./types").NetPulseState>("/api/netpulse/discovery/confirm", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ server }),
    }),
  restartAgent: () => request<{ ok: boolean }>("/api/netpulse/agent/restart", { method: "POST" }),
  mqtt: () =>
    request<import("./types").MQTTInfo>("/api/mqtt"),
  setMqtt: (cfg: import("./types").MQTTSet) =>
    request<import("./types").MQTTInfo>("/api/mqtt", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  testMqtt: (cfg: import("./types").MQTTSet) =>
    request<{ ok: boolean; error?: string }>("/api/mqtt/test", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  tokens: () =>
    request<{ tokens: import("./types").TokenInfo[] }>("/api/tokens"),
  pairDevice: (name: string, role: string) =>
    request<import("./types").PairLink>("/api/pair", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, role }),
    }),
  deleteToken: (name: string) =>
    request<void>(`/api/tokens/${encodeURIComponent(name)}`, { method: "DELETE" }),
  mcp: () =>
    request<import("./types").MCPSettings>("/api/mcp"),
  setMcp: (cfg: import("./types").MCPSet) =>
    request<import("./types").MCPSettings>("/api/mcp", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  newMcpToken: () =>
    request<{ token: string }>("/api/mcp/token", { method: "POST" }),
  parental: () =>
    request<import("./types").ParentalProbe>("/api/parental"),
  setParental: (rule: import("./types").ParentalRule) =>
    request<import("./types").ParentalProbe>("/api/parental", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(rule),
    }),
  deleteParental: (mac: string) =>
    request<import("./types").ParentalProbe>(`/api/parental?mac=${encodeURIComponent(mac)}`, {
      method: "DELETE",
    }),
  quotas: () =>
    request<import("./types").QuotaProbe>("/api/quotas"),
  setQuota: (quota: import("./types").Quota) =>
    request<import("./types").QuotaProbe>("/api/quotas", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(quota),
    }),
  deleteQuota: (mac: string) =>
    request<import("./types").QuotaProbe>(`/api/quotas?mac=${encodeURIComponent(mac)}`, {
      method: "DELETE",
    }),
  pushConfigGet: () =>
    request<{ server_url: string; router_id: string; token: string }>("/api/push-config"),
  pushConfigSet: (server_url: string, router_id: string, token: string) =>
    request<{ status: string }>("/api/push-config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ server_url, router_id, token }),
    }),
  pushSnapshot: () =>
    request<{ ok: boolean; snapshot_id?: string; error?: string }>("/api/push-config/push", { method: "POST" }),
  lanServices: () =>
    request<import("./types").LanServicesProbe>("/api/lanservices"),
  discoverLanServices: () =>
    request<import("./types").LanDiscoveryResult>("/api/lanservices/discover", { method: "POST" }),
  upsertLanService: (svc: import("./types").LanService) =>
    request<import("./types").LanServicesProbe>("/api/lanservices", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(svc),
    }),
  deleteLanService: (id: string) =>
    request<void>(`/api/lanservices?id=${encodeURIComponent(id)}`, { method: "DELETE" }),

  // banIP (#351)
  banip: () =>
    request<import("./types").BanipProbe>("/api/banip"),
  banipAction: (action: string) =>
    request<import("./types").ModuleResult<import("./types").BanipProbe>>("/api/banip/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    }),
  banipSetCountries: (countries: string[]) =>
    request<import("./types").ModuleResult<import("./types").BanipProbe>>("/api/banip/countries", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ countries }),
    }),
  banipSetFeeds: (cfg: import("./types").BanipFeedsConfig) =>
    request<import("./types").ModuleResult<import("./types").BanipProbe>>("/api/banip/feeds", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    }),
  banipInstall: () =>
    request<import("./types").BanipProbe>("/api/banip/install", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  banipUninstall: () =>
    request<import("./types").BanipProbe>("/api/banip/uninstall", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  banipStatus: () =>
    request<import("./types").BanipStatus>("/api/banip/status"),
  banipDismissRamWarning: () =>
    request<import("./types").BanipProbe>("/api/banip/dismiss-ram-warning", { method: "POST" }),
  banipSearch: (ip: string) =>
    request<import("./types").BanipSearchResult>(`/api/banip/search?ip=${encodeURIComponent(ip)}`),
  banipList: (list: "allowlist" | "blocklist") =>
    request<{ entries: string[] }>(`/api/banip/${list}`),
  banipListAdd: (list: "allowlist" | "blocklist", entry: string) =>
    request<import("./types").ModuleResult<import("./types").BanipProbe>>(`/api/banip/${list}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ entry }),
    }),
  banipListRemove: (list: "allowlist" | "blocklist", entry: string) =>
    request<import("./types").ModuleResult<import("./types").BanipProbe>>(`/api/banip/${list}`, {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ entry }),
    }),

  // UPnP / NAT-PMP (#448)
  upnp: () =>
    request<import("./types").UpnpProbe>("/api/upnp"),
  upnpStatus: () =>
    request<import("./types").UpnpStatus>("/api/upnp/status"),
  upnpAction: (action: string) =>
    request<import("./types").ModuleResult<import("./types").UpnpProbe>>("/api/upnp/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    }),
  upnpInstall: () =>
    request<import("./types").UpnpProbe>("/api/upnp/install", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  upnpUninstall: () =>
    request<import("./types").UpnpProbe>("/api/upnp/uninstall", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true }),
    }),
  upnpRuleAdd: (rule: import("./types").UpnpRuleConfig) =>
    request<import("./types").ModuleResult<import("./types").UpnpProbe>>("/api/upnp/rule", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(rule),
    }),
  upnpRuleDelete: (section: string) =>
    request<import("./types").ModuleResult<import("./types").UpnpProbe>>("/api/upnp/rule", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ section }),
    }),

};

/** API pública: delega en `src/demo` cuando el modo demo está activo.
 *  El demo se importa de forma perezosa (dynamic import) para que las
 *  fixtures NO viajen en el bundle de producción embebido en el router. */
type DemoModule = typeof import("./demo");
let demoPromise: Promise<DemoModule> | undefined;
const loadDemo = () => (demoPromise ??= import("./demo"));

export const api = new Proxy(realApi, {
  get(target, prop) {
    const real = (target as Record<string | symbol, unknown>)[prop];
    if (typeof real !== "function") return real;
    return (...args: unknown[]) => {
      if (isDemo()) {
        return loadDemo().then((m) => {
          const demo = m.demoApi as unknown as Record<string | symbol, (...a: unknown[]) => unknown>;
          return demo[prop](...args);
        });
      }
      return (real as (...a: unknown[]) => unknown)(...args);
    };
  },
});
