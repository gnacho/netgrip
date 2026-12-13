import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Data for the fleet network map (#1230), shaped as a tree of cards.
 *
 * The tree is what the reference layout (netui) does and reads better than a
 * canvas of chips for this data: the member on top, and under it one card per
 * thing it exposes — its wired ports, and one card per SSID with the clients
 * on it. Extra SSIDs are their own card, so guests and IoT are separate
 * places, and inside a card every client carries its band colour.
 *
 * Nothing here is geometry: the render lays it out with the design system and
 * a CSS tree. The link between two fleet members is NOT inferred, so the
 * render says "uplink (unknown)" instead of pretending to know the medium.
 */

export type WifiGroup = TopologyWifiNetwork["group"];
export type Band = "2g" | "5g" | "6g" | "unknown";
export type NodeRole = "router" | "ap" | "switch";

/** One colour family per band, consistent with the rest of the panel. */
export const BAND_HEX: Record<Band, string> = {
  "2g": "#F97316",
  "5g": "#06B6D4",
  "6g": "#D946EF",
  unknown: "#94A3B8",
};

/** Short form for the badge on each client row. */
export const BAND_SHORT: Record<Band, string> = {
  "2g": "2.4G",
  "5g": "5G",
  "6g": "6G",
  unknown: "Wi-Fi",
};

export const BAND_LABEL: Record<Band, string> = {
  "2g": "2.4 GHz",
  "5g": "5 GHz",
  "6g": "6 GHz",
  unknown: "Wi-Fi",
};

const BAND_ORDER: Band[] = ["2g", "5g", "6g", "unknown"];
const GROUP_ORDER: Record<WifiGroup, number> = { main: 0, guest: 1, iot: 2 };

/** Below this the row shows the amber signal, same threshold as the table. */
const WEAK_SIGNAL = -72;

export interface TopoClient {
  mac: string;
  name: string;
  ip?: string;
  /** Device type the user assigned; empty falls back to the name guess. */
  kind: string;
  wired: boolean;
  band: Band;
  weak: boolean;
  signal?: number;
  /** Physical port the bridge learned it on, wired clients only. */
  port?: string;
}

export interface TopoPort {
  name: string;
  up: boolean;
  count: number;
}

/** One card: a member's wired side, or one SSID it broadcasts. */
export interface TopoGroup {
  key: string;
  kind: "cable" | "wifi";
  /** "Cable" or the SSID. */
  title: string;
  /** Band when the SSID lives on exactly one radio. */
  band?: Band;
  /** Every band it lives on, in reading order, for the header subtitle. */
  bands?: Band[];
  group?: WifiGroup;
  ports?: TopoPort[];
  clients: TopoClient[];
}

export interface TopoMember {
  id: string;
  name: string;
  role: NodeRole;
  local: boolean;
  reachable: boolean;
  address?: string;
  error?: string;
  groups: TopoGroup[];
  clients: number;
}

export interface TopologyTree {
  /** The member the rest hangs from (the router, when there is one). */
  root?: TopoMember;
  /** Every other member, drawn beside the root's own cards. */
  members: TopoMember[];
  empty: boolean;
  /** Bands the fleet actually uses, so the legend lists only those. */
  bands: Band[];
}

function realNodes(report: { nodes: TopologyFleetNode[] }): TopologyFleetNode[] {
  return report.nodes.filter((n) => n.reachable || n.local);
}

/** One group per SSID, bands folded into it and sorted for a stable read. */
function wifiGroups(ownerID: string, nets: TopologyWifiNetwork[]): TopoGroup[] {
  const bySSID = new Map<string, TopologyWifiNetwork[]>();
  for (const net of nets) {
    const list = bySSID.get(net.ssid) ?? [];
    list.push(net);
    bySSID.set(net.ssid, list);
  }
  const groups: TopoGroup[] = [];
  for (const [ssid, list] of bySSID) {
    list.sort((a, b) => BAND_ORDER.indexOf(a.band as Band) - BAND_ORDER.indexOf(b.band as Band));
    const clients: TopoClient[] = [];
    for (const net of list) {
      for (const c of net.clients) {
        clients.push({
          mac: c.mac,
          name: c.name || c.mac,
          ip: c.ip,
          kind: c.kind ?? "",
          wired: false,
          band: (net.band ?? "unknown") as Band,
          weak: (c.signal ?? 0) < WEAK_SIGNAL,
          signal: c.signal,
        });
      }
    }
    clients.sort((a, b) => a.name.localeCompare(b.name));
    groups.push({
      key: `${ownerID}-ssid-${ssid}`,
      kind: "wifi",
      title: ssid,
      // A band only when there is a single one: with two, each row shows its own.
      band: list.length === 1 ? ((list[0].band ?? "unknown") as Band) : undefined,
      bands: [...new Set(list.map((n) => (n.band ?? "unknown") as Band))].sort(
        (a, b) => BAND_ORDER.indexOf(a) - BAND_ORDER.indexOf(b),
      ),
      group: list[0].group,
      clients,
    });
  }
  // Main network first, then guests and IoT, then anything else by name.
  groups.sort(
    (a, b) =>
      GROUP_ORDER[a.group ?? "main"] - GROUP_ORDER[b.group ?? "main"] || a.title.localeCompare(b.title),
  );
  return groups;
}

function cableGroup(ownerID: string, ports: NonNullable<TopologyFleetNode["node"]>["ports"]): TopoGroup {
  const clients: TopoClient[] = [];
  const view: TopoPort[] = ports.map((p) => {
    for (const d of p.devices) {
      clients.push({
        mac: d.mac,
        name: d.name || d.mac,
        ip: d.ip,
        kind: d.kind ?? "",
        wired: true,
        band: "unknown",
        weak: false,
        port: p.name,
      });
    }
    return { name: p.name, up: p.up, count: p.devices.length };
  });
  clients.sort((a, b) => (a.port ?? "").localeCompare(b.port ?? "") || a.name.localeCompare(b.name));
  return { key: `${ownerID}-cable`, kind: "cable", title: "", ports: view, clients };
}

function toMember(node: TopologyFleetNode): TopoMember {
  const groups: TopoGroup[] = [];
  const ports = node.node?.ports ?? [];
  const cable = cableGroup(node.id, ports);
  if (ports.length > 0) {
    groups.push(cable);
  }
  const wifi = wifiGroups(node.id, node.node?.wifi ?? []);
  groups.push(...wifi);
  return {
    id: node.id,
    name: node.name,
    role: (node.node?.role ?? "router") as NodeRole,
    local: node.local,
    reachable: node.reachable,
    address: node.address,
    error: node.error,
    groups,
    clients: groups.reduce((a, g) => a + g.clients.length, 0),
  };
}

export function buildTopologyTree(report: { nodes: TopologyFleetNode[] }): TopologyTree {
  const nodes = realNodes(report);
  if (nodes.length === 0) {
    return { members: [], empty: true, bands: [] };
  }
  const members = nodes.map(toMember);
  const root = members.find((m) => m.role === "router") ?? members[0];
  const others = members.filter((m) => m.id !== root?.id);

  const bands = new Set<Band>();
  for (const m of members) {
    for (const g of m.groups) {
      if (g.kind !== "wifi") continue;
      for (const c of g.clients) bands.add(c.band);
    }
  }

  return {
    root,
    members: others,
    empty: false,
    bands: BAND_ORDER.filter((b) => bands.has(b)),
  };
}

/** Keeps one line inside its box. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
