import type { Page } from "./nav";

/**
 * What people type when they are looking for a page (#1241).
 *
 * The nav labels are the words someone reads once they have found the page,
 * not the words they type: nobody types "LAN" to reach DHCP, they type "dhcp"
 * or "reserva". These aliases are the difference between a palette that saves
 * time and one that makes you scroll the menu anyway.
 *
 * They live here, next to the page model, rather than inside components: an
 * alias is part of how a page is reachable, not part of how it is drawn.
 * Both languages are listed in one table because a person switches language
 * without switching what they call things ("ports", "puertos").
 *
 * Empty for a page means the nav label is enough.
 */
const ALIASES: Record<Page, string> = {
  overview: "home inicio resumen dashboard estado start",
  internet: "wan internet conexion isp fibra digi cable pppoe ip publica salida",
  wan: "wan configuracion interfaz protocolo mtu vlan pppoe dhcp cliente",
  clients: "clientes dispositivos equipos dhcp leases arrendamientos mac ip online kick bloquear wifi cable",
  coverage: "wifi canales canal cobertura interferencias radio spectral scan",
  wifi: "wifi inalambrica ssid clave password contrasena seguridad wpa wpa2 wpa3 oculta bandas 2.4 5 6 roaming",
  lan: "lan red local ip direccion mascara subred dhcp dns servidor dominio ipv6 passthrough",
  trafficrules: "firewall cortafuegos reglas puertos abiertos forward reenvio redireccion",
  banip: "banip bloqueo ips listas blacklist firewall",
  upnp: "upnp igd apertura automatica puertos juegos consola",
  ports: "puertos bocas ethernet switch vlan agregacion lag lacp velocidad led enlace",
  forwards: "redireccion puertos port forward nat dmz exposicion",
  diagnostics: "diagnostico ping traceroute dns resolucion puerto test pruebas red",
  repeater: "repetidor travelmate wifi extender ampliar cobertura",
  mesh: "mesh 802.11s malla wifi nodos",
  wanusb: "usb modem 4g 5g lte tethering movil compartir datos apn qmi mbim",
  processes: "procesos cpu memoria ram top carga",
  startup: "arranque inicio servicios init cron tareas programadas",
  terminal: "terminal consola shell comandos ssh",
  certificate: "certificado tls https ssl acme letsencrypt renovar importar",
  thermal: "temperatura termico ventilador fan calor",
  fleet: "flota equipos otros routers aps agentes actualizaciones remotas",
  topology: "mapa topologia red diagrama flota nodos",
  storage: "almacenamiento disco flash overlay espacio usb limpieza",
  system: "ajustes sistema configuracion usuario contrasena idioma tema backup copia",
  dpi: "dpi netifyd trafico aplicaciones categorias analisis",
  protection: "proteccion seguridad bloqueo dns adguard filtrado",
  vpn: "vpn tunel remoto wireguard openvpn tailscale",
  wg: "wireguard wg pares peers claves qr",
  ovpn: "openvpn ovpn certificados cliente servidor",
  tailscale: "tailscale malla vpn",
  vpnout: "vpn salida proveedor ocultar ip kill switch viaje hotel wireguard conf",
  parental: "parental control hijos horarios pausa bloquear tiempo",
  dmz: "dmz host expuesto servidor",
  traffic: "trafico monitor en vivo ancho de banda velocidad consumo",
  quality: "qos calidad prioridad sqm latencia bufferbloat",
  ddns: "ddns dns dinamico dominio nombre duckdns noip cloudflare ipv6",
  lanservices: "servicios locales mdns nombre.local avahi descubrimiento",
};

/**
 * The words that name a page's own job, as opposed to words it merely
 * mentions. "dhcp" appears in Clients (it lists DHCP leases) and in Local
 * network (where DHCP is configured); someone typing it almost always wants
 * the second. Primary terms rank above a plain alias hit, which is what keeps
 * the list honest instead of ordering by nav position.
 */
const PRIMARY: Partial<Record<Page, string>> = {
  lan: "dhcp dns subred direccion ip mascara",
  clients: "dispositivos equipos clientes arrendamientos",
  wifi: "ssid clave wifi inalambrica",
  ports: "puertos vlans bocas",
  parental: "horarios parental",
  ddns: "dominio ddns",
  protection: "bloqueo adguard filtrado",
  storage: "disco espacio almacenamiento",
  fleet: "flota routers",
  traffic: "trafico ancho de banda",
};

/** Alias terms for a page, as one lowercase search string. */
export function aliasText(page: Page): string {
  return ALIASES[page] ?? "";
}

/** Primary terms for a page, or "" when it has none declared. */
export function primaryText(page: Page): string {
  return PRIMARY[page] ?? "";
}

/**
 * Every word in the query must appear somewhere in the haystack, in any
 * order and any position: "puertos vlan" finds the page whose text contains
 * both, whether or not they are adjacent. Case-insensitive; an empty query
 * matches everything so the palette opens with the full list.
 *
 * Deliberately not fuzzy: a typo returning the wrong page is worse in a panel
 * that configures a router than a miss that shows nothing, and the list is
 * short enough that scrolling it is a valid fallback.
 */
export function matchesQuery(haystack: string, query: string): boolean {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const text = haystack.toLowerCase();
  return words.every((w) => text.includes(w));
}

/** A palette entry: the page plus everything the matcher looks at. */
export interface PaletteEntry {
  page: Page;
  /** Everything searchable, lowercase. */
  haystack: string;
}

/**
 * Builds the searchable text for one page from its label, its group/hub title
 * and its aliases. `labels` are already translated by the caller, so the
 * matcher works in whatever language the panel is showing, while the aliases
 * cover both.
 */
export function paletteHaystack(labels: {
  label: string;
  group?: string;
  hub?: string;
}, page: Page): string {
  return [labels.label, labels.group, labels.hub, aliasText(page)]
    .filter(Boolean)
    .join(" ")
    .toLowerCase();
}

/** Filters and ranks entries: label prefix, then the page's own primary
 *  terms, then a label that contains the query, then any alias. Ties keep the
 *  input order (the nav order). The primary step is what makes "dhcp" reach
 *  Local network before Clients, which only mentions DHCP leases. */
export function rankEntries(entries: PaletteEntry[], query: string, labelOf: (p: Page) => string): PaletteEntry[] {
  const matched = entries.filter((e) => matchesQuery(e.haystack, query));
  const q = query.trim().toLowerCase();
  if (!q) return matched;
  const score = (e: PaletteEntry) => {
    const label = labelOf(e.page).toLowerCase();
    if (label.startsWith(q)) return 0;
    if (matchesQuery(primaryText(e.page), q)) return 1;
    if (label.includes(q)) return 2;
    return 3;
  };
  return matched
    .map((e, i) => ({ e, i, s: score(e) }))
    .sort((a, b) => a.s - b.s || a.i - b.i)
    .map((x) => x.e);
}
