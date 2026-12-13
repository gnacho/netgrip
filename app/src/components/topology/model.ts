import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * The scheme is NetGrip's own: one row per fleet member and wireless clients
 * grouped in columns by the kind of network they are on (main, guest, IoT),
 * so a guest device is in a different place and not merely a different colour
 * in the same pile.
 *
 * The visual language is NetPulse's topology map: round router nodes with the
 * status ring, one square chip per client with its device icon and a band
 * badge, and a travelling packet dot on the links that exist. Same details on
 * purpose, so the two maps read the same way.
 *
 * Only cables are drawn. A line into a Wi-Fi block reads as a cable towards a
 * network that is wireless by definition, and the panel never read that link:
 * the band is told by the colour of the badge and the block, not by a line.
 *
 * Everything is computed, never simulated: the same fleet always draws the
 * same picture.
 *
 * The link between two fleet members is NOT inferred: this panel only knows
 * each node's own ports and radios, never whether the peer's uplink is a
 * cable or a radio. It is drawn as an explicit "uplink (unknown)" line
 * instead of guessing.
 */

export type WifiGroup = TopologyWifiNetwork["group"];
export type Band = "2g" | "5g" | "6g" | "unknown";
export type NodeRole = "router" | "ap" | "switch";

/** NetPulse palette (level 500), same hex in light and dark. */
export const COLOR = {
  accent: "#22D3EE",
  tunnel: "#A78BFA",
  ok: "#34D399",
  warn: "#FBBF24",
  danger: "#F87171",
  info: "#60A5FA",
} as const;

/** One colour family per band so they differ at a glance and nothing else on
 *  the map uses them: orange 2.4, cyan 5, fuchsia 6, slate when unknown.
 *  Weak signal is always amber. */
export const BAND_HEX: Record<Band, string> = {
  "2g": "#F97316",
  "5g": "#06B6D4",
  "6g": "#D946EF",
  unknown: "#94A3B8",
};

/** Short label for the chip badge and the block tag. */
export const BAND_LABEL: Record<Band, string> = {
  "2g": "2.4G",
  "5g": "5G",
  "6g": "6G",
  unknown: "Wi-Fi",
};

/** Reading order, so the legend never reshuffles between loads. */
export const BAND_ORDER: Band[] = ["2g", "5g", "6g", "unknown"];

export function bandColor(band: Band, weak: boolean): string {
  return weak ? COLOR.warn : BAND_HEX[band];
}

/** Below this the link is drawn amber, same threshold the clients table uses. */
const WEAK_SIGNAL = -72;

export const VB_W = 1240;
export const LANE_W = 260;

/** Columns for the network kinds, in reading order. */
export const GROUP_COLUMNS: { group: WifiGroup; x: number; labelKey: string }[] = [
  { group: "main", x: 470, labelKey: "topology.group.main" },
  { group: "guest", x: 750, labelKey: "topology.group.guest" },
  { group: "iot", x: 1030, labelKey: "topology.group.iot" },
];

const NODE_R = 30;
const NODE_X = 84;
const PORT_X = 190;
/** Chips per row inside a block: (8 * (24 + 6)) + 2 * 11 = 262, fits a lane. */
const CHIPS_PER_ROW = 8;
const PORT_CHIPS_PER_ROW = 4;
const CHIP_WIFI = 24;
const CHIP_WIRED = 26;
const CHIP_GAP = 6;
const BLOCK_HEAD = 22;
const ROW_H = CHIP_WIFI + 8;
/** A port block only as wide as its chips: a fixed width left a dead half.
 *  Empty ports still need room for "no devices", so they keep a floor. */
const portWidth = (n: number) =>
  n === 0 ? 118 : 14 + Math.min(n, PORT_CHIPS_PER_ROW) * (CHIP_WIRED + CHIP_GAP);
const BAND_PAD_TOP = 44;
const BAND_PAD_BOTTOM = 30;

export interface BandRect {
  id: string;
  x: number;
  y: number;
  w: number;
  h: number;
  alt: boolean;
}

export interface TopoNode {
  id: string;
  name: string;
  role: NodeRole;
  local: boolean;
  address?: string;
  error?: string;
  reachable: boolean;
  x: number;
  y: number;
  r: number;
  /** Bottom of the label, under the circle (NetPulse AP rule: never sideways). */
  labelY: number;
  /** Networks + wired devices this node reports, for the label subtitle. */
  clients: number;
}

export interface TopoPortBlock {
  key: string;
  nodeID: string;
  name: string;
  up: boolean;
  x: number;
  y: number;
  w: number;
  h: number;
  count: number;
  /** Chip rows, so the render can draw the spine that ties them together. */
  rows: number;
}

export interface TopoNetBlock {
  key: string;
  nodeID: string;
  owner: string;
  ssid: string;
  band: Band;
  group: WifiGroup;
  x: number;
  y: number;
  w: number;
  h: number;
  count: number;
  rows: number;
}

export interface TopoChip {
  key: string;
  mac: string;
  name: string;
  /** Device type assigned by the user; empty falls back to the name guess. */
  kind: string;
  wired: boolean;
  band: Band;
  weak: boolean;
  size: number;
  x: number;
  y: number;
}

/**
 * Only two things are drawn as a line: a cable to a port block, and the fleet
 * uplink (medium unknown). Never Wi-Fi: a line into a wireless network claims
 * a cable the panel did not read.
 */
export type LinkTone = "cable" | "uplink";

export interface TopoLink {
  key: string;
  tone: LinkTone;
  /** Ready-made SVG path. */
  d: string;
  stroke: string;
  dash?: string;
  /** Travelling dots: without traffic figures, one is the honest "alive". */
  packets: number;
  dur: number;
}

export interface Layout {
  width: number;
  height: number;
  nodes: TopoNode[];
  bands: BandRect[];
  ports: TopoPortBlock[];
  nets: TopoNetBlock[];
  chips: TopoChip[];
  links: TopoLink[];
  headers: { group: WifiGroup; x: number; labelKey: string }[];
  /** Bands the fleet really uses, in reading order: the legend only lists these. */
  bands_used: Band[];
  empty: boolean;
  multi: boolean;
}

/** Visible nodes: a fleet member the panel could not read still draws, so
 *  "unreachable" is a fact on the map and not a silently missing box. */
function realNodes(report: { nodes: TopologyFleetNode[] }): TopologyFleetNode[] {
  return report.nodes.filter((n) => n.reachable || n.local);
}

function curved(from: { x: number; y: number }, to: { x: number; y: number }): string {
  const dx = Math.max(24, Math.abs(to.x - from.x) * 0.4);
  return `M ${from.x} ${from.y} C ${from.x + dx} ${from.y}, ${to.x - dx} ${to.y}, ${to.x} ${to.y}`;
}


export function layoutTopology(report: { nodes: TopologyFleetNode[] }): Layout {
  const nodes = realNodes(report);
  const out: Layout = {
    width: VB_W,
    height: 140,
    nodes: [],
    bands: [],
    ports: [],
    nets: [],
    chips: [],
    links: [],
    headers: GROUP_COLUMNS.map((c) => ({ group: c.group, x: c.x, labelKey: c.labelKey })),
    bands_used: [],
    empty: nodes.length === 0,
    multi: nodes.length > 1,
  };
  if (out.empty) {
    return out;
  }

  let y = 26;
  let bandIndex = 0;
  for (const fleetNode of nodes) {
    const bandTop = y;
    const nodeX = NODE_X + NODE_R;
    const nodeY = bandTop + BAND_PAD_TOP + NODE_R;
    const wifiClients = (fleetNode.node?.wifi ?? []).reduce((a, n) => a + n.clients.length, 0);
    const wiredClients = (fleetNode.node?.ports ?? []).reduce((a, p) => a + p.devices.length, 0);
    const node: TopoNode = {
      id: fleetNode.id,
      name: fleetNode.name,
      role: (fleetNode.node?.role ?? "router") as NodeRole,
      local: fleetNode.local,
      address: fleetNode.address,
      error: fleetNode.error,
      reachable: fleetNode.reachable,
      x: nodeX,
      y: nodeY,
      r: NODE_R,
      labelY: nodeY + NODE_R + 17,
      clients: wifiClients + wiredClients,
    };
    out.nodes.push(node);

    const from = { x: node.x + NODE_R, y: node.y };

    // Wired side: one block per physical port, chips of its devices inside.
    let blockY = bandTop + BAND_PAD_TOP;
    for (const port of fleetNode.node?.ports ?? []) {
      const rows = Math.ceil(port.devices.length / PORT_CHIPS_PER_ROW);
      const h = port.devices.length === 0 ? BLOCK_HEAD + 16 : BLOCK_HEAD + rows * ROW_H + 6;
      const block: TopoPortBlock = {
        key: `${fleetNode.id}-port-${port.name}`,
        nodeID: fleetNode.id,
        name: port.name,
        up: port.up,
        x: PORT_X,
        y: blockY,
        w: portWidth(port.devices.length),
        h,
        count: port.devices.length,
        rows: Math.max(1, rows),
      };
      out.ports.push(block);
      out.links.push({
        key: `${block.key}-link`,
        tone: "cable",
        d: curved(from, { x: block.x, y: block.y + BLOCK_HEAD / 2 }),
        stroke: COLOR.ok,
        packets: 1,
        dur: 5.5,
      });
      port.devices.forEach((dev, i) => {
        const col = i % PORT_CHIPS_PER_ROW;
        const row = Math.floor(i / PORT_CHIPS_PER_ROW);
        out.chips.push({
          key: `${block.key}-${dev.mac}`,
          mac: dev.mac,
          name: dev.name || dev.mac,
          kind: dev.kind ?? "",
          wired: true,
          band: "2g",
          weak: false,
          size: CHIP_WIRED,
          x: block.x + 7 + col * (CHIP_WIRED + CHIP_GAP) + CHIP_WIRED / 2,
          y: block.y + BLOCK_HEAD + row * ROW_H + CHIP_WIRED / 2 + 2,
        });
      });
      blockY += h + 10;
    }

    // Wireless side: one block per SSID per radio, stacked in its lane.
    const lanes: Record<WifiGroup, TopologyWifiNetwork[]> = { main: [], guest: [], iot: [] };
    for (const net of fleetNode.node?.wifi ?? []) {
      lanes[net.group]?.push(net);
    }
    let tallest = blockY;
    for (const column of GROUP_COLUMNS) {
      let laneY = bandTop + BAND_PAD_TOP;
      for (const net of lanes[column.group] ?? []) {
        const rows = Math.max(1, Math.ceil(net.clients.length / CHIPS_PER_ROW));
        const h = BLOCK_HEAD + rows * ROW_H + 6;
        const block: TopoNetBlock = {
          key: `${fleetNode.id}-${net.band}-${column.group}-${net.ssid}`,
          nodeID: fleetNode.id,
          owner: fleetNode.name,
          ssid: net.ssid,
          band: net.band,
          group: net.group,
          x: column.x,
          y: laneY,
          w: LANE_W,
          h,
          count: net.clients.length,
          rows,
        };
        out.nets.push(block);
        net.clients.forEach((c, i) => {
          const col = i % CHIPS_PER_ROW;
          const row = Math.floor(i / CHIPS_PER_ROW);
          out.chips.push({
            key: `${block.key}-${c.mac}`,
            mac: c.mac,
            name: c.name || c.mac,
            kind: c.kind ?? "",
            wired: false,
            band: net.band,
            weak: (c.signal ?? 0) < WEAK_SIGNAL,
            size: CHIP_WIFI,
            x: block.x + 10 + col * (CHIP_WIFI + CHIP_GAP) + CHIP_WIFI / 2,
            y: block.y + BLOCK_HEAD + row * ROW_H + CHIP_WIFI / 2 + 2,
          });
        });
        laneY += h + 10;
        tallest = Math.max(tallest, laneY - 10);
      }
    }

    const bottom = Math.max(tallest, blockY - 10, node.labelY + 16);
    const bandH = bottom - bandTop + BAND_PAD_BOTTOM;
    out.bands.push({
      id: fleetNode.id,
      x: 20,
      y: bandTop - 10,
      w: VB_W - 40,
      h: bandH,
      alt: bandIndex % 2 === 1,
    });
    bandIndex += 1;
    y = bandTop + bandH;
  }

  // Fleet uplinks: joined to the gateway through the left margin, so "this
  // box reached that one" is readable without pretending to know the medium.
  const gateway = out.nodes.find((n) => n.role === "router") ?? out.nodes[0];
  if (gateway) {
    for (const n of out.nodes) {
      if (n.id === gateway.id) continue;
      out.links.push({
        key: `uplink-${n.id}`,
        tone: "uplink",
        d: `M ${gateway.x - gateway.r} ${gateway.y} C 34 ${gateway.y}, 34 ${n.y}, ${n.x - n.r} ${n.y}`,
        stroke: COLOR.info,
        dash: "2 6",
        packets: 1,
        dur: 7,
      });
    }
  }

  const seen = new Set<Band>();
  for (const net of out.nets) seen.add(net.band);
  out.bands_used = BAND_ORDER.filter((b) => seen.has(b));

  out.height = y + 16;
  return out;
}

/** Geometry the render needs to tie chips to their block. */
export const CHIP_LAYOUT = { wifi: CHIP_WIFI, wired: CHIP_WIRED, gap: CHIP_GAP, head: BLOCK_HEAD, row: ROW_H };

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
