import type * as T from "../types";
import type { api } from "../api";
import { fwdConflict } from "../lib/fwdConflict";
import { demoRestrictions } from "./restrictions";
import * as D from "./data";

/**
 * Modo demo §9: objeto con la MISMA interfaz que `api`. Los GET resuelven
 * con latencia simulada (150–400 ms); los writes devuelven ModuleResult tras
 * 800–1500 ms. Las series de tráfico evolucionan entre llamadas.
 */

const wait = (min: number, max: number) =>
  new Promise<void>((r) => setTimeout(r, min + Math.random() * (max - min)));

const get = async <V>(v: V): Promise<V> => { await wait(150, 400); return v; };
const write = async <V>(state: V): Promise<T.ModuleResult<V>> => {
  await wait(800, 1500);
  return { status: "applied", rolled_back: false, state };
};

// demoArm simula la ventana de confirmación del servidor (uhttpd, SSH) para
// que la demo enseñe el mismo diálogo keep/revert que el router.
const demoArm = <V,>(res: T.ModuleResult<V>, confirm?: boolean): T.ModuleResult<V> => {
  if (confirm) res.confirm = openDemoConfirm();
  return res;
};

// ── Estado mutable del escenario ──────────────────────────────────────────
// The pending-confirm window a change opens. The poller asks for it, so without
// keeping it here the rollback dialog would never show in the demo. A fresh id
// per window, like the server's: with a repeated one the panel thinks the
// dialog was already dismissed.
let demoConfirm: { id: string; expires: number } | undefined;
const openDemoConfirm = () => {
  const now = Date.now();
  demoConfirm = { id: `demo-${now}`, expires: Math.floor(now / 1000) + 120 };
  return demoConfirm;
};
const state = {
  clients: structuredClone(D.demoClients),
  // Tokens del demo: uno de ejemplo, viewer, para que la tarjeta no abra vacia.
  tokens: [{ name: "phone", role: "viewer", created: 1790000000 }] as { name: string; role: string; created: number }[],
  wireless: D.demoWireless,
  wifi: D.demoWifi,
  wifischedule: structuredClone(D.demoWifiSchedules),
  wifichan: structuredClone(D.demoWifiChan),
  wg: structuredClone(D.demoWg),
  ddns: { ...D.demoDdns },
  mdns: { ...D.demoMdns },
  sqm: { ...D.demoSqm },
  ovpn: structuredClone(D.demoOvpn),
  board: { ...D.demoBoard },
  ipv6: { ...D.demoIpv6 },
  guest: { ...D.demoGuest },
  captive: { ...D.demoCaptivePortal },
  iot: { ...D.demoIot },
  fwd: structuredClone(D.demoFwd),
  mwan: structuredClone(D.demoMultiWan),
  ts: { ...D.demoTailscale },
  lan: structuredClone(D.demoLan),
  dns: structuredClone(D.demoDns),
  packages: [...D.demoPackages],
  macAcl: structuredClone(D.demoMacAcl),
  optionalPkgs: structuredClone(D.demoOptionalPackages),
  drift: structuredClone(D.demoDriftClean),
  snapshots: [...D.demoSnapshots],
  vlans: structuredClone(D.demoVlans),
  vlanNetworks: [
    { vid: 1, name: "Casa", gateway: "192.168.8.1", netmask: "255.255.255.0", dhcp: true, dhcp_start: 100, dhcp_limit: 150, internet: true, ports: ["lan1", "lan2"], trunks: ["lan3"], managed: true },
    { vid: 20, name: "Invitados", gateway: "192.168.20.1", netmask: "255.255.255.0", dhcp: true, dhcp_start: 100, dhcp_limit: 100, internet: false, ports: ["lan4"], trunks: [], managed: true },
    { vid: 30, name: "", gateway: "", netmask: "", dhcp: false, dhcp_start: 0, dhcp_limit: 0, internet: false, ports: [], trunks: ["lan4"], managed: false, problem: "only tagged on the switch, no network" },
  ],
  lag: structuredClone(D.demoLag),
  portRoles: structuredClone(D.demoPortRoles),
  firewall: structuredClone(D.demoFirewall),
  nlbwmon: { ...D.demoNlbwmon },
  banip: structuredClone(D.demoBanip),
  upnp: structuredClone(D.demoUpnp),
  offload: { ...D.demoOffload },
  mode: { ...D.demoMode },
  time: { ...D.demoTime },
  webdav: { ...D.demoWebDAV },
  dmz: { ...D.demoDmz },
  igmp: { ...D.demoIgmp },
  access: structuredClone(D.demoAccess),
  remote: { ...D.demoRemoteAccess },
  storage: structuredClone(D.demoStorage),
  disk: structuredClone(D.demoDisk),
  // Línea declarada y última medida del test de velocidad (#919). Los números
  // son plausibles y llevan su hora: el escenario nunca enseña una cifra sin
  // fecha.
  speedtest: {
    config: { enabled: true, interval_hours: 24, provider: "cloudflare", isp: "Movistar", down_mbps: 600, up_mbps: 600 },
    result: {
      state: "done", down_mbps: 587.4, up_mbps: 601.2, ping_ms: 11.8,
      server: "speed.cloudflare.com", origin: "scheduled",
      started_at: Math.floor(Date.now() / 1000) - 7200,
      finished_at: Math.floor(Date.now() / 1000) - 7180,
    } as T.SpeedTestResult,
    runningSince: 0,
  },
  fleet: structuredClone(D.demoFleet),
  discoveredFleet: structuredClone(D.demoDiscoveredFleet),
  lanServices: structuredClone(D.demoLanServices),
  telegram: { ...D.demoTelegram },
  ntfy: { ...D.demoNtfy },
  netpulse: {
    enabled: true,
    configured: true,
    server: "https://netpulse.example.com",
    slug: "garcia-gw",
    interval: "30s",
  },
  netpulseSearch: true,
  mqtt: {
    enabled: true,
    host: "broker.example.com",
    port: 1883,
    user: "netgrip",
    node_id: "garcia-gw",
    interval: 60,
    tls: false,
    tls_insecure: false,
  },
  mcp: {
    enabled: true,
    token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    rate_per_min: 60,
  },
  parental: {
    rules: {
      "FA:22:9C:71:08:55": { mac: "FA:22:9C:71:08:55", enabled: true, days: [5, 6], start: "21:00", end: "07:00", paused: true },
      "9C:B6:D0:12:AB:77": { mac: "9C:B6:D0:12:AB:77", enabled: true, days: [0, 1, 2, 3, 4, 5, 6], start: "21:00", end: "07:00", paused: false },
    } as Record<string, T.ParentalRule>,
  },
  quota: structuredClone(D.demoQuotas),
  clientLimits: [] as T.ClientLimit[],
  portTemplates: [...D.demoPortTemplates],
  hasCert: true,
  panelHttps: false,
  panelCert: "panel" as "panel" | "router" | "custom",
  history: D.buildDemoHistory(),
  netifyd: { ...D.demoNetifyd },
};

// Estado previo de la tarjeta de acceso, para que la ventana keep/revert de
// la demo deshaga de verdad el cambio como hace el servidor.
let accessSnapshot: { web?: T.WebAccess; ssh?: T.SSHAccess } = {};

// ── Contadores de tráfico que evolucionan con ruido suave acotado ─────────
const rates: Record<string, { rx: number; tx: number }> = {
  "br-lan": { rx: 5.2e6, tx: 1.1e6 },
  eth0: { rx: 5.4e6, tx: 1.15e6 },
  wlan0: { rx: 2.1e6, tx: 0.4e6 },
  wlan1: { rx: 2.8e6, tx: 0.6e6 },
};
const counters: Record<string, { rx_bytes: number; tx_bytes: number }> = Object.fromEntries(
  Object.keys(rates).map((k) => [k, { rx_bytes: 38e9 * Math.random() + 5e9, tx_bytes: 6e9 }]),
);
let countersTs = Date.now();

function nextNetdev() {
  const ts = Date.now();
  const dt = Math.max(0.5, (ts - countersTs) / 1000);
  countersTs = ts;
  for (const [name, base] of Object.entries(rates)) {
    // ruido suave acotado ±35 % con deriva lenta
    const noise = 1 + 0.35 * Math.sin(ts / 7000 + name.length) * Math.random();
    counters[name].rx_bytes += base.rx * noise * dt;
    counters[name].tx_bytes += base.tx * (2 - noise) * dt;
  }
  return {
    ts,
    counters: Object.entries(counters).map(([name, c]) => ({
      name, rx_bytes: Math.round(c.rx_bytes), tx_bytes: Math.round(c.tx_bytes),
    })),
  };
}

let clientsTs = Date.now();
const DEMO_BANDS = ["2g", "5g"];
function nextClients() {
  const ts = Date.now();
  const dt = Math.max(0.5, (ts - clientsTs) / 1000);
  clientsTs = ts;
  for (const c of state.clients) {
    const factor = c.type === "cable" ? 2.2 : c.type === "wifi5" ? 1.4 : 0.15;
    const noise = 1 + 0.5 * Math.sin(ts / 9000 + c.mac.length) * Math.random();
    c.rx_bytes += Math.round(6e5 * factor * noise * dt);
    c.tx_bytes += Math.round(1.2e5 * factor * (2 - noise) * dt);
    const rule = state.parental.rules[c.mac];
    c.parental_blocked = !!rule?.paused;
    c.parental_next = rule && !rule.paused ? rule.start : undefined;
    const q = state.quota.quotas[c.mac];
    const u = q ? state.quota.usage[c.mac] : undefined;
    if (q && u) {
      c.quota_used = u.used;
      c.quota_limit = u.limit;
      c.quota_remaining = u.remaining;
      c.quota_period = q.period;
      c.quota_throttled = u.throttled;
      c.quota_exceeded = u.exceeded;
    } else {
      delete c.quota_used;
      delete c.quota_limit;
      delete c.quota_remaining;
      delete c.quota_period;
      delete c.quota_throttled;
      delete c.quota_exceeded;
    }
  }
  return { ts, clients: state.clients, bands: DEMO_BANDS };
}

/** Foto del endpoint /api/speedtest en el escenario: un test lanzado a mano
 *  tarda ~3 s en dar cifras nuevas, y mientras tanto se anuncia la fase. */
function speedTestProbe(): T.SpeedTestProbe {
  const st = state.speedtest;
  const running = st.runningSince > 0 && Date.now() - st.runningSince < 3000;
  if (st.runningSince > 0 && !running) {
    st.runningSince = 0;
    st.result = {
      state: "done", down_mbps: 592.3, up_mbps: 598.1, ping_ms: 10.9,
      server: "speed.cloudflare.com", origin: "manual",
      started_at: Math.floor(Date.now() / 1000) - 12,
      finished_at: Math.floor(Date.now() / 1000),
    };
  }
  const cfg = st.config;
  const next = Math.floor(Date.now() / 1000) + cfg.interval_hours * 3600;
  // En AP no hay WAN que medir: el escenario sigue al modo del equipo, igual
  // que el backend.
  const applicable = state.mode.mode !== "ap";
  // Historial de ejemplo para la gráfica: una serie con bajada/subida realistas.
  const history: T.SpeedTestResult[] = Array.from({ length: 8 }, (_, i) => {
    const daysAgo = 7 - i;
    const t = Math.floor(Date.now() / 1000) - daysAgo * 86400;
    const down = 540 + Math.round(Math.sin(i) * 45) + i * 6;
    const up = 560 + Math.round(Math.cos(i) * 30);
    return { state: "done", down_mbps: down, up_mbps: up, ping_ms: 9 + (i % 4), server: "speed.cloudflare.com", origin: "scheduled", started_at: t - 15, finished_at: t };
  });
  return {
    ...st.result,
    state: running ? "running" : st.result.state,
    phase: running ? "download" : undefined,
    config: cfg,
    running,
    applicable,
    next_run: cfg.enabled && applicable ? next : undefined,
    data_usage_mb: 1038,
    history,
  };
}

let demoRepeaterOn = true;
let demoUplinks: T.RepeaterUplink[] = [
  { section: "ng_hotel", ssid: "Hotel Guest", radio: "radio0", enabled: true, has_key: true, linked: true, failed: false, random_mac: false },
  { section: "ng_cafe", ssid: "Cafe", radio: "radio0", enabled: false, has_key: true, linked: true, failed: true, random_mac: false },
  { section: "ng_airport", ssid: "Airport", radio: "radio0", enabled: true, has_key: false, linked: false, failed: false, random_mac: false },
];
function demoRepeater(): T.RepeaterProbe {
  const active = demoRepeaterOn ? demoUplinks.find((u) => u.enabled && u.linked) : undefined;
  return {
    installed: true, enabled: demoRepeaterOn, running: demoRepeaterOn, captive: true, proactive: false,
    iface: "trm_wwan", setup_done: true, radios: ["radio0", "radio1"], uplinks: demoUplinks,
    ...(demoRepeaterOn ? { state: active ? "connected" : "waiting" } : {}),
    ...(active ? { active: active.section } : {}),
  };
}

let demoVpnOut = { configured: true, enabled: true, openUntil: 0, direct: [] as string[] };
let remoteTunnel: T.RemoteTunnelProbe = {
  installed: true, enabled: false, server: "", port: 7000, token_set: false, url: "", state: "off",
};
function demoVpnOutProbe(): T.VPNOutProbe {
  const { configured, enabled, openUntil, direct } = demoVpnOut;
  const zones = ["guest", "lan"].map((name) => ({ name, networks: [name], direct: direct.includes(name) }));
  const now = Math.floor(Date.now() / 1000);
  return {
    installed: true, configured, enabled, connected: enabled, ipv6: false, outside: [],
    zones, networks: zones.filter((z) => !z.direct).map((z) => z.name), filter_paused: enabled && direct.length === 0, rx_bytes: enabled ? 734003200 : 0, tx_bytes: enabled ? 52428800 : 0,
    ...(configured ? { endpoint: "vpn.example.com:51820", address: "10.2.0.2/32", dns: "10.2.0.1" } : {}),
    ...(enabled ? { handshake: now - 40 } : {}),
    ...(enabled && openUntil > now ? { open_until: openUntil } : {}),
  };
}
function demoVpnOutSet(change: Partial<typeof demoVpnOut>): Promise<T.ModuleResult<T.VPNOutProbe>> {
  demoVpnOut = { ...demoVpnOut, ...change };
  return Promise.resolve({ status: "applied", rolled_back: false, state: demoVpnOutProbe() });
}

let demoLedsOff = false;
function demoLeds(): T.LEDEditProbe {
  const leds: T.DeviceLED[] = [
    { section: "led_wan_port_link", name: "WAN-PORT-LINK", sysfs: "90000.mdio-1:18:green:wan", trigger: "netdev", dev: "wan", default_on: true, brightness: 1, on: true },
    { section: "led_lan1_port_link", name: "LAN1-PORT-LINK", sysfs: "90000.mdio-1:03:green:lan", trigger: "netdev", dev: "lan1", default_on: true, brightness: 1, on: true },
    { section: "blue:_1", name: "blue:_1", sysfs: "blue:_1", trigger: "default-on", default_on: true, brightness: 1, on: true },
    { section: "yellow:_1", name: "yellow:_1", sysfs: "yellow:_1", trigger: "none", default_on: false, brightness: 0, on: false },
    { section: "white:_1", name: "white:_1", sysfs: "white:_1", trigger: "timer", default_on: true, brightness: 1, on: true },
    { section: "red:_power", name: "red:power", sysfs: "red:power", trigger: "heartbeat", default_on: true, brightness: 1, on: true },
  ];
  return {
    applicable: true,
    leds: demoLedsOff ? leds.map((l) => ({ ...l, trigger: "none", default_on: false, brightness: 0, on: false })) : leds,
    triggers: { "blue:_1": ["none", "timer", "heartbeat", "default-on", "netdev"], "yellow:_1": ["none", "timer", "heartbeat", "default-on", "netdev"], "white:_1": ["none", "timer", "heartbeat", "default-on"], "red:_power": ["none", "timer", "heartbeat", "default-on"] },
    devices: ["lan1", "lan2", "wan", "br-lan"],
    all_off: demoLedsOff,
  };
}

export const demoApi: typeof api = {
  // sesión
  login: async () => { await wait(400, 800); },
  logout: async () => { await wait(100, 200); },
  me: () => get(undefined as void),
  snmp: () => get({ installed: true, running: true, enabled: true, managed: true, location: "Rack 1", contact: "admin@example.com", listen: "UDP:161", community_ro: "monitors" }),
  wizardState: () => get(D.demoWizard),
  wizardSetup: () => get(D.demoWizardSetup),
  installWizardSetup: async () => { await wait(800, 1500); return { job: { phase: "done", total: 1, done: 1, installed: ["ethtool-full"] } }; },
  wizardComplete: async () => { await wait(400, 800); return { status: "ok" }; },
  wizardReset: async () => { await wait(400, 800); return { ...D.demoWizard, completed: false }; },
  setSnmp: async () => { await wait(400, 800); return { status: "applied", rolled_back: false, state: { installed: true, running: true, enabled: true, managed: true, location: "Rack 1", contact: "admin@example.com", listen: "UDP:161", community_ro: "monitors" } }; },

  // núcleo
  board: () => get(state.board),
  setDisplayName: async (displayName: string) => {
    await wait(400, 800);
    const name = displayName.trim();
    state.board.display_name = name || state.board.hostname;
    state.board.display_name_custom = name !== "";
    return { display_name: state.board.display_name, display_name_custom: state.board.display_name_custom };
  },
  system: () => get(D.demoSystem),
  wan: () => get(D.demoWan),
  wanConfig: async () => ({ iface: "wan", proto: "dhcp", device: "wan", mtu: "1500" }),
  checkPublicIp: async () => {
    await wait(600, 1200);
    // Demo: a public uplink the internet agrees with, so the exposure banner
    // stays out of the way. Setting state.wan.ipv4 to a private or CGNAT
    // address in the console makes it appear, classified by kind.
    const wan = D.demoWan.ipv4[0] ?? "";
    const pub = wan.startsWith("100.") || wan.startsWith("192.168.") ? "203.0.113.45" : wan;
    const kind = wan.startsWith("100.") ? "cgnat" : wan.startsWith("192.168.") || wan.startsWith("10.") ? "private" : "public";
    return {
      ip: pub, iface: "wan", source: "api.ipify.org", checked_at: Math.floor(Date.now() / 1000),
      exposure: {
        kind,
        address: wan,
        public_address: pub,
        mismatch: wan !== pub,
        inbound_blocked: kind === "cgnat" || kind === "private",
        ipv4_ddns_useless: kind !== "public" || wan !== pub,
      },
    };
  },
  // The demo plans against the demo config, so the review dialog shows the
  // fields that actually differ from `wanConfig` above instead of a canned
  // list that contradicts the form the visitor just filled in.
  planWanConfig: async (cfg) => {
    await wait(200, 400);
    const current: Record<string, string> = { proto: "dhcp", device: "wan", mtu: "1500" };
    const typed = cfg as unknown as Record<string, string | undefined>;
    const changes: T.UCIChange[] = ["proto", "device", "mtu", "ipaddr", "netmask", "gateway", "dns", "username", "vlanid"]
      .flatMap((option) => {
        const staged = typed[option] ?? "";
        const value = current[option] ?? "";
        if (staged === value) return [];
        const base = { config: "network", section: "wan", option, section_type: "interface" };
        return [staged
          ? { ...base, action: "set" as const, staged, current: value }
          : { ...base, action: "delete" as const, current: value }];
      });
    if (cfg.password) {
      changes.push({
        config: "network", section: "wan", option: "password", section_type: "interface",
        action: "set", staged: "", current: "", secret: true,
      });
    }
    return { iface: "wan", changes, reload: ["network"] };
  },
  setWanConfig: async (cfg) => { await wait(300, 600); return cfg; },
  wireless: () => get(state.wireless),
  leases: () => get(D.demoLeases),
  clients: async () => { await wait(150, 400); return nextClients(); },
  clientRestrictions: (mac, at) => get(demoRestrictions(
    state.clients.find((c) => c.mac === mac), at, state.parental.rules[mac],
    state.quota.quotas[mac], state.quota.usage[mac], state.clientLimits.find((l) => l.mac === mac),
  )),
  blockedClients: async () => {
    await wait(80, 200);
    const blocked = state.clients
      .filter((c) => c.blocked || (c.blocked_on?.length ?? 0) > 0)
      .map((c): import("../types").BlockedClient => ({
        mac: c.mac,
        type: c.type === "cable" ? "cable" : "wifi",
        bands: c.blocked_on,
        blocked_everywhere: !!c.blocked,
      }));
    return { blocked, ts: Date.now() };
  },
  reserveClient: async (mac, _ip, reserved) => {
    await wait(800, 1200);
    const c = state.clients.find((x) => x.mac === mac);
    if (c) c.reserved = reserved;
    return { status: "ok" };
  },
  blockClient: async (mac, _type, blocked, band) => {
    await wait(800, 1200);
    const c = state.clients.find((x) => x.mac === mac);
    if (!c) return { status: "ok" };
    if (band) {
      const on = new Set(c.blocked_on ?? []);
      if (blocked) on.add(band); else on.delete(band);
      const list = [...on].sort();
      c.blocked_on = list.length ? list : undefined;
      c.blocked = DEMO_BANDS.every((b) => on.has(b));
    } else {
      c.blocked = blocked;
      c.blocked_on = blocked ? [...DEMO_BANDS] : undefined;
    }
    return { status: "ok" };
  },
  clientMeta: async () => {
    await wait(100, 250);
    const meta: Record<string, { name: string; device_type: string }> = {};
    for (const c of state.clients) if (c.device_type) meta[c.mac] = { name: "", device_type: c.device_type };
    return { meta };
  },
  setClientMeta: async (mac, name, device_type) => {
    await wait(500, 900);
    const c = state.clients.find((x) => x.mac === mac);
    if (c) { if (name) c.name = name; c.device_type = device_type; }
    return { meta: { [mac]: { name, device_type } } };
  },
  kickClient: async () => { await wait(400, 900); return { status: "kicked" }; },
  wakeOnLan: async () => { await wait(400, 900); return { status: "ok" }; },
  netdev: async () => { await wait(150, 400); return nextNetdev(); },
  history: (window?: string) => {
    // 7d y 30d en el demo: se pliegan igual que el anillo grueso del router,
    // para que se puedan ver las ventanas largas sin un equipo delante.
    const step = window === "7d" ? 3600 : window === "30d" ? 6 * 3600 : 0;
    const entries = step > 0 ? D.foldDemoHistory(state.history, step) : state.history;
    const cap = window === "7d" ? 168 : window === "30d" ? 120 : entries.length;
    return get({ entries: entries.slice(-cap), window: window ?? "24h", step_seconds: step || 300 });
  },
  dmz: () => get(state.dmz),
  setDMZ: async (host) => {
    state.dmz = { ...state.dmz, enabled: host !== "", host };
    return write({ ...state.dmz });
  },
  mode: () => get(state.mode),
  // La demo no puede cambiar de modo de verdad (reiniciaría la red del
  // dispositivo desde el que se mira), así que responde como si el router
  // hubiera aceptado y terminado al instante.
  modeApply: async (target: "router" | "ap") => {
    state.mode = { ...state.mode, mode: target };
    return { running: false, target, status: "applied" as const };
  },
  modeApplyState: async () => ({ running: false, status: "applied" as const }),
  time: () => get(state.time),
  setTime: async (patch) => {
    if (patch.zone !== undefined) {
      state.time.zone = patch.zone;
    }
    if (patch.ntp_server !== undefined) state.time.ntp_server = patch.ntp_server;
    state.time.local_time = new Date().toISOString();
    return write({ ...state.time });
  },
  setMode: async (target) => { state.mode.mode = target; return write({ ...state.mode }); },

  // servicios
  repeaterScan: () => get({ scan: [
    { ssid: "Hotel Guest", bssid: "aa:bb:cc:dd:ee:ff", channel: 6, quality: 72, encrypted: true, radio: "radio0", encryption: "psk2" },
    { ssid: "Hotel Guest", bssid: "aa:bb:cc:dd:ee:02", channel: 11, quality: 60, encrypted: false, radio: "radio0", encryption: "none" },
    { ssid: "Office", bssid: "aa:bb:cc:dd:ee:01", channel: 40, quality: 55, encrypted: true, radio: "radio1", encryption: "wpa-eap" },
    { ssid: "", bssid: "11:22:33:44:55:66", channel: 36, quality: 40, hidden: true, encrypted: false, radio: "radio1", encryption: "none" },
  ] }),
  repeater: () => get(demoRepeater()),
  vpnOut: () => get(demoVpnOutProbe()),
  importVpnOut: () => demoVpnOutSet({ configured: true }),
  deleteVpnOut: () => demoVpnOutSet({ configured: false, direct: [] }),
  setVpnOutEnabled: (enabled) => demoVpnOutSet({ enabled, openUntil: 0 }),
  setVpnOutDirect: (direct) => demoVpnOutSet({ direct, openUntil: 0 }),
  openVpnOut: (open) => demoVpnOutSet({ openUntil: open ? Math.floor(Date.now() / 1000) + 300 : 0 }),
  setRepeaterUplink: async (n) => {
    const section = `ng_${n.ssid.toLowerCase()}`;
    demoUplinks = [...demoUplinks.filter((u) => u.section !== section),
      { section, ssid: n.ssid, radio: n.radio, enabled: true, has_key: n.key !== "", linked: true, failed: false, random_mac: n.random_mac }];
    return { status: "applied", rolled_back: false, state: demoRepeater() };
  },
  setRepeaterEnabled: async (enabled) => {
    demoRepeaterOn = enabled;
    return { status: "applied", rolled_back: false, state: demoRepeater() };
  },
  repeaterUplinkDelete: async (section) => {
    demoUplinks = demoUplinks.filter((u) => u.section !== section);
    return { status: "applied", rolled_back: false, state: demoRepeater() };
  },
  setRepeaterUplinkEnabled: async (section, enabled) => {
    demoUplinks = demoUplinks.map((u) => (u.section === section ? { ...u, enabled, failed: false } : u));
    return { status: "applied", rolled_back: false, state: demoRepeater() };
  },
  fan: () => get({ available: true, chip: "pwmfan", chip_path: "/sys/class/hwmon/hwmon2", mode: "auto", curve: { low: 55, high: 70, low_pwm: 64, mid_pwm: 160, high_pwm: 255, crit: 85 }, pwm: 128, enable: 2, temp_c: 58 }),
  setFan: async (mode: string) => ({ status: "applied", rolled_back: false, state: { available: true, chip: "pwmfan", chip_path: "/sys/class/hwmon/hwmon2", mode, curve: { low: 55, high: 70, low_pwm: 64, mid_pwm: 160, high_pwm: 255, crit: 85 }, pwm: 128, enable: 1, temp_c: 58 } }),
  thermal: () => get({ zones: [{ name: "cpu-thermal", temp_c: 58, trips: [{ type: "passive", temp_c: 85 }, { type: "critical", temp_c: 110 }] }], chips: [{ name: "pwmfan", path: "/sys/class/hwmon/hwmon2", temps: [{ label: "SoC", temp_c: 58, crit_c: 110 }], fan: { rpm: 3115, pwm: 128, pwm_max: 255, enable: 2, fault: false, state: "ok" } }], cooling: [{ name: "pwm-fan", state: 1, max_state: 4 }] }),
  wwan: () => get({ interfaces: [{ name: "usb0", driver: "rndis_host", proto: "dhcp", modem: false, up: true, managed: false }], control_devices: ["/dev/cdc-wdm0"], qmi: true, mbim: true, ppp: true, serials: ["/dev/ttyUSB0"] }),
  wwanCreate: async () => ({ status: "applied", rolled_back: false, state: { interfaces: [{ name: "usb0", driver: "rndis_host", proto: "dhcp", modem: false, up: true, section: "wanusb", managed: true }], qmi: true, mbim: true, ppp: true } }),
  wwanModem: async () => ({ status: "applied", rolled_back: false, state: { interfaces: [{ name: "wwan0", driver: "qmi_wwan", proto: "qmi", modem: true, up: true, section: "wwanqmi", managed: true }], qmi: true, mbim: true, ppp: true, control_devices: ["/dev/cdc-wdm0"], serials: ["/dev/ttyUSB0"] } }),
  wwanDelete: async () => ({ status: "applied", rolled_back: false, state: { interfaces: [], qmi: true, mbim: true, ppp: true } }),
  capabilities: () => get({ pm: "apk", binaries: { ttyd: true, uqmi: false, umbim: false, comgt: false, snmpwalk: true, snmpset: true, iw: true, iwinfo: true, wg: false, openvpn: false, tc: true, apk: true }, files: { "/etc/config/acme": false, "/sys/class/hwmon": true, "/sys/class/thermal": true }, features: { hwmon_pwm: false, thermal: true } }),
  // The demo router has nothing staged by another session, so the banner
  // stays out of the way.
  uciChanges: async () => ({ changes: [], configs: [] }),
  tls: () => get({ active: { present: true, source: "panel", path: "/etc/netgrip/ssl/cert.pem", subject: "CN=netgrip", issuer: "CN=netgrip", dns_names: ["netgrip.lan"], not_after: Math.floor(Date.now() / 1000) + 365 * 86400, days_left: 365, self_signed: true, trusted: false, trust_error: "x509: certificate signed by unknown authority", fingerprint: "AA:BB:CC" }, panel: { present: true, source: "panel", self_signed: true, trusted: false }, acme_available: false }),
  acme: () => get({ installed: true, service_enabled: true, email: "ops@example.org", certificates: [{ section: "netgrip", domains: ["panel.example.org"], enabled: true, validation: "webroot", staging: false, present: false, trusted: false, panel_uses: false }], log: ["daemon.err acme-acmesh: Fetching http://panel.example.org/.well-known/acme-challenge/xyz: Connection refused"] }),
  acmeIssue: async () => ({ status: "applied", rolled_back: false, state: { installed: true, service_enabled: true, email: "ops@example.org", certificates: [] } }),
  acmeRenew: async () => ({ status: "applied", rolled_back: false, state: { installed: true, service_enabled: true, email: "ops@example.org", certificates: [] } }),
  acmeAdopt: async () => ({ status: "applied", rolled_back: false, state: { installed: true, service_enabled: true, email: "ops@example.org", certificates: [] } }),
  importTLS: async () => ({ status: "applied", state: { present: true, source: "panel", self_signed: false, trusted: true, days_left: 90 } }),
  exportTLS: async () => ({ cert: "-----BEGIN CERTIFICATE-----", key: "-----BEGIN PRIVATE KEY-----" }),
  terminal: () => get({ available: true, running: false, packaged: { present: false, enabled: false, running: false } }),
  setTerminal: async (enabled: boolean) => ({ status: "applied", state: { available: true, running: enabled, packaged: { present: false, enabled: false, running: false } } }),
  ipv6Passthrough: () => get({ available: true, enabled: false, upstream: "wan6", prefix: "2001:db8:1234:5600::/56" }),
  setIPv6Passthrough: async (enabled: boolean) => {
    demoPassthrough.enabled = enabled;
    return { status: "applied", rolled_back: false, state: demoPassthrough };
  },
  ipv6: () => get(state.ipv6),
  setWebDAV: async (cfg) => {
    state.webdav = {
      ...state.webdav,
      installed: true,
      running: true,
      enabled: true,
      user: cfg.user,
      port: cfg.port,
      read_only: cfg.read_only,
      paths: cfg.paths,
    };
    return write({ ...state.webdav });
  },
  webdavPassword: async () => {
    await wait(150, 400);
    return { password: "k7Qm2xRtb9Wz" };
  },
  setIpv6: async (enabled) => {
    await wait(800, 1500);
    state.ipv6.state = enabled ? "enabled" : "disabled";
    return { status: "applied" as const, rolled_back: false, state: { ...state.ipv6 } };
  },
  wireguard: () => get(state.wg),
  setWireguard: async (action) => {
    state.wg.active = state.wg.running = action === "enable";
    return write(state.wg);
  },
  addWgPeer: async (name, publicKey, admin, routing) => {
    state.wg.peers.push({ section: `peer_${state.wg.peers.length}`, name, public_key: publicKey, allowed_ips: [], admin, routing: routing ?? "split" });
    return write(state.wg);
  },
  setWgPeerRouting: async (publicKey, routing) => {
    const peer = state.wg.peers.find((p) => p.public_key === publicKey);
    if (peer) peer.routing = routing;
    return write(state.wg);
  },
  setWgEndpoint: async (endpoint) => {
    state.wg.endpoint = endpoint;
    return state.wg;
  },
  addWgPeerQr: async (name, admin) => {
    await wait(800, 1500);
    state.wg.peers.push({ section: `peer_${state.wg.peers.length}`, name, public_key: "DEMO" + "x".repeat(39) + "=", allowed_ips: [], admin });
    return { config: "[Interface]\nPrivateKey = <demo>\nAddress = 10.9.0.9/32\n\n[Peer]\nPublicKey = " + state.wg.public_key + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = casa.duckdns.org:51820\n", state: state.wg };
  },
  deleteWgPeer: async (publicKey) => {
    state.wg.peers = state.wg.peers.filter((p) => p.public_key !== publicKey);
    return write(state.wg);
  },
  wgPeerConfig: async (publicKey) => {
    await wait(500, 900);
    const peer = state.wg.peers.find((p) => p.public_key === publicKey);
    if (!peer || publicKey.startsWith("DEMO")) throw new Error("no stored private key");
    return {
      config:
        "[Interface]\nPrivateKey = <demo>\nAddress = " + (peer.allowed_ips[0] ?? "10.9.0.9/32") +
        "\nDNS = " + state.wg.address.split("/")[0] +
        "\nListenPort = 51820\n\n[Peer]\nPublicKey = " + state.wg.public_key +
        "\nAllowedIPs = 0.0.0.0/0\nEndpoint = casa.duckdns.org:51820\nPersistentKeepalive = 25\n",
    };
  },
  wgRenamePeer: async (publicKey, name) => {
    await wait(700, 1200);
    const peer = state.wg.peers.find((p) => p.public_key === publicKey);
    if (peer) peer.name = name;
    return write(state.wg);
  },
  wgRotatePeer: async (publicKey) => {
    await wait(900, 1500);
    const peer = state.wg.peers.find((p) => p.public_key === publicKey);
    if (peer) peer.public_key = "ROT" + "y".repeat(39) + "=";
    return {
      config: "[Interface]\nPrivateKey = <demo-nueva>\nAddress = 10.9.0.9/32\n\n[Peer]\nPublicKey = " + state.wg.public_key + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = casa.duckdns.org:51820\n",
      state: state.wg,
    };
  },
  ddns: () => get(state.ddns),
  setDdns: async (cfg) => {
    await wait(800, 1500);
    const existing = state.ddns.entries.find((e) => e.domain === cfg.domain);
    if (existing) {
      existing.enabled = cfg.enabled;
      if (cfg.service_name) existing.service_name = cfg.service_name;
      if (cfg.domain) existing.domain = cfg.domain;
      if (cfg.lookup_host !== undefined) existing.lookup_host = cfg.lookup_host;
      if (cfg.username !== undefined) existing.username = cfg.username;
      if (cfg.use_ipv6 !== undefined) existing.use_ipv6 = cfg.use_ipv6;
      existing.running = cfg.enabled;
    } else if (cfg.enabled && cfg.domain) {
      const useIPv6 = !!cfg.use_ipv6;
      state.ddns.entries.push({
        section: cfg.domain.replace(/[^a-zA-Z0-9]+/g, "_").replace(/^_+|_+$/g, "").replace(/^[0-9]/, "d$&") || "d",
        enabled: true,
        running: true,
        service_name: cfg.service_name || "duckdns.org",
        domain: cfg.domain,
        lookup_host: cfg.lookup_host || "",
        username: cfg.username || "",
        use_ipv6: useIPv6,
        registered_ip: useIPv6 ? (state.ddns.wan_ipv6 ?? "") : (D.demoWan.ipv4[0] || ""),
        last_update: new Date().toISOString(),
      });
    }
    return { status: "applied" as const, rolled_back: false, state: state.ddns };
  },
  updateDdns: async (section, cfg) => {
    state.ddns.entries = state.ddns.entries.map((e) =>
      e.section === section ? { ...e, ...cfg, domain: cfg.domain ?? e.domain, use_ipv6: cfg.use_ipv6 ?? e.use_ipv6 } : e);
    return write(state.ddns);
  },
  deleteDdns: async (section) => {
    await wait(800, 1500);
    state.ddns.entries = state.ddns.entries.filter((e) => e.section !== section);
    return { status: "applied" as const, rolled_back: false, state: state.ddns };
  },
  forceDdns: async (section) => {
    await wait(800, 1500);
    const e = state.ddns.entries.find((x) => x.section === section);
    if (e) {
      e.registered_ip = e.use_ipv6 ? (state.ddns.wan_ipv6 ?? "") : (state.ddns.wan_ip ?? "");
      e.last_update = new Date().toISOString();
    }
    return { status: "applied" as const, rolled_back: false, state: state.ddns };
  },
  mdns: () => get(state.mdns),
  setMdns: async (enabled) => {
    state.mdns.enabled = state.mdns.running = enabled;
    return write(state.mdns);
  },
  sqm: () => get(state.sqm),
  setSqm: async (cfg) => {
    await wait(800, 1500);
    // §9.1: 10 % de rollbacks simulados en SQM para fotografiar el ActionBanner
    if (Math.random() < 0.1) {
      return { status: "rolled_back" as const, rolled_back: true, state: state.sqm, error: "rtnetlink: file exists (cake no pudo recrearse en wan)" };
    }
    state.sqm.active = state.sqm.running = cfg.enabled;
    if (cfg.download) state.sqm.download = cfg.download;
    if (cfg.upload) state.sqm.upload = cfg.upload;
    if (cfg.profile) state.sqm.profile = cfg.profile;
    return { status: "applied" as const, rolled_back: false, state: state.sqm };
  },
  openvpn: () => get(state.ovpn),
  setOpenvpn: async (action) => {
    state.ovpn.active = state.ovpn.running = action === "enable";
    return write(state.ovpn);
  },
  addOvpnClient: async (name) => {
    await wait(800, 1500);
    state.ovpn.clients.push({ name, not_after: Math.floor(Date.now() / 1000) + 3650 * 86400 });
    return { config: "# demo .ovpn para " + name + "\nclient\ndev tun\nproto udp\nremote casa.duckdns.org 1194\n", state: state.ovpn };
  },
  deleteOvpnClient: async (name) => {
    await wait(800, 1500);
    state.ovpn.clients = state.ovpn.clients.filter((c) => c.name !== name);
    return { state: state.ovpn };
  },
  setOvpnPublicHost: async (host) => {
    await wait(400, 900);
    state.ovpn.public_host = host.trim();
    return { ...state.ovpn };
  },
  tailscale: () => get(state.ts),
  setTailscale: async (enabled) => {
    state.ts.running = enabled;
    state.ts.state = enabled ? "connected" : "stopped";
    return write(state.ts);
  },
  setTailscaleServer: async (login_server, auth_key, lan_access) => {
    state.ts = {
      installed: true,
      running: true,
      state: auth_key ? "Running" : "NeedsLogin",
      ips: auth_key ? ["100.64.0.3"] : [],
      auth_url: auth_key ? undefined : `${login_server || "https://login.tailscale.com"}/register/demo`,
      login_server: login_server || undefined,
      lan_access: lan_access || state.ts.lan_access,
    };
    return write(state.ts);
  },
  guestwifi: () => get(state.guest),
  ledsEdit: () => get(demoLeds()),
  setLeds: async (body: { patches: Array<Record<string, unknown>>; off?: boolean }) => {
    await wait(300, 700);
    if (typeof body.off === "boolean") demoLedsOff = body.off;
    return { status: "applied" as const, rolled_back: false, state: demoLeds() };
  },
  addLed: async () => ({ applicable: true, leds: [
    { section: "led_new", name: "nueva", sysfs: "white:_1", trigger: "none", default_on: true, brightness: 1, on: true },
  ], triggers: {}, devices: ["lan1", "wan"], all_off: demoLedsOff }),
  deleteLed: async () => ({ applicable: true, leds: [], triggers: {}, devices: ["lan1", "wan"], all_off: demoLedsOff }),
  mesh: () => get({
    applicable: true,
    supported: true,
    enabled: true,
    mesh_id: "casa-mesh",
    radios: ["radio0", "radio1", "radio2"],
    interfaces: [
      { ifname: "phy1-mesh0", mesh_id: "casa-mesh", links: [
        { mac: "AA:BB:CC:00:11:22", inactive_ms: 0, signal: -52, rx_rate: 13000, tx_rate: 13000 },
        { mac: "AA:BB:CC:00:33:44", inactive_ms: 0, signal: -67, rx_rate: 8660, tx_rate: 7800 },
      ] },
    ],
    nodes: 2,
    note: "",
  }),
  setMesh: async (cfg: { enabled: boolean; radio: string; mesh_id: string; key?: string; network?: string }) => {
    await wait(300, 700);
    return {
      status: "applied" as const,
      rolled_back: false,
      state: {
        applicable: true, supported: true, enabled: cfg.enabled, mesh_id: cfg.mesh_id,
        radios: ["radio0", "radio1", "radio2"],
        interfaces: cfg.enabled
          ? [{ ifname: "phy1-mesh0", mesh_id: cfg.mesh_id, links: [
              { mac: "AA:BB:CC:00:11:22", inactive_ms: 0, signal: -52, rx_rate: 13000, tx_rate: 13000 },
            ] }]
          : [],
        nodes: cfg.enabled ? 1 : 0,
        note: "",
      },
    };
  },
  setGuestwifi: async (cfg) => {
    state.guest.active = cfg.enabled;
    if (cfg.ssid) state.guest.ssid = cfg.ssid;
    return write(state.guest);
  },
  captiveportal: () => get(state.captive),
  setCaptiveportal: async (cfg) => {
    state.captive.active = cfg.enabled;
    state.captive.running = cfg.enabled;
    if (cfg.title !== undefined) state.captive.title = cfg.title;
    if (cfg.message !== undefined) state.captive.message = cfg.message;
    // Like the router: an empty code or page keeps the stored one, also when
    // the portal is turned off.
    if (cfg.access_code || cfg.clear_access_code) state.captive.has_access_code = !!cfg.access_code;
    if (cfg.session_minutes !== undefined) state.captive.session_minutes = cfg.session_minutes;
    if (cfg.custom_html || cfg.clear_custom_html) state.captive.custom_html = !!cfg.custom_html;
    return write(state.captive);
  },
  uploadCaptivePortalImage: async () => {
    state.captive.has_image = true;
    return write(state.captive);
  },
  iotwifi: () => get(state.iot),
  setIotwifi: async (cfg) => {
    state.iot.active = cfg.enabled;
    if (cfg.ssid) state.iot.ssid = cfg.ssid;
    return write(state.iot);
  },
  cpu: () => get(D.demoCpu),
  nlbwmon: () => get(state.nlbwmon),
  nlbwmonTop: () => get(D.demoNlbwmonTop),
  setNlbwmon: async (cfg) => write({ ...state.nlbwmon, ...cfg, running: cfg.enabled ?? state.nlbwmon.running }),
  banip: () => get(state.banip),
  banipAction: async (action: string) => {
    await wait(800, 1500);
    if (action === "start" || action === "reload" || action === "restart" || action === "enable") {
      state.banip.enabled = true;
      state.banip.running = true;
    } else {
      state.banip.running = false;
      if (action === "disable") state.banip.enabled = false;
    }
    return { status: "applied" as const, rolled_back: false, state: state.banip };
  },
  banipSetCountries: async (countries: string[]) => {
    state.banip.countries = [...countries];
    return { status: "applied", rolled_back: false, state: state.banip };
  },
  banipSetFeeds: async (cfg: T.BanipFeedsConfig) => {
    await wait(800, 1500);
    state.banip.feeds = structuredClone(cfg.feeds);
    if (cfg.enabled !== undefined) {
      state.banip.enabled = cfg.enabled;
      state.banip.running = cfg.enabled;
    }
    if (cfg.nft_count !== undefined) state.banip.nft_count = cfg.nft_count;
    return { status: "applied" as const, rolled_back: false, state: state.banip };
  },
  banipInstall: async () => {
    await wait(1500, 3000);
    state.banip.installed = true;
    state.banip.enabled = true;
    state.banip.running = true;
    return state.banip;
  },
  banipUninstall: async () => {
    await wait(1500, 3000);
    state.banip.installed = false;
    state.banip.running = false;
    state.banip.enabled = false;
    return state.banip;
  },
  banipStatus: async () => {
    await wait(100, 250);
    return {
      installed: state.banip.installed,
      enabled: state.banip.enabled,
      running: state.banip.running,
      applicable: state.banip.applicable,
    };
  },
  banipDismissRamWarning: async () => {
    await wait(100, 250);
    if (state.banip.ram_warning) state.banip.ram_warning.dismissed = true;
    return state.banip;
  },
  banipSearch: async (ip: string) => {
    await wait(400, 900);
    const blocked = ["198.51.100.23", "203.0.113.66"];
    return {
      ip,
      found: blocked.includes(ip),
      sets: blocked.includes(ip) ? ["cinsscore.v4", "debl.v4"] : [],
    };
  },
  banipList: async (list: "allowlist" | "blocklist") => {
    await wait(100, 250);
    return { entries: list === "allowlist" ? state.banip.allowlist : state.banip.blocklist };
  },
  banipListAdd: async (list: "allowlist" | "blocklist", entry: string) => {
    await wait(800, 1500);
    const target = list === "allowlist" ? state.banip.allowlist : state.banip.blocklist;
    if (!target.includes(entry)) target.push(entry);
    return { status: "applied" as const, rolled_back: false, state: state.banip };
  },
  banipListRemove: async (list: "allowlist" | "blocklist", entry: string) => {
    await wait(800, 1500);
    const target = list === "allowlist" ? state.banip.allowlist : state.banip.blocklist;
    const i = target.indexOf(entry);
    if (i >= 0) target.splice(i, 1);
    return { status: "applied" as const, rolled_back: false, state: state.banip };
  },
  upnp: () => get(state.upnp),
  upnpStatus: async () => {
    await wait(100, 250);
    return {
      installed: state.upnp.installed,
      enabled: state.upnp.enabled,
      running: state.upnp.running,
      applicable: state.upnp.applicable,
    };
  },
  upnpAction: async (action: string) => {
    await wait(800, 1500);
    if (action === "start" || action === "reload" || action === "restart" || action === "enable") {
      state.upnp.enabled = true;
      state.upnp.running = true;
    } else {
      state.upnp.running = false;
      if (action === "disable") state.upnp.enabled = false;
    }
    return { status: "applied" as const, rolled_back: false, state: state.upnp };
  },
  upnpInstall: async () => {
    await wait(1500, 3000);
    state.upnp.installed = true;
    state.upnp.enabled = false;
    state.upnp.running = false;
    return state.upnp;
  },
  upnpUninstall: async () => {
    await wait(1500, 3000);
    state.upnp.installed = false;
    state.upnp.running = false;
    state.upnp.enabled = false;
    return state.upnp;
  },
  upnpRuleAdd: async (rule: T.UpnpRuleConfig) => {
    await wait(800, 1500);
    const n = state.upnp.rules.filter((r) => r.section.startsWith("netgrip_upnp_")).length + 1;
    state.upnp.rules.push({
      section: `netgrip_upnp_${n}`,
      action: rule.action,
      int_addr: rule.int_addr,
      int_ports: rule.int_ports ?? "",
      ext_ports: rule.ext_ports ?? "",
      comment: rule.comment ?? "",
      managed: true,
    });
    return { status: "applied" as const, rolled_back: false, state: state.upnp };
  },
  upnpRuleDelete: async (section: string) => {
    await wait(800, 1500);
    state.upnp.rules = state.upnp.rules.filter((r) => r.section !== section);
    return { status: "applied" as const, rolled_back: false, state: state.upnp };
  },
  firewall: () => get(state.firewall),
  addFirewallRule: async (rule) => {
    const n = state.firewall.rules.filter((r) => r.managed).length + 1;
    state.firewall.rules.push({ section: `netgrip_fw_${n}`, managed: true, enabled: true, editable: true, ...rule, unzoned: rule.target === "ACCEPT" });
    return write(state.firewall);
  },
  updateFirewallRule: async (section, rule) => {
    state.firewall.rules = state.firewall.rules.map((r) =>
      r.section !== section ? r : {
        ...r, ...rule,
        // Como el backend: una regla propia sin zonas ajenas las lleva solo si bloquea.
        unzoned: r.managed && !r.extra_options?.some((o) => o.name === "src" || o.name === "dest")
          ? rule.target === "ACCEPT" : r.unzoned,
      });
    return write(state.firewall);
  },
  deleteFirewallRule: async (section) => {
    state.firewall.rules = state.firewall.rules.filter((r) => r.section !== section);
    return write(state.firewall);
  },
  speedtest: () => get(speedTestProbe()),
  startSpeedtest: async () => {
    state.speedtest.runningSince = Date.now();
    return get(speedTestProbe());
  },
  speedtestConfig: async (patch: Partial<T.SpeedTestConfig>) => {
    state.speedtest.config = { ...state.speedtest.config, ...patch };
    return get(speedTestProbe());
  },
  sysUpdateSchedule: () => get({ config: { enabled: false, intervalHours: 168, windowStart: 3, windowEnd: 5 },
    state: { lastCheck: 0, lastResult: "", lastApply: 0, lastVersion: "" }, health: D.demoSysUpdateHealth }),
  sysUpdateScheduleSave: async (patch) => {
    const cur = await get({ config: { enabled: false, intervalHours: 168, windowStart: 3, windowEnd: 5 },
      state: { lastCheck: 0, lastResult: "", lastApply: 0, lastVersion: "" }, health: D.demoSysUpdateHealth });
    return get({ ...cur, config: { ...cur.config, ...patch } });
  },
  dpi: () => get(D.demoDpi),
  netifyd: () => get(state.netifyd),
  setNetifyd: async (enabled) => {
    state.netifyd.enabled = enabled;
    state.netifyd.running = enabled;
    return write(state.netifyd);
  },
  dpiApps: () => get({ apps: state.netifyd.apps }),
  dpiDomains: () => get({ domains: D.demoDpiDomains }),
  dpiTimeline: () => get(D.demoNetifydTimeline),

  // red local
  lan: () => get(state.lan),
  assessLan: async (req) => {
    const same = req.prev_ip.split(".").slice(0, 3).join(".") === req.next_ip.split(".").slice(0, 3).join(".");
    const moved = req.prev_ip !== req.next_ip;
    const warnings: string[] = [];
    if (moved) warnings.push(same ? "same_subnet" : "leaves_subnet", "address_moves");
    if (req.prev_mask !== req.next_mask) warnings.push("mask_change");
    return { address_changed: moved, mask_changed: req.prev_mask !== req.next_mask, both_reachable: same, dhcp_outside_subnet: false, dhcp_disabled: !req.next_dhcp, new_url: moved ? `http://${req.next_ip}:8080` : undefined, warnings };
  },
  assessMode: async (req) => ({
    new_url: req.to === "router" ? "http://192.168.1.1:8080" : undefined,
    warnings: req.to === "ap" ? ["ap_dhcp", "dnsmasq_off", "firewall_off", "wan_becomes_lan"] : ["lan_static_restored"],
  }),
  // Demo: the scenario's browser is on the main network, so editing it behaves
  // the way a real one would and editing the guest or IoT one does not.
  assessWifi: async (req) => {
    const mine = state.wifi[0];
    if (!mine || !req.sections.includes(mine.section)) {
      return { on_wifi: !!mine, section: mine?.section, ssid: mine?.ssid, cuts_link: false, reasons: [] };
    }
    const reasons: string[] = [];
    if (req.disables) reasons.push("network_disabled");
    if (req.next_ssid && req.next_ssid !== mine.ssid) reasons.push("ssid_changes");
    if (req.security_changes) reasons.push("security_changes");
    return { on_wifi: true, section: mine.section, ssid: mine.ssid, cuts_link: reasons.length > 0, reasons };
  },
  setLan: async (opts) => { Object.assign(state.lan, opts); return write(state.lan); },
  setDhcp: async (cfg) => { state.lan.dhcp = { ...cfg }; return write(state.lan); },
  updateReservation: async (old_mac, mac, ip, name) => {
    state.lan.reservations = state.lan.reservations.map((r) =>
      r.mac === old_mac ? { ...r, mac, ip, name } : r);
    return write(state.lan);
  },
  setReservation: async (mac, ip, name, reserved) => {
    state.lan.reservations = reserved
      ? [...state.lan.reservations.filter((r) => r.mac !== mac), { mac, ip, name, managed: true }]
      : state.lan.reservations.filter((r) => r.mac !== mac);
    const c = state.clients.find((x) => x.mac === mac);
    if (c) c.reserved = reserved;
    return write(state.lan);
  },
  clearReservations: async () => {
    state.lan.reservations = [];
    state.clients.forEach((c) => { c.reserved = false; });
    return write(state.lan);
  },
  dns: () => get(state.dns),
  adguardAction: async (action: "start" | "stop") => {
    await wait(800, 1500);
    state.dns.adguard_running = action === "start";
    state.dns.adguard_installed = true;
    return { status: "applied" as const, rolled_back: false, state: { ...state.dns } };
  },
  adguardClients: async (enabled: boolean) => {
    await wait(800, 1500);
    state.dns.adguard_clients = enabled;
    return {
      status: "applied" as const,
      rolled_back: false,
      state: { ...state.dns },
      confirm: openDemoConfirm(),
    };
  },
  adguardProtection: async (enable: boolean) => {
    await wait(1200, 2000);
    state.dns.adguard_installed = true;
    state.dns.adguard_running = enable;
    state.dns.adguard_protection = enable;
    state.dns.adguard_has_backup = enable;
    state.dns.adguard_active = enable;
    state.dns.adguard_dns_port = 5353;
    state.dns.adguard_credentials = enable ? "managed" : state.dns.adguard_credentials;
    return { status: "applied" as const, rolled_back: false, state: { ...state.dns } };
  },
  adguardJail: () => get({
    installed: true,
    user: "adguardhome",
    group: "adguardhome",
    work_dir: "/var/lib/adguardhome",
    config: "/etc/adguardhome/adguardhome.yaml",
    no_update_check: true,
    jail: true,
    capabilities: true,
    run_user: "adguardhome",
    warnings: [],
  }),
  adguardCredentials: async () => {
    await wait(200, 400);
    return { state: "managed", username: "admin", password: "demo-adguard-pass-42" };
  },
  adguardForwarders: async () => {
    await wait(600, 1000);
    state.dns.adguard_other_forwarders = [];
    return { status: "applied" as const, rolled_back: false, state: { ...state.dns } };
  },
  adguardRegeneratePassword: async () => {
    await wait(600, 1000);
    state.dns.adguard_credentials = "managed";
    return { state: "managed", username: "admin", password: "demo-adguard-pass-" + Math.floor(Math.random() * 900 + 100) };
  },
  adguardDoh: async (action: "enable" | "disable", upstreams: string[]) => {
    await wait(1200, 2000);
    if (action === "enable") {
      state.dns.doh_enabled = true;
      state.dns.doh_upstreams = [...upstreams];
    } else {
      state.dns.doh_enabled = false;
      state.dns.doh_upstreams = [];
    }
    return { status: "applied" as const, rolled_back: false, state: { ...state.dns } };
  },
  setDns: async (opts) => { Object.assign(state.dns, opts); return write(state.dns); },
  setDnsHost: async (ip, hostname, remove) => {
    state.dns.hosts = remove
      ? state.dns.hosts.filter((h) => h.ip !== ip || h.hostname !== hostname)
      : [...state.dns.hosts, { ip, hostname }];
    return write(state.dns);
  },
  vlansSnmp: () =>
    get({
      configured: false,
      reachable: false,
      writable: false,
      write_available: true,
      writes_confirmed: false,
      community_set: false,
      reason: "no managed switch configured",
    }),
  setVlansSnmp: async (cfg) => {
    await wait(500, 900);
    return {
      configured: Boolean(cfg.host),
      reachable: Boolean(cfg.host),
      writable: false,
      write_available: true,
      writes_confirmed: false,
      community_set: Boolean(cfg.community),
      host: cfg.host,
      reason: cfg.host ? "read only until a write is confirmed: check it on this card first" : "no managed switch configured",
      vlans: cfg.host
        ? [
            { vid: 10, name: "Oficina", untagged: ["lan1", "lan2"], tagged: ["lan9"] },
            { vid: 20, name: "Invitados", tagged: ["lan9"] },
          ]
        : [],
    };
  },
  vlans: () => get(state.vlans),
  setVlan: async () => write(state.vlans),
  deleteVlan: async () => write(state.vlans),
  vlanNetworks: async () => structuredClone(state.vlanNetworks),
  vlanCapabilities: async () => ({ kind: "router", routing: true, writable: true }),
  confirmVlansSnmpWrites: async () => ({ status: "applied", rolled_back: false, state: { configured: true, reachable: true, writable: true, write_available: true, writes_confirmed: true, community_set: true, host: "192.0.2.10", vlans: [{ vid: 10, name: "Oficina", untagged: ["lan1"], tagged: ["lan2"] }] } }),
  planVlansSnmpMembership: async () => ({ status: "ok", plan: [{ oid: "1.3.6.1.2.1.17.7.1.4.3.1.2.10", value: "E0 00", prev: "C0 00" }] }),
  setVlansSnmpMembership: async () => ({ status: "applied", rolled_back: false, state: { configured: true, reachable: true, writable: true, write_available: true, writes_confirmed: true, community_set: true, host: "192.0.2.10", vlans: [{ vid: 10, name: "Oficina", untagged: ["lan1"], tagged: ["lan2"] }] } }),
  vlanTrunkSuggestion: async () => ({ port: "lan3", neighbors: 14, reason: "most learned neighbours" }),
  saveVlanNetwork: async (n: any) => {
    await wait(700, 1100);
    const i = state.vlanNetworks.findIndex((x) => x.vid === n.vid);
    const saved = { ...n, managed: true, problem: undefined };
    if (i >= 0) state.vlanNetworks[i] = saved;
    else state.vlanNetworks.push(saved);
    return structuredClone(state.vlanNetworks);
  },
  deleteVlanNetwork: async (vid: number) => {
    await wait(700, 1100);
    state.vlanNetworks = state.vlanNetworks.filter((x) => x.vid !== vid);
    return structuredClone(state.vlanNetworks);
  },
  lag: () => get(state.lag),
  setLag: async (cfg) => {
    await wait(800, 1500);
    const existing = state.lag.lags.find((l) => l.name === cfg.name);
    if (existing) {
      existing.mode = cfg.mode;
      state.lag.free_ports = [...existing.slaves, ...state.lag.free_ports].filter(
        (p) => !cfg.slaves.includes(p),
      ).sort();
      existing.slaves = [...cfg.slaves];
      existing.up = true;
    } else {
      state.lag.lags.push({ name: cfg.name, device: "bond-" + cfg.name, mode: cfg.mode, slaves: [...cfg.slaves], up: true });
      state.lag.free_ports = state.lag.free_ports.filter((p) => !cfg.slaves.includes(p));
    }
    return { status: "applied" as const, rolled_back: false, state: state.lag };
  },
  deleteLag: async (name) => {
    await wait(800, 1500);
    const lag = state.lag.lags.find((l) => l.name === name);
    state.lag.lags = state.lag.lags.filter((l) => l.name !== name);
    if (lag) state.lag.free_ports = [...state.lag.free_ports, ...lag.slaves].sort();
    return { status: "applied" as const, rolled_back: false, state: state.lag };
  },

  // puertos
  // Port counters grow on every read for the busy ports and stay put for the
  // quiet ones, so the panel's LED (which compares two reads) blinks where
  // there is traffic and stays solid where there is none. The clock starts at
  // module load: a counter built from Date.now() jumps between reads and the
  // panel correctly reads that as a reboot, not as traffic.
  ethports: (() => {
    let reads = 0;
    return () => {
      reads += 1;
      return get({ ports: D.demoEthPorts.map((p) =>
        p.name === "lan1" || p.name === "wan"
          ? { ...p, rx_bytes: p.rx_bytes + reads * 948_213, tx_bytes: p.tx_bytes + reads * 27_011 }
          : p) });
    };
  })(),
  l2clients: () => get(D.demoL2Clients),
  multiwan: () => get(state.mwan),
  // 31 days with a few short drops, one long one on the fibre, a reboot
  // (no data, not an outage) and an LTE backup that flaps more (#1932).
  wanAvailability: () => {
    const now = Math.floor(Date.now() / 1000);
    const day = 86400;
    const since = now - 31 * day;
    const build = (cuts: Array<[number, number]>, gaps: Array<[number, number]>) => {
      // cuts/gaps: [days ago, minutes]; sorted from the oldest.
      const marks = [
        ...cuts.map(([d, m]) => ({ at: now - d * day, len: m * 60, up: false })),
        ...gaps.map(([d, m]) => ({ at: now - d * day, len: m * 60, up: null as boolean | null })),
      ].sort((a, b) => a.at - b.at);
      const segs: Array<{ start: number; end: number; up: boolean }> = [];
      let t = since + 3 * day; // the panel was installed 28 days ago
      for (const m of marks) {
        if (m.at > t) segs.push({ start: t, end: m.at, up: true });
        if (m.up === false) segs.push({ start: m.at, end: m.at + m.len, up: false });
        t = m.at + m.len;
      }
      segs.push({ start: t, end: now - 5, up: true });
      return segs;
    };
    const uplinks = [
      { name: "wan", source: "mwan3" as const, current: true, segments: build([[26.3, 4], [19.6, 95], [11.2, 2], [3.4, 7]], [[14.1, 40]]) },
    ];
    if (state.mwan.installed) {
      uplinks.push({ name: "lte", source: "mwan3" as const, current: true, segments: build([[24.5, 12], [22.1, 3], [15.8, 30], [9.9, 6], [6.2, 240], [1.3, 9]], [[14.1, 40]]) });
    }
    return get({ since, now, interval: 30, uplinks });
  },
  setMultiwan: async (req) => {
    const m = state.mwan;
    m.installed = true;
    m.mode = req.mode;
    m.managed = req.mode !== "off";
    m.running = req.mode !== "off";
    m.enabled = m.running;
    m.primary_iface = req.mode === "failover" ? req.primary : undefined;
    m.sticky = req.mode === "balance" ? req.sticky !== false : false;
    m.candidates = m.candidates.map((c) => {
      const pooled = req.mode === "balance" && (req.balance?.[c.name] ?? !c.metered);
      return {
        ...c,
        primary: req.mode === "failover" && c.name === req.primary,
        balance: pooled,
        weight: req.weights?.[c.name] ?? 1,
        track: req.track?.[c.name] ?? c.track,
        active: req.mode === "failover" ? c.name === req.primary : pooled || c.active,
      };
    });
    return write(state.mwan);
  },
  setMultiwanPrimary: async (iface) => {
    const m = state.mwan;
    m.primary_iface = iface;
    m.candidates = m.candidates.map((c) => ({ ...c, primary: c.name === iface, active: c.name === iface }));
    return write(state.mwan);
  },
  portforward: () => get(state.fwd),
  addFwdRule: async (src_dport, dest_ip, dest_port, proto) => {
    // Like the router: a forward whose external port is already taken is
    // refused instead of stacked next to the other one (#1678).
    const conflict = fwdConflict(state.fwd.rules, { srcDport: src_dport, destIP: dest_ip, proto });
    if (conflict === "sameHost") {
      throw new Error(`external port ${src_dport} is already forwarded to ${dest_ip}: edit that rule and choose TCP+UDP`);
    }
    if (conflict === "duplicate") {
      throw new Error(`a rule for external port ${src_dport} already exists`);
    }
    state.fwd.rules.push({ section: `fwd_${state.fwd.rules.length}`, name: "", src_dport, dest_ip, dest_port, proto, managed: true });
    return write(state.fwd);
  },
  updateFwdRule: async (section, name, src_dport, dest_ip, dest_port, proto) => {
    state.fwd.rules = state.fwd.rules.map((r) =>
      r.section === section ? { ...r, name, src_dport, dest_ip, dest_port, proto } : r);
    return write(state.fwd);
  },
  deleteFwdRule: async (section) => {
    state.fwd.rules = state.fwd.rules.filter((r) => r.section !== section);
    return write(state.fwd);
  },
  bouncePort: async (iface) => { await wait(800, 1500); return { iface, ok: true }; },
  blockPort: async (iface, _blocked) => { await wait(800, 1500); return { iface, ok: true }; },
  switchPorts: () => get(D.demoSwitch),
  setSwitchPort: async () => write(D.demoSwitch),
  stp: () => get(D.demoStp),
  setSTPBridge: async () => { await wait(800, 1500); return { status: "applied" }; },
  setSTPPort: async () => { await wait(800, 1500); return { status: "applied" }; },
  portRoles: () => get(state.portRoles),
  setPortRole: async (port, role) => {
    await wait(800, 1500);
    state.portRoles = { ...state.portRoles, ports: state.portRoles.ports.map((p) => (p.name === port ? { ...p, role } : p)) };
    return {
      status: "applied" as const,
      rolled_back: false,
      state: state.portRoles,
      confirm: openDemoConfirm(),
    };
  },
  setPortMac: async (port, mac) => {
    await wait(800, 1500);
    state.portRoles = { ...state.portRoles, ports: state.portRoles.ports.map((p) => (p.name === port ? { ...p, mac_override: mac, mac: mac || p.factory_mac } : p)) };
    return {
      status: "applied" as const,
      rolled_back: false,
      state: state.portRoles,
      confirm: openDemoConfirm(),
    };
  },
  physPorts: () => get(D.demoPhysPorts),
  setPhysPort: async () => { await wait(800, 1500); return { status: "applied" }; },
  portStats: () => get(D.demoPortStats),
  switchModes: () => get({ modes: D.demoSwitchModes }),
  applySwitchMode: async () => { await wait(800, 1500); return { status: "ok" }; },
  poe: () => get(D.demoPoe),
  setPoESchedule: async () => { await wait(800, 1500); return { status: "ok", state: D.demoPoe }; },
  poeWatchdogs: () => get({ watchdogs: D.demoPoeWatchdogs }),
  setPoEWatchdog: async (cfg) => {
    await wait(800, 1500);
    const rest = D.demoPoeWatchdogs.filter((w) => w.config.port !== cfg.port);
    if (cfg.enabled) {
      rest.push({ config: { ...cfg }, failures: 0, last_check: "", last_cycle: "", cooling: false });
    }
    return { status: "applied" as const, watchdogs: rest };
  },
  portTemplates: () => get({ templates: state.portTemplates }),
  savePortTemplate: async (tpl) => {
    await wait(800, 1500);
    state.portTemplates = [...state.portTemplates.filter((p) => p.name !== tpl.name), { ...tpl }];
    return { status: "ok" };
  },
  deletePortTemplate: async (name) => {
    await wait(800, 1500);
    state.portTemplates = state.portTemplates.filter((p) => p.name !== name);
    return { status: "ok" };
  },
  applyPortTemplate: async () => { await wait(800, 1500); return { status: "ok" }; },
  roleProfiles: () => get({ roles: D.demoRoleProfiles }),
  applyRoleProfile: async () => { await wait(800, 1500); return { status: "ok" }; },
  usteer: () => get({ aps: D.demoUsteer }),
  tokens: () => get({ tokens: state.tokens }),
  pairDevice: async (name, role) => {
    await wait(400, 900);
    const token = { name, role, created: Math.floor(Date.now() / 1000) };
    state.tokens = [...state.tokens.filter((t) => t.name !== name), token];
    const link = `netgrip://pair?u=http%3A%2F%2F192.168.1.1%3A8090&t=ngt_demo_${name}&n=casa`;
    return { ...token, url: "http://192.168.1.1:8090", link };
  },
  deleteToken: async (name) => {
    await wait(300, 700);
    state.tokens = state.tokens.filter((t) => t.name !== name);
    return undefined;
  },
  offload: () => get(state.offload),
  processes: () => get({
    processes: [
      { pid: 1, ppid: 0, name: "procd", state: "S", rss_kb: 1400, cpu_ticks: 120, cmdline: "/sbin/procd", kernel: false },
      { pid: 812, ppid: 1, name: "netgrip", state: "S", rss_kb: 9800, cpu_ticks: 540, cmdline: "/usr/sbin/netgrip -listen 0.0.0.0 -port 8090", kernel: false },
    ],
    total: 2,
    truncated: false,
  }),
  startup: () => get({ services: demoStartup }),
  setStartup: async ({ name, enabled }: { name: string; enabled: boolean }) => {
    const svc = demoStartup.find((s) => s.name === name);
    if (svc) svc.enabled = enabled;
    return { status: "applied", rolled_back: false, state: { services: demoStartup } };
  },
  apkTrust: () => get(demoApkTrust()),
  setApkPin: async ({ name, version }: { name: string; version: string }) => {
    const entry = demoApkWorld.find((e) => e.name === name);
    if (entry) {
      entry.pinned = version !== "";
      entry.version = version || undefined;
    }
    return { status: "applied", rolled_back: false, state: demoApkTrust() };
  },
  setOffload: async (enabled) => { state.offload.software = enabled; return write(state.offload); },
  igmp: () => get(state.igmp),
  setIgmp: async (enabled) => { await wait(800, 1500); state.igmp.enabled = enabled; return { ...state.igmp }; },
  loops: () => get(D.demoLoops),
  cableTest: () => get(D.demoCableTest),
  selftest: () => get(D.demoSelfTest),
  runDiagnostics: async (test) => {
    await wait(800, 2000);
    switch (test) {
      case "ping": return D.demoPing;
      case "traceroute": return D.demoTraceroute;
      case "dns": return D.demoDnsLookup;
      case "tcp": return D.demoTcp;
      default: return D.demoPing;
    }
  },
  stormControl: () => get(D.demoStorm),
  setStormControl: async () => { await wait(800, 1500); return { status: "ok" }; },
  setStormControlAll: async () => { await wait(800, 1500); return { status: "ok" }; },
  mirror: () => get(D.demoMirror),
  // El demo no deduce boca de gestion: el chasis se muestra sin badge.
  managementPort: () => get({ port: "" }),
  setMirror: async () => { await wait(800, 1500); return { status: "ok" }; },
  rateLimit: () => get(D.demoRate),
  setRateLimit: async () => { await wait(800, 1500); return { status: "ok" }; },
  setRateLimitAll: async () => { await wait(800, 1500); return { status: "ok" }; },
  portIsolation: () => get(D.demoPortIsolation),
  setPortIsolation: async () => { await wait(800, 1500); return { status: "ok" }; },
  portSecurity: () => get(D.demoPortSecurity),
  setPortLearning: async () => { await wait(800, 1500); return { status: "ok" }; },
  setPortStaticMac: async () => { await wait(800, 1500); return { status: "ok" }; },
  macAcl: () => get(state.macAcl),
  runBufferbloatTest: async () => {
    await wait(2500, 4000);
    return { timestamp: new Date().toISOString(), baseline_ms: 8, loaded_ms: 14, delta_ms: 6, grade: "A", samples_loaded: [12, 14, 11, 13] };
  },
  bufferbloatHistory: () => get({ entries: [
    { ts: Date.now() / 1000 - 86400, baseline_ms: 8, loaded_ms: 90, delta_ms: 82, grade: "C", timestamp: new Date(Date.now() * 1000 - 86400 * 1000).toISOString(), samples_loaded: [12, 14, 11, 13] },
    { ts: Date.now() / 1000 - 43200, baseline_ms: 8, loaded_ms: 30, delta_ms: 22, grade: "B", timestamp: new Date(Date.now() * 1000 - 43200 * 1000).toISOString(), samples_loaded: [12, 14, 11, 13] },
    { ts: Date.now() / 1000 - 600, baseline_ms: 8, loaded_ms: 14, delta_ms: 6, grade: "A", timestamp: new Date(Date.now() * 1000 - 600 * 1000).toISOString(), samples_loaded: [12, 14, 11, 13] },
  ] }),
  pushConfigGet: () => get({ server_url: "https://netpulse.example.com", router_id: "rt1", token: "" }),
  pushConfigSet: async () => { await wait(600, 1200); return { status: "saved" }; },
  pushSnapshot: async () => { await wait(1200, 2000); return { ok: true, snapshot_id: "20260829-210000" }; },
  setMacAcl: async (port, mode, macs) => {
    await wait(800, 1500);
    state.macAcl.ports = state.macAcl.ports.map((p) =>
      p.port === port ? { port, mode: mode as typeof p.mode, macs, pending: false } : p);
    return { status: "ok" };
  },

  // sistema / herramientas
  updateCheck: () => get(D.demoUpdate),
  updateStatus: () => get({ upgrade_started: false }),
  startUpdate: async () => { await wait(800, 1500); return { started: true, reboot_pending: true }; },
  packages: () => get({ upgradable: state.packages }),
  optionalPackages: () => get({ packages: state.optionalPkgs }),
  searchPackages: async (q: string) => {
    const all = [
      { name: "nginx-full", installed: false, denied: false },
      { name: "ariang-nginx", installed: false, denied: false },
      { name: "luci-nginx", installed: false, denied: false },
      { name: "haproxy", installed: false, denied: false },
      { name: "busybox", installed: true, denied: true },
      { name: "wireguard-tools", installed: true, denied: false },
      { name: "tailscale", installed: false, denied: false },
    ];
    const term = q.trim().toLowerCase();
    const results = term ? all.filter((p) => p.name.includes(term)) : all.filter((p) => p.installed);
    return { query: q, results, total: results.length, truncated: false, installed: 2 };
  },
  installAnyPackage: async (name: string) => {
    await wait(300, 700);
    return { query: name, results: [{ name, installed: true, denied: false }], total: 1, truncated: false, installed: 3 };
  },
  removeAnyPackage: async (name: string) => {
    await wait(300, 700);
    return { query: name, results: [{ name, installed: false, denied: false }], total: 1, truncated: false, installed: 2 };
  },
  wizardPackages: async (ids) => {
    await wait(800, 1500);
    for (const p of state.optionalPkgs) if (ids.includes(p.id)) p.installed = true;
    return { job: { phase: "done", total: ids.length, done: ids.length, installed: ids } };
  },
  installJob: async () => ({ job: { phase: "done", total: 0, done: 0, installed: [] } }),
  removePackages: async (ids) => {
    await wait(800, 1500);
    const removed: string[] = [];
    for (const p of state.optionalPkgs) {
      if (ids.includes(p.id) && p.installed) {
        p.installed = false;
        removed.push(p.id);
      }
    }
    return { status: "ok", removed, packages: state.optionalPkgs };
  },
  upgradePackage: async (name) => {
    await wait(800, 1500);
    state.packages = state.packages.filter((p) => p.name !== name);
    return { upgradable: state.packages };
  },
  cron: async () => ({ applicable: true, tasks: [
    { id: "abc123", schedule: "0 4 * * *", command: "/usr/bin/logger nightly backup done", managed: true, raw: "0 4 * * * /usr/bin/logger nightly backup done", description: "Aviso de copia" },
    { id: "", schedule: "*/5 * * * *", command: "/usr/sbin/netgrip -restore-fdb", managed: false, raw: "*/5 * * * * /usr/sbin/netgrip -restore-fdb", description: "netgrip" },
  ] }),
  addCronTask: async (task) => ({ applicable: true, tasks: [
    { id: "new1", schedule: task.schedule, command: task.command, managed: true, raw: `${task.schedule} ${task.command}`, description: task.description },
  ] }),
  removeCronTask: async () => ({ applicable: true, tasks: [] }),
  logs: async (kind) => {
    await wait(150, 350);
    const sys: { ts: string; level: string; tag: string; message: string; facility: string }[] = [
      { ts: "Sat Dec 12 11:20:01 2026", level: "info", tag: "netifd", message: "Interface 'wan' is now up", facility: "daemon" },
      { ts: "Sat Dec 12 11:20:03 2026", level: "notice", tag: "dnsmasq", message: "reading /etc/resolv.conf", facility: "daemon" },
      { ts: "Sat Dec 12 11:21:10 2026", level: "info", tag: "netgrip", message: "2026/12/12 11:21:10 listening on :443", facility: "daemon" },
      { ts: "Sat Dec 12 11:22:40 2026", level: "warning", tag: "usteer", message: "node has no neighbours yet", facility: "daemon" },
      { ts: "Sat Dec 12 11:24:05 2026", level: "err", tag: "pkg", message: "example: failed to fetch feed", facility: "daemon" },
    ];
    const kernel = [
      { ts: "12.483710", level: "kernel", tag: "kernel", message: "br-lan: port 4(lan3) entered blocking state", facility: "" },
      { ts: "12.484002", level: "kernel", tag: "kernel", message: "br-lan: port 4(lan3) entered forwarding state", facility: "" },
      { ts: "15.112030", level: "kernel", tag: "kernel", message: "ath11k: firmware ready", facility: "" },
    ];
    const entries = kind === "kernel" ? kernel : sys;
    return { entries, total: entries.length };
  },
  releaseSupport: () => get({ series: "25.12", version: "25.12.5", newest: "25.12", state: "supported", checked: new Date().toISOString() }),
  // The measured case from a live gateway: kernel 6.12.112, before the
  // 6.12.119 the table asks for. The demo shows the state worth seeing, not
  // the empty one. The release named here is the one this demo's update card
  // offers, so the two cards do not contradict each other; upstream it was
  // 25.12.7 that shipped the fix for qualcommax/ipq807x (#1432).
  kernelCve: () => get({
    kernel: "6.12.112",
    state: "exposed",
    findings: [{
      id: "CVE-2026-139281",
      kernel: "6.12.112",
      branch: "6.12",
      fixed_in: "6.12.119",
      what: "an IPv6 fragment can bypass stateful firewall rules (conntrack reassembly)",
      updatable: true,
      fixed_release: "25.12.6",
    }],
    fix_state: "named",
    fix_release: "25.12.6",
    fix_kernel: "6.12.119",
  }),
  restrictions: () => get({ suspended: false }),
  resumeRestrictions: () => get({ suspended: false }),
  clientLimits: () => get({ applicable: true, tc_installed: true, offload_bypasses: false, bridge: "br-lan", limits: state.clientLimits }),
  clientLimitsInstall: async () => ({ job: { phase: "done", total: 0, done: 0, installed: [] } }),
  setClientLimits: async (limits: { mac?: string; ip: string; down: number; up: number; name?: string }[]) => {
    await wait(300, 700);
    state.clientLimits = limits.map(l => ({ mac: l.mac, ip: l.ip, down: l.down, up: l.up, name: l.name, active: true }));
    return { status: "applied" as const, rolled_back: false, state: { applicable: true, tc_installed: true, offload_bypasses: false, bridge: "br-lan", limits: state.clientLimits } };
  },
  selfUpdateCheck: () => get(D.demoSelfUpdate),
  version: () => get({ version: "v0.84.0" }),
  announcement: () => get({ active: true, announcement: D.demoAnnouncement }),
  selfUpdateSchedule: () => get({ config: { enabled: true, intervalHours: 168, windowStart: 3, windowEnd: 5 }, state: { lastCheck: Math.floor(Date.now() / 1000) - 3600, lastResult: "up-to-date", lastApply: 0, lastVersion: "" }, status: { phase: "idle", progress: 0, message: "" } }),
  selfUpdateScheduleSave: async (cfg: { enabled?: boolean; intervalHours?: number; windowStart?: number; windowEnd?: number }) => { await wait(300, 600); return { enabled: cfg.enabled ?? true, intervalHours: cfg.intervalHours ?? 168, windowStart: cfg.windowStart ?? 3, windowEnd: cfg.windowEnd ?? 5 }; },
  selfUpdateApply: async () => { await wait(800, 1500); return { status: "ok", restarting: false } },
  selfUpdateStatus: () => get<T.SelfUpdateStatus>({ phase: "idle", progress: 0 }),
  snapshots: () => get({ snapshots: state.snapshots }),
  createSnapshot: async () => {
    await wait(800, 1500);
    const snap: T.ConfigSnapshot = { id: `demo-${Date.now()}`, timestamp: Math.floor(Date.now() / 1000), configs: 14 };
    state.snapshots = [snap, ...state.snapshots];
    state.drift.has_baseline = true;
    state.drift.snapshot_id = snap.id;
    state.drift.snapshot_ts = snap.timestamp;
    state.drift.changes = 0;
    state.drift.configs = [];
    return snap;
  },
  deleteSnapshot: async (id) => {
    await wait(400, 800);
    state.snapshots = state.snapshots.filter((s) => s.id !== id);
  },
  snapshotDiff: () => get({ diffs: [] }),
  rollbackSnapshot: async () => { await wait(800, 1500); return { status: "ok" }; },
  confirmStatus: async () => {
    if (demoConfirm && demoConfirm.expires <= Date.now() / 1000) await demoApi.confirmRevert(demoConfirm.id);
    return get(demoConfirm
      ? { pending: true, ...demoConfirm, remaining: Math.max(0, Math.ceil(demoConfirm.expires - Date.now() / 1000)) }
      : { pending: false });
  },
  confirmKeep: async () => {
    await wait(300, 600);
    demoConfirm = undefined;
    accessSnapshot = {};
    return { status: "kept" };
  },
  confirmRevert: async () => {
    await wait(300, 600);
    demoConfirm = undefined;
    if (accessSnapshot.web) state.access.web = accessSnapshot.web;
    if (accessSnapshot.ssh) state.access.ssh = accessSnapshot.ssh;
    accessSnapshot = {};
    return { status: "reverted" };
  },
  drift: () => get(state.drift),
  access: () => {
    // El panel real informa del puerto en marcha: en la demo es el mismo que
    // el configurado, y el esquema sigue al interruptor de HTTPS.
    state.access.panel.serving_port = state.access.panel.http_port;
    state.access.panel.serving_https = state.panelHttps;
    state.access.panel.https_enabled = state.panelHttps;
    return get(state.access);
  },
  // El estado de la tarjeta se guarda entero: `installed` lo pone el
  // servidor y el cliente no lo envía, así que se conserva. Con confirm se
  // devuelve la ventana keep/revert como el servidor real.
  setWebAccess: async (web, confirm) => {
    if (confirm) accessSnapshot = { ...accessSnapshot, web: structuredClone(state.access.web) };
    state.access.web = { ...state.access.web, ...web };
    return demoArm(await write(state.access), confirm);
  },
  setSshAccess: async (ssh, confirm) => {
    if (confirm) accessSnapshot = { ...accessSnapshot, ssh: structuredClone(state.access.ssh) };
    state.access.ssh = { ...state.access.ssh, ...ssh };
    return demoArm(await write(state.access), confirm);
  },
  setPanelSessionTtl: async (minutes) => {
    await wait(400, 800);
    state.access.panel.session_ttl = `${minutes}m`;
    return { status: "ok", panel: state.access.panel };
  },
  keepPanelPort: async () => {
    await wait(200, 400);
    delete state.access.panel.pending_from;
    delete state.access.panel.pending_until;
    return { status: "kept", panel: state.access.panel };
  },
  revertPanelPort: async () => {
    await wait(200, 400);
    delete state.access.panel.pending_from;
    delete state.access.panel.pending_until;
    return { status: "reverted", restarting: true };
  },
  setPanelPort: async (port) => {
    await wait(400, 800);
    state.access.panel.http_port = port;
    state.access.panel.serving_port = port;
    return { status: "applied", restarting: true, port };
  },
  setSecureAccess: async (secure) => {
    await wait(600, 1000);
    if (secure) {
      state.access.panel.http_port = 443;
      state.access.panel.serving_port = 443;
      state.access.panel.serving_https = true;
      state.access.panel.https_enabled = true;
      state.panelHttps = true;
      state.hasCert = true;
      state.access.web.https_port = 4443;
      state.access.web.force_https = true;
      state.access.secure = { enabled: true, recommended: true, plain: [], previous: true };
      return { status: "applied", secure: true, restarting: false };
    }
    state.access.panel.http_port = 8090;
    state.access.panel.serving_port = 8090;
    state.access.panel.serving_https = false;
    state.access.panel.https_enabled = false;
    state.panelHttps = false;
    state.access.web.https_port = 443;
    state.access.web.force_https = false;
    state.access.secure = {
      enabled: false,
      recommended: false,
      plain: [{ service: "panel", port: 8090 }, { service: "web", port: 80 }],
      previous: false,
    };
    return { status: "applied", secure: false, restarting: false };
  },
  remoteAccess: () => get(state.remote),
  remoteTunnel: () => get(remoteTunnel),
  setRemoteTunnel: async (cfg: { enabled: boolean; server: string; port: number; token: string; url: string }) => {
    const { token, enabled, ...rest } = cfg;
    remoteTunnel = { ...remoteTunnel, ...rest, enabled, token_set: remoteTunnel.token_set || token !== "", state: enabled ? "connected" : "off" };
    return get(remoteTunnel);
  },
  deleteRemoteTunnel: async () => {
    remoteTunnel = { ...remoteTunnel, enabled: false, server: "", port: 7000, token_set: false, url: "", state: "off" };
    return get(remoteTunnel);
  },
  remoteTunnelInstall: async () => ({ job: { phase: "done", total: 0, done: 0, installed: [] } }),
  setRemoteAccess: async (opts) => { Object.assign(state.remote, opts); return write(state.remote); },
  httpsState: () => get({
    has_cert: state.hasCert, enabled: state.panelHttps, serving: state.panelHttps,
    cert: state.panelCert, router_cert: true,
    serving_cert: state.panelHttps ? "/etc/netgrip/ssl/cert.pem" : "",
    serving_source: state.panelHttps ? state.panelCert : "",
  }),
  setPanelHttps: async (enabled: boolean, cert?: "panel" | "router" | "custom") => {
    await wait(800, 1500);
    if (cert) state.panelCert = cert;
    if (enabled && state.panelCert === "panel") state.hasCert = true;
    state.panelHttps = enabled;
    return { status: enabled ? "enabled" : "disabled", https: enabled, restarting: false };
  },
  setPassword: async () => { await wait(800, 1500); },
  telegramGet: () => get(state.telegram),
  telegramSet: async (botToken, chatId, enabled) => {
    await wait(800, 1500);
    state.telegram = { botToken, chatId, enabled };
    return { ok: true, botName: "NetGripCasaBot", chatName: "Familia García" };
  },
  telegramTest: async () => { await wait(400, 900); return { ok: true } },
  // web push: the demo has no router to send from, and registers no worker.
  pushKey: async () => { throw new Error("not available in the demo") },
  pushSubscribe: async () => ({ ok: true }),
  pushUnsubscribe: async () => ({ ok: true }),
  pushTest: async () => ({ ok: true }),
  ntfyGet: () => get(state.ntfy),
  ntfySet: async (server, topic, token, enabled) => {
    await wait(800, 1500);
    state.ntfy = { server, topic, tokenSet: token !== "" || state.ntfy.tokenSet, enabled };
    return { ok: true };
  },
  ntfyTest: async () => { await wait(400, 900); return { ok: true } },

  // netpulse (agente embebido): estado sano y push reciente en la demo
  netpulse: () => get({
    ...state.netpulse,
    phase: "connected",
    discovery: { foundServer: "https://netpulse.example.com", lastDiscoveryAt: new Date(Date.now() - 60_000).toISOString(), lastEnrollNote: "", enabled: state.netpulseSearch, offeredServer: "", offerEnrollable: false },
    status: { running: true, pushOk: true, lastPush: new Date(Date.now() - 15_000).toISOString(), lastError: "" },
    standaloneReplacedAt: null,
  }),
  setNetPulse: async (cfg) => {
    await wait(800, 1500);
    state.netpulse = {
      enabled: cfg.enabled,
      configured: cfg.enabled ? true : state.netpulse.configured,
      server: cfg.server || state.netpulse.server,
      slug: cfg.slug || state.netpulse.slug,
      interval: cfg.interval || state.netpulse.interval,
    };    return {
      ...state.netpulse,
      phase: cfg.enabled ? "connected" : "searching",
      discovery: { foundServer: cfg.server || state.netpulse.server, lastDiscoveryAt: new Date().toISOString(), lastEnrollNote: "", enabled: state.netpulseSearch, offeredServer: "", offerEnrollable: false },
      status: { running: cfg.enabled, pushOk: cfg.enabled, lastPush: cfg.enabled ? new Date().toISOString() : null, lastError: "" },
      standaloneReplacedAt: null,
    };
  },
  setNetPulseDiscovery: async (enabled) => {
    await wait(200, 500);
    state.netpulseSearch = enabled;
    return demoApi.netpulse();
  },
  confirmNetPulse: async () => { await wait(400, 900); return demoApi.netpulse(); },
  restartAgent: async () => { await wait(200, 500); return { ok: true }; },

  // mqtt (integración #398): conexión sana en la demo
  mqtt: () => get({
    ...state.mqtt,
    configured: state.mqtt.host !== "",
    connected: state.mqtt.enabled,
    last_publish: state.mqtt.enabled ? new Date(Date.now() - 20_000).toISOString() : undefined,
    version: "v0.72.18",
  }),
  setMqtt: async (cfg) => {
    await wait(500, 900);
    state.mqtt = {
      enabled: cfg.enabled,
      host: cfg.host || state.mqtt.host,
      port: cfg.port || state.mqtt.port,
      user: cfg.user ?? state.mqtt.user,
      node_id: cfg.nodeId || state.mqtt.node_id,
      interval: cfg.interval || state.mqtt.interval,
      tls: cfg.tls ?? state.mqtt.tls,
      tls_insecure: cfg.tlsInsecure ?? state.mqtt.tls_insecure,
    };
    return {
      ...state.mqtt,
      configured: state.mqtt.host !== "",
      connected: state.mqtt.enabled,
      last_publish: state.mqtt.enabled ? new Date().toISOString() : undefined,
      version: "v0.72.18",
    };
  },
  testMqtt: async (cfg) => {
    await wait(600, 1200);
    if (!cfg.host) return { ok: false, error: "host is required" };
    if (cfg.host.includes("fail")) return { ok: false, error: "connection refused" };
    return { ok: true };
  },
  mcp: () => get({ ...state.mcp, tools: 10, url: `${window.location.origin}/mcp` }),
  setMcp: async (cfg) => {
    await wait(400, 800);
    const token = cfg.token.trim();
    if (cfg.enabled && token.length < 16) throw new Error("a token of at least 16 characters is required to enable the endpoint");
    state.mcp = {
      enabled: cfg.enabled,
      token: token || state.mcp.token,
      rate_per_min: cfg.rate_per_min || state.mcp.rate_per_min,
    };
    return { ...state.mcp, tools: 10, url: `${window.location.origin}/mcp` };
  },
  newMcpToken: async () => {
    await wait(200, 500);
    return { token: Array.from(crypto.getRandomValues(new Uint8Array(32))).map((b) => b.toString(16).padStart(2, "0")).join("") };
  },
  parental: () => get({ rules: state.parental.rules, ts: Date.now() }),
  setParental: async (rule) => {
    await wait(800, 1200);
    state.parental.rules[rule.mac] = { ...rule };
    return { rules: state.parental.rules, ts: Date.now() };
  },
  deleteParental: async (mac) => {
    await wait(800, 1200);
    delete state.parental.rules[mac];
    return { rules: state.parental.rules, ts: Date.now() };
  },
  quotas: () => get({ ...state.quota }),
  setQuota: async (q) => {
    await wait(800, 1500);
    state.quota.quotas[q.mac] = { ...q };
    const prev = state.quota.usage[q.mac]?.used ?? 0;
    state.quota.usage[q.mac] = {
      used: prev,
      limit: q.limit,
      remaining: Math.max(0, q.limit - prev),
      period: q.period,
      throttled: false,
      exceeded: prev >= q.limit,
    };
    return { ...state.quota };
  },
  deleteQuota: async (mac) => {
    await wait(800, 1500);
    delete state.quota.quotas[mac];
    delete state.quota.usage[mac];
    return { ...state.quota };
  },

  // wifi
  wifi: () => get({ interfaces: state.wifi }),
  wifiSchedule: () => get({ schedules: state.wifischedule }),
  setWifiSchedule: async (sched) => {
    const st = state.wifischedule.find((x) => x.section === sched.section);
    const off = sched.paused || (sched.enabled && sched.days.length > 0);
    if (st) {
      st.schedule = sched;
      st.disabled = off;
      st.off_by_schedule = off;
      const w = state.wifi.find((x) => x.section === sched.section);
      if (w) w.disabled = off;
    }
    return write({ schedules: state.wifischedule });
  },
  wifiKey: async () => { await wait(80, 200); return { key: "demo-passkey-1234" }; },
  wifiChan: () => get({ radios: state.wifichan, down_radios: [] }),
  wifiRadar: () => get({
    events: [{ time: "Sat Dec  5 21:14:02 2026", device: "wlan1", channel: 52, freq_mhz: 5260, line: "wlan1: DFS-RADAR-DETECTED freq=5260 chan=52" }],
    log_read: true,
  }),
  setWifiChan: async (edit) => {
    const r = state.wifichan.find((x) => x.radio === edit.radio);
    const w = state.wireless.find((x) => x.name === edit.radio);
    if (r && r.suggestion) {
      r.channel = edit.channel;
      r.width = edit.width;
      // Like the router: the radio keeps its mode family, only the width moves.
      const family = /^(EHT|HE|VHT|HT)/.exec(w?.htmode || r.htmode)?.[1] ?? "HE";
      r.htmode = `${family}${edit.width}`;
      r.suggestion.channel = edit.channel;
      r.suggestion.width = edit.width;
      r.suggestion.htmode = r.htmode;
      r.suggestion.reason = "current_ok";
      if (r.plan) {
        r.plan.channel = edit.channel;
        r.plan.width = edit.width;
        r.plan.htmode = r.htmode;
        r.plan.recommended = edit.channel;
        r.plan.reason = "current_ok";
      }
    }
    // Both stores describe the same radio: applying a channel here must show
    // up in the radio editor too (#1671).
    if (w) {
      w.channel = String(edit.channel);
      if (r) w.htmode = r.htmode;
    }
    return write(w ?? state.wireless[0]);
  },
  setWifi: async (edit) => {
    const w = state.wifi.find((x) => x.section === edit.section);
    if (w) {
      if (edit.ssid !== undefined) w.ssid = edit.ssid;
      if (edit.encryption !== undefined) w.encryption = edit.encryption;
      if (edit.hidden !== undefined) w.hidden = edit.hidden;
      if (edit.disabled !== undefined) w.disabled = edit.disabled;
      if (edit.key !== undefined) w.has_key = edit.key.length > 0;
    }
    return write(w ?? state.wifi[0]);
  },
  setWifiRadio: async (edit) => {
    const r = state.wireless.find((x) => x.name === edit.radio);
    if (r) {
      if (edit.channel !== undefined) r.channel = edit.channel;
      if (edit.htmode !== undefined) r.htmode = edit.htmode;
      if (edit.txpower) r.txpower = edit.txpower;
      if (edit.country !== undefined) r.country = edit.country;
      // Keep the channel probe in step with the radio editor (#1671).
      const c = state.wifichan.find((x) => x.radio === edit.radio);
      if (c) {
        const ch = Number(r.channel);
        if (Number.isFinite(ch) && ch > 0) c.channel = ch;
        if (r.htmode) {
          c.htmode = r.htmode;
          const m = /(\d+)/.exec(r.htmode);
          if (m) c.width = Number(m[1]);
        }
        if (c.suggestion) {
          c.suggestion.channel = c.channel;
          c.suggestion.width = c.width;
          c.suggestion.htmode = c.htmode;
          c.suggestion.reason = "current_ok";
        }
        if (c.plan) {
          c.plan.channel = c.channel;
          c.plan.width = c.width;
          c.plan.htmode = c.htmode;
          c.plan.recommended = c.channel;
          c.plan.reason = "current_ok";
        }
      }
    }
    return write(r ?? state.wireless[0]);
  },

  // almacenamiento
  storage: () => get(state.storage),
  usteerProfile: async () => demoUsteerProfile(),
  setUsteerConfig: async () => {
    await wait(300, 700);
    return { status: "applied" as const, rolled_back: false, state: demoUsteerProfile() };
  },
  startUsteer: async () => {
    await wait(300, 700);
    return { ...demoUsteerProfile(), running: true };
  },
  fleetUsteerPreflight: async () => {
    const profile = demoUsteerProfile();
    return {
      ok: true,
      nodes: [
        { id: "local", name: "Casa", address: "192.168.8.1", local: true, reachable: true, profile },
        { id: "n2", name: "AP salón", address: "192.168.8.2", local: false, reachable: true, profile },
        { id: "n3", name: "AP estudio", address: "192.168.8.3", local: false, reachable: true, profile },
      ],
      issues: [],
    };
  },
  fleetTopology: () => get(structuredClone(D.demoTopology)),
  fleetUsteerApply: async (nodes: string[]) => {
    await wait(1200, 1800);
    const names: Record<string, string> = { local: "Casa", n2: "AP salón", n3: "AP estudio" };
    const addrs: Record<string, string> = { local: "192.168.8.1", n2: "192.168.8.2", n3: "192.168.8.3" };
    const profile = demoUsteerProfile();
    return {
      ok: true,
      results: nodes.map((id) => ({
        id, name: names[id] ?? id, address: addrs[id] ?? "", local: id === "local",
        ok: true, restarted: true, profile,
      })),
    };
  },
  setStorageService: async (name, action) => {
    await wait(800, 1500);
    const s = state.storage.services.find((x) => x.name === name);
    if (s) { s.enabled = s.running = action === "enable"; }
    return { status: "ok" };
  },
  mountStorage: async ({ device, target, read_only }) => {
    await wait(800, 1500);
    const d = state.storage.devices.find((x) => x.path === device);
    if (d) {
      d.mount_point = target;
      d.managed = true;
      d.fs_type = read_only ? "vfat (ro)" : "vfat";
    }
    return state.storage;
  },
  unmountStorage: async (target) => {
    await wait(600, 1200);
    const d = state.storage.devices.find((x) => x.mount_point === target);
    if (d) { d.mount_point = undefined; d.managed = false; }
    return state.storage;
  },
  setStoragePaths: async (service, paths) => {
    await wait(900, 1500);
    const s = state.storage.services.find((x) => x.name === service);
    if (s) s.paths = paths;
    return state.storage;
  },
  installStorageService: async (name) => {
    await wait(1200, 1800);
    const s = state.storage.services.find((x) => x.name === name);
    if (s) { s.installed = true; s.enabled = false; s.running = false; }
    return { status: "installed" };
  },

  // espacio en disco (#1169)
  disk: () => get(state.disk),
  cleanDisk: async (id) => {
    await wait(900, 1600);
    const c = state.disk.consumers.find((x) => x.id === id);
    if (c) {
      c.size_bytes = 0;
      c.cleanable = false;
      c.detail = undefined;
    }
    return state.disk;
  },

  // flota
  fleet: () => get({
    nodes: state.fleet,
    can_manage: true,
    managed_by: "",
    manager: { id: "netgrip-demo", name: "NetGrip demo", address: "192.168.1.1:8090" },
    self: { id: "netgrip-demo", name: "NetGrip demo", address: "192.168.1.1:8090" },
  }),
  fleetClaim: async (fromAddress) => {
    await wait(300, 600);
    return { code: "DEMO-CODE-ABCD-EFGH-IJKL-MNOP-QRST-UVWX", expires_in: 600, from_address: fromAddress };
  },
  fleetClaimConfirm: async () => { await wait(300, 600); return { status: "manager" }; },
  fleetHandover: async (req) => {
    await wait(800, 1400);
    const target = state.fleet.find((n) => n.id === req.to_id);
    return { status: "handed_over", manager: { id: req.to_id || "new", name: target?.name || req.to_address, address: req.to_address }, imported: state.fleet.length };
  },
  fleetReboot: async (ids, all) => {
    await wait(600, 1200);
    const targets = all ? state.fleet : state.fleet.filter((n) => ids.includes(n.id));
    return {
      results: targets.map((n) => ({ id: n.id, name: n.name, state: n.reachable ? "applied" : "unconfirmed" })),
    };
  },
  fleetSqm: async (ids, all) => {
    await wait(700, 1400);
    const targets = all ? state.fleet : state.fleet.filter((n) => ids.includes(n.id));
    return {
      results: targets.map((n, i) => ({
        id: n.id,
        name: n.name,
        state: i === 0 ? "rolled_back" : "applied",
        error: i === 0 ? "sqm reload failed" : undefined,
      })),
    };
  },
  fleetWifiDrift: () => get({
    equal: true, ssid_mismatch: false, key_mismatch: false, keys_compared: true, unreachable: 0,
    members: [
      { id: "gw", name: "casa", local: true, reachable: true, ssids: ["CasaGarcia"] },
      ...state.fleet.map((n) => ({ id: n.id, name: n.name, local: false, reachable: n.reachable, error: n.error, ssids: n.reachable ? ["CasaGarcia"] : [] })),
    ],
  }),
  fleetDrift: () => get({
    nodes: [
      {
        id: "gw", name: "casa", local: true, reachable: true, has_baseline: true,
        snapshot_id: "20261221-120000", snapshot_ts: Math.floor(Date.now() / 1000), changes: 2,
        configs: [
          { config: "dhcp", lines: [{ kind: "added" as const, text: "option dns '1.1.1.1'" }] },
          { config: "firewall", lines: [], order_changed: true },
        ],
      },
      ...state.fleet.map((n) => ({
        id: n.id, name: n.name, local: false, reachable: n.reachable, error: n.error,
        has_baseline: n.reachable, changes: 0, configs: [],
      })),
    ],
    drifted: 1,
    unreachable: state.fleet.filter((n) => !n.reachable).length,
    no_baseline: 0,
  }),
  fleetDriftBaseline: (id) => get({
    id, name: state.fleet.find((n) => n.id === id)?.name || id, local: false, reachable: true,
    has_baseline: true, changes: 0, configs: [],
  }),
  fleetWifi: async (ids, all, cfg) => {
    await wait(700, 1400);
    const targets = all ? state.fleet : state.fleet.filter((n) => ids.includes(n.id));
    return {
      results: targets.map((n, i) => ({
        id: n.id,
        name: n.name,
        state: i === 0 ? "skipped" : "applied",
        error: i === 0 ? `no AP broadcasts "${cfg.from_ssid}" on this node` : undefined,
        detail: i === 0 ? undefined : "2 interfaces",
      })),
    };
  },
  fleetMonitor: () =>
    get({
      checked_at: Math.floor(Date.now() / 1000),
      nodes: state.fleet.map((n) => ({
        id: n.id,
        name: n.name,
        address: n.address,
        online: n.reachable,
        since: Math.floor(Date.now() / 1000) - 3600,
      })),
    }),
  // Demo: two changes already recorded, one of them already undone, so the
  // card shows every state without the visitor having to make a change.
  changes: () =>
    get({
      capped: false,
      changes: [
        { id: "demo-2", time: Math.floor(Date.now() / 1000) - 300, configs: ["wireless"], reloads: ["wireless"], blobs: {} },
        { id: "demo-1", time: Math.floor(Date.now() / 1000) - 5400, configs: ["network", "firewall"], reloads: ["network", "firewall"], blobs: {}, undone: true },
      ],
    }),
  undoChange: async (_id) => {
    await wait(400, 800);
    return { status: "applied", configs: ["network"], confirm: openDemoConfirm() };
  },
  audit: () =>
    get({
      entries: [
        { time: Math.floor(Date.now() / 1000) - 120, subject: "owner", method: "POST", path: "/api/sqm", status: 200, ip: "192.168.1.20" },
        { time: Math.floor(Date.now() / 1000) - 900, subject: "phone", method: "POST", path: "/api/wifi", status: 403, ip: "192.168.1.31" },
      ],
    }),
  email: () =>
    get({
      enabled: false,
      host: "smtp.example.com",
      port: 587,
      security: "starttls",
      user: "",
      from: "router@example.com",
      to: "yo@example.com",
      has_password: false,
    }),
  setEmail: async (cfg) => {
    await wait(400, 800);
    return { ...cfg, password: undefined, has_password: Boolean(cfg.password) };
  },
  testEmail: async () => {
    await wait(600, 1200);
    return { ok: true };
  },
  addFleetNode: async (node) => {
    await wait(800, 1500);
    state.fleet.push({ id: node.id, name: node.name, address: node.address, reachable: true, current_version: "0.1.2", latest_version: "0.1.2", update_available: false });
    return { status: "ok" };
  },
  deleteFleetNode: async (id) => {
    await wait(400, 800);
    state.fleet = state.fleet.filter((n) => n.id !== id);
    return { status: "ok" };
  },
  setFleetAddress: async (id, address) => {
    await wait(300, 600);
    const n = state.fleet.find((x) => x.id === id);
    if (n) n.address = address;
    return { status: "ok" };
  },
  acceptFleetCertificate: async (id) => {
    await wait(300, 600);
    const n = state.fleet.find((x) => x.id === id);
    if (n) { n.reachable = true; n.problem = undefined; n.new_fingerprint = undefined; n.error = undefined; }
    return { status: "accepted" };
  },
  authorizeFleetNode: async () => { await wait(500, 900); return { status: "taken_over" }; },
  fleetTakeover: async () => {
    await wait(500, 900);
    return {
      status: "manager",
      manager: { id: "demo", name: "NetGrip Demo", address: "192.168.1.1:8090" },
      previous: { id: "old", name: "Old Gateway", address: "192.168.1.254:8090" },
      needs_password: state.fleet.length,
    };
  },
  fleetLeave: async () => { await wait(300, 600); return { status: "detached" }; },
  checkFleetNode: async (id) => {
    await wait(400, 900);
    const n = state.fleet.find((x) => x.id === id);
    if (!n) throw new Error("nodo no encontrado");
    return n;
  },
  checkAllFleet: async () => { await wait(600, 1200); return { nodes: state.fleet }; },
  discoveredFleet: () => get({ peers: state.discoveredFleet }),
  adoptFleetPeer: async (peer) => {
    await wait(800, 1500);
    state.fleet.push({ id: peer.id, name: peer.name, address: peer.address, reachable: true, current_version: "0.1.2", latest_version: "0.1.2", update_available: false });
    state.discoveredFleet = state.discoveredFleet.filter((p) => p.id !== peer.id);
    return { status: "ok" };
  },
  updateFleetNode: async (id) => {
    await wait(800, 1500);
    const n = state.fleet.find((x) => x.id === id);
    if (n) { n.current_version = n.latest_version; n.update_available = false; }
    return { status: "ok" };
  },
  fleetDiscoveryConfig: () => get({ enabled: true }),
  setFleetDiscoveryConfig: async (enabled: boolean) => {
    await wait(200, 400);
    return { enabled };
  },
  lanServices: () => get(state.lanServices),
  upsertLanService: async (svc) => {
    await wait(600, 1200);
    const id = svc.id || svc.name.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "service";
    const existing = state.lanServices.services.find((s) => s.id === id);
    if (existing) {
      Object.assign(existing, svc, { id, ok: true, latency_ms: 8, http_status: 200, resolved_ip: "192.168.8.10", error: undefined });
    } else {
      state.lanServices.services.push({ ...svc, id, ok: true, latency_ms: 8, http_status: 200, resolved_ip: "192.168.8.10" });
    }
    return { ...state.lanServices };
  },
  deleteLanService: async (id) => {
    await wait(400, 800);
    state.lanServices.services = state.lanServices.services.filter((s) => s.id !== id);
  },
  discoverLanServices: () => get(D.demoLanDiscovery),
};

function demoUsteerProfile() {
  return {
    installed: true,
    running: true,
    network: ["lan"],
    aggressiveness: 2,
    band_steering_threshold: 5,
    band_steering_interval: 30000,
    band_steering_min_snr: -55,
    signal_diff_threshold: 8,
    roam_scan_snr: -65,
    ssid_list: [],
    aggressiveness_mac_list: ["9c:b6:d0:12:ab:77,0"],
    remote_hosts: ["192.168.8.2", "192.168.8.3"],
    ifaces: [{
      section: "default_radio0", device: "radio0", network: "lan", ssid: "CasaGarcia",
      encryption: "sae-mixed", k: true, v: true, r: true, mobility_domain: "2025",
      random_bssid: false,
    }],
  };
}

const demoApkWorld: import("../types").ApkWorldEntry[] = [
  { name: "netgrip", pinned: true, version: "0.88.0-r1" },
  { name: "busybox", pinned: false },
  { name: "dnsmasq", tag: "netgrip", pinned: false },
];

function demoApkTrust(): import("../types").ApkTrustProbe {
  return {
    applicable: true,
    keys: [{ file: "netgrip-feed.pem", sha256: "9f2c41a8d3b6c0e5a7f1d2c3b4a5968778695a4b3c2d1e0f", type: "PUBLIC KEY" }],
    world: demoApkWorld.map((e) => ({ ...e })),
  };
}

const demoStartup: import("../types").StartupService[] = [
  { name: "dnsmasq", enabled: true, s_link: "S19dnsmasq", script: true },
  { name: "dropbear", enabled: true, s_link: "S19dropbear", script: true },
  { name: "netgrip", enabled: true, s_link: "S95netgrip", script: true },
];

const demoPassthrough = { available: true, enabled: false, upstream: "wan6", prefix: "2001:db8:1234:5600::/56" };
