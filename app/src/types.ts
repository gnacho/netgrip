export interface Board {
  model: string;
  hostname: string;
  kernel: string;
  release?: { distribution: string; version: string; revision: string };
}

export interface SystemInfo {
  uptime: number;
  load: number[];
  memory: { total: number; free: number; available: number; cached: number; buffered: number };
  root: { total: number; free: number };
}

export interface WanStatus {
  present: boolean;
  up: boolean;
  uptime: number;
  ipv4: string[];
  gateway?: string;
  dns: string[];
}

export interface WirelessClient {
  mac: string;
  signal?: number;
}

export interface WirelessInterface {
  ifname: string;
  ssid: string;
  encryption: string;
  disabled: boolean;
  hidden: boolean;
  bssid: string;
  rname: string;
  clients: WirelessClient[];
}

export interface WirelessRadio {
  name: string;
  up: boolean;
  band: string;
  channel: string;
  htmode: string;
  txpower: number;
  interfaces: WirelessInterface[];
}

export interface Lease {
  expires: string;
  mac: string;
  ip: string;
  hostname: string;
}

export interface IPv6Probe {
  state: "enabled" | "disabled" | "partial";
  lan_ipv6: string;
  odhcpd_enabled: boolean;
  ra_mode: string;
  dhcpv6_mode: string;
}

export interface IPv6SetResult {
  status: "applied" | "rolled_back" | "failed";
  rolled_back: boolean;
  state: IPv6Probe;
  error?: string;
}

/** Programación de la actualización de firmware (owut). */
export interface SysUpdateSchedule {
  config: { enabled: boolean; intervalHours: number; windowStart: number; windowEnd: number };
  state: { lastCheck: number; lastResult: string; lastApply: number; lastVersion: string };
}

export interface UpdateCheck {
  available: boolean;
  same_version: boolean;
  owut_present: boolean;
  version_from: string;
  version_to: string;
  out_of_date_packages: number;
  warnings: string[];
  safe_to_proceed: boolean;
  missing_packages: string[];
  safe_with_reinstall: boolean;
}

export interface WGPeer {
  section: string;
  name: string;
  public_key: string;
  allowed_ips: string[];
  admin: boolean;
}

/** WireGuard tunnel run by the GL.iNet firmware (read-only for NetGrip). */
export interface GLTunnel {
  iface: string;
  address: string;
  port: string;
  public_key: string;
  peers: WGPeer[];
  running: boolean;
}

export interface WGProbe {
  installed: boolean;
  /** Nombre externo configurado (dominio o IP) para las configs de cliente. */
  endpoint: string;
  /** DDNS ya configurado, propuesto como nombre externo. */
  suggested_endpoint?: string;
  active: boolean;
  running: boolean;
  port: string;
  address: string;
  public_key: string;
  peers: WGPeer[];
  /** "gl_firmware" when the GL.iNet firmware manages WireGuard here */
  managed_by?: string;
  gl_tunnels: GLTunnel[];
}

export interface ModuleResult<T> {
  status: "applied" | "rolled_back" | "failed";
  rolled_back: boolean;
  state: T;
  error?: string;
  /** Set when the change arms a revert timer (connectivity-risky saves). */
  confirm?: { id: string; expires: number };
}

export interface DDNSEntry {
  section: string;
  enabled: boolean;
  running: boolean;
  service_name: string;
  domain: string;
  lookup_host: string;
  username: string;
  registered_ip: string;
  last_update: string;
}

export interface DDNSProbe {
  installed: boolean;
  entries: DDNSEntry[];
  wan_ip: string;
}

export interface MDNSProbe {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  domain: string;
}

export interface SQMProbe {
  installed: boolean;
  /** El router tiene la página de ajustes avanzados de SQM. */
  web_ui_app: boolean;
  has_wan: boolean;
  active: boolean;
  running: boolean;
  interface: string;
  download: string;
  upload: string;
  profile: string;
  qdisc: string;
  script: string;
}

export interface BufferbloatResult {
  baseline_ms: number;
  loaded_ms: number;
  delta_ms: number;
  grade: string;
  timestamp: string;
  samples_loaded: number[];
}

export interface OVPNClient {
  name: string;
}

export interface OVPNProbe {
  installed: boolean;
  has_pki: boolean;
  active: boolean;
  running: boolean;
  port: string;
  subnet: string;
  clients: OVPNClient[];
  /** Stable hostname configured for client configs ("" when unset). */
  public_host: string;
  /** Current WAN IPv4, shown while no stable host is set. */
  wan_ip: string;
  /** DDNS domains already managed by this router, as suggestions. */
  ddns_domains: string[];
}

export interface PkgUpgrade {
  name: string;
  current: string;
  available: string;
}

export interface OptionalPackage {
  id: string;
  packages: string[];
  i18n_key: string;
  module: string;
  installed: boolean;
  /** false when the firmware's feeds do not offer the package at all. */
  available?: boolean;
}

export interface IoTProbe {
  active: boolean;
  ssid: string;
  band: string;
  isolated: boolean;
  ifaces: string[];
  clients: number;
}

export interface FwdRule {
  section: string;
  name: string;
  src_dport: string;
  dest_ip: string;
  dest_port: string;
  proto: string;
  /** "forward": DNAT to a host on the LAN. "input": a port on the router
   *  itself (a VPN listener, an exposed admin page). */
  kind?: "forward" | "input";
  /** Created by NetGrip, so it can be removed from here. Rules set up in
   *  outside NetGrip or by hand are listed read-only. */
  managed?: boolean;
}

export interface FwdProbe {
  has_wan: boolean;
  firewall: boolean;
  rules: FwdRule[];
  /** LAN address of the router itself. A forward pointing at it is not a
   *  service on another machine. */
  router_ip?: string;
}

/** One internet connection. `name` is the UCI network section, which is also
 *  the name mwan3 addresses it by. */
/** Cómo se comprueba un enlace (#827): cada cuántos segundos, cuántos fallos
 *  lo dan por caído y cuántos aciertos lo devuelven. */
export interface TrackSensitivity {
  interval: number;
  down: number;
  up: number;
}

export interface WanCandidate {
  name: string;
  proto: string;
  device?: string;
  l3_device?: string;
  /** Physical socket, when the uplink has one (a modem does not). */
  port?: string;
  up: boolean;
  /** Carrying traffic right now. */
  active: boolean;
  /** The preferred uplink, in failover mode. */
  primary: boolean;
  /** mwan3's own verdict on the link; absent when it is not running. */
  online?: string;
  tracking?: string;
  share_pct: number;
  ipv4: string[];
  gateway?: string;
  metric: number;
  uptime: number;
  weight: number;
  balance: boolean;
  /** Mobile broadband: traffic over it usually costs money. */
  metered: boolean;
  managed: boolean;
  track: string[];
  /** Timings this link is probed with today (#827). */
  sensitivity?: TrackSensitivity;
  /** Which signal qualified it: zone | route | marker. */
  reason: string;
}

/** What the panel asks for. Weights and balance only mean anything while
 *  balancing; primary only in failover. */
/** DMZ (#828): un equipo de la LAN recibe todo el tráfico entrante. */
export interface DMZProbe {
  applicable: boolean;
  enabled: boolean;
  host?: string;
  /** Hay una DMZ creada fuera del panel: se muestra, no se toca. */
  foreign: boolean;
  lan_subnet?: string;
  devices?: { ip: string; name?: string; mac?: string }[];
}

export interface MultiWanRequest {
  mode: string;
  primary?: string;
  weights?: Record<string, number>;
  balance?: Record<string, boolean>;
  track?: Record<string, string[]>;
  sensitivity?: Record<string, TrackSensitivity>;
  sticky?: boolean;
  confirm_foreign?: boolean;
}

export interface MultiWanProbe {
  applicable: boolean;
  candidates: WanCandidate[];
  multi_wan_possible: boolean;
  installed: boolean;
  enabled: boolean;
  running: boolean;
  /** off | failover | balance | custom ("custom" = configured outside NetGrip). */
  mode: string;
  managed: boolean;
  foreign: boolean;
  foreign_sections: string[];
  primary_iface?: string;
  active_policy?: string;
  /** Each device stays on one connection while balancing. */
  sticky: boolean;
  default_track: string[];
  package_id: string;
  config_present: boolean;
}

export interface TSProbe {
  installed: boolean;
  running: boolean;
  state: string;
  auth_url?: string;
  ips: string[];
}

export interface GuestProbe {
  gateway: boolean;
  active: boolean;
  ssid: string;
  subnet: string;
  isolate: boolean;
  ifaces: string[];
  clients: number;
  gl_conflict: boolean;
}

export interface CaptivePortalProbe {
  applicable: boolean;
  installed: boolean;
  active: boolean;
  running: boolean;
  interface: string;
  title: string;
  message: string;
  has_access_code: boolean;
  session_minutes: number;
  custom_html: boolean;
  has_image: boolean;
}

export interface IfaceCounters {
  name: string;
  rx_bytes: number;
  tx_bytes: number;
}

export interface EthDevice {
  mac: string;
  name?: string;
}

export interface EthPort {
  name: string;
  wan: boolean;
  up: boolean;
  speed_mbps: number;
  devices: EthDevice[];
}

export interface ModeProbe {
  role?: "router" | "ap" | "switch";
  mode: "router" | "ap";
  hardware_class: "router" | "ap" | "switch";
  wan_in_bridge: boolean;
  wan_configured: boolean;
  dnsmasq_on: boolean;
  firewall_on: boolean;
  has_wifi: boolean;
  port_count: number;
  /** The server offers POST /api/mode/apply, which answers before the
   *  network restarts. Older servers omit it and the panel keeps using the
   *  synchronous POST (#819). */
  async_apply?: boolean;
}

/** State of an asynchronous mode change, polled after POST /api/mode/apply. */
export interface ModeApplyState {
  running: boolean;
  target?: "router" | "ap";
  status: "running" | "applied" | "rolled_back" | "failed";
  error?: string;
}

export interface PanelAccess {
  /** Puerto configurado, el mismo que lee /etc/init.d/netgrip (8090 por defecto). */
  http_port: number;
  https_enabled: boolean;
  force_https: boolean;
  session_ttl: string;
  /** Puerto en el que escucha de verdad este proceso (0 = el servidor no lo ha dicho). */
  serving_port?: number;
  /** Esquema real del proceso; solo vale si serving_port > 0. */
  serving_https?: boolean;
  /** Puerto anterior mientras un cambio de acceso espera confirmación. */
  pending_from?: number;
  /** Esquema del puerto anterior (true = HTTPS), para revertir los dos a la vez. */
  pending_from_https?: boolean;
  /** Momento (RFC3339) en el que ese cambio se revierte solo. */
  pending_until?: string;
  /** Identificador del cambio pendiente: solo ese id puede confirmarlo. */
  pending_id?: string;
  /** Puerto al que va el panel con el cambio pendiente. */
  pending_to_port?: number;
  /** Esquema al que va el panel con el cambio pendiente (true = HTTPS). */
  pending_to_https?: boolean;
}

export interface WebAccess {
  /** La interfaz web del router está instalada (lo pone el servidor; el
   *  cliente no lo envía al guardar). */
  installed?: boolean;
  http_port: number;
  https_port: number;
  force_https: boolean;
  enabled: boolean;
  /** uhttpd tiene un listener HTTP real (los puertos llevan valores por defecto). */
  http_listening?: boolean;
}

export interface SSHAccess {
  enabled: boolean;
  port: string;
}

/** Un acceso web de administración que aún responde en claro. */
export interface PlainAccess {
  service: "panel" | "web";
  port: number;
}

/** El interruptor único de acceso seguro: NetGrip en 443 y LuCI en 4443. */
export interface SecureAccess {
  enabled: boolean;
  /** La disposición recomendada: NetGrip 443 sin puerto y LuCI 4443 con redirect. */
  recommended: boolean;
  plain: PlainAccess[];
  /** Hay un estado anterior guardado al que volver al apagar el interruptor. */
  previous: boolean;
}

export interface AccessProbe {
  panel: PanelAccess;
  web: WebAccess;
  ssh: SSHAccess;
  secure: SecureAccess;
}

export interface RemoteAccess {
  applicable: boolean;
  ping_wan: boolean;
  remote_https: boolean;
  remote_ssh: boolean;
}

export interface Reservation {
  mac: string;
  ip: string;
  name?: string;
  /** Creada por NetGrip: es la unica que borra el boton de vaciar. */
  managed: boolean;
}

export interface DHCPConfig {
  enabled: boolean;
  start: number;
  limit: number;
  lease_time: number;
  gateway?: string;
  dns1?: string;
  dns2?: string;
}

export interface LANConfig {
  applicable: boolean;
  ipaddr: string;
  netmask: string;
  ap_isolation: boolean;
  dhcp: DHCPConfig;
  reservations: Reservation[];
}

export interface HostEntry {
  ip: string;
  hostname: string;
}

/** Clock state of the router (#822). Zone may be "" on an image that never
 *  set one, which is what leaves every date in the panel in UTC. */
export interface TimeProbe {
  applicable: boolean;
  zone: string;
  posix_tz: string;
  ntp_server: string;
  ntp_enabled: boolean;
  ntp_synced: boolean;
  local_time: string;
  utc: string;
  zones: TimeZone[];
}

export interface TimeZone {
  id: string;
  label: string;
}

export interface DNSConfig {
  applicable: boolean;
  rebind_protection: boolean;
  override_dns: boolean;
  dns_vpn: boolean;
  force_dns: boolean;
  adguard_active: boolean;
  adguard_installed: boolean;
  adguard_running: boolean;
  adguard_protection: boolean;
  /** Guardia DNS (#1085): engaged = dnsmasq responde desde sus upstreams
   *  porque AdGuard Home dejo de contestar. */
  adguard_fallback?: {
    protected: boolean;
    engaged: boolean;
    servers?: string[];
    last_probe?: number;
    last_ok: boolean;
  };
  adguard_has_backup: boolean;
  /** Redirect of LAN DNS straight to AdGuard (#671), so its statistics see
   *  each device instead of the router. */
  adguard_clients: boolean;
  /** Global dnsmasq servers other than the AdGuard listener. With noresolv set
   *  they are still used, so their queries bypass AdGuard (#673). */
  adguard_other_forwarders?: string[];
  adguard_dns_port?: number;
  /** Credential ownership (#424): "managed" (panel can show/rotate),
   *  "external" (set up in AdGuard itself, never touched) or "none". */
  adguard_credentials?: string;
  /** DoH (#364): active upstreams, current list (capped at 8) and the
   *  provider presets the UI offers (backend single source of truth). */
  doh_enabled: boolean;
  doh_upstreams: string[];
  doh_providers: { id: string; url: string }[];
  hosts: HostEntry[];
  /** Memoria y listas de AdGuard (#1016). AdGuard duplica los filtros
   *  mientras actualiza una lista, así que el pico decide si el router
   *  aguanta la siguiente actualización. */
  adguard_rss_kb?: number;
  adguard_peak_rss_kb?: number;
  adguard_mem_total_kb?: number;
  adguard_mem_available_kb?: number;
  adguard_rules?: number;
  adguard_lists?: number;
  adguard_memory_warning?: boolean;
  adguard_rules_warning?: boolean;
}

export interface AdGuardCredentials {
  state: string;
  username?: string;
  password?: string;
}

export interface WifiUI {
  section: string;
  radio: string;
  ifname: string;
  band: string;
  ssid: string;
  encryption: string;
  has_key: boolean;
  hidden: boolean;
  mac: string;
  bssid: string;
  disabled: boolean;
  clients: { mac: string; signal?: number }[];
}

export interface WifiSchedule {
  section: string;
  enabled: boolean;
  days: number[];
  start: string;
  end: string;
  paused: boolean;
}

export interface WifiScheduleState {
  section: string;
  ifname: string;
  ssid: string;
  disabled: boolean;
  off_by_schedule: boolean;
  schedule?: WifiSchedule;
}

export interface WifiChanNeighbor {
  bssid: string;
  ssid: string;
  freq: number;
  channel: number;
  signal: number;
  width: number;
}

export interface WifiChanSuggestion {
  channel: number;
  width: number;
  htmode: string;
  reason: string;
  confidence: "high" | "medium" | "low";
}

/** Resultado del sondeo de canales. `down_radios` nombra las radios que
 *  existen pero están caídas: sin esa lista, "no hay radios" y "el escaneo
 *  falló" se pintaban con el mismo mensaje (#903). */
export interface WifiChanProbe {
  radios: WifiChanRadio[];
  down_radios: string[];
}

export interface WifiChanRadio {
  radio: string;
  band: string;
  ifname: string;
  channel: number;
  width: number;
  htmode: string;
  utilization: number;
  noise: number;
  neighbors: WifiChanNeighbor[];
  scan_complete: boolean;
  suggestion?: WifiChanSuggestion;
  /** Plan de toda la banda con el motor portado de NetPulse (#846). */
  plan?: ChannelPlan;
}

/** Una entrada del plan: un canal en 2,4 GHz o un bloque a su ancho. */
export interface ChannelScore {
  channel: number;
  /** Carga ponderada; menor es más limpio. */
  score: number;
  neighbors: number;
  /** dBm de la vecina más fuerte contada; 0 cuando no hay. */
  strongest: number;
  dfs: boolean;
  recommendable: boolean;
}

export interface ChannelPlan {
  radio: string;
  band: string;
  channel: number;
  width: number;
  htmode: string;
  utilization: number;
  scan_error?: string;
  scores: ChannelScore[];
  recommended: number;
  current_score: number;
  best_score: number;
  reason: string;
  confidence: string;
}

/** Cómo confina el paquete a AdGuard Home (#1085). */
export interface AdGuardJailProbe {
  installed: boolean;
  user: string;
  group: string;
  work_dir: string;
  config: string;
  no_update_check: boolean;
  jail: boolean;
  capabilities: boolean;
  run_user?: string;
  warnings: string[];
}

export interface OffloadProbe {
  applicable: boolean;
  software: boolean;
  hardware: boolean;
  hardware_known: boolean;
  hardware_active: boolean;
}

// usteer mesh AP/client types.
export interface UsteerClient {
  mac: string;
  signal: number;
}
export interface UsteerAP {
  bssid: string;
  ssid: string;
  hostname: string;
  iface: string;
  channel: number;
  freq: number;
  util: number;
  num_sta: number;
  local: boolean;
  clients: UsteerClient[];
}


export interface Client {
  name: string;
  ip?: string;
  mac: string;
  type: "wifi24" | "wifi5" | "wifi6" | "cable";
  device_type?: string;
  iface?: string;
  signal?: number;
  rx_bytes: number;
  tx_bytes: number;
  self: boolean;
  reserved: boolean;
  reservable: boolean;
  blocked: boolean;
  blocked_on?: string[];
  blockable: boolean;
  parental_blocked?: boolean;
  parental_next?: string;
  lease_expiry?: number;
  lease_source?: "local" | "gateway";
  ip_source?: "arp";
  quota_used?: number;
  quota_limit?: number;
  quota_remaining?: number;
  quota_period?: string;
  quota_throttled?: boolean;
  quota_exceeded?: boolean;
}

export interface BlockedClient {
  mac: string;
  type: "wifi" | "cable";
  bands?: string[];
  blocked_everywhere: boolean;
}

export type DeviceType =
  | "pc" | "phone" | "tablet" | "camera" | "wearable" | "laptop" | "printer"
  | "audio" | "tv" | "iot" | "gaming" | "gateway" | "nas" | "server"
  | "appliance" | "ac" | "speaker" | "vacuum" | "pool" | "mower" | "other";

export interface ConfigSnapshot {
  id: string;
  timestamp: number;
  configs: number;
}

export interface ConfigDiff {
  config: string;
  before: string;
  after: string;
}

export interface IGMPProbe {
  applicable: boolean;
  enabled: boolean;
}

export interface LoopEntry {
  mac: string;
  ports: string[];
}

export interface LoopResult {
  loops: LoopEntry[];
  has_hub: boolean;
}

export interface Announcement {
  id: string;
  urgency: "info" | "warn";
  title: Record<string, string>;
  body?: Record<string, string>;
  url?: string;
  urlLabel?: Record<string, string>;
  starts?: string;
  expires?: string;
}

export interface SelfUpdateCheck {
  current: string;
  latest: string;
  available: boolean;
  notes: string;
  check_error?: string;
  asset_url?: string;
  asset_size?: number;
  /** Tag is newer but the downloadable asset is not published yet (CI window). */
  assets_pending?: boolean;
}

export interface SelfUpdateStatus {
  phase: "idle" | "downloading" | "installing" | "restarting" | "error";
  progress: number;
  message?: string;
}

export interface WizardState {
  completed: boolean;
  mode: "router" | "ap";
}

export interface WizardSetupGroup {
  id: string;
  title_key: string;
  packages: string[];
}

export interface WizardSetupProbe {
  manager: "apk" | "opkg";
  groups: WizardSetupGroup[];
}

export interface DriftLine {
  kind: "added" | "removed";
  text: string;
}

export interface DriftConfig {
  config: string;
  lines: DriftLine[];
}

export interface DriftProbe {
  has_baseline: boolean;
  snapshot_id: string;
  snapshot_ts: number;
  changes: number;
  configs: DriftConfig[];
}

export interface VLANPort {
  port: string;
  tagged: boolean;
  /** Port's ingress VLAN (the "*" in UCI's "lan2:u*"); round-tripped untouched. */
  pvid?: boolean;
}

export interface VLAN {
  vid: number;
  name: string;
  device: string;
  ports: VLANPort[];
  default: boolean;
}

export interface VLANProbe {
  applicable: boolean;
  bridge: string;
  vlans: VLAN[];
  ports: string[];
}

/** One learned MAC in a switch's bridge FDB (#520). */
export interface L2Client {
  mac: string;
  vendor?: string;
  random?: boolean;
  port: string;
  vlans: number[];
  age?: number;
  static?: boolean;
}

/** GET /api/l2clients payload (#520). */
export interface L2Probe {
  applicable: boolean;
  bridge?: string;
  ports?: string[];
  clients: L2Client[];
}

export interface VLANEdit {
  vid: number;
  ports: VLANPort[];
}

export interface LAGEntry {
  name: string;
  device: string;
  mode: string;
  slaves: string[];
  up: boolean;
}

export interface LAGProbe {
  applicable: boolean;
  installed: boolean;
  lags: LAGEntry[];
  free_ports: string[];
}

export interface LAGConfig {
  name: string;
  mode: string;
  slaves: string[];
}

export interface HistoryEntry {
  ts: number;
  rx: number;
  tx: number;
  load: number;
  clients: number;
}

/** One accounted row from nlbwmon: a device (key = MAC) or a protocol
 *  (key = "HTTPS", "QUIC", "other"…). Down/Up are from the DEVICE's point
 *  of view, unlike Client.rx_bytes where rx is what the AP received. */
/** One core. dropped/squeezed are since boot; the _rate fields are per
 *  second since the previous poll — the ones that say it is happening now. */
export interface CPUCore {
  idx: number;
  usage_pct: number;
  freq_mhz?: number;
  dropped: number;
  dropped_rate: number;
  squeezed: number;
  squeezed_rate: number;
}

export interface CPUProc {
  pid: number;
  name: string;
  /** CPU% between polls; absent on the memory ranking, where only RSS matters. */
  usage_pct?: number;
  /** Resident set in bytes: the memory side of "who is consuming". */
  rss_bytes?: number;
}

export interface CPUProbe {
  cores: CPUCore[];
  usage_pct: number;
  /** The highest single core: on a router this predicts trouble, the
   *  average does not. */
  busiest_pct: number;
  load: number[];
  temp_c?: number;
  /** Which chip the reading came from: a board may expose no CPU sensor,
   *  and a WiFi radio idles warmer than a SoC. */
  temp_source?: string;
  procs: CPUProc[];
  /** Processes holding the most resident memory (point-in-time, top 10). */
  mem_procs?: CPUProc[];
  /** True until there are two samples to compare. */
  warming: boolean;
}

export interface NlbwUsage {
  key: string;
  ip?: string;
  conns: number;
  down_bytes: number;
  up_bytes: number;
}

export interface NlbwmonTop {
  devices: NlbwUsage[];
  apps: NlbwUsage[];
}

export interface NlbwmonProbe {
  installed: boolean;
  running: boolean;
  generations: number;
  commit_interval: number;
  prealloc_days: number;
  protocol_database: boolean;
}

export interface NlbwmonConfig {
  enabled?: boolean;
  generations?: number;
  commit_interval?: number;
  prealloc_days?: number;
}

// banIP (#351). banIP owns its nft table; NetGrip reads UCI + init.d only.
export interface BanipFeed {
  name: string;
  enabled: boolean;
  /** "in" | "out" | "inout" override; "" = feed default */
  direction: "" | "in" | "out" | "inout";
  /** true when the feed exists in the local catalog (banip.feeds / custom) */
  in_catalog: boolean;
  /** catalog defaults, attached by the backend for configured feeds too */
  chain?: "" | "in" | "out" | "inout";
  ipv6?: boolean;
  /** true when the last download failed and the feed's sets are still empty */
  last_download_failed?: boolean;
}

/** One feed available in the local catalog, not yet configured in UCI. */
export interface BanipCatalogFeed {
  name: string;
  descr: string;
  /** default direction from the catalog: "in" | "out" | "inout"; "" = unspecified */
  chain: "" | "in" | "out" | "inout";
  ipv6: boolean;
  custom: boolean;
}

export interface BanipSetStat {
  name: string;
  elements: number;
  packets_in: number;
  packets_out: number;
  local_allow: boolean;
  local_block: boolean;
}

export interface BanipDos {
  syn_packets: number;
  udp_packets: number;
  icmp_packets: number;
  invalid_ct_packets: number;
  invalid_tcp_packets: number;
  syn_limit: number;
  udp_limit: number;
  icmp_limit: number;
}

export interface BanipReport {
  parsed: boolean;
  timestamp: string;
  sets: BanipSetStat[];
  total_ips: number;
  packets_in: number;
  packets_out: number;
  auto_allow: number;
  auto_block: number;
  dos: BanipDos;
}

/** Low-RAM-after-last-run warning. Dismissible per run: `last_run` is the
 * dismiss identifier, so a new banIP run shows the warning again. */
export interface BanipRamWarning {
  free_mb: number;
  last_run: string;
  dismissed: boolean;
}

export interface BanipProbe {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  nft_count: boolean;
  applicable: boolean;
  version: string;
  mem_available_mb: number;
  /** set when the last run left little free RAM (server-side threshold) */
  ram_warning?: BanipRamWarning;
  feeds: BanipFeed[];
  /** available feeds not configured in UCI (from banip.feeds / custom.feeds) */
  catalog: BanipCatalogFeed[];
  report?: BanipReport;
  allowlist: string[];
  blocklist: string[];
}

export interface BanipFeedsConfig {
  feeds: BanipFeed[];
  enabled?: boolean;
  nft_count?: boolean;
}

export interface BanipSearchResult {
  ip: string;
  found: boolean;
  sets: string[];
}

/** Lightweight banIP status for the Services overview card (no report/lists). */
export interface BanipStatus {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  applicable: boolean;
}

// UPnP / NAT-PMP (#448). miniupnpd owns its nft table; NetGrip reads UCI + the
// lease file only. Mappings are read-only (owned by the requesting client).
export interface UpnpLease {
  proto: "TCP" | "UDP";
  ext_port: number;
  int_addr: string;
  int_port: number;
  /** seconds remaining; 0 = no expiry */
  lease_time: number;
  desc: string;
}

/** One perm_rule (ACL) entry. */
export interface UpnpRule {
  section: string;
  action: "allow" | "deny";
  int_addr: string;
  int_ports: string;
  ext_ports: string;
  comment: string;
  managed: boolean;
}

export interface UpnpProbe {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  applicable: boolean;
  secure_mode: boolean;
  natpmp: boolean;
  upnp: boolean;
  lease_file: string;
  leases: UpnpLease[];
  rules: UpnpRule[];
}

export interface UpnpRuleConfig {
  action: "allow" | "deny";
  int_addr: string;
  int_ports?: string;
  ext_ports?: string;
  comment?: string;
}

export interface UpnpStatus {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  applicable: boolean;
}

export interface FWZone {
  name: string;
  input: string;
  output: string;
  forward: string;
  network: string[];
  masq: boolean;
}

export interface FWOption {
  name: string;
  value?: string;
}

export interface FWRule {
  name: string;
  section: string;
  proto: string;
  src_ip?: string;
  dest_ip?: string;
  src_port?: string;
  dest_port?: string;
  target: string;
  start_time?: string;
  stop_time?: string;
  weekdays?: string;
  utc_time?: boolean;
  enabled: boolean;
  /** Creada por NetGrip: se edita y se borra desde aquí. */
  managed: boolean;
  /** Regla de fábrica del firmware: solo lectura. */
  stock?: boolean;
  /** El editor puede abrirla (falso en las de fábrica y en las que el formulario no sabe representar). */
  editable: boolean;
  /** Opciones que el panel no modela (zonas, MAC, ipset, familia...). Se conservan intactas. */
  extra_options?: FWOption[];
}

export interface FirewallProbe {
  applicable: boolean;
  zones: FWZone[];
  rules: FWRule[];
  mgmt_cidr?: string;
}

export interface FirewallRuleAdd {
  name: string;
  proto: string;
  src_ip?: string;
  dest_ip?: string;
  src_port?: string;
  dest_port?: string;
  target: string;
  start_time?: string;
  stop_time?: string;
  weekdays?: string;
  utc_time?: boolean;
}

export interface Template {
  id: string;
  name: string;
  description: string;
  destructive: boolean;
}

export interface SwitchPort {
  name: string;
  admin_up: boolean;
  oper_up: boolean;
  speed_mbps: number;
  duplex: string;
  poe_enabled: boolean;
  poe_supported: boolean;
  description: string;
}

export interface SwitchProbe {
  applicable: boolean;
  ports: SwitchPort[];
}

export interface SwitchPortEdit {
  name: string;
  admin_up?: boolean;
  speed_mbps?: number;
  poe_enabled?: boolean;
  description?: string;
}

export interface STPBridge {
  enabled: boolean;
  priority: number;
  hello_time: number;
  max_age: number;
  forward_delay: number;
  bridge_id: string;
  designated_root: string;
  root_port: string;
  root_path_cost: number;
  topology_change: boolean;
}

export interface STPPort {
  port: string;
  state: number;
  state_name: string;
  path_cost: number;
  priority: number;
  bpdu_guard: boolean;
  bpdu_filter: boolean;
  root_block: boolean;
  /** Coste que el kernel asignaria por velocidad de enlace (restablecer). */
  default_path_cost: number;
  /** true cuando la boca se sale de los valores por defecto del kernel. */
  custom: boolean;
  port_id: string;
  designated_root: string;
  designated_cost: number;
  designated_port: string;
}

export interface STPProbe {
  applicable: boolean;
  bridge: string;
  bridge_info: STPBridge;
  ports: STPPort[];
}

export interface STPBridgeEdit {
  enabled: boolean;
  priority: number;
  hello_time: number;
  max_age: number;
  forward_delay: number;
}

export interface STPPortEdit {
  name: string;
  path_cost?: number;
  priority?: number;
  bpdu_guard?: boolean;
  bpdu_filter?: boolean;
  root_block?: boolean;
}

export interface LinkMode {
  speed_mbps: number;
  duplex: string;
}

export interface SFPInfo {
  state: "module" | "empty" | "unsupported" | "error";
  identifier?: string;
  vendor?: string;
  pn?: string;
  sn?: string;
  date?: string;
  temp_c?: number;
  voltage?: number;
  bias_ma?: number;
  tx_power_mw?: number;
  tx_power_dbm?: number;
  rx_power_mw?: number;
  rx_power_dbm?: number;
}

export interface PhysPort {
  name: string;
  autoneg: boolean;
  speed_mbps: number;
  duplex: string;
  supported: LinkMode[];
  /** Techo que anuncia el otro extremo (0 si el driver no lo reporta). */
  partner_max_mbps?: number;
  eee_supported: boolean;
  eee_enabled: boolean;
  /** False en Realtek DSA (rtl83xx/rtl93xx): escribir EEE reinicia el SoC (#485). */
  eee_writable: boolean;
  mtu: number;
  mtu_max: number;
  mtu_supported: boolean;
  sfp?: SFPInfo;
}

export interface PhysPortsProbe {
  applicable: boolean;
  ports: PhysPort[];
}

/** Rol de una boca ethernet (#662). Derivado de la config, no guardado. */
export interface PortRoleEntry {
  name: string;
  role: "lan" | "wan" | "unused";
  link_up: boolean;
  speed_mbps: number;
  mac: string;
  factory_mac: string;
  mac_override: string;
  vlan_suffix?: string;
}

export interface PortRolesProbe {
  applicable: boolean;
  reason?: string;
  mode: string;
  wan_iface?: string;
  wan_device?: string;
  can_assign_wan: boolean;
  ports: PortRoleEntry[];
}

export interface PhysPortEdit {
  name: string;
  autoneg?: boolean;
  speed_mbps?: number;
  duplex?: string;
  mtu?: number;
  eee?: boolean;
}

export interface PortStats {
  name: string;
  rx_bytes: number;
  tx_bytes: number;
  rx_errors: number;
  tx_errors: number;
  rx_drops: number;
  tx_drops: number;
}

export interface PortStatsProbe {
  ports: PortStats[];
  ts: number;
}

export interface SwitchMode {
  id: string;
  name: string;
  description: string;
}

export interface PoEPort {
  name: string;
  enabled: boolean;
  power_w: number;
  class: string;
  status: string;
  schedule_on: string;
  schedule_off: string;
}

export interface PoEProbe {
  applicable: boolean;
  total_budget_w: number;
  used_w: number;
  ports: PoEPort[];
}

export interface PoESchedule {
  port: string;
  on_time: string;
  off_time: string;
}

export interface PoEWatchdogConfig {
  port: string;
  enabled: boolean;
  target: string;
  threshold: number;
  interval_s: number;
  cooldown_s: number;
}

export interface PoEWatchdogState {
  config: PoEWatchdogConfig;
  failures: number;
  last_check: string;
  last_cycle: string;
  cooling: boolean;
}

export interface PortTemplateVLAN {
  vid: number;
  tagged: boolean;
}

export interface PortTemplate {
  name: string;
  description: string;
  vlans: PortTemplateVLAN[];
  admin_up: boolean;
  speed_mbps: number;
}

export interface PortTemplateSave {
  name: string;
  description: string;
  vlans: PortTemplateVLAN[];
  admin_up: boolean;
  speed_mbps: number;
}

export interface RoleProfile {
  id: string;
  name: string;
  description: string;
  vid: number;
  isolated: boolean;
}

export interface DPIProtocol {
  name: string;
  bytes: number;
  flows: number;
  category: string;
}

/** Medición de velocidad ejecutada en el propio router contra los endpoints
 *  HTTP de Cloudflare (el mismo runner que NetPulse). Las cifras y su hora
 *  siempre son de la última medición buena: un fallo trae `error` y no toca
 *  los números (#919). */
export interface SpeedTestResult {
  state: "idle" | "running" | "done" | "error";
  phase?: "download" | "upload";
  down_mbps: number;
  up_mbps: number;
  ping_ms?: number;
  server?: string;
  error?: string;
  started_at?: number;
  finished_at?: number;
  origin?: "manual" | "scheduled";
}

/** Línea declarada por el usuario: proveedor, velocidad contratada y cada
 *  cuánto se comprueba sola (#919). */
export interface SpeedTestConfig {
  enabled: boolean;
  interval_hours: number;
  provider: string;
  isp: string;
  down_mbps: number;
  up_mbps: number;
}

/** Vista del endpoint /api/speedtest: medición, línea declarada, programación
 *  y si en este equipo hay algo que medir. */
export interface SpeedTestProbe extends SpeedTestResult {
  config: SpeedTestConfig;
  running: boolean;
  applicable: boolean;
  next_run?: number;
  data_usage_mb: number;
  last_error?: string;
  last_error_at?: number;
}

export interface DPIProbe {
  applicable: boolean;
  total_bytes: number;
  total_flows: number;
  protocols: DPIProtocol[];
}

export interface NetifydApp {
  name: string;
  /** nDPI category ("streaming", "social", ...), when it reported one. */
  category?: string;
  bytes: number;
  local_bytes: number;
  other_bytes: number;
  packets: number;
  flows: number;
}

export interface NetifydBucket {
  local: number;
  other: number;
  total: number;
}

export interface NetifydTimelineBucket {
  time: string;
  apps: Record<string, NetifydBucket>;
}

/** Un sitio visto por netifyd: el dominio del SNI o del DNS, sin la ruta
 *  (HTTPS cifra la ruta) (#1010). */
export interface NetifydDomain {
  name: string;
  bytes: number;
  local_bytes: number;
  other_bytes: number;
  flows: number;
}

export interface NetifydTimeline {
  buckets: NetifydTimelineBucket[];
  top: NetifydApp[];
  totals: NetifydBucket;
}

export interface NetifydProbe {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  applicable: boolean;
  low_end: boolean;
  apps: NetifydApp[];
}

export interface FleetNodeStatus {
  id: string;
  name: string;
  address: string;
  reachable: boolean;
  current_version: string;
  latest_version: string;
  update_available: boolean;
  error?: string;
}

export interface DiscoveredFleetPeer {
  id: string;
  name: string;
  version: string;
  address: string;
  port: number;
  seen_at: string;
}

export interface NftQoSLimit {
  mac: string;
  ip: string;
  download: number;
  upload: number;
}

export interface NftQoSProbe {
  applicable: boolean;
  limits: Record<string, NftQoSLimit>;
}

export interface ParentalRule {
  mac: string;
  enabled: boolean;
  days: number[]; // 0=Sunday..6=Saturday
  start: string; // "HH:MM" local
  end: string; // "HH:MM" local; earlier than start = overnight
  paused: boolean;
}

export interface ParentalProbe {
  rules: Record<string, ParentalRule>;
  ts: number;
}

export interface Quota {
  mac: string;
  ip: string;
  period: "daily" | "monthly";
  limit: number; // bytes
  action: "notify" | "throttle";
  throttle_kbps: number; // kbps, throttle action only
}

export interface QuotaUsage {
  used: number;
  limit: number;
  remaining: number;
  period: string;
  throttled: boolean;
  exceeded: boolean;
}

export interface QuotaProbe {
  applicable: boolean;
  quotas: Record<string, Quota>;
  usage: Record<string, QuotaUsage>;
  ts: number;
}

export interface CableTestResult {
  port: string;
  supported: boolean;
  pair_status?: string;
  length?: string;
  error?: string;
}

export interface CableTestProbe {
  applicable: boolean;
  missing_tool?: string;
  ports: CableTestResult[];
}

export interface DiagnosticsTools {
  ping: boolean;
  traceroute: boolean;
  nslookup: boolean;
  dig: boolean;
}

/** One line of the self-test with the reason behind it. `info` marks
 *  something that could not be proven but is not a fault — a provider that
 *  does not answer pings is the usual case. */
export interface SelfTestCheck {
  key: "gateway" | "wan" | "dns" | "ntp";
  ok: boolean;
  info?: boolean;
  detail?: string;
}

export interface SelfTestResult {
  gateway: boolean;
  wan: boolean;
  dns: boolean;
  ntp: boolean;
  all_ok: boolean;
  /** The same results with their reasons, in display order. */
  checks: SelfTestCheck[];
  tools: DiagnosticsTools;
}

export interface PingSample {
  seq: number;
  time_ms: number;
  error: boolean;
}

export interface PingResult {
  host: string;
  count: number;
  sent: number;
  received: number;
  loss_pct: number;
  min_ms: number;
  avg_ms: number;
  max_ms: number;
  samples: PingSample[];
  missing_tool?: string;
}

export interface TraceHop {
  hop: number;
  host: string;
  rtts: number[];
  raw?: string;
  parsed: boolean;
}

export interface TracerouteResult {
  host: string;
  hops: TraceHop[];
  missing_tool?: string;
}

export interface DNSAnswer {
  name: string;
  type?: string;
  value: string;
  ttl?: number;
}

export interface DNSResult {
  query: string;
  resolver?: string;
  answers: DNSAnswer[];
  raw?: string;
  parsed: boolean;
  missing_tool?: string;
}

export interface TCPResult {
  host: string;
  port: number;
  open: boolean;
  error?: string;
}

export type DiagnosticsResult = PingResult | TracerouteResult | DNSResult | TCPResult;

export interface StormPort {
  port: string;
  link_speed_mbps: number;
  broadcast_kbps: number;
  multicast_kbps: number;
  unknown_unicast_kbps: number;
  active: boolean;
  /** Limite configurado en % (0 = sin control); fiable aun sin enlace. */
  percent: number;
}

export interface StormProbe {
  applicable: boolean;
  ports: StormPort[];
  tc_installed?: boolean;
}

/** Espejo de puertos (#443): una boca monitor recibe copia del trafico de las bocas origen. */
export interface MirrorPort {
  port: string;
  link_speed_mbps: number;
  /** La boca esta configurada como origen (mirror.conf). */
  mirrored: boolean;
  /** Los filtros tc del espejo estan presentes. */
  active: boolean;
}

export interface MirrorProbe {
  applicable: boolean;
  ports: MirrorPort[];
  tc_installed?: boolean;
  /** La accion mirred funciona en este kernel (probe real). */
  mirror_supported?: boolean;
  /** Heuristica: boca hacia el gateway por defecto (la de gestion). */
  management_port?: string;
  /** Config actual: monitor "" = desactivado. */
  monitor: string;
  sources: string[];
}

/** Boca de gestion deducida para el badge del chasis (#543): port vacio
 * cuando la heuristica (gateway -> ARP -> FDB) no ha podido deducirla. */
export interface ManagementPortProbe {
  port: string;
}

/** Banda ancha por boca (#443): limites in/out en % del ancho de enlace. */
export interface RatePort {
  port: string;
  link_speed_mbps: number;
  ingress_percent: number;
  egress_percent: number;
  active: boolean;
}

export interface RateProbe {
  applicable: boolean;
  ports: RatePort[];
  tc_installed?: boolean;
  /** El police de entrada funciona en este kernel (probe real). */
  ingress_supported?: boolean;
  /** El tbf de salida funciona en este kernel (probe real). */
  egress_supported?: boolean;
}

/** Aislamiento de bocas (#449): las bocas aisladas solo hablan con las no aisladas. */
export interface PortIsolationPort {
  port: string;
  /** Flag real del kernel (sysfs brport/isolated). */
  isolated: boolean;
  /** La boca figura en isolation.conf (aun no re-aplicada, p. ej. tras el arranque). */
  configured: boolean;
}

export interface PortIsolationProbe {
  applicable: boolean;
  ports: PortIsolationPort[];
  /** El kernel expone brport/isolated (>= 5.10). */
  isolated_supported?: boolean;
}

/** Seguridad de boca (#449): aprendizaje, FDB estatica y limite de MACs. */
export interface PortSecurityPort {
  port: string;
  /** Flag real del kernel (sysfs brport/learning). */
  learning: boolean;
  /** learning.conf fija esta boca con el aprendizaje desactivado. */
  learning_configured: boolean;
  /** MACs fijas de la boca (fdb.conf). */
  static_macs: string[];
}

export interface PortSecurityProbe {
  applicable: boolean;
  ports: PortSecurityPort[];
  /** El kernel expone brport/learning. */
  learning_supported?: boolean;
  /** El kernel acepta entradas estaticas FDB (probe netlink real). */
  fdb_supported?: boolean;
  /** Siempre false: el bridge del kernel no soporta limite de MACs por boca. */
  mac_limit_supported?: boolean;
}

export interface StorageDevice {
  name: string;
  path: string;
  fs_type: string;
  size_bytes: number;
  used_bytes: number;
  free_bytes: number;
  mount_point?: string;
  /** La entrada de fstab la creó el panel: se puede desmontar desde aquí. */
  managed: boolean;
}

export interface StorageService {
  name: string;
  running: boolean;
  enabled: boolean;
  /** El paquete está instalado. Si no, la página ofrece instalarlo. */
  installed: boolean;
  /** El paquete existe en los repos del router. */
  available: boolean;
  /** Carpetas que comparte el servicio. */
  paths: string[];
}

/** Estado del servicio WebDAV (#826): lighttpd con mod_webdav sirviendo las
 *  carpetas del disco con usuario y contraseña. */
export interface WebDAVProbe {
  applicable: boolean;
  installed: boolean;
  available: boolean;
  running: boolean;
  enabled: boolean;
  user: string;
  port: number;
  read_only: boolean;
  paths: string[];
  url: string;
}

export interface StorageProbe {
  applicable: boolean;
  /** El equipo tiene buses USB aunque no haya ningún disco conectado. */
  supported: boolean;
  /** Hay un dispositivo USB conectado (no un hub). */
  usb_present: boolean;
  /** El kernel tiene el controlador de almacenamiento USB cargado. */
  usb_storage_loaded: boolean;
  devices: StorageDevice[];
  services: StorageService[];
  webdav?: WebDAVProbe;
}

export interface MACACLPort {
  port: string;
  mode: string;
  macs: string[];
}

export interface MACACLProbe {
  applicable: boolean;
  ports: MACACLPort[];
}

export interface NetPulseAgentStatus {
  running: boolean;
  pushOk: boolean;
  lastPush: string | null;
  lastError: string;
}

export interface NetPulseDiscovery {
  foundServer: string | null;
  lastDiscoveryAt: string | null;
  lastEnrollNote: string;
}

export interface NetPulseState {
  enabled: boolean;
  configured: boolean;
  server: string;
  slug: string;
  phase: string; // "connected" | "searching" (always-on, #146)
  discovery?: NetPulseDiscovery;
  status: NetPulseAgentStatus;
  standaloneReplacedAt: string | null;
}

export interface NetPulseSet {
  server: string;
  slug: string;
  token: string;
  enabled: boolean;
  serverFp?: string;
  interval?: string;
  wanTarget?: string;
  gwTarget?: string;
}

export interface MQTTInfo {
  enabled: boolean;
  configured: boolean;
  host: string;
  port: number;
  user: string;
  node_id: string;
  interval: number;
  tls: boolean;
  tls_insecure: boolean;
  connected: boolean;
  last_error?: string;
  last_publish?: string;
  version?: string;
}

export interface MQTTSet {
  enabled: boolean;
  host: string;
  port: number;
  user: string;
  pass: string;
  nodeId: string;
  interval: number;
  tls: boolean;
  tlsInsecure: boolean;
}


export interface SelfUpdateConfig {
  enabled: boolean;
  intervalHours: number;
  windowStart: number;
  windowEnd: number;
}

export interface SelfUpdateSchedule {
  config: SelfUpdateConfig;
  state: {
    lastCheck: number;
    lastResult: string;
    lastApply: number;
    lastVersion: string;
  };
  status: SelfUpdateStatus;
}

export interface LanService {
  id: string;
  name: string;
  kind: string; // a catalog preset (e.g. "jellyfin") or "custom"
  host?: string;
  port?: number;
  scheme?: string;
  path?: string;
  url?: string;
  alias?: string;
  enabled: boolean;
}

export interface LanServiceStatus extends LanService {
  ok: boolean;
  latency_ms?: number;
  http_status?: number;
  resolved_ip?: string;
  error?: string;
}

export interface LanServiceCatalogEntry {
  kind: string;
  port: number;
  scheme: string;
  path: string;
}

export interface LanHost {
  name: string;
  ip: string;
}

export interface LanServicesProbe {
  services: LanServiceStatus[];
  catalog: LanServiceCatalogEntry[];
  hosts: LanHost[];
  ts: number;
}

export interface LanDiscoverySuggestion {
  host: string;
  ip: string;
  kind: string;
  port: number;
  scheme: string;
  path?: string;
}

export interface LanDiscoveryResult {
  suggestions: LanDiscoverySuggestion[];
  scanned_hosts: number;
  skipped_hosts?: number;
  ts: number;
}

export interface AdvancedProbe {
  advanced: boolean;
}

export interface SNMPProbe {
  installed: boolean;
  running: boolean;
  enabled: boolean;
  managed: boolean;
  location: string;
  contact: string;
  listen: string;
  community_ro?: string;
  community_rw?: string;
}

/** Endpoint MCP (#807): los ajustes que el panel guarda en UCI más la URL y
 *  el número de herramientas que reporta el servidor. Las herramientas son
 *  de solo lectura. */
export interface MCPSettings {
  enabled: boolean;
  token: string;
  rate_per_min: number;
  tools: number;
  url: string;
}

export interface MCPSet {
  enabled: boolean;
  token: string;
  rate_per_min: number;
}

/** GET /api/tokens: un token por movil, con su rol. */
export interface TokenInfo {
  name: string;
  role: string;
  created: number;
}

/** POST /api/pair: enlace de emparejamiento, con el token dentro. */
export interface PairLink {
  name: string;
  role: string;
  url: string;
  /** Address the phone uses away from the LAN, empty when the router has none. */
  external_url?: string;
  link: string;
}

/** VLAN gestionada como red (interfaz + DHCP + firewall, #956). */
export interface VLANNetwork {
  vid: number;
  name: string;
  gateway: string;
  netmask: string;
  dhcp: boolean;
  dhcp_start: number;
  dhcp_limit: number;
  internet: boolean;
  ports: string[];
  trunks: string[];
  managed: boolean;
  problem?: string;
}

/** Qué puede hacer este equipo con las redes VLAN (#956). */
export interface VLANCapabilities {
  kind: string;
  routing: boolean;
  writable: boolean;
  reason?: string;
}

/** Perfil de steering de un nodo (preflight y ajustes de usteer, #935). */
export interface UsteerProfileIface {
  section: string;
  device: string;
  network: string;
  ssid: string;
  encryption: string;
  k: boolean;
  v: boolean;
  r: boolean;
  mobility_domain: string;
  random_bssid: boolean;
}

export interface UsteerProfile {
  installed: boolean;
  running: boolean;
  network: string[];
  aggressiveness: number;
  band_steering_threshold: number;
  band_steering_interval: number;
  band_steering_min_snr: number;
  signal_diff_threshold: number;
  roam_scan_snr: number;
  ssid_list: string[];
  aggressiveness_mac_list: string[];
  remote_hosts: string[];
  ifaces: UsteerProfileIface[];
}

export interface UsteerFleetNode {
  id: string;
  name: string;
  address: string;
  local: boolean;
  reachable: boolean;
  error?: string;
  profile?: UsteerProfile;
}

export interface UsteerFleetIssue {
  code: string;
  severity: "error" | "warn";
  node_id?: string;
  detail: string;
}

export interface UsteerFleetReport {
  ok: boolean;
  nodes: UsteerFleetNode[];
  issues: UsteerFleetIssue[];
}

export interface UsteerSettings {
  aggressiveness?: number;
  band_steering_threshold?: number;
  band_steering_interval?: number;
  band_steering_min_snr?: number;
  signal_diff_threshold?: number;
  roam_scan_snr?: number;
  ssid_list?: string[];
  aggressiveness_mac_list?: string[];
}

export interface UsteerApplyResult {
  id: string;
  name: string;
  address: string;
  local: boolean;
  ok: boolean;
  restarted: boolean;
  error?: string;
  profile?: UsteerProfile;
}

export interface UsteerApplyReport {
  ok: boolean;
  results: UsteerApplyResult[];
}

/** Puerto que concentra los vecinos, para preseleccionar el enlace (#956). */
export interface TrunkSuggestion {
  port: string;
  neighbors: number;
  reason?: string;
}

/** Una fila de una accion de flota (reboot, SQM, WiFi). */
export interface FleetActionRow {
  id: string;
  name: string;
  state: "applied" | "rolled_back" | "unconfirmed" | "failed" | "skipped" | string;
  error?: string;
  detail?: string;
}

/** Plantilla WiFi de flota: estandariza el SSID que ya emiten los nodos. */
export interface FleetWifiConfig {
  from_ssid: string;
  ssid?: string;
  encryption?: string;
  key?: string;
  hidden?: boolean;
}

/** GET /api/fleet/monitor. */
export interface FleetMonitorNode {
  id: string;
  name: string;
  address: string;
  online: boolean;
  since: number;
  error?: string;
}

export interface FleetMonitorState {
  checked_at: number;
  nodes: FleetMonitorNode[];
}

/** GET /api/audit. */
export interface AuditEntry {
  time: number;
  subject: string;
  method: string;
  path: string;
  status: number;
  ip?: string;
}

/** GET/POST /api/email: la contrasena nunca vuelve. */
export interface EmailSettings {
  enabled: boolean;
  host: string;
  port: number;
  security: "starttls" | "tls" | "none" | string;
  user: string;
  from: string;
  to: string;
  password?: string;
  has_password?: boolean;
}

/** Switch de terceros leido por SNMP (#956). Solo lectura. */
export interface SNMPVLAN {
  vid: number;
  name: string;
  untagged?: string[];
  tagged?: string[];
}

export interface SNMPVLANProbe {
  configured: boolean;
  reachable: boolean;
  writable: boolean;
  community_set: boolean;
  reason?: string;
  host?: string;
  vlans?: SNMPVLAN[];
}
