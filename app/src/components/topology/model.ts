import type { TopologyFleetNode } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * As simple as the fleet lets it go: one row per equipo (fleet member), and
 * under it a short row of BIG round HUBS - one for everything cabled, one
 * for each Wi-Fi band the equipo actually broadcasts (2.4, 5, 6 GHz - never
 * a band it does not have) and, on the gateway's row, one for the rest of
 * the fleet. Tapping a hub fans its devices out underneath on a full-width
 * responsive grid grouped by a tinted box, joined by a clean trunk, spine
 * and row rails instead of one crossing curve per device; tapping one of
 * those devices opens its read-only detail. Nothing is filtered or listed
 * twice here: the hub is a view of what this equipo reported, not a second
 * Clients table.
 *
 * A device never loses precision for living inside an aggregate hub: every
 * fanned-out chip still carries its own real port or SSID and its own real
 * band, so the inspector (and the dot on the chip) says exactly what the
 * equipo reported, 6 GHz included. A hub's colour is its band, never a mix.
 *
 * A line is drawn from the equipo to every hub, cable or Wi-Fi: it says
 * "these clients belong to this hub", never a specific medium for one
 * device. The fleet uplink between two equipos stays the one thing drawn as
 * "medium unknown" — that link is never inferred.
 *
 * The map is measured, not scaled down: the caller passes the width it has,
 * hub rows spread across that full width and only wrap when the minimum
 * readable gap no longer fits, and an expanded fan uses every column the
 * width allows. Same fleet, same width and same expanded set always draw the
 * same picture.
 */

export type Band = "2g" | "5g" | "6g";
export type NodeRole = "router" | "ap" | "switch";
export type HubKind = "cable" | Band | "fleet";

/** NetPulse palette (level 500), same hex in light and dark. */
export const COLOR = {
  accent: "#22D3EE",
  tunnel: "#A78BFA",
  ok: "#34D399",
  warn: "#FBBF24",
  danger: "#F87171",
  info: "#60A5FA",
} as const;

/** One colour per hub kind and per band: green cable, orange 2.4, cyan 5,
 *  fuchsia 6, violet fleet. Same family the clients table already uses, and
 *  a band colour never means anything else on this map. */
export const HUB_HEX: Record<HubKind, string> = {
  cable: COLOR.ok,
  "2g": "#F97316",
  "5g": "#06B6D4",
  "6g": "#D946EF",
  fleet: COLOR.tunnel,
};

/** Short label for a band, used on chips and in the inspector. */
export const BAND_LABEL: Record<Band, string> = {
  "2g": "2.4G",
  "5g": "5G",
  "6g": "6G",
};

const HUB_LABEL_KEY: Record<HubKind, string> = {
  cable: "topology.section.cable",
  "2g": "topology.band.2g",
  "5g": "topology.band.5g",
  "6g": "topology.band.6g",
  fleet: "topology.section.fleet",
};

/** Reading order, so the row never reshuffles between loads. */
const BAND_ORDER: Band[] = ["2g", "5g", "6g"];

export function bandColor(band: Band, weak: boolean): string {
  return weak ? COLOR.warn : HUB_HEX[band];
}

/** Below this the single column replaces the row of equipo-wide hubs. */
export const NARROW_MAX = 420;

const PAD = 24;
const PAD_TOP = 48;
const ROW_GAP = 44;
const NODE_R = 34;
/** Hub radius: a deliberately big, confident circle — the point of this row
 *  is that it reads at a glance, not that it is tidy. */
export const HUB_R = 34;
/** Minimum gap between hubs: tighter on a phone so three fit per row. The
 *  row always spreads across the full content width; this is only the floor
 *  used to decide how many hubs fit in one row. */
const HUB_GAP_MIN = 56;
const HUB_GAP_MIN_NARROW = 24;
const HUB_LABEL_GAP = 22;
const CHIP_WIFI = 45;
const CHIP_WIRED = 48;
const CHIP_WIFI_NARROW = 38;
const CHIP_WIRED_NARROW = 40;
const CHIP_GAP = 26;
const CHIP_GAP_NARROW = 16;
/** Distance from the hub's bottom edge to the first row of fanned chips. */
const FAN_GAP = 56;
/** Space above each chip row for the horizontal rail and its drops. */
const FAN_RAIL_OFFSET = 18;
const BAND_PAD_BOTTOM = 40;
/** Breathing room between one equipo's band and the next, so the stack does
 *  not read as a single unbroken wall. */
const MEMBER_GAP = 18;

/** Below this the chip badge turns amber, same threshold as the clients table. */
const WEAK_SIGNAL = -72;

/** Devices gathered for one hub, each still carrying its own real port/SSID
 *  and band so a chip never loses precision inside an aggregate hub. */
interface HubDevice {
  mac: string;
  name?: string;
  ip?: string;
  kind?: string;
  signal?: number;
  via: string;
  band: Band | "unknown";
  wired: boolean;
  /** Set only for the fleet hub's entries, which are equipos, not clients:
   *  the map already draws each of them, so a chip here is a label, not a
   *  device with an address, a band or a detail sheet. */
  role?: NodeRole;
}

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
}

/**
 * A hub: big round pill with the count inside. `expandable` is false for the
 * fleet hub, whose "devices" are the other equipos already drawn on this
 * same map — repeating them as chips would be noise, not information.
 */
export interface TopoHub {
  key: string;
  nodeID: string;
  kind: HubKind;
  labelKey: string;
  tint: string;
  dim: boolean;
  x: number;
  y: number;
  count: number;
  expanded: boolean;
  expandable: boolean;
}

/** Background of an expanded hub: a soft tinted box that groups the whole
 *  fan so it is obvious which hub the chips belong to. */
export interface TopoFan {
  key: string;
  nodeID: string;
  kind: HubKind;
  tint: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface TopoChip {
  key: string;
  mac: string;
  name: string;
  /** Device type assigned by the user; empty falls back to the name guess. */
  kind: string;
  ip?: string;
  wired: boolean;
  band: Band | "unknown";
  weak: boolean;
  size: number;
  x: number;
  y: number;
  /** Context for the device inspector: whose device it is and how it hangs
   *  off that device (a port name, or an SSID). */
  owner: string;
  via: string;
  /** Equipos shown under the fleet hub: a label, not a clickable device. */
  role?: NodeRole;
}

/**
 * `cable`/`2g`/`5g`/`6g`/`fleet` join the equipo to one of its hubs, in that
 * hub's own colour. `uplink` is the one line between two equipos, medium
 * deliberately unknown.
 */
export type LinkTone = HubKind | "uplink";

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
  /** Thin branch of an expanded fan (rail or drop): drawn quieter than the
   *  main link so dozens of chips do not turn into a hairball. */
  soft?: boolean;
}

export interface Layout {
  width: number;
  height: number;
  nodes: TopoNode[];
  bands: BandRect[];
  hubs: TopoHub[];
  fans: TopoFan[];
  chips: TopoChip[];
  links: TopoLink[];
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
  const dy = Math.max(16, Math.abs(to.y - from.y) * 0.55);
  return `M ${from.x} ${from.y} C ${from.x} ${from.y + dy}, ${to.x} ${to.y - dy}, ${to.x} ${to.y}`;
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
    nodes: [],
    bands: [],
    hubs: [],
    fans: [],
    chips: [],
    links: [],
    bands_used: [],
    empty: nodes.length === 0,
    multi: nodes.length > 1,
  };
  if (out.empty) {
    return out;
  }

  const narrow = W < NARROW_MAX;
  const nodeX = Math.round(W / 2);

  /** Fans out one hub's devices on a full-width responsive grid. The hub
   *  connects through a single curved trunk to a central spine, one thin
   *  rail per row and a short drop per chip: clean tree, never one long
   *  curve per device crossing all the others. */
  function placeFan(args: {
    nodeID: string;
    kind: HubKind;
    hx: number;
    hy: number;
    gridTop: number;
    devices: HubDevice[];
    chipSize: number;
    owner: string;
    tint: string;
  }): number {
    const { nodeID, kind, hx, hy, gridTop, devices, chipSize, owner, tint } = args;
    const count = devices.length;
    const gap = narrow ? CHIP_GAP_NARROW : CHIP_GAP;
    const rowStep = chipSize + (narrow ? 32 : 36);
    const availW = Math.max(chipSize, W - PAD * 2);
    const perRow = Math.max(1, Math.floor((availW + gap) / (chipSize + gap)));
    const rows = Math.ceil(count / perRow);
    const lastCenterY = gridTop + (rows - 1) * rowStep + chipSize / 2;
    const bottom = lastCenterY + chipSize / 2 + 26;

    const fx = 12;
    const fy = gridTop - FAN_RAIL_OFFSET - 8;
    out.fans.push({
      key: `${nodeID}-${kind}-fan`,
      nodeID,
      kind,
      tint,
      x: fx,
      y: fy,
      w: Math.max(0, W - fx * 2),
      h: bottom - fy,
    });

    const spineX = nodeX;
    const firstRailY = gridTop - FAN_RAIL_OFFSET;
    const lastRailY = firstRailY + (rows - 1) * rowStep;
    out.links.push({
      key: `${nodeID}-${kind}-trunk`,
      tone: kind,
      d: curved({ x: hx, y: hy + HUB_R }, { x: spineX, y: firstRailY }),
      stroke: tint,
      dash: kind === "cable" || kind === "fleet" ? undefined : "4 4",
      packets: 0,
      dur: 4,
    });
    if (rows > 1) {
      out.links.push({
        key: `${nodeID}-${kind}-spine`,
        tone: kind,
        d: `M ${spineX} ${firstRailY} L ${spineX} ${lastRailY}`,
        stroke: tint,
        packets: 0,
        dur: 4,
        soft: true,
      });
    }

    for (let row = 0; row < rows; row++) {
      const rowStart = row * perRow;
      const rowCount = Math.min(perRow, count - rowStart);
      const rowW = rowCount * chipSize + (rowCount - 1) * gap;
      const firstCenterX = nodeX - rowW / 2 + chipSize / 2;
      const lastCenterX = firstCenterX + (rowCount - 1) * (chipSize + gap);
      const centerY = gridTop + row * rowStep + chipSize / 2;
      const railY = centerY - chipSize / 2 - FAN_RAIL_OFFSET;
      if (rowCount > 1) {
        out.links.push({
          key: `${nodeID}-${kind}-rail-${row}`,
          tone: kind,
          d: `M ${firstCenterX} ${railY} L ${lastCenterX} ${railY}`,
          stroke: tint,
          packets: 0,
          dur: 4,
          soft: true,
        });
      }
      for (let col = 0; col < rowCount; col++) {
        const dev = devices[rowStart + col];
        const px = firstCenterX + col * (chipSize + gap);
        const py = centerY;
        out.chips.push({
          key: `${nodeID}-${kind}-${dev.mac}`,
          mac: dev.mac,
          name: dev.name || dev.mac,
          kind: dev.kind ?? "",
          ip: dev.ip,
          wired: dev.wired,
          band: dev.band,
          weak: !dev.wired && (dev.signal ?? 0) < WEAK_SIGNAL,
          size: chipSize,
          x: px,
          y: py,
          owner,
          via: dev.via,
          role: dev.role,
        });
        out.links.push({
          key: `${nodeID}-${kind}-fan-${dev.mac}`,
          tone: kind,
          d: `M ${px} ${railY} L ${px} ${py - chipSize / 2}`,
          stroke: tint,
          packets: 0,
          dur: 4,
          soft: true,
        });
      }
    }
    return bottom;
  }

  let y = 20;
  let bandIndex = 0;
  for (const fleetNode of nodes) {
    const bandTop = y;
    const ny = bandTop + PAD_TOP + NODE_R;
    const node: TopoNode = {
      id: fleetNode.id,
      name: fleetNode.name,
      role: (fleetNode.node?.role ?? "router") as NodeRole,
      local: fleetNode.local,
      address: fleetNode.address,
      error: fleetNode.error,
      reachable: fleetNode.reachable,
      x: nodeX,
      y: ny,
      r: NODE_R,
      labelY: ny + NODE_R + 17,
    };
    out.nodes.push(node);
    const from = { x: node.x, y: node.y + NODE_R };

    // Every device, gathered once per band (or as cable), each still tagged
    // with its own real port/SSID and band: the hub aggregates, the chip
    // never forgets.
    const cableDevices: HubDevice[] = (fleetNode.node?.ports ?? []).flatMap((p) =>
      p.devices.map((d) => ({ ...d, via: p.name, band: "2g" as const, wired: true })),
    );
    const byBand: Record<Band, HubDevice[]> = { "2g": [], "5g": [], "6g": [] };
    for (const net of fleetNode.node?.wifi ?? []) {
      // A radio that does not say its band gets no bucket: inventing one
      // would paint it with another band's colour for the wrong reason.
      if (!(net.band in byBand)) continue;
      byBand[net.band as Band].push(
        ...net.clients.map((c) => ({ ...c, via: net.ssid, band: net.band, wired: false })),
      );
    }

    const isGateway = node.role === "router";
    const otherEquipos = isGateway ? nodes.length - 1 : 0;

    // A hub exists for a kind only if THIS equipo actually has it: a plain
    // switch has no Wi-Fi hub at all, an AP with no ports has no Cable hub,
    // and neither shows a dishonest "0" for a category it never had.
    const hasCable = (fleetNode.node?.ports?.length ?? 0) > 0;
    const bandsHere = BAND_ORDER.filter((b) => (fleetNode.node?.wifi ?? []).some((w) => w.band === b));
    const kinds: HubKind[] = [
      ...(hasCable ? (["cable"] as const) : []),
      ...bandsHere,
      ...(isGateway && otherEquipos > 0 ? (["fleet"] as const) : []),
    ];
    const specs = kinds.map((kind) => {
      const devices: HubDevice[] =
        kind === "cable" ? cableDevices : kind === "fleet" ? [] : byBand[kind];
      const count = kind === "fleet" ? otherEquipos : devices.length;
      const chipSize =
        kind === "cable"
          ? (narrow ? CHIP_WIRED_NARROW : CHIP_WIRED)
          : (narrow ? CHIP_WIFI_NARROW : CHIP_WIFI);
      return { kind, devices, count, chipSize, expandable: kind !== "fleet" && count > 0 };
    });

    // Spread every hub row across the full content width. Hubs only wrap
    // when the minimum readable gap no longer fits, so the row never leaves
    // empty margins on a wide screen.
    const rowTop = node.labelY + ROW_GAP;
    const contentW = W - PAD * 2;
    const minHubGap = narrow ? HUB_GAP_MIN_NARROW : HUB_GAP_MIN;
    const hubsPerRow = Math.max(
      1,
      Math.min(specs.length || 1, Math.floor((contentW + minHubGap) / (HUB_R * 2 + minHubGap))),
    );
    const hubRows = Math.ceil(specs.length / hubsPerRow);
    let cursorY = rowTop;
    let tallest = rowTop;
    for (let rowIdx = 0; rowIdx < hubRows; rowIdx++) {
      const rowSpecs = specs.slice(rowIdx * hubsPerRow, (rowIdx + 1) * hubsPerRow);
      const m = rowSpecs.length;
      const gap = m > 1 ? Math.max(minHubGap, (contentW - m * HUB_R * 2) / (m - 1)) : 0;
      const rowW = m * HUB_R * 2 + (m - 1) * gap;
      const rowX0 = nodeX - rowW / 2 + HUB_R;
      const hy = cursorY + HUB_R;
      const rowLabelBottom = hy + HUB_R + HUB_LABEL_GAP;
      let fanCursor = hy + HUB_R + FAN_GAP;
      let rowEnd = rowLabelBottom;

      rowSpecs.forEach((spec, i) => {
        const hx = m === 1 ? nodeX : rowX0 + i * (HUB_R * 2 + gap);
        const { kind, devices, count, chipSize, expandable } = spec;
        const isOpen = expandable && expanded.has(`${fleetNode.id}-${kind}`);
        const tint = HUB_HEX[kind];
        out.hubs.push({
          key: `${fleetNode.id}-${kind}`,
          nodeID: fleetNode.id,
          kind,
          labelKey: HUB_LABEL_KEY[kind],
          tint,
          dim: count === 0,
          x: hx,
          y: hy,
          count,
          expanded: isOpen,
          expandable,
        });
        out.links.push({
          key: `${fleetNode.id}-${kind}-link`,
          tone: kind,
          d: curved(from, { x: hx, y: hy - HUB_R }),
          stroke: tint,
          dash: kind === "cable" || kind === "fleet" ? undefined : "6 5",
          packets: count > 0 ? 1 : 0,
          dur: kind === "cable" ? 5.5 : 4.2,
        });
        if (isOpen) {
          const bottom = placeFan({
            nodeID: fleetNode.id,
            kind,
            hx,
            hy,
            gridTop: fanCursor,
            devices,
            chipSize,
            owner: fleetNode.name,
            tint,
          });
          fanCursor = bottom + 18;
          rowEnd = Math.max(rowEnd, bottom);
        }
      });

      tallest = Math.max(tallest, rowEnd);
      cursorY = rowEnd + 18;
    }

    const bottom = Math.max(tallest, node.labelY + 16);
    const bandH = bottom - bandTop + BAND_PAD_BOTTOM;
    out.bands.push({ id: fleetNode.id, x: 8, y: bandTop - 10, w: W - 16, h: bandH, alt: bandIndex % 2 === 1 });
    bandIndex += 1;
    y = bandTop + bandH + MEMBER_GAP;

    for (const b of BAND_ORDER) if (byBand[b].length > 0 && !out.bands_used.includes(b)) out.bands_used.push(b);
  }
  out.bands_used.sort((a, b) => BAND_ORDER.indexOf(a) - BAND_ORDER.indexOf(b));

  // Fleet uplinks: joined to the gateway through a corridor beside its own
  // column, so "this box reached that one" is readable without pretending
  // to know the medium.
  const gateway = out.nodes.find((n) => n.role === "router") ?? out.nodes[0];
  const uplinkX = Math.max(10, nodeX - NODE_R - 40);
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

  out.height = y + 10;
  return out;
}

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
