import type { BanipFeed, DNSResult, PingResult, TCPResult, TopologyNode, TracerouteResult, WirelessClient } from "./types.generated";
/** apk trust (#1083): claves aceptadas y world con pins. */








/** Generado desde los structs Go: ver types.generated.ts (npm run schema:generate). */
export type {
  DisplayNameState,
  LANRiskReport,
  ModeRiskReport,
  WifiImpactReport,
  Capabilities,
  AdGuardCredentials,
  AdGuardFallbackStatus,
  AdGuardJailProbe,
  ApkKey,
  ApkTrustProbe,
  ApkWorldEntry,
  BanipCatalogFeed,
  BanipDos,
  BanipFeed,
  BanipProbe,
  BanipRamWarning,
  BanipReport,
  BanipSetStat,
  BanipStatus,
  ChannelPlan,
  ChannelScore,
  Client,
  DNSAnswer,
  ClientLimit,
  ClientRestriction,
  ClientRestrictions,
  DNSConfig,
  DNSResult,
  EthPort,
  DohProvider,
  HostEntry,
  IPv6PassthroughProbe,
  MACACLPort,
  MACACLProbe,
  ModuleConfirm,
  ModuleResult,
  NlbwmonProbe,
  OffloadProbe,
  PingResult,
  PingSample,
  ProcessEntry,
  ProcessesProbe,
  PublicIP,
  Change,
  ChangeJournal,
  WanExposure,
  RepeaterProbe,
  RepeaterScan,
  RepeaterUplink,
  VPNOutProbe,
  StartupProbe,
  StartupService,
  CronProbe,
  CronTask,
  StorageDevice,
  StorageProbe,
  StorageService,
  TCPResult,
  AcmeCert,
  AcmeProbe,
  TerminalProbe,
  FanCurve,
  FanProbe,
  ThermalProbe,
  TLSCertInfo,
  TLSCertsProbe,
  TraceHop,
  TracerouteResult,
  UCIChange,
  UCIChangesProbe,
  UpnpLease,
  UpnpProbe,
  MeshProbe,
  TopologyNode,
  TopologyWifiNetwork,
  ReleaseSupportProbe,
  KernelCVEProbe,
  KernelCVEFinding,
  ClientLimitsProbe,
  RestrictionsState,
  RemoteTunnelProbe,
  LEDEditProbe,
  PkgSearch,
  PkgResult,
  DeviceLED,
  UpnpRule,
  WANConfig,
  WanAvailability,
  WanAvailSegment,
  WanAvailUplink,
  WanStatus,
  WebDAVProbe,
  WifiChanMove,
  WwanInterface,
  WANPlan,
  WwanProbe,
  WifiChanNeighbor,
  WifiChanProbe,
  WifiChanRadio,
  WifiChanSuggestion,
  WifiUI,
  WirelessClient,
} from "./types.generated";

// display_name y display_name_custom los añade el panel a la salida de ubus
// (#1496): la etiqueta libre del router o, sin ella, el hostname.
export interface Board extends Partial<import("./types.generated").DisplayNameState> {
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
  // /tmp filesystem. On OpenWrt /tmp is tmpfs (RAM), so a full /tmp is a
  // full-RAM situation; the panel must not report free memory while the
  // kernel is OOM-killing processes (#1183).
  tmpfs: { total: number; used: number; free: number; warning: boolean };
  // tmpfs-backed shared memory (from /proc/meminfo "Shmem:"), in bytes.
  shmem: number;
}

// Disk cleanup assistant (#1169): one category of overlay usage.
export interface DiskConsumer {
  id: string;
  size_bytes: number;
  count: number;
  cleanable: boolean;
  // Semantic hint the UI translates. "grows": the query log is still being
  // written to disk without a cap.
  detail?: string;
}

export interface DiskSpaceProbe {
  consumers: DiskConsumer[];
}



export interface WirelessInterface {
  ifname: string;
  ssid: string;
  networks?: string[];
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
  country?: string;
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

/** Verdict of the check that runs on the first boot after a firmware
 *  upgrade (#1437). Absent until this router has been upgraded once. */
export interface SysUpdateHealth {
  at: number;
  versionFrom: string;
  versionTo: string;
  release: string;
  /** The upgrade ran unattended, from the scheduler, with nobody watching. */
  unattended: boolean;
  /** Blocking verdict: uplink up with an address and DNS resolving. */
  ok: boolean;
  wan: boolean;
  gateway?: string;
  dns: boolean;
  /** Reported, never blocking: an ISP dropping ICMP is a policy, not an outage. */
  outbound: number;
  outboundOf: number;
  dhcp: boolean;
  waitedSeconds: number;
  /** Installed before the flash and gone after it. */
  missingPackages?: string[];
  /** Came back disabled and were switched back on. */
  reenabledServices?: string[];
  /** Came back disabled and could not be switched back on. */
  stillDisabled?: string[];
}

export interface SysUpdateSchedule {
  config: { enabled: boolean; intervalHours: number; windowStart: number; windowEnd: number };
  state: { lastCheck: number; lastResult: string; lastApply: number; lastVersion: string };
  health?: SysUpdateHealth;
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
  /** Default packages the check was told to ignore (replaced by the user). */
  ignored_defaults: string[];
  /** A firmware upgrade is building/installing right now. */
  upgrade_started: boolean;
  /** Why the last upgrade attempt stopped without rebooting. */
  upgrade_error?: string;
}

/** Cheap poll while a firmware upgrade runs (no owut call). */
/** Where owut actually is while a firmware update runs (#1430). The first
 *  minutes are spent waiting in the ASU build queue, shared by every OpenWrt
 *  user, so the wait is one minute or thirty with nothing to tell them apart
 *  unless the server says so. */
export interface UpgradeProgress {
  /** "" while owut has not said anything recognisable yet. */
  phase: "" | "queued" | "building" | "built" | "downloaded" | "installing" | "build-failed";
  /** Builds in front of this one. Negative means the ASU server sent no
   *  queue header; zero is a real answer and means next in line. */
  queue_ahead: number;
  /** The imagebuilder's own phase word ("setup"...), shown verbatim. */
  builder_status?: string;
  total_seconds: number;
  queue_seconds: number;
  build_seconds: number;
}

export interface UpgradeStatus {
  upgrade_started: boolean;
  upgrade_error?: string;
  progress?: UpgradeProgress;
}

export interface WGPeer {
  section: string;
  name: string;
  public_key: string;
  allowed_ips: string[];
  admin: boolean;
  /** full | lan | split, the stored choice (inferred for older peers). */
  routing?: string;
  /** Split-mode networks: they live in the client profile, not in allowed_ips. */
  routing_networks?: string[];
}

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
  /** WireGuard interfaces on the router that NetGrip does not manage. */
  unmanaged: WGUnmanaged[];
}

export interface WGUnmanaged {
  iface: string;
  address: string;
  port: string;
  peers: number;
  running: boolean;
}


export interface DDNSEntry {
  section: string;
  enabled: boolean;
  running: boolean;
  service_name: string;
  domain: string;
  lookup_host: string;
  username: string;
  use_ipv6: boolean;
  registered_ip: string;
  last_update: string;
}

export interface DDNSProbe {
  installed: boolean;
  entries: DDNSEntry[];
  wan_ip: string;
  wan_ipv6: string;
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
  /** When the certificate expires, unix seconds; absent when it cannot be read. */
  not_after?: number;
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
  /** When the CA, the server certificate and the revocation list expire, unix
   *  seconds; each is absent when its file is missing or cannot be read. */
  ca_not_after?: number;
  server_not_after?: number;
  crl_not_after?: number;
  /** The revocation list is there and does not parse. */
  crl_unreadable?: boolean;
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
  /** mwan3 installed and 2+ usable uplinks: the Balance mode is offered only then. */
  balance_supported: boolean;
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
  /** The user's own control server, absent with the Tailscale cloud. */
  login_server?: string;
  /** tailscale0 is in the lan zone: the tailnet reaches the router and its LAN. */
  lan_access: boolean;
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
  /** Segundos que faltan, sin depender del reloj del router; ausente en versiones anteriores. */
  pending_remaining?: number;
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

export interface PlainAccess {
  service: "panel" | "web";
  port: number;
}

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


/** Clock state of the router (#822). Zone may be "" on an image that never
 *  set one, which is what leaves every date in the panel in UTC. */
export interface TimeProbe {
  applicable: boolean;
  zone: string;
  posix_tz: string;
  ntp_server: string;
  ntp_enabled: boolean;
  ntp_use_dhcp: boolean;
  ntp_synced: boolean;
  local_time: string;
  utc: string;
  zones: TimeZone[];
}

export interface TimeZone {
  id: string;
  label: string;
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



/** Resultado del sondeo de canales. `down_radios` nombra las radios que
 *  existen pero están caídas: sin esa lista, "no hay radios" y "el escaneo
 *  falló" se pintaban con el mismo mensaje (#903). */

/** DFS radar detections the Wi-Fi drivers logged (#1052). "No detections"
 *  and "could not read the log" are different states: log_read tells them
 *  apart. */
export interface RadarEvent {
  time?: string;
  device?: string;
  channel?: number;
  freq_mhz?: number;
  line: string;
}

export interface RadarReport {
  events: RadarEvent[];
  log_read: boolean;
}


/** Una entrada del plan: un canal en 2,4 GHz o un bloque a su ancho. */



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



export interface BlockedClient {
  mac: string;
  type: "wifi" | "cable";
  bands?: string[];
  blocked_everywhere: boolean;
}

export type DeviceType =
  | "pc" | "phone" | "tablet" | "camera" | "wearable" | "laptop" | "printer"
  | "audio" | "tv" | "iot" | "gaming" | "gateway" | "nas" | "server"
  | "appliance" | "ac" | "speaker" | "vacuum" | "pool" | "mower"
  | "solar" | "intercom" | "alarm" | "other";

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
  /** Set when updates come from the system's package manager, not from us. */
  packager?: string;
  asset_url?: string;
  asset_size?: number;
  /** Tag is newer but the downloadable asset is not published yet (CI window). */
  assets_pending?: boolean;
}

/** The last update installed a version that is not the one that came back. */
export interface UnconfirmedUpdate {
  expected: string;
  running: string;
  /** The exact command that puts the previous binary back, when there is one. */
  recover?: string;
  at: number;
}

export interface SelfUpdateStatus {
  phase: "idle" | "downloading" | "installing" | "restarting" | "error";
  progress: number;
  message?: string;
  unconfirmed?: UnconfirmedUpdate;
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
  /** Header of the UCI section the line belongs to, when known. */
  section?: string;
}

export interface DriftConfig {
  config: string;
  lines: DriftLine[];
  /** Same lines in another order. Only the firewall reports it, with no lines. */
  order_changed?: boolean;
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

export interface L2Client {
  mac: string;
  vendor?: string;
  random?: boolean;
  port: string;
  vlans: number[];
  age?: number;
  static?: boolean;
}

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
  /** Present only when a fan controller is there and in trouble (#1439):
   *  speed and duty live on the thermal page, this is the warning. */
  fan?: FanAlert;
}

/** A fan that is stuck (duty written, nothing turning) or that the driver
 *  itself reports as faulty. Absent on a healthy or stopped fan. */
export interface FanAlert {
  chip: string;
  /** "stuck" or "fault". */
  state: string;
  rpm?: number;
  pwm_pct?: number;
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


export interface NlbwmonConfig {
  enabled?: boolean;
  generations?: number;
  commit_interval?: number;
  prealloc_days?: number;
}

// banIP (#351). banIP owns its nft table; NetGrip reads UCI + init.d only.

/** One feed available in the local catalog, not yet configured in UCI. */




/** Low-RAM-after-last-run warning. Dismissible per run: `last_run` is the
 * dismiss identifier, so a new banIP run shows the warning again. */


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

// UPnP / NAT-PMP (#448). miniupnpd owns its nft table; NetGrip reads UCI + the
// lease file only. Mappings are read-only (owned by the requesting client).

/** One perm_rule (ACL) entry. */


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
  /** Regla propia sin zonas (#1698): fw4 solo la aplica al tráfico del propio router. Lo son todas las de permitir y las de bloqueo antiguas; estas ganan las zonas al guardarlas desde el editor. */
  unzoned?: boolean;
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
  /** Recent good measurements for the chart, oldest first. */
  history?: SpeedTestResult[];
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
  problem?: string;
  suggested_address?: string;
  /** Huella que presenta ahora, con problem certificate_changed (#1737). */
  new_fingerprint?: string;
  /** El nodo que gestiona la flota (#1494). */
  manager?: boolean;
  /** Solo en el gestor: miembro sin contraseña root guardada. */
  needs_password?: boolean;
}

/** Quién gestiona una flota (#1494). */
export interface FleetManagerRef {
  id: string;
  name: string;
  address: string;
}

/** GET /api/fleet */
export interface FleetOverview {
  nodes: FleetNodeStatus[];
  can_manage?: boolean;
  managed_by?: string;
  /** null cuando nadie gestiona la flota de este equipo. */
  manager?: FleetManagerRef | null;
  self?: FleetManagerRef;
  /** Gestor al que la flota sigue ahora: este equipo queda en solo lectura
   *  hasta que su owner lo pase a miembro (POST /api/fleet/leave). */
  superseded_by?: FleetManagerRef;
}

/** POST /api/fleet/takeover */
export interface FleetTakeoverResult {
  status: "manager";
  manager: FleetManagerRef;
  previous: FleetManagerRef;
  needs_password: number;
}

/** POST /api/fleet/claim: el código se muestra una sola vez. */
export interface FleetClaim {
  code: string;
  expires_in: number;
  from_address: string;
}

export interface DiscoveredFleetPeer {
  id: string;
  name: string;
  version: string;
  address: string;
  port: number;
  seen_at: string;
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
 *  something that could not be proven but is not a fault. */
export interface SelfTestCheck {
  key: "wan" | "address_overlap" | "internet" | "gateway" | "dns" | "ntp" | "fleet_roaming" | "wifi_country";
  ok: boolean;
  info?: boolean;
  /** English text, for nodes that do not send a reason code. */
  detail?: string;
  reason?: string;
  params?: Record<string, string>;
  /** Key of the check that explains this failure. */
  because?: string;
}

export interface SelfTestResult {
  gateway: boolean;
  wan: boolean;
  dns: boolean;
  ntp: boolean;
  all_ok: boolean;
  /** Key of the check to look at first. Empty without faults. */
  problem?: string;
  /** The same results with their reasons, from cause to effect. */
  checks: SelfTestCheck[];
  tools: DiagnosticsTools;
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
  /** Aceleración por hardware pedida en la config (#1047). */
  offload_hw?: boolean;
  /** El chip está reenviando flujos por su cuenta, leído de conntrack: es lo
   *  que hace que el límite no se cumpla, y no el valor de la config (#1563). */
  hw_offload_flows?: boolean;
}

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



/** Estado del servicio WebDAV (#826): lighttpd con mod_webdav sirviendo las
 *  carpetas del disco con usuario y contraseña. */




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
  /** the search for servers on the network is on */
  enabled: boolean;
  /** server found and waiting for the owner; "" when there is none */
  offeredServer: string;
  /** false: that server wants its slug and token typed by hand */
  offerEnrollable: boolean;
}

export interface NetPulseState {
  enabled: boolean;
  configured: boolean;
  server: string;
  slug: string;
  interval?: string;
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

export interface TokenInfo {
  name: string;
  role: string;
  created: number;
  /** Created by a fleet manager on this router. */
  fleet?: boolean;
}

export interface PairLink {
  name: string;
  role: string;
  url: string;
  /** Address the phone uses away from the LAN, empty when the router has none. */
  external_url?: string;
  link: string;
}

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
  lan?: boolean;
  problem?: string;
}

export interface VLANCapabilities {
  kind: string;
  routing: boolean;
  writable: boolean;
  reason?: string;
}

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
  problem?: string;
  suggested_address?: string;
  profile?: UsteerProfile;
  /** Settings this node differs in from the local one, as stable keys. */
  drift?: string[];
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

// Fleet-wide topology map (#1230). TopologyNode (ports/wifi) is generated
// from the Go struct the local endpoint returns; this wrapper tags each
// fleet member the same way UsteerFleetNode does.
export interface TopologyFleetNode {
  id: string;
  name: string;
  address?: string;
  local: boolean;
  reachable: boolean;
  error?: string;
  problem?: string;
  suggested_address?: string;
  node?: TopologyNode;
}

export interface FleetTopologyReport {
  nodes: TopologyFleetNode[];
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

export interface TrunkSuggestion {
  port: string;
  neighbors: number;
  reason?: string;
}

export interface FleetActionRow {
  id: string;
  name: string;
  state: "applied" | "rolled_back" | "unconfirmed" | "failed" | "skipped" | string;
  error?: string;
  detail?: string;
}

export interface FleetWifiDriftMember {
  id: string;
  name: string;
  local: boolean;
  reachable: boolean;
  error?: string;
  ssids: string[];
}

export interface FleetWifiDrift {
  equal: boolean;
  ssid_mismatch: boolean;
  key_mismatch: boolean;
  keys_compared: boolean;
  unreachable: number;
  members: FleetWifiDriftMember[];
}

export interface FleetDriftNode {
  id: string;
  name: string;
  local: boolean;
  reachable: boolean;
  error?: string;
  has_baseline: boolean;
  snapshot_id?: string;
  snapshot_ts?: number;
  changes: number;
  configs: DriftConfig[];
}

export interface FleetDriftReport {
  nodes: FleetDriftNode[];
  drifted: number;
  unreachable: number;
  no_baseline: number;
}

export interface FleetWifiConfig {
  from_ssid: string;
  ssid?: string;
  encryption?: string;
  key?: string;
  hidden?: boolean;
}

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

export interface AuditEntry {
  time: number;
  subject: string;
  method: string;
  path: string;
  status: number;
  ip?: string;
}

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
  write_available: boolean;
  writes_confirmed: boolean;
  community_set: boolean;
  reason?: string;
  host?: string;
  vlans?: SNMPVLAN[];
}


export interface DeviceLogEntry {
  ts: string;
  facility: string;
  level: string;
  tag: string;
  message: string;
}

export interface DeviceLogs {
  entries: DeviceLogEntry[];
  total: number;
  error?: string;
}
