import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * Shape, as asked: the member sits on top, then two columns under it — the
 * wired side on the left, Wi-Fi on the right — and inside Wi-Fi, the main
 * network first (one row per band, each band with its own colour) followed by
 * the extra SSIDs when the member broadcasts any. A guest or IoT network is
 * therefore its own box in its own place, not a colour buried in one pile.
 *
 * Visual language is NetPulse's map: a round node with its status ring and
 * halo, one square chip per client with its device icon and a band badge,
 * link colours by medium (green cable, orange 2.4 GHz, cyan 5 GHz, fuchsia
 * 6 GHz) and a travelling dot on every live link.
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
 *  the map uses them: orange 2.4, cyan 5, fuchsia 6, slate when unknown. */
export const BAND_HEX: Record<Band, string> = {
  "2g": "#F97316",
  "5g": "#06B6D4",
  "6g": "#D946EF",
  unknown: "#94A3B8",
};

export const BAND_LABEL: Record<Band, string> = {
  "2g": "2.4G",
  "5g": "5G",
  "6g": "6G",
  unknown: "Wi-Fi",
};

const BAND_ORDER: Band[] = ["2g", "5g", "6g", "unknown"];

export function bandColor(band: Band, weak: boolean): string {
  return weak ? COLOR.warn : BAND_HEX[band];
}

/** Below this the chip badge turns amber, same threshold as the clients table. */
const WEAK_SIGNAL = -72;

export const VB_W = 1240;
const MARGIN = 40;
const COL_CABLE_X = MARGIN;
const COL_CABLE_W = 540;
const COL_WIFI_X = COL_CABLE_X + COL_CABLE_W + MARGIN;
const COL_WIFI_W = VB_W - MARGIN - COL_WIFI_X;
/** The member sits over the seam between the two columns. */
const NODE_CX = VB_W / 2;
const NODE_R = 30;
const NODE_TOP = 40;
/** Space between the node's label and the top of the columns. */
const STACK_GAP = 48;

const CHIP_WIFI = 24;
const CHIP_WIRED = 26;
const CHIP_GAP = 6;
const CELL = CHIP_WIFI + CHIP_GAP;
const SECTION_HEAD = 24;
const NET_HEAD = 20;
const BAND_LABEL_W = 78;
const ROW_PAD = 8;

const chipsPerRow = (w: number) => Math.max(1, Math.floor((w - BAND_LABEL_W - ROW_PAD * 2) / CELL));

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
  clients: number;
}

export interface TopoSection {
  key: string;
  nodeID: string;
  kind: "cable" | "wifi";
  x: number;
  y: number;
  w: number;
  h: number;
  count: number;
}

export interface TopoPortRow {
  key: string;
  nodeID: string;
  name: string;
  up: boolean;
  x: number;
  y: number;
  w: number;
  h: number;
  count: number;
  rows: number;
}

export interface TopoNetGroup {
  key: string;
  nodeID: string;
  owner: string;
  ssid: string;
  group: WifiGroup;
  primary: boolean;
  x: number;
  y: number;
  w: number;
  h: number;
  count: number;
}

export interface TopoBandRow {
  key: string;
  nodeID: string;
  band: Band;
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

export type LinkTone = "cable" | "wifi24" | "wifi5" | "wifi6" | "uplink";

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
  sections: TopoSection[];
  ports: TopoPortRow[];
  nets: TopoNetGroup[];
  bandRows: TopoBandRow[];
  chips: TopoChip[];
  links: TopoLink[];
  empty: boolean;
  multi: boolean;
  /** Bands actually present, so the legend never lists one the map lacks. */
  bands_used: Band[];
}

/** Visible nodes: a fleet member the panel could not read still draws, so
 *  "unreachable" is a fact on the map and not a silently missing box. */
function realNodes(report: { nodes: TopologyFleetNode[] }): TopologyFleetNode[] {
  return report.nodes.filter((n) => n.reachable || n.local);
}

/** Network kinds in reading order: main first, then the extra SSIDs. */
const GROUP_ORDER: Record<WifiGroup, number> = { main: 0, guest: 1, iot: 2 };

export function layoutTopology(report: { nodes: TopologyFleetNode[] }): Layout {
  const nodes = realNodes(report);
  const out: Layout = {
    width: VB_W,
    height: 200,
    nodes: [],
    bands: [],
    sections: [],
    ports: [],
    nets: [],
    bandRows: [],
    chips: [],
    links: [],
    empty: nodes.length === 0,
    multi: nodes.length > 1,
    bands_used: [],
  };
  if (out.empty) {
    return out;
  }

  const usedBands = new Set<Band>();
  let y = 24;
  let bandIndex = 0;

  for (const fleetNode of nodes) {
    const bandTop = y;
    const node: TopoNode = {
      id: fleetNode.id,
      name: fleetNode.name,
      role: (fleetNode.node?.role ?? "router") as NodeRole,
      local: fleetNode.local,
      address: fleetNode.address,
      error: fleetNode.error,
      reachable: fleetNode.reachable,
      x: NODE_CX,
      y: bandTop + NODE_TOP,
      r: NODE_R,
      clients: 0,
    };
    out.nodes.push(node);

    const stackTop = node.y + NODE_R + STACK_GAP;
    const ports = fleetNode.node?.ports ?? [];
    const nets = [...(fleetNode.node?.wifi ?? [])].sort(
      (a, b) => GROUP_ORDER[a.group] - GROUP_ORDER[b.group] || a.ssid.localeCompare(b.ssid) || BAND_ORDER.indexOf(a.band) - BAND_ORDER.indexOf(b.band),
    );
    const primarySSID = (nets.find((n) => n.group === "main") ?? nets[0])?.ssid ?? "";
    const wiredCount = ports.reduce((a, p) => a + p.devices.length, 0);
    const wifiCount = nets.reduce((a, n) => a + n.clients.length, 0);
    node.clients = wiredCount + wifiCount;

    // ---- Columns ----------------------------------------------------------
    // A member with nothing on one side does not get an empty box: the other
    // column takes the whole width instead.
    const hasWifi = nets.length > 0;
    const hasCable = ports.length > 0 || !hasWifi;
    const cableX = COL_CABLE_X;
    const cableW = hasCable && hasWifi ? COL_CABLE_W : VB_W - 2 * MARGIN;
    const wifiX = hasCable && hasWifi ? COL_WIFI_X : MARGIN;
    const wifiW = hasCable && hasWifi ? COL_WIFI_W : VB_W - 2 * MARGIN;

    const cable: TopoSection = {
      key: `${fleetNode.id}-cable`,
      nodeID: fleetNode.id,
      kind: "cable",
      x: cableX,
      y: stackTop,
      w: cableW,
      h: 0,
      count: wiredCount,
    };
    let cy = cable.y + SECTION_HEAD;
    for (const port of ports) {
      const per = chipsPerRow(cable.w);
      const rows = Math.max(1, Math.ceil(port.devices.length / per));
      const h = rows * CELL + 6;
      const row: TopoPortRow = {
        key: `${cable.key}-${port.name}`,
        nodeID: fleetNode.id,
        name: port.name,
        up: port.up,
        x: cable.x,
        y: cy,
        w: cable.w,
        h,
        count: port.devices.length,
        rows,
      };
      out.ports.push(row);
      port.devices.forEach((dev, i) => {
        const col = i % per;
        const r = Math.floor(i / per);
        out.chips.push({
          key: `${row.key}-${dev.mac}`,
          mac: dev.mac,
          name: dev.name || dev.mac,
          kind: dev.kind ?? "",
          wired: true,
          band: "unknown",
          weak: false,
          size: CHIP_WIRED,
          x: cable.x + BAND_LABEL_W + ROW_PAD + col * CELL + CHIP_WIRED / 2,
          y: cy + r * CELL + CHIP_WIRED / 2 + 3,
        });
      });
      cy += h;
    }
    cable.h = cy - cable.y + (ports.length === 0 ? 18 : 6);
    if (hasCable) out.sections.push(cable);

    // ---- Wi-Fi column -----------------------------------------------------
    const wifi: TopoSection = {
      key: `${fleetNode.id}-wifi`,
      nodeID: fleetNode.id,
      kind: "wifi",
      x: wifiX,
      y: stackTop,
      w: wifiW,
      h: 0,
      count: wifiCount,
    };
    let wy = wifi.y + SECTION_HEAD;
    let lastSSID = "";
    let openGroup: TopoNetGroup | undefined;
    for (const net of nets) {
      const band = net.band as Band;
      usedBands.add(band);
      if (net.ssid !== lastSSID) {
        if (openGroup) openGroup.h = wy - openGroup.y;
        lastSSID = net.ssid;
        const groupCount = nets.filter((n) => n.ssid === net.ssid).reduce((a, n) => a + n.clients.length, 0);
        openGroup = {
          key: `${wifi.key}-${net.ssid}`,
          nodeID: fleetNode.id,
          owner: fleetNode.name,
          ssid: net.ssid,
          group: net.group,
          primary: net.ssid === primarySSID,
          x: wifi.x,
          y: wy,
          w: wifi.w,
          h: NET_HEAD,
          count: groupCount,
        };
        out.nets.push(openGroup);
        wy += NET_HEAD;
      }
      const per = chipsPerRow(wifi.w);
      const rows = Math.max(1, Math.ceil(net.clients.length / per));
      const h = rows * CELL + 4;
      const bandRow: TopoBandRow = {
        key: `${wifi.key}-${net.ssid}-${band}`,
        nodeID: fleetNode.id,
        band,
        x: wifi.x,
        y: wy,
        w: wifi.w,
        h,
        count: net.clients.length,
        rows,
      };
      out.bandRows.push(bandRow);
      net.clients.forEach((c, i) => {
        const col = i % per;
        const r = Math.floor(i / per);
        out.chips.push({
          key: `${bandRow.key}-${c.mac}`,
          mac: c.mac,
          name: c.name || c.mac,
          kind: c.kind ?? "",
          wired: false,
          band,
          weak: (c.signal ?? 0) < WEAK_SIGNAL,
          size: CHIP_WIFI,
          x: wifi.x + BAND_LABEL_W + ROW_PAD + col * CELL + CHIP_WIFI / 2,
          y: wy + r * CELL + CHIP_WIFI / 2 + 2,
        });
      });
      wy += h;
    }
    if (openGroup) openGroup.h = wy - openGroup.y;
    wifi.h = wy - wifi.y + (nets.length === 0 ? 18 : 8);
    if (hasWifi) out.sections.push(wifi);

    // ---- Links from the member to each column ------------------------------
    const top = { x: node.x, y: node.y + NODE_R };
    if (hasCable) {
      out.links.push({
        key: `${cable.key}-link`,
        tone: "cable",
        d: `M ${node.x} ${top.y} C ${node.x} ${cable.y - 14}, ${cable.x + cable.w * 0.35} ${cable.y - 4}, ${cable.x + cable.w * 0.35} ${cable.y}`,
        stroke: COLOR.ok,
        packets: wiredCount > 0 ? 1 : 0,
        dur: 5.5,
      });
    }
    if (hasWifi) {
      out.links.push({
        key: `${wifi.key}-link`,
        tone: "wifi5",
        d: `M ${node.x} ${top.y} C ${node.x} ${wifi.y - 14}, ${wifi.x + wifi.w * 0.35} ${wifi.y - 4}, ${wifi.x + wifi.w * 0.35} ${wifi.y}`,
        stroke: BAND_HEX["5g"],
        dash: "7 5",
        packets: wifiCount > 0 ? 1 : 0,
        dur: 3.6,
      });
    }

    const bottom = Math.max(hasCable ? cable.y + cable.h : 0, hasWifi ? wifi.y + wifi.h : 0);
    const bandH = bottom - bandTop + 26;
    out.bands.push({
      id: fleetNode.id,
      x: 20,
      y: bandTop - 12,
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
        d: `M ${gateway.x - gateway.r} ${gateway.y} L 26 ${gateway.y} L 26 ${n.y} L ${n.x - n.r} ${n.y}`,
        stroke: COLOR.info,
        dash: "2 6",
        packets: 1,
        dur: 7,
      });
    }
  }

  out.bands_used = BAND_ORDER.filter((b) => usedBands.has(b));
  out.height = y + 16;
  return out;
}

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}

/** Geometry the render needs to place labels next to a band row. */
export const ROW_LABEL_W = BAND_LABEL_W;
export const ROW_CHIP_CELL = CELL;
