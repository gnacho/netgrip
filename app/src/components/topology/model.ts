import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * The scheme is NetGrip's own: one row per fleet member, split into its
 * wired ports and its Wi-Fi networks grouped by kind (main, guest, IoT), so a
 * guest device is in a different place and not merely a different colour in
 * the same pile.
 *
 * Every port and every network is a block that starts COLLAPSED: a header
 * and a count badge, nothing else. Clicking the badge reveals that one
 * block's device chips; the caller (the page) keeps the set of expanded
 * block keys and re-lays out on every change, so the map never shows every
 * device of every network at once by default — that was the clutter the
 * fleet map used to drown in.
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
 * The map is measured, not scaled down: the caller passes the width it has,
 * the layout uses it (wide: ports on the left, one lane per network kind that
 * the fleet really has; narrow: everything stacked full width) and every
 * block is sized from its content. Same fleet, same width and same expanded
 * set always draw the same picture.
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

/** Below this the two-lane canvas no longer fits and the map stacks. */
export const NARROW_MAX = 760;

const GAP = 16;
const PAD = 16;
const PAD_TOP = 40;
const PAD_BOTTOM = 18;
const BLOCK_GAP = 8;
const SECTION_GAP = 14;
const NODE_R = 30;
/** Node and ports share this column in every mode: keeping it fixed is what
 *  keeps the cable and the uplink line short instead of wandering. */
const NODE_X = 84;
const PORT_X = 190;
const LANE_MIN = 210;
const LANE_MAX = 340;
/** Narrow: one column of full-width cards, capped so a phone-wide block is
 *  not stretched across a desktop. */
const CARD_MAX = 560;

const CHIP_WIFI = 24;
const CHIP_WIRED = 26;
const CHIP_GAP = 6;
const BLOCK_HEAD = 22;
/** Height of a collapsed block: just its header row. */
const COLLAPSED_H = BLOCK_HEAD + 16;
const ROW_H = CHIP_WIFI + 8;

/** Below this the chip badge turns amber, same threshold as the clients table. */
const WEAK_SIGNAL = -72;

/** Columns for the network kinds, in reading order. */
const GROUP_COLUMNS: { group: WifiGroup; labelKey: string }[] = [
  { group: "main", labelKey: "topology.group.main" },
  { group: "guest", labelKey: "topology.group.guest" },
  { group: "iot", labelKey: "topology.group.iot" },
];

/** Chips that fit in a block of that width, one row. */
const chipsPerRow = (w: number, size: number, inset: number) =>
  Math.max(1, Math.floor((w - inset) / (size + CHIP_GAP)));

/** A port block is only as wide as its chips: a fixed width left a dead half.
 *  Empty ports still need room for "no devices", so they keep a floor. A
 *  collapsed block (just a header and a count badge) needs far less. */
const portWidth = (n: number, perRow: number, expanded: boolean) =>
  n === 0 || !expanded ? 128 : 14 + Math.min(n, perRow) * (CHIP_WIRED + CHIP_GAP);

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
  expanded: boolean;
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
  expanded: boolean;
  rows: number;
}

export interface TopoChip {
  key: string;
  mac: string;
  name: string;
  /** Device type assigned by the user; empty falls back to the name guess. */
  kind: string;
  ip?: string;
  wired: boolean;
  band: Band;
  weak: boolean;
  size: number;
  x: number;
  y: number;
  /** Context for the device inspector: whose device it is and how it hangs
   *  off that device (a port name, or an SSID + which kind of network). */
  owner: string;
  via: string;
  group?: WifiGroup;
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

/** Column headings: network kinds in the wide canvas, its sections when the
 *  map stacks. `anchor` is the SVG text-anchor. */
export interface TopoHeader {
  key: string;
  labelKey: string;
  x: number;
  y: number;
  anchor: "start" | "middle";
}

export interface Layout {
  width: number;
  height: number;
  /** True when the map stacked instead of using the two-lane canvas. */
  narrow: boolean;
  nodes: TopoNode[];
  bands: BandRect[];
  ports: TopoPortBlock[];
  nets: TopoNetBlock[];
  chips: TopoChip[];
  links: TopoLink[];
  headers: TopoHeader[];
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

/** Groups that at least one member really has: an empty column is a hole, not
 *  information. `main` stays first because it is the one every member has. */
function usedGroups(nodes: TopologyFleetNode[]): WifiGroup[] {
  const seen = new Set<WifiGroup>();
  for (const n of nodes) for (const w of n.node?.wifi ?? []) seen.add(w.group);
  return GROUP_COLUMNS.filter((c) => seen.has(c.group)).map((c) => c.group);
}

export function layoutTopology(
  report: { nodes: TopologyFleetNode[] },
  width = 1240,
  expanded: ReadonlySet<string> = new Set(),
): Layout {
  const nodes = realNodes(report);
  const W = Math.max(280, Math.round(width));
  const out: Layout = {
    width: W,
    height: 140,
    narrow: false,
    nodes: [],
    bands: [],
    ports: [],
    nets: [],
    chips: [],
    links: [],
    headers: [],
    bands_used: [],
    empty: nodes.length === 0,
    multi: nodes.length > 1,
  };
  if (out.empty) {
    return out;
  }

  const groups = usedGroups(nodes);
  const wide = W >= NARROW_MAX;
  out.narrow = !wide;

  // Wide geometry, decided once for the whole map so the lanes line up across
  // members. Falls back to stacking when the lanes would not fit.
  const right = W - PAD;
  const portLaneW = Math.max(
    128,
    ...nodes.flatMap((n) =>
      (n.node?.ports ?? []).map((p) => portWidth(p.devices.length, 4, expanded.has(`${n.id}-port-${p.name}`))),
    ),
  );
  const laneStart = PORT_X + portLaneW + GAP * 2;
  const avail = right - laneStart - GAP * Math.max(0, groups.length - 1);
  const laneW = groups.length === 0 ? 0 : Math.min(LANE_MAX, Math.floor(avail / groups.length));
  const fits = wide && (groups.length === 0 || laneW >= LANE_MIN);
  const canvas = fits;

  // Narrow geometry: one capped column of cards, in the SAME column the
  // ports use on the canvas. The node never moves off that column: a node
  // centred mid-page with a corridor pinned to the left margin is exactly
  // what used to draw the long, wandering curves.
  const cardX = PORT_X;
  const cardW = Math.min(Math.max(160, right - cardX), CARD_MAX);

  // Wide: centre the whole row when the lanes hit their cap.
  const laneX = (i: number) => laneStart + i * (laneW + GAP);
  const contentRight = groups.length === 0 ? PORT_X + portLaneW : laneX(groups.length - 1) + laneW;
  const shift = canvas ? Math.max(0, Math.round((W - (contentRight + PAD)) / 2)) : 0;
  /** The uplink corridor always hugs the node's own column, never a fixed
   *  page-left margin: that is what kept it short in every mode. */
  const uplinkX = Math.max(10, NODE_X + shift - 56);

  if (canvas) {
    groups.forEach((g, i) => {
      const column = GROUP_COLUMNS.find((c) => c.group === g);
      out.headers.push({
        key: `head-${g}`,
        labelKey: column?.labelKey ?? "topology.group.main",
        x: laneX(i) + shift,
        y: 18,
        anchor: "start",
      });
    });
  }

  let y = 20;
  let bandIndex = 0;
  for (const fleetNode of nodes) {
    const bandTop = y;
    const nodeX = NODE_X + NODE_R + shift;
    const nodeY = bandTop + PAD_TOP + NODE_R;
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
      clients:
        (fleetNode.node?.wifi ?? []).reduce((a, n) => a + n.clients.length, 0) +
        (fleetNode.node?.ports ?? []).reduce((a, p) => a + p.devices.length, 0),
    };
    out.nodes.push(node);
    const from = { x: node.x + NODE_R, y: node.y };

    let bodyY: number;
    if (canvas) {
      bodyY = bandTop + PAD_TOP;
    } else {
      // Stacked: a section heading, then the cards of that section.
      bodyY = node.labelY + SECTION_GAP;
      out.headers.push({
        key: `head-cable-${fleetNode.id}`,
        labelKey: "topology.section.cable",
        x: cardX,
        y: bodyY + 9,
        anchor: "start",
      });
      bodyY += 18;
    }

    // Wired side: one block per physical port, collapsed to a header and a
    // count badge until its key is in `expanded`.
    let blockY = bodyY;
    const ports = fleetNode.node?.ports ?? [];
    for (const port of ports) {
      const key = `${fleetNode.id}-port-${port.name}`;
      const isOpen = expanded.has(key) && port.devices.length > 0;
      const w = canvas ? portWidth(port.devices.length, 4, isOpen) : cardW;
      const perRow = chipsPerRow(w, CHIP_WIRED, 14);
      const rows = Math.max(1, Math.ceil(port.devices.length / perRow));
      const h = isOpen ? BLOCK_HEAD + rows * ROW_H + 6 : COLLAPSED_H;
      const block: TopoPortBlock = {
        key,
        nodeID: fleetNode.id,
        name: port.name,
        up: port.up,
        x: (canvas ? PORT_X : cardX) + shift,
        y: blockY,
        w,
        h,
        count: port.devices.length,
        expanded: isOpen,
        rows,
      };
      out.ports.push(block);
      // Stacked has its own single heading for the section: one line there,
      // one per port on the canvas.
      if (canvas || out.ports.filter((p) => p.nodeID === fleetNode.id).length === 1) {
        out.links.push({
          key: `${block.key}-link`,
          tone: "cable",
          d: curved(from, { x: block.x, y: block.y + BLOCK_HEAD / 2 }),
          stroke: COLOR.ok,
          packets: 1,
          dur: 5.5,
        });
      }
      if (isOpen) {
        port.devices.forEach((dev, i) => {
          const col = i % perRow;
          const row = Math.floor(i / perRow);
          out.chips.push({
            key: `${block.key}-${dev.mac}`,
            mac: dev.mac,
            name: dev.name || dev.mac,
            kind: dev.kind ?? "",
            ip: dev.ip,
            wired: true,
            band: "2g",
            weak: false,
            size: CHIP_WIRED,
            x: block.x + 7 + col * (CHIP_WIRED + CHIP_GAP) + CHIP_WIRED / 2,
            y: block.y + BLOCK_HEAD + row * ROW_H + CHIP_WIRED / 2 + 2,
            owner: fleetNode.name,
            via: port.name,
          });
        });
      }
      blockY += h + BLOCK_GAP;
    }

    // Wireless side: one block per SSID per radio. On the canvas the blocks
    // stack inside their kind's lane; stacked they follow one another, each
    // kind announced by its own heading.
    const lanes: Record<WifiGroup, TopologyWifiNetwork[]> = { main: [], guest: [], iot: [] };
    for (const net of fleetNode.node?.wifi ?? []) {
      lanes[net.group]?.push(net);
    }
    const laneY: Record<WifiGroup, number> = {
      main: bodyY,
      guest: bodyY,
      iot: bodyY,
    };
    let tallest = blockY;
    const narrowY = canvas ? 0 : Math.max(blockY, bodyY);
    let stackedY = narrowY;
    for (const column of GROUP_COLUMNS) {
      const nets = lanes[column.group] ?? [];
      if (nets.length === 0 || !groups.includes(column.group)) continue;
      if (!canvas) {
        if (stackedY > narrowY) stackedY += SECTION_GAP - BLOCK_GAP;
        out.headers.push({
          key: `head-${column.group}-${fleetNode.id}`,
          labelKey: column.labelKey,
          x: cardX,
          y: stackedY + 9,
          anchor: "start",
        });
        stackedY += 18;
      }
      for (const net of nets) {
        const key = `${fleetNode.id}-${net.band}-${column.group}-${net.ssid}`;
        const isOpen = expanded.has(key) && net.clients.length > 0;
        const x = canvas ? laneX(groups.indexOf(column.group)) + shift : cardX;
        const w = canvas ? laneW : cardW;
        const perRow = chipsPerRow(w, CHIP_WIFI, 20);
        const rows = Math.max(1, Math.ceil(net.clients.length / perRow));
        const h = isOpen ? BLOCK_HEAD + rows * ROW_H + 6 : COLLAPSED_H;
        const block: TopoNetBlock = {
          key,
          nodeID: fleetNode.id,
          owner: fleetNode.name,
          ssid: net.ssid,
          band: net.band,
          group: net.group,
          x,
          y: canvas ? laneY[column.group] : stackedY,
          w,
          h,
          count: net.clients.length,
          expanded: isOpen,
          rows,
        };
        out.nets.push(block);
        let bottom: number;
        if (canvas) {
          laneY[column.group] += h + BLOCK_GAP;
          bottom = laneY[column.group] - BLOCK_GAP;
        } else {
          stackedY += h + BLOCK_GAP;
          bottom = stackedY - BLOCK_GAP;
        }
        tallest = Math.max(tallest, bottom);
        if (isOpen) {
          net.clients.forEach((c, i) => {
            const col = i % perRow;
            const row = Math.floor(i / perRow);
            out.chips.push({
              key: `${block.key}-${c.mac}`,
              mac: c.mac,
              name: c.name || c.mac,
              kind: c.kind ?? "",
              ip: c.ip,
              wired: false,
              band: net.band,
              weak: (c.signal ?? 0) < WEAK_SIGNAL,
              size: CHIP_WIFI,
              x: block.x + 10 + col * (CHIP_WIFI + CHIP_GAP) + CHIP_WIFI / 2,
              y: block.y + BLOCK_HEAD + row * ROW_H + CHIP_WIFI / 2 + 2,
              owner: fleetNode.name,
              via: net.ssid,
              group: net.group,
            });
          });
        }
      }
    }

    const bottom = Math.max(tallest, blockY - BLOCK_GAP, node.labelY + 16);
    const bandH = bottom - bandTop + PAD_BOTTOM;
    out.bands.push({
      id: fleetNode.id,
      x: 8,
      y: bandTop - 10,
      w: W - 16,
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
        d: `M ${gateway.x - gateway.r} ${gateway.y} C ${uplinkX} ${gateway.y}, ${uplinkX} ${n.y}, ${n.x - n.r} ${n.y}`,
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

  out.height = y + 10;
  return out;
}

/** Geometry the render needs to tie chips to their block. */
export const CHIP_LAYOUT = { wifi: CHIP_WIFI, wired: CHIP_WIRED, gap: CHIP_GAP, head: BLOCK_HEAD, row: ROW_H };

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
