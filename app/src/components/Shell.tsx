import { useCallback, useEffect, useRef, useState, lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { Activity, ArrowLeftRight, FileLock2, Radio, Thermometer, Usb, Blocks, Cpu, Power, SquareTerminal, ChartColumn, Download, EyeOff, Forward, Gauge, Globe, HardDrive, Link2, Lock, Search, Shield, LayoutDashboard, LogOut, Menu, Network, Radar, Server, Settings, ShieldAlert, ShieldBan, Smartphone, Wifi, ShieldOff, Share2, UserRound } from "lucide-react";
import { api, disableDemo, isDemo } from "../api";
import type { Board, DDNSProbe, DriftProbe, EthPort, GuestProbe, IoTProbe, IPv6Probe, MultiWanProbe, OVPNProbe, PhysPortsProbe, SelfUpdateCheck, SQMProbe, StorageProbe, SystemInfo, TSProbe, UsteerAP, UpdateCheck, WanStatus, WGProbe, WirelessRadio } from "../types";
import { useHealthScore } from "../hooks/useHealthScore";
import { useMode } from "../hooks/useMode";
import { usePolling } from "../hooks/usePolling";
import { AnnouncementBanner } from "./AnnouncementBanner";
import { Banner, Button, ConfirmDialog, Drawer, Pill, SegmentedControl, ThemeToggle, ToastProvider } from "./ui";
import { useTheme } from "../hooks/useTheme";
import { Logo } from "./ui/illustrations";
import { NAV_GROUPS, VALID_PAGES, hubById, hubOfPage, type Page } from "../lib/nav";
import { CommandPalette, usePaletteShortcut } from "./CommandPalette";
import { ExternalChangesBanner } from "./system/ExternalChangesBanner";
import { clearUnsaved, hasUnsaved, useUnsavedCount } from "../lib/unsaved";
import { Overview } from "../pages/Overview";
const ChannelsPage = lazy(() => import("../pages/Channels").then(m => ({ default: m.ChannelsPage })));
const ClientsPage = lazy(() => import("../pages/Clients").then(m => ({ default: m.ClientsPage })));
const L2ClientsPage = lazy(() => import("../pages/L2Clients").then(m => ({ default: m.L2ClientsPage })));
const WifiPage = lazy(() => import("../pages/Wifi").then(m => ({ default: m.WifiPage })));
const InternetPage = lazy(() => import("../pages/Internet").then(m => ({ default: m.InternetPage })));
const TrafficRulesPage = lazy(() => import("../pages/TrafficRules").then(m => ({ default: m.TrafficRulesPage })));
const DmzPage = lazy(() => import("../pages/Dmz").then(m => ({ default: m.DmzPage })));
const UpnpPage = lazy(() => import("../pages/Upnp").then(m => ({ default: m.UpnpPage })));
const Ports = lazy(() => import("../pages/Ports").then(m => ({ default: m.Ports })));
const System = lazy(() => import("../pages/System").then(m => ({ default: m.System })));
const LanPage = lazy(() => import("../pages/Lan").then(m => ({ default: m.LanPage })));
const DiagnosticsPage = lazy(() => import("../pages/Diagnostics").then(m => ({ default: m.DiagnosticsPage })));
const ProcessesPage = lazy(() => import("../pages/Processes").then(m => ({ default: m.ProcessesPage })));
const StartupPage = lazy(() => import("../pages/Startup").then(m => ({ default: m.StartupPage })));
const TerminalPage = lazy(() => import("../pages/Terminal").then(m => ({ default: m.TerminalPage })));
const CertificatePage = lazy(() => import("../pages/Certificate").then(m => ({ default: m.CertificatePage })));
const ThermalPage = lazy(() => import("../pages/Thermal").then(m => ({ default: m.ThermalPage })));
const RepeaterPage = lazy(() => import("../pages/Repeater").then(m => ({ default: m.RepeaterPage })));
const WwanPage = lazy(() => import("../pages/Wwan").then(m => ({ default: m.WwanPage })));
const FleetPage = lazy(() => import("../pages/Fleet").then(m => ({ default: m.FleetPage })));
const StoragePage = lazy(() => import("../pages/Storage").then(m => ({ default: m.StoragePage })));
import { SelfUpdateDialog } from "../components/system/SelfUpdateDialog";
const ProtectionPage = lazy(() => import("../pages/Protection").then(m => ({ default: m.ProtectionPage })));
const MeshPage = lazy(() => import("../pages/Mesh").then(m => ({ default: m.MeshPage })));
const TopologyPage = lazy(() => import("../pages/Topology").then(m => ({ default: m.TopologyPage })));
const DdnsPage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.DdnsPage })));
const LanServicesPage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.LanServicesPage })));
const QualityPage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.QualityPage })));
const TrafficPage = lazy(() => import("../pages/TrafficPage").then(m => ({ default: m.TrafficPage })));
const WireguardPage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.WireguardPage })));
const OpenvpnPage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.OpenvpnPage })));
const TailscalePage = lazy(() => import("../pages/ServicePages").then(m => ({ default: m.TailscalePage })));
const ParentalPage = lazy(() => import("../pages/Parental").then(m => ({ default: m.ParentalPage })));

import { AlertBell } from "./AlertBell";

const NAV_ICONS: Record<Page, LucideIcon> = {
  overview: LayoutDashboard,
  internet: Globe,
  wan: Globe,
  clients: Smartphone,
  coverage: Radar,
  wifi: Wifi,
  lan: Network,
  trafficrules: ShieldAlert,
  dmz: ShieldOff,
  banip: ShieldBan,
  upnp: ArrowLeftRight,
  ports: ArrowLeftRight,
  topology: Network,
  forwards: Forward,
  diagnostics: Activity,
  repeater: Radio,
  mesh: Share2,
  wanusb: Usb,
  processes: Cpu,
  startup: Power,
  terminal: SquareTerminal,
  certificate: FileLock2,
  thermal: Thermometer,
  storage: HardDrive,
  fleet: Server,
  system: Settings,
  dpi: ChartColumn,
  protection: Shield,
  vpn: Lock,
  wg: Lock,
  ovpn: FileLock2,
  tailscale: Link2,
  parental: UserRound,
  traffic: Activity,
  quality: Gauge,
  ddns: Link2,
  lanservices: Blocks,
};

/** Icons for the grouped destinations in the sidebar. */
const HUB_ICONS: Record<string, LucideIcon> = {
  wifi: Wifi,
  internet: Globe,
  lan: Network,
  security: Shield,
  vpn: Lock,
  services: Activity,
  system: Settings,
};

/** Badge de rol en la cabecera del sidebar (#487): colores del mockup de
 *  rediseño. Solo se pinta cuando useMode confirma el rol (modeReady). */
const ROLE_BADGE: Record<"router" | "ap" | "switch", { labelKey: string; cls: string; dot: string }> = {
  router: { labelKey: "nav.role.router", cls: "bg-accent-soft text-accent", dot: "bg-accent" },
  ap: { labelKey: "nav.role.ap", cls: "bg-success-soft text-success", dot: "bg-success" },
  switch: { labelKey: "nav.role.switch", cls: "bg-violet-soft text-violet", dot: "bg-violet" },
};

// Deep-linking (#508): cada página es direccionable por hash (`#/clients`).
// F5 conserva la vista, atrás/adelante del navegador funcionan y la doc y el
// soporte pueden enlazar a una página concreta ("Puertos y VLANs" =
// `#/ports`). El hash es la fuente de verdad: navegar escribe el hash y el
// listener hashchange actualiza el estado (cubre atrás/adelante y enlaces
// pegados a mano).
// The page ids live in lib/nav.ts next to the hub definitions: grouping a page
// behind tabs must not change its route.

// Pages that are no longer menu entries and live inside another one: opening
// them means opening their container and scrolling to the block (#628).
// Module scope so a pasted link or F5 resolves them too, not only a click.
const COMPOSED_PAGE: Partial<Record<Page, { page: Page; anchor?: string }>> = {
  wan: { page: "internet", anchor: "page-wan" },
  forwards: { page: "lanservices", anchor: "page-forwards" },
  dpi: { page: "traffic", anchor: "page-dpi" },
  banip: { page: "protection", anchor: "page-banip" },
};

function pageFromHash(): { page: Page; anchor?: string } | null {
  const h = window.location.hash.replace(/^#\/?/, "").split(/[/?]/)[0];
  if (!VALID_PAGES.includes(h) && !(h in COMPOSED_PAGE)) return null;
  return COMPOSED_PAGE[h as Page] ?? { page: h as Page };
}

function ShellInner({ onLogout }: { onLogout: () => void }) {
  const { t } = useTranslation();
  // #508: la página inicial sale del hash si lo hay (deep link / F5).
  const initialRoute = pageFromHash();
  const [page, setPage] = useState<Page>(() => initialRoute?.page ?? "overview");
  // Read by the port-counter poller, which must not restart when the page
  // changes (a restart resets its timer).
  const effectPageRef = useRef<Page>(page);
  const [menuOpen, setMenuOpen] = useState(false);
  // Command palette (#1241): Ctrl/Cmd+K from anywhere, so a page is reached
  // by what it does instead of by which hub it hides in.
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [board, setBoard] = useState<Board>();
  const [system, setSystem] = useState<SystemInfo>();
  const [wan, setWan] = useState<WanStatus>();
  const [ipv6, setIpv6] = useState<IPv6Probe>();
  const [update, setUpdate] = useState<UpdateCheck>();
  const [wg, setWg] = useState<WGProbe>();
  const [ddns, setDdns] = useState<DDNSProbe>();
  const [sqm, setSqm] = useState<SQMProbe>();
  const [ovpn, setOvpn] = useState<OVPNProbe>();
  const [iot, setIot] = useState<IoTProbe>();
  const [mwan, setMwan] = useState<MultiWanProbe>();
  const [ts, setTs] = useState<TSProbe>();
  const [guest, setGuest] = useState<GuestProbe>();
  const [ethports, setEthports] = useState<EthPort[]>();
  const [usteerAps, setUsteerAps] = useState<UsteerAP[]>();
  // usteerError kept: the channels page tolerates a missing usteer, but the
  // failure is still tracked for the mesh row.
  const [, setUsteerError] = useState(false);
  const [selfUpdate, setSelfUpdate] = useState<SelfUpdateCheck>();
  const [drift, setDrift] = useState<DriftProbe>();
  const [storage, setStorage] = useState<StorageProbe>();
  const [wireless, setWireless] = useState<WirelessRadio[]>();
  // #522: probe de puertos físicos (salud: enlace por debajo de capacidad).
  const [physports, setPhysports] = useState<PhysPortsProbe>();
  const [loadError, setLoadError] = useState(false);
  const [failCount, setFailCount] = useState(0);
  const [demoBannerDismissed, setDemoBannerDismissed] = useState(false);
  const [selfUpdateDialogOpen, setSelfUpdateDialogOpen] = useState(false);
  // #521: desplegable del pie del sidebar con las secciones ocultas por rol.
  const [hiddenOpen, setHiddenOpen] = useState(false);
  // Navigation held back because a form still has unsaved edits.
  const [pendingNav, setPendingNav] = useState<{ page: Page; anchor?: string } | null>(null);
  const unsaved = useUnsavedCount();
  // Every page reachable from the sidebar, hubs expanded, so route validation
  // and role gating keep working on page ids.
  const navPages: Page[] = NAV_GROUPS.flatMap((g) =>
    g.items.flatMap((it) => (it.hub ? (hubById(it.hub)?.tabs ?? []) : [it.page as Page])),
  );

  const load = useCallback(async () => {
    setLoadError(false);
    try {
      const [b, s, w, v6] = await Promise.all([
        api.board(), api.system(), api.wan(), api.ipv6(),
      ]);
      setBoard(b); setSystem(s); setWan(w); setIpv6(v6);
      setFailCount(0);
    } catch {
      setLoadError(true);
      setFailCount((n) => n + 1);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  // Título de la pestaña (#159): "nombre del router | NetGrip"; antes del
  // primer dato de board se queda en "NetGrip" (igual que en el login).
  useEffect(() => {
    document.title = board?.hostname ? `${board.hostname} | NetGrip` : "NetGrip";
  }, [board?.hostname]);

  // Error de red §11: reintento automático con backoff (5s, 10s, 30s).
  useEffect(() => {
    if (!loadError) return;
    const delay = [5000, 10000, 30000][Math.min(failCount, 2)];
    const id = setTimeout(() => { void load(); }, delay);
    return () => clearTimeout(id);
  }, [loadError, failCount, load]);

  // Slow checks (owut hits the ASU server): load in the background.
  // The self-update check is not a one-shot: an update can be applied from
  // the scheduler, another tab or the card on the System page, and the
  // ribbon that offers it must go away without a manual refresh (#977).
  const refreshSelfUpdate = useCallback(() => {
    api.selfUpdateCheck().then(setSelfUpdate).catch(() => { /* se conserva */ });
  }, []);

  useEffect(() => {
    const onVisible = () => { if (!document.hidden) refreshSelfUpdate(); };
    document.addEventListener("visibilitychange", onVisible);
    const id = window.setInterval(refreshSelfUpdate, 15 * 60 * 1000);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.clearInterval(id);
    };
  }, [refreshSelfUpdate]);

  useEffect(() => {
    // Boot fires these probes for every hub, but fourteen at once queue ahead
    // of the one the landing page needs: on a loaded router the first paint
    // waited behind all of them. Three waves instead, cheapest and most
    // visible first. The ones below feed cards that are not on screen yet,
    // so their latency is invisible either way.
    const first = [
      api.updateCheck().then(setUpdate).catch(() => {}),
      api.ethports().then((r) => setEthports(r.ports)).catch(() => {}),
      api.selfUpdateCheck().then(setSelfUpdate).catch(() => {}),
    ];
    void Promise.all(first).then(() => {
      const second = [
        api.guestwifi().then(setGuest).catch(() => {}),
        api.iotwifi().then(setIot).catch(() => {}),
        api.multiwan().then(setMwan).catch(() => {}),
        api.wireless().then(setWireless).catch(() => {}),
        api.drift().then(setDrift).catch(() => {}),
      ];
      return Promise.all(second);
    }).then(() => {
      // Cards behind a tab. Measured on a busy AX9000, these are the cheap
      // ones: none of them belongs on the landing page, so doing them after
      // the visible probes is what keeps the first screen fast.
      api.wireguard().then(setWg).catch(() => {});
      api.ddns().then(setDdns).catch(() => {});
      api.sqm().then(setSqm).catch(() => {});
      api.openvpn().then(setOvpn).catch(() => {});
      api.tailscale().then(setTs).catch(() => {});
      api.usteer().then((r) => { setUsteerAps(r.aps); setUsteerError(false); }).catch(() => setUsteerError(true));
      // Storage is the outlier: about a second on a loaded router, because it
      // stats every mount. It is only shown on the Storage page, so it waits
      // for the browser to be idle instead of competing with the first paint.
      const idle = window.requestIdleCallback ?? ((cb: (() => void)) => window.setTimeout(cb, 400));
      idle(() => { api.storage().then(setStorage).catch(() => {}); });
    });
  }, []);

  // Port counters change all the time and the port LEDs read their delta, so
  // the probe refreshes only while a page that shows ports is open: overview
  // and ports. A hidden document stops polling (usePolling).
  const refreshEthPorts = useCallback(() => {
    api.ethports().then((r) => setEthports(r.ports)).catch(() => {});
  }, []);
  // The condition lives in the timer, not in the callback: usePolling restarts
  // on every new callback identity, so checking `page` inside it tied the
  // timer to the page and left it running outside ports too, or never.
  effectPageRef.current = page;
  usePolling(() => {
    if (effectPageRef.current === "overview" || effectPageRef.current === "ports") refreshEthPorts();
  }, 4000);

  const { mode, modeReady } = useMode();

  // #891: la actualización no siempre pasa por el diálogo de esta pestaña
  // (el planificador la aplica de madrugada, u otro equipo). Se vigila la
  // versión que sirve el proceso y, cuando cambia, se recarga: para entonces
  // el reinicio ya se llevó por delante las peticiones en vuelo, así que no
  // se pierde nada que el usuario estuviera guardando.
  useEffect(() => {
    let loaded: string | undefined;
    const check = () => {
      api.version().then((r) => {
        if (loaded === undefined) {
          if (r.version) loaded = r.version;
          return;
        }
        if (r.version && r.version !== loaded) window.location.reload();
      }).catch(() => { /* router reiniciando: el siguiente sondeo lo pilla */ });
    };
    check();
    const id = window.setInterval(check, 60_000);
    return () => window.clearInterval(id);
  }, []);

  // #522: probe de puertos físicos SOLO cuando el equipo tiene bocas de
  // switch (ethtool por puerto no es gratis; en un AP/router sin switch no
  // aplica). En segundo plano, como el resto de checks lentos.
  useEffect(() => {
    if (!modeReady || (mode?.port_count ?? 0) === 0) return;
    api.physPorts().then(setPhysports).catch(() => {});
  }, [modeReady, mode?.port_count]);

  const health = useHealthScore({ system, wan, drift, mode, wireless, physports });

  // In AP mode the router is not the gateway: hide pages that only apply to
  // the gateway (LAN config with dnsmasq, port forwarding).
  // On switches (no WiFi, many ports): hide WiFi and services pages.
  // Role is first-class (#447): a device with only LAN ports is a managed
  // switch whatever its port count; hardware_class stays as fallback for
  // older probes.
  // Los grupos de área se gobiernan por rol (#447) y hardware: las páginas
  // de gateway exigen role=router, las de WiFi exigen radios y la de Switch
  // exige bocas ethernet. El rol llega por useMode (#484): caché en
  // localStorage para el primer paint + refetch en segundo plano.
  // Matriz de roles (#484): gateway ve todo; ap ve bocas LAN + radios;
  // switch solo bocas LAN + opciones de switch: sin Servicios ni Consumo
  // (DNS blocker, VPN, QoS... nada de eso aplica a un L2 puro), y desde
  // #518 tampoco Clientes ni Tráfico (sin dnsmasq ni nlbwmon no tienen
  // fuente de datos).
  // Hasta que modeReady es falso NADA gateado se pinta: solo overview. Así
  // las entradas del rol nunca parpadean: o salen cacheadas (recarga) o no
  // salen hasta que el probe confirma el rol (primera visita).
  const role = mode?.role ?? (mode?.mode === "ap" ? "ap" : "router");
  const isRouter = role === "router";
  const isSwitch = role === "switch";
  // Fallbacks por campo solo cuando modeReady: si el probe trae un campo
  // concreto se usa tal cual; si falta (probes antiguos sin role), el
  // fallback actual aplica solo a ese campo.
  const hasWifiRadios = mode?.has_wifi ?? true;
  const hasSwitchPorts = (mode?.port_count ?? 1) > 0;
  // #521: gateOf devuelve la CLAVE del motivo cuando la entrada se oculta
  // (null = visible). El mismo cálculo alimenta el menú y el desplegable
  // "N secciones ocultas por este rol" del pie del sidebar, que nombra cada
  // sección oculta y explica por qué no aplica.
  const gateOf = (id: Page): string | null => {
    if (!modeReady) return id === "overview" ? null : "loading";
    // La línea de salida y todo lo que cuelga de ella (reenvío de puertos,
    // DPI, banIP) solo aplica a la puerta de enlace.
    if ((id === "internet" || id === "wan" || id === "forwards" || id === "dpi" || id === "banip" || id === "upnp" || id === "trafficrules" || id === "protection" || id === "vpn" || id === "quality" || id === "ddns" || id === "lanservices") && !isRouter) return "gatewayOnly";
    // Red local (DHCP/DNS/reservas): sin dnsmasq la página quedaría vacía
    // (p. ej. un switch gestionado), así que la entrada no se ofrece.
    if (id === "lan" && !mode?.dnsmasq_on) return "noDnsmasq";
    if ((id === "wifi" || id === "coverage") && !hasWifiRadios) return "noWifi";
    // #500: en un AP el detalle de bocas vive en Resumen; la página de
    // puertos queda para gateway y switch.
    if (id === "ports" && role === "ap") return "portsAp";
    if (id === "ports" && !hasSwitchPorts) return "noPorts";
    if (id === "storage" && !storage?.applicable) return "noStorage";
    // #500: Servicios solo gateway (en AP solo quedaba AdGuard/mDNS;
    // el nombre local se movió a Ajustes).
    return null;
  };
  const visible = (id: Page) => gateOf(id) === null;
  // #521: secciones ocultas por el rol actual (solo con rol confirmado).
  const hiddenSections = modeReady
    ? navPages.filter((id) => gateOf(id) !== null && gateOf(id) !== "loading")
    : [];
  const activePage = navPages.includes(page) && visible(page) ? page : "overview";
  const activeHub = hubOfPage(activePage);

  // #508: navegar = escribir el hash (la barra de direcciones siempre
  // refleja la vista y cada navegación entra en el historial). El estado se
  // actualiza aquí para respuesta inmediata; el listener hashchange cubre
  // atrás/adelante y enlaces pegados a mano.
  const [pendingAnchor, setPendingAnchor] = useState<string | undefined>(initialRoute?.anchor);

  const go = useCallback((p: Page) => {
    const composed = COMPOSED_PAGE[p];
    const dest = composed?.page ?? p;
    setPage(dest);
    if (composed?.anchor) setPendingAnchor(composed.anchor);
    const target = `#/${dest}`;
    if (window.location.hash !== target) {
      window.location.hash = target;
    }
  }, []);

  const navigateTo = useCallback((p: Page) => {
    const dest = COMPOSED_PAGE[p]?.page ?? p;
    // A page with unsaved edits would be unmounted here: ask first. The
    // dialog lives at the shell so every page gets the guard for free.
    if (unsaved > 0 && dest !== page) {
      setPendingNav({ page: p });
      return;
    }
    go(p);
  }, [go, page, unsaved]);

  // El bloque destino ya está en el DOM cuando corre este efecto: la página se
  // acaba de pintar con el cambio de estado. Se repite a los 600 ms porque las
  // tarjetas crecen cuando llegan sus datos: el primer salto se queda corto si
  // el bloque estaba dentro de la primera pantalla con el esqueleto.
  useEffect(() => {
    if (!pendingAnchor) return;
    const anchor = pendingAnchor;
    document.getElementById(anchor)?.scrollIntoView({ behavior: "smooth", block: "start" });
    const timer = setTimeout(() => {
      document.getElementById(anchor)?.scrollIntoView({ behavior: "smooth", block: "start" });
      setPendingAnchor(undefined);
    }, 600);
    return () => clearTimeout(timer);
  }, [pendingAnchor]);

  // Atrás/adelante del navegador y deep links escritos a mano.
  useEffect(() => {
    const onHash = () => {
      const p = pageFromHash();
      if (!p) return;
      // The browser already changed the hash: put it back and ask instead of
      // unmounting a form with edits.
      if (hasUnsaved() && p.page !== page) {
        window.location.hash = `#/${page}`;
        setPendingNav({ page: p.page, anchor: p.anchor });
        return;
      }
      setPage(p.page);
      if (p.anchor) setPendingAnchor(p.anchor);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [page]);

  // Closing the tab or reloading with a dirty form: the browser asks.
  useEffect(() => {
    if (unsaved === 0) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [unsaved]);

  const discardAndGo = useCallback(() => {
    const target = pendingNav;
    setPendingNav(null);
    clearUnsaved();
    if (!target) return;
    go(target.page);
    if (target.anchor) setPendingAnchor(target.anchor);
  }, [go, pendingNav]);

  const navigate = useCallback((p: string, anchor?: string) => {
    const dest = COMPOSED_PAGE[p as Page]?.page ?? (p as Page);
    if (unsaved > 0 && dest !== page) {
      setPendingNav({ page: p as Page, anchor });
      setMenuOpen(false);
      return;
    }
    navigateTo(p as Page);
    if (anchor) setPendingAnchor(anchor);
    setMenuOpen(false);
  }, [navigateTo, page, unsaved]);

  // Palette wiring: the shortcut opens it from any page, and the entries it
  // offers are the ones the current role may actually open.
  const { toggle: toggleTheme } = useTheme();
  usePaletteShortcut(() => setPaletteOpen((v) => !v));
  const paletteActions = [
    { id: "theme", labelKey: "palette.actionTheme", run: toggleTheme },
    { id: "settings", labelKey: "palette.actionSettings", run: () => navigate("system") },
  ];

  const navList = (compact: boolean, onPick?: () => void) => (
    <div className="flex flex-col gap-0.5">
      {NAV_GROUPS.map((g, gi) => {
        const items = g.items.filter((it) => (it.hub ? (hubById(it.hub)?.tabs.some(visible) ?? false) : visible(it.page as Page)));
        // Grupo vacío tras el filtro por rol (p.ej. Router en un AP, o
        // WiFi y Servicios en un switch): no se pinta la cabecera suelta.
        if (items.length === 0) return null;
        return (
        <div key={g.group ?? "top"} className={gi > 0 ? "mt-4" : ""}>
          {g.group && !compact && (
            <p className="text-eyebrow text-faint px-2.5 mb-1">{t(g.group)}</p>
          )}
          {g.group && compact && gi > 0 && <div className="mx-2 my-2 border-t border-border" aria-hidden="true" />}
          {items.map((it) => {
            const hub = it.hub ? hubById(it.hub) : undefined;
            const tabs: Page[] = hub ? hub.tabs : [it.page as Page];
            const firstVisible = tabs.find(visible);
            if (!firstVisible) return null;
            // Opening a hub keeps the tab you were on when it is already the
            // active one: clicking "Wi-Fi" from "Canales" must not jump back.
            const target = hub && tabs.includes(activePage) ? activePage : firstVisible;
            const Icon = hub ? HUB_ICONS[hub.id] : NAV_ICONS[it.page as Page];
            const active = tabs.includes(activePage);
            const label = hub
              ? t(hub.labelKey)
              // En un switch la entrada de puertos cambia de nombre y lleva
              // el número de bocas (#487), como en el mockup de rediseño.
              : it.page === "ports" && isSwitch ? t("nav.portsSwitch") : t(`nav.${it.page}`);
            const portCount = it.page === "ports" && isSwitch ? mode?.port_count : undefined;
            return (
              <button
                key={hub ? `hub-${hub.id}` : it.page}
                type="button"
                data-page={hub ? `hub-${hub.id}` : it.page}
                data-tabs={hub ? hub.tabs.join(",") : undefined}
                title={hub ? t(hub.labelKey) : t(`nav.desc.${it.page}`)}
                onClick={() => { navigateTo(target); onPick?.(); }}
                aria-current={active ? "page" : undefined}
                className={`relative flex items-center gap-2.5 rounded-md px-2.5 py-2 text-body font-medium text-left w-full
                  transition-colors duration-[var(--dur-fast)]
                  ${compact ? "justify-center" : ""}
                  ${active ? "bg-accent-soft text-accent" : "text-muted hover:text-text hover:bg-surface-2"}`}
              >
                {active && (
                  <span aria-hidden="true" className="absolute left-0 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-accent" />
                )}
                <span className="relative shrink-0">
                  <Icon size={18} />
                </span>
                {!compact && <span className="flex-1 truncate">{label}</span>}
                {!compact && portCount !== undefined && portCount > 0 && (
                  <span className="px-1.5 py-0.5 rounded-md bg-accent-soft text-accent text-[10px] font-bold tabular-nums">
                    {portCount}
                  </span>
                )}
              </button>
            );
          })}
        </div>
        );
      })}
      {/* #521: pie del menú - las secciones que el rol oculta, nombradas y
          con su motivo. El menú se encoge por capacidades; esto lo dice en
          voz alta en vez de dejar al usuario adivinando. */}
      {!compact && hiddenSections.length > 0 && (
        <div className="mt-4 border-t border-border pt-2 px-1">
          <button
            type="button"
            onClick={() => setHiddenOpen((v) => !v)}
            aria-expanded={hiddenOpen}
            className="flex items-center gap-2 w-full rounded-md px-2 py-1.5 text-caption text-muted hover:text-text transition-colors duration-[var(--dur-fast)]"
          >
            <EyeOff size={14} />
            <span className="flex-1 text-left">{t("nav.hiddenSections", { count: hiddenSections.length })}</span>
          </button>
          {hiddenOpen && (
            <ul className="mt-1 flex flex-col gap-1.5 px-2 pb-1">
              {hiddenSections.map((id) => (
                <li key={id} className="text-caption">
                  <span className="font-medium text-text">{t(`nav.${id}`)}</span>
                  <span className="block text-muted">{t(`nav.hiddenReason.${gateOf(id)}`)}</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );

  // Bottom bar móvil §7.4: los 3-4 destinos más usados del modo actual + Menú.
  const bottomItems: Page[] = (
    isSwitch
      ? (["overview", "ports", "diagnostics"] as Page[])
      : !isRouter
        ? (["overview", "wifi", "ports", "diagnostics"] as Page[])
        : (["overview", "wifi", "clients", "diagnostics"] as Page[])
  ).filter(visible);

  const demo = isDemo();
  const exitDemo = () => {
    disableDemo();
    window.location.reload();
  };

  const header = (
    <header className="flex items-center gap-2 mb-4 md:mb-5">
      {/* móvil: logo + hostname; desktop: título de página */}
      <div className="flex-1 min-w-0">
        <div className="md:hidden flex items-center gap-2">
          <span className="text-accent"><Logo size={22} /></span>
          <span className="text-body font-semibold truncate">
            NetGrip <span className="text-muted font-normal font-mono text-small">· {board?.hostname ?? "…"}</span>
          </span>
        </div>
        <div className="hidden md:block">
          <h1 className="text-h1">{activeHub ? t(activeHub.labelKey) : t(`nav.${activePage}`)}</h1>
        </div>
      </div>
      <button
        type="button"
        onClick={() => setPaletteOpen(true)}
        title={t("palette.open")}
        aria-label={t("palette.open")}
        className="inline-flex h-9 w-9 items-center justify-center rounded-md text-muted hover:text-text hover:bg-surface-2 ring-focus transition-colors"
      >
        <Search size={18} />
      </button>
      <AlertBell />
      <div className="hidden md:block"><ThemeToggle /></div>
      <button
        type="button"
        onClick={onLogout}
        title={t("nav.logout")}
        aria-label={t("nav.logout")}
        className="inline-flex h-9 w-9 items-center justify-center rounded-md text-muted hover:text-danger hover:bg-surface-2 ring-focus transition-colors"
      >
        <LogOut size={18} />
      </button>
    </header>
  );

  // A stale check can say "available" while the running version is already
  // the latest: the ribbon follows the version that is actually serving.
  const selfUpdatePending = !!selfUpdate?.available && !!selfUpdate.latest
    && selfUpdate.current.replace(/^v/, "") !== selfUpdate.latest.replace(/^v/, "");
  const updateBanner = selfUpdatePending ? (
    <Banner tone="info" icon={Download} className="mb-4"
      action={<Button variant="secondary" size="sm" onClick={() => setSelfUpdateDialogOpen(true)}>{t("selfupdate.update")}</Button>}>
      {t("selfupdate.bannerText", { version: selfUpdate.latest })}
    </Banner>
  ) : null;

  const demoBanner = demo && !demoBannerDismissed ? (
    <Banner tone="warn" className="mb-4" onDismiss={() => setDemoBannerDismissed(true)}
      action={
        <span className="flex gap-2 shrink-0">
          <Button variant="ghost" size="sm" onClick={exitDemo}>{t("demo.realLogin")}</Button>
          <Button variant="secondary" size="sm" onClick={exitDemo}>{t("demo.exit")}</Button>
        </span>
      }>
      {t("demo.banner")}
    </Banner>
  ) : null;

  const pageContent = (
    <>
      {loadError && (
        <Banner tone="danger" className="mb-4"
          action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retryNow")}</Button>}>
          {t("error.network")}
        </Banner>
      )}
      {activePage === "overview" && (
        <Overview
          board={board} system={system} wan={wan}
          drift={drift} onDriftChange={setDrift}
          isSwitch={role === "switch"} health={health} mode={mode}
          wireless={wireless} ethports={ethports} iot={iot} guest={guest} onNavigate={navigate}
        />
      )}
      {/* Pages download on demand: the bundle used to carry all thirty, and
          on a slow line the whole panel waited for them. Overview stays eager
          because it is the landing screen. */}
      <Suspense fallback={<div className="py-16 text-center text-small text-muted">{t("common.loading")}</div>}>
      {activePage === "clients" && (isSwitch ? <L2ClientsPage /> : <ClientsPage />)}
      {activePage === "internet" && (
        <InternetPage mwan={mwan} onMwanChange={setMwan} />
      )}
      {activePage === "coverage" && <ChannelsPage aps={usteerAps} onOpenWifi={() => navigateTo("wifi")} />}
      {activePage === "trafficrules" && <TrafficRulesPage />}
      {activePage === "dmz" && <DmzPage />}
      {activePage === "upnp" && <UpnpPage />}
      {activePage === "wifi" && (
        <WifiPage iot={iot} onIotChange={setIot} guest={guest} onGuestChange={setGuest} />
      )}
      {activePage === "lan" && (
        <LanPage ipv6={ipv6} onIpv6Change={setIpv6} />
      )}
      {activePage === "protection" && <ProtectionPage />}
      {activePage === "mesh" && <MeshPage />}
      {activePage === "wg" && <WireguardPage wg={wg} onWgChange={setWg} />}
      {activePage === "ovpn" && <OpenvpnPage ovpn={ovpn} onOvpnChange={setOvpn} />}
      {activePage === "tailscale" && <TailscalePage ts={ts} onTsChange={setTs} />}
      {activePage === "parental" && <ParentalPage />}
      {activePage === "traffic" && <TrafficPage />}
      {activePage === "quality" && <QualityPage sqm={sqm} onSqmChange={setSqm} />}
      {activePage === "ddns" && <DdnsPage ddns={ddns} onDdnsChange={setDdns} />}
      {activePage === "lanservices" && <LanServicesPage />}
      {activePage === "ports" && (
        <Ports ethports={ethports ?? []} />
      )}
      {activePage === "diagnostics" && <DiagnosticsPage ethports={ethports ?? []} />}
      {activePage === "processes" && <ProcessesPage />}
      {activePage === "startup" && <StartupPage />}
      {activePage === "terminal" && <TerminalPage />}
      {activePage === "certificate" && <CertificatePage />}
      {activePage === "thermal" && <ThermalPage />}
      {activePage === "repeater" && <RepeaterPage />}
      {activePage === "wanusb" && <WwanPage />}
      {activePage === "fleet" && (
        <FleetPage />
      )}
      {activePage === "topology" && <TopologyPage />}
      {activePage === "storage" && (
        <StoragePage />
      )}
      {activePage === "system" && (
        <System board={board} update={update} onUpdateChange={setUpdate} onLogout={onLogout} />
      )}
      </Suspense>
      <SelfUpdateDialog
        open={selfUpdateDialogOpen}
        onClose={() => { setSelfUpdateDialogOpen(false); refreshSelfUpdate(); }}
        initialCheck={selfUpdate}
      />
    </>
  );

  return (
    <div className="min-h-screen">
      <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        visible={visible}
        onNavigate={(page) => navigate(page)}
        actions={paletteActions}
      />
      {/* The network map is a canvas: it gets the whole window width instead
          of the usual 1280px reading column, so a large fleet has room. */}
      <div className={`w-full ${activePage === "topology" ? "" : "max-w-[1280px] mx-auto"} md:flex`}>
        {/* Sidebar §7.1: 240px desktop, 64px tablet §7.5, oculta en móvil */}
        <nav aria-label={t("app.name")} className="hidden md:flex md:flex-col md:w-16 lg:w-60 md:shrink-0 md:min-h-screen border-r border-border bg-surface/40 p-2 lg:p-3 sticky top-0 max-h-screen overflow-y-auto">
          <div className="flex items-center gap-2 px-1.5 py-2 mb-2">
            <span className="text-accent shrink-0"><Logo size={26} /></span>
            <p className="hidden lg:block text-body font-semibold truncate">
              NetGrip <span className="text-muted font-normal font-mono text-small">· {board?.hostname ?? "…"}</span>
            </p>
          </div>
          {/* Badge de rol (#487): debajo del nombre, solo cuando el rol es
              fiable (caché o probe confirmado); nunca en la versión compacta. */}
          {modeReady && (
            <div className="hidden lg:block px-1.5 pb-2 -mt-1">
              <span className={`inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-semibold ${ROLE_BADGE[role].cls}`}>
                <span aria-hidden="true" className={`h-1.5 w-1.5 rounded-full ${ROLE_BADGE[role].dot}`} />
                {t(ROLE_BADGE[role].labelKey)}
              </span>
            </div>
          )}
          <div className="lg:hidden">{navList(true)}</div>
          <div className="hidden lg:block">{navList(false)}</div>
        </nav>

        {/* Contenido */}
        <main className="flex-1 min-w-0 p-4 md:p-6 pb-[calc(84px+env(safe-area-inset-bottom))] md:pb-12">
          {header}
          {/* Hub tabs: the sidebar points at a group, these are its pages.
              Every tab keeps its own hash, so a bookmark still lands on it. */}
          {activeHub && (
            <div className="mb-4">
              <SegmentedControl
                ariaLabel={t(activeHub.labelKey)}
                value={activePage}
                onChange={(next) => navigateTo(next as Page)}
                options={activeHub.tabs.filter(visible).map((id) => ({ value: id, label: t(`nav.${id}`) }))}
              />
            </div>
          )}
          {demoBanner}
          {updateBanner}
          <AnnouncementBanner />
          <ExternalChangesBanner />
          {activeHub
            ? <div role="tabpanel" aria-label={t(`nav.${activePage}`)}>{pageContent}</div>
            : pageContent}
        </main>
      </div>

      {/* Bottom bar móvil §7.4 */}
      <nav aria-label={t("nav.menu")} className="md:hidden fixed bottom-0 inset-x-0 z-40 bg-surface border-t border-border flex pb-[env(safe-area-inset-bottom)]">
        {bottomItems.map((id) => {
          const Icon = NAV_ICONS[id];
          const active = activePage === id;
          return (
            <button
              key={id}
              type="button"
              data-page={id}
              onClick={() => navigateTo(id)}
              aria-current={active ? "page" : undefined}
              className={`flex-1 relative flex flex-col items-center gap-0.5 py-2 text-[10px] font-medium transition-colors
                ${active ? "text-accent" : "text-muted"}`}
            >
              <span className="relative">
                <Icon size={22} />
              </span>
              {t(`nav.${id}`)}
            </button>
          );
        })}
        <button
          type="button"
          onClick={() => setMenuOpen(true)}
          aria-expanded={menuOpen}
          className="flex-1 flex flex-col items-center gap-0.5 py-2 text-[10px] font-medium text-muted"
        >
          <Menu size={22} />
          {t("nav.menu")}
        </button>
      </nav>

      {/* Drawer Menú móvil: lista completa agrupada + toggle de tema
          (idioma y densidad viven en Sistema > Opciones, #158) */}
      <Drawer open={menuOpen} onClose={() => setMenuOpen(false)} title={t("nav.menu")}>
        {navList(false, () => setMenuOpen(false))}
        <div className="mt-5 pt-4 border-t border-border flex items-center justify-between">
          <ThemeToggle />
          <Pill tone={health.tone}>{t(health.labelKey)}</Pill>
        </div>
      </Drawer>

      {/* Unsaved edits: leaving now unmounts the form that holds them. */}
      <ConfirmDialog
        open={pendingNav !== null}
        onClose={() => setPendingNav(null)}
        onConfirm={discardAndGo}
        title={t("unsaved.title")}
        consequence={t("unsaved.consequence")}
        confirmLabel={t("unsaved.discard")}
      />
    </div>
  );
}

export function Shell(props: { onLogout: () => void }) {
  return (
    <ToastProvider>
      <ShellInner {...props} />
    </ToastProvider>
  );
}
