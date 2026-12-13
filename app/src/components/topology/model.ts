import type { TopologyFleetNode } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * As simple as the fleet lets it go: one row per equipo (fleet member), and
 * under it a short row of BIG round HUBS — one for everything cabled, one
 * for each Wi-Fi band the equipo actually broadcasts (2.4, 5, 6 GHz — never
 * a band it does not have) and, on the gateway's row, one for the rest of
 * the fleet. Tapping a hub fans its devices out underneath, each on its own
 * short curved line; tapping one of those devices opens its read-only
 * detail. Nothing is filtered or listed twice here: the hub is a view of
 * what this equipo reported, not a second Clients table.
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
 * The map is measured, not scaled down: the caller passes the width it has
 * and the hub row wraps if it does not fit. Same fleet, same width and same
 * expanded set always draw the same picture.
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
/** Target width of the hub row, before it is clamped to the canvas: wide
 *  enough to spread the hubs apart on a roomy screen instead of clumping
 *  them in the middle of empty space. */
const HUB_ROW_TARGET = 820;
const HUB_GAP_MIN = 70;
const HUB_GAP_MAX = 210;
const HUB_LABEL_GAP = 22;
const CHIP_WIFI = 30;
const CHIP_WIRED = 32;
const CHIP_GAP = 24;
const CHIP_ROW_H = CHIP_WIFI + 34;
const FAN_GAP = 30;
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
}

export interface Layout {
  width: number;
  height: number;
  nodes: TopoNode[];
  bands: BandRect[];
  hubs: TopoHub[];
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

  function placeHub(args: {
    nodeID: string;
    kind: HubKind;
    hx: number;
    hy: number;
    from: { x: number; y: number };
    devices: HubDevice[];
    chipSize: number;
    owner: string;
    expandable: boolean;
  }): number {
    const { nodeID, kind, hx, hy, from, devices, chipSize, owner, expandable } = args;
    const count = devices.length;
    const isOpen = expandable && expanded.has(`${nodeID}-${kind}`) && count > 0;
    const tint = HUB_HEX[kind];
    out.hubs.push({
      key: `${nodeID}-${kind}`,
      nodeID,
      kind,
      labelKey: HUB_LABEL_KEY[kind],
      tint,
      dim: count === 0,
      x: hx,
      y: hy,
      count,
      expanded: isOpen,
      expandable: expandable && count > 0,
    });
    out.links.push({
      key: `${nodeID}-${kind}-link`,
      tone: kind,
      d: curved(from, { x: hx, y: hy - HUB_R }),
      stroke: tint,
      dash: kind === "cable" || kind === "fleet" ? undefined : "6 5",
      packets: count > 0 ? 1 : 0,
      dur: kind === "cable" ? 5.5 : 4.2,
    });

    let bottom = hy + HUB_R + HUB_LABEL_GAP;
    if (isOpen) {
      const fanTop = hy + HUB_R + FAN_GAP;
      const availW = Math.max(chipSize, Math.min(W - PAD * 2, 6 * (chipSize + CHIP_GAP)));
      const perRow = Math.max(1, Math.floor(availW / (chipSize + CHIP_GAP)));
      devices.forEach((dev, i) => {
        const col = i % perRow;
        const row = Math.floor(i / perRow);
        const rowCount = Math.min(perRow, count - row * perRow);
        const rowW = rowCount * chipSize + (rowCount - 1) * CHIP_GAP;
        const rowX0 = hx - rowW / 2 + chipSize / 2;
        const px = Math.max(PAD + chipSize / 2, Math.min(W - PAD - chipSize / 2, rowX0 + col * (chipSize + CHIP_GAP)));
        const py = fanTop + row * CHIP_ROW_H + chipSize / 2;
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
          d: curved({ x: hx, y: hy + HUB_R }, { x: px, y: py - chipSize / 2 }),
          stroke: tint,
          dash: kind === "cable" ? undefined : "4 4",
          packets: 0,
          dur: 4,
        });
      });
      const rows = Math.ceil(count / perRow);
      bottom = fanTop + rows * CHIP_ROW_H;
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

    // Spread the hubs across as much of the canvas as is sensible, instead of
    // a fixed gap that leaves a roomy screen mostly empty on both sides: the
    // gap grows with the available width, between a floor (still a row, not
    // a wall) and a ceiling (so two hubs on an ultrawide screen do not end up
    // a field apart).
    const contentW = Math.min(W - PAD * 2, HUB_ROW_TARGET);
    const gap = kinds.length > 1
      ? Math.max(HUB_GAP_MIN, Math.min(HUB_GAP_MAX, (contentW - kinds.length * HUB_R * 2) / (kinds.length - 1)))
      : HUB_GAP_MIN;
    const hubsPerRow = kinds.length === 0 ? 1 : narrow ? Math.max(1, Math.floor(W / (HUB_R * 2 + gap))) : kinds.length;

    const rowTop = node.labelY + ROW_GAP;
    const rowW = Math.min(hubsPerRow, kinds.length) * (HUB_R * 2 + gap) - gap;
    const rowX0 = nodeX - rowW / 2 + HUB_R;

    let tallest = rowTop;
    kinds.forEach((kind, i) => {
      const col = i % hubsPerRow;
      const rowIdx = Math.floor(i / hubsPerRow);
      const hx = hubsPerRow === 1 ? nodeX : rowX0 + col * (HUB_R * 2 + gap);
      const hy = rowTop + rowIdx * (HUB_R * 2 + HUB_LABEL_GAP + FAN_GAP) + HUB_R;
      // The fleet hub expands to the other equipos, names only: their own
      // clients hang from their own row, never from here.
      const devices: HubDevice[] =
        kind === "cable"
          ? cableDevices
          : kind === "fleet"
            ? nodes
                .filter((n) => n.id !== fleetNode.id)
                .map((n) => ({
                  mac: n.id,
                  name: n.name,
                  via: "",
                  band: "unknown" as const,
                  wired: false,
                  role: (n.node?.role ?? "router") as NodeRole,
                }))
            : byBand[kind];
      const bottom = placeHub({
        nodeID: fleetNode.id,
        kind,
        hx,
        hy,
        from,
        devices,
        chipSize: kind === "cable" ? CHIP_WIRED : CHIP_WIFI,
        owner: fleetNode.name,
        expandable: true,
      });
      tallest = Math.max(tallest, bottom);
    });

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
