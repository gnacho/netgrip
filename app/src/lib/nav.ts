/** Navigation model: a short sidebar of destinations where related pages are
 *  grouped behind tabs instead of taking one entry each. The route of a page
 *  does not change (`#/wifi` keeps working), so deep links, bookmarks and
 *  support messages stay valid.
 *
 *  A hub is only a presentation group: the pages inside it are the same
 *  components with the same role gating. A hub disappears from the menu when
 *  the role hides every one of its tabs.
 *
 *  Every page in `Page` is reachable: it is either a sidebar entry, a tab of
 *  a hub or composed inside another page. There is no off-menu list any more
 *  (#1446). A page nothing can open still ships, still gets translated and
 *  still gets maintained, for nobody - `activePage` falls back to the
 *  overview, so even its own hash does not reach it. Hiding a page is not a
 *  way to postpone it: either it goes in the menu or it leaves the build. */

export type Page =
  | "overview"
  | "internet"
  | "wan"
  | "clients"
  | "coverage"
  | "wifi"
  | "lan"
  | "trafficrules"
  | "banip"
  | "upnp"
  | "ports"
  | "topology"
  | "forwards"
  | "diagnostics"
  | "repeater"
  | "mesh"
  | "wanusb"
  | "processes"
  | "startup"
  | "terminal"
  | "certificate"
  | "thermal"
  | "fleet"
  | "storage"
  | "system"
  | "dpi"
  | "protection"
  | "vpn"
  | "wg"
  | "ovpn"
  | "tailscale"
  | "vpnout"
  | "parental"
  | "dmz"
  | "traffic"
  | "quality"
  | "ddns"
  | "lanservices";

export interface Hub {
  id: string;
  /** Translation key of the hub title, shared by the header and the sidebar. */
  labelKey: string;
  /** Tabs in display order. The first visible one is where the hub opens. */
  tabs: Page[];
}

/** Grouped destinations. Order matters: it is the tab order. */
export const HUBS: Hub[] = [
  { id: "wifi", labelKey: "nav.hub.wifi", tabs: ["wifi", "coverage", "mesh", "repeater"] },
  { id: "internet", labelKey: "nav.hub.internet", tabs: ["internet", "wanusb", "ddns"] },
  { id: "security", labelKey: "nav.hub.security", tabs: ["protection", "trafficrules", "parental", "dmz", "upnp", "lanservices"] },
  { id: "vpn", labelKey: "nav.hub.vpn", tabs: ["wg", "ovpn", "tailscale", "vpnout"] },
  { id: "services", labelKey: "nav.hub.services", tabs: ["traffic", "quality"] },
  { id: "maintenance", labelKey: "nav.hub.maintenance", tabs: ["processes", "startup", "terminal", "certificate"] },
];

/** A sidebar entry is either a plain page or a hub that opens on its first
 *  visible tab. */
export type NavItem = { page: Page; hub?: never } | { hub: string; page?: never };

export const NAV_GROUPS: { group: string | null; items: NavItem[] }[] = [
  { group: null, items: [{ page: "overview" }, { page: "clients" }] },
  {
    group: "nav.group.connection",
    items: [{ hub: "internet" }, { hub: "wifi" }, { page: "lan" }, { page: "ports" }, { page: "topology" }, { hub: "security" }, { hub: "vpn" }, { hub: "services" }],
  },
  {
    group: "nav.group.system",
    items: [{ page: "diagnostics" }, { hub: "maintenance" }, { page: "thermal" }, { page: "storage" }, { page: "fleet" }, { page: "system" }],
  },
];

/** Pages no longer in the menu that live inside another one: opening their
 *  hash opens the container and scrolls to the block (#628). The mapping
 *  itself lives in Shell because it carries anchors. */
export const COMPOSED_PAGES: Page[] = ["wan", "forwards", "dpi", "banip"];

export function hubById(id: string): Hub | undefined {
  return HUBS.find((h) => h.id === id);
}

/** The hub a page belongs to, or undefined for a standalone route. */
export function hubOfPage(page: Page): Hub | undefined {
  return HUBS.find((h) => h.tabs.includes(page));
}

/** Every route a pasted hash may legitimately carry: standalone entries,
 *  the tabs of every hub and the pages that live composed inside another
 *  one. A page removed from a hub must stay routable, so this walks the
 *  navigation model instead of the hub list. */
export const VALID_PAGES: string[] = Array.from(
  new Set<string>([
    ...NAV_GROUPS.flatMap((g) =>
      g.items.flatMap((it) => (it.hub ? (hubById(it.hub)?.tabs ?? []) : [it.page as Page])),
    ),
    ...COMPOSED_PAGES,
  ]),
);
