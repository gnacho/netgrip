import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * As simple as the fleet lets it be: one row per equipo (fleet member), and
 * under it a short row of small round HUBS — same family as the equipo
 * node, a quarter its size, the count written big inside. One hub for
 * everything cabled, one more for each Wi-Fi network kind the equipo
 * actually broadcasts (main, guest, IoT) — never for a kind it does not
 * have, and never split further by port or by SSID: that split is what
 * turned the map into a wall of boxes. A hub starts collapsed; tapping it
 * fans its devices out underneath, each on its own short curved line, same
 * "tap a hub to expand" gesture everywhere else that inspired it.
 *
 * A device never loses precision for living inside an aggregate hub: every
 * fanned-out chip still carries its own real port or SSID and its own real
 * band, so the inspector (and the dot on the chip) says exactly what the
 * equipo reported, 6 GHz included. The hub's colour is a plain category
 * marker, not a medium claim.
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

/** One colour family per band so a device's own chip and dot differ at a
 *  glance: orange 2.4, cyan 5, fuchsia 6, slate when unknown. Weak signal is
 *  always amber. Never used on a hub: a hub can mix bands. */
export const BAND_HEX: Record<Band, string> = {
  "2g": "#F97316",
  "5g": "#06B6D4",
  "6g": "#D946EF",
  unknown: "#94A3B8",
};

/** Short label for the band badge on a device chip. */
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

/** Plain category colour per hub kind — never a band, a hub can mix them. */
const HUB_TINT: Record<"cable" | WifiGroup, string> = {
  cable: COLOR.ok,
  main: COLOR.info,
  guest: COLOR.tunnel,
  iot: COLOR.warn,
};

const HUB_LABEL_KEY: Record<"cable" | WifiGroup, string> = {
  cable: "topology.section.cable",
  main: "topology.group.main",
  guest: "topology.group.guest",
  iot: "topology.group.iot",
};

/** Below this the single column replaces the row of equipos-wide hubs. */
export const NARROW_MAX = 420;

const PAD = 24;
const PAD_TOP = 48;
const ROW_GAP = 40;
const NODE_R = 34;
export const HUB_R = 27;
/** Target width of the hub row, before it is clamped to what the canvas
 *  actually has: wide enough to spread the hubs apart on a roomy screen
 *  instead of clumping them in the middle of empty space. */
const HUB_ROW_TARGET = 760;
const HUB_GAP_MIN = 60;
const HUB_GAP_MAX = 190;
const HUB_LABEL_GAP = 20;
const CHIP_WIFI = 27;
const CHIP_WIRED = 29;
const CHIP_GAP = 22;
const CHIP_ROW_H = CHIP_WIFI + 32;
const FAN_GAP = 28;
const BAND_PAD_BOTTOM = 36;
/** Breathing room between one equipo's band and the next, so the stack does
 *  not read as a single unbroken wall. */
const MEMBER_GAP = 14;

/** Below this the chip badge turns amber, same threshold as the clients table. */
const WEAK_SIGNAL = -72;

/** Devices gathered for one hub, each still carrying its own real port/SSID
 *  and band so a chip never loses precision for sitting inside an aggregate. */
interface HubDevice {
  mac: string;
  name?: string;
  ip?: string;
  kind?: string;
  signal?: number;
  via: string;
  band: Band;
  wired: boolean;
  group?: WifiGroup;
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
  /** Networks + wired devices this node reports, for the label subtitle. */
  clients: number;
}

export type HubKind = "cable" | "wifi";

/** A hub: the collapsed form of "everything cabled" or "this Wi-Fi kind" for
 *  one equipo. Centre `x,y`, always radius `HUB_R`. */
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
   *  off that device (a port name, or an SSID). */
  owner: string;
  via: string;
  group?: WifiGroup;
}

/**
 * `cable`/`wifi` join the equipo to one of its hubs, or a hub to one of its
 * fanned-out chips — always within the medium a hub already announced.
 * `uplink` is the one line between two equipos, medium deliberately unknown.
 */
export type LinkTone = "cable" | "wifi" | "uplink";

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
  /** Wi-Fi kinds the fleet actually uses, in reading order. */
  groups_used: WifiGroup[];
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

/** Wi-Fi kinds that at least one member really has, main first: an empty
 *  hub is a hole, not information. */
function usedGroups(nodes: TopologyFleetNode[]): WifiGroup[] {
  const order: WifiGroup[] = ["main", "guest", "iot"];
  const seen = new Set<WifiGroup>();
  for (const n of nodes) for (const w of n.node?.wifi ?? []) seen.add(w.group);
  return order.filter((g) => seen.has(g));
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
    groups_used: [],
    bands_used: [],
    empty: nodes.length === 0,
    multi: nodes.length > 1,
  };
  if (out.empty) {
    return out;
  }

  const groups = usedGroups(nodes);
  out.groups_used = groups;
  const narrow = W < NARROW_MAX;
  const nodeX = Math.round(W / 2);

  function placeHub(args: {
    key: string;
    nodeID: string;
    kind: HubKind;
    tint: string;
    labelKey: string;
    hx: number;
    hy: number;
    from: { x: number; y: number };
    devices: HubDevice[];
    chipSize: number;
    owner: string;
  }): number {
    const { key, nodeID, kind, tint, labelKey, hx, hy, from, devices, chipSize, owner } = args;
    const count = devices.length;
    const isOpen = expanded.has(key) && count > 0;
    out.hubs.push({ key, nodeID, kind, labelKey, tint, dim: count === 0, x: hx, y: hy, count, expanded: isOpen });

    out.links.push({
      key: `${key}-link`,
      tone: kind,
      d: curved(from, { x: hx, y: hy - HUB_R }),
      stroke: tint,
      dash: kind === "cable" ? undefined : "6 5",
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
          key: `${key}-${dev.mac}`,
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
          group: dev.group,
        });
        out.links.push({
          key: `${key}-fan-${dev.mac}`,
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
      clients:
        (fleetNode.node?.wifi ?? []).reduce((a, n) => a + n.clients.length, 0) +
        (fleetNode.node?.ports ?? []).reduce((a, p) => a + p.devices.length, 0),
    };
    out.nodes.push(node);
    const from = { x: node.x, y: node.y + NODE_R };

    // Gather every device once per kind, each still tagged with its own real
    // port/SSID and band: the hub aggregates, the chip never forgets.
    const cableDevices: HubDevice[] = (fleetNode.node?.ports ?? []).flatMap((p) =>
      p.devices.map((d) => ({ ...d, via: p.name, band: "2g" as Band, wired: true })),
    );
    const wifiByGroup: Record<WifiGroup, HubDevice[]> = { main: [], guest: [], iot: [] };
    const hasGroup: Record<WifiGroup, boolean> = { main: false, guest: false, iot: false };
    for (const net of fleetNode.node?.wifi ?? []) {
      hasGroup[net.group] = true;
      wifiByGroup[net.group].push(
        ...net.clients.map((c) => ({ ...c, via: net.ssid, band: net.band, wired: false, group: net.group })),
      );
    }
    // A hub exists for a kind only if THIS equipo actually has it (a port,
    // an SSID of that kind): a plain switch has no Wi-Fi hub at all, an AP
    // with no ports has no Cable hub, and neither shows a dishonest "0" for
    // a category it never had in the first place.
    const hasCable = (fleetNode.node?.ports?.length ?? 0) > 0;
    const kinds: Array<"cable" | WifiGroup> = [
      ...(hasCable ? (["cable"] as const) : []),
      ...groups.filter((g) => hasGroup[g]),
    ];
    // Spread the hubs across as much of the canvas as is sensible, instead of
    // a fixed gap that leaves a roomy screen mostly empty on both sides: the
    // gap grows with the available width, between a floor (still a row, not
    // a wall) and a ceiling (so three hubs on an ultrawide screen do not end
    // up a field apart).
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
      const devices = kind === "cable" ? cableDevices : wifiByGroup[kind];
      const bottom = placeHub({
        key: `${fleetNode.id}-${kind}`,
        nodeID: fleetNode.id,
        kind: kind === "cable" ? "cable" : "wifi",
        tint: HUB_TINT[kind],
        labelKey: HUB_LABEL_KEY[kind],
        hx,
        hy,
        from,
        devices,
        chipSize: kind === "cable" ? CHIP_WIRED : CHIP_WIFI,
        owner: fleetNode.name,
      });
      tallest = Math.max(tallest, bottom);
    });

    const bottom = Math.max(tallest, node.labelY + 16);
    const bandH = bottom - bandTop + BAND_PAD_BOTTOM;
    out.bands.push({ id: fleetNode.id, x: 8, y: bandTop - 10, w: W - 16, h: bandH, alt: bandIndex % 2 === 1 });
    bandIndex += 1;
    y = bandTop + bandH + MEMBER_GAP;
  }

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

  const seen = new Set<Band>();
  for (const c of out.chips) if (!c.wired) seen.add(c.band);
  out.bands_used = BAND_ORDER.filter((b) => seen.has(b));

  out.height = y + 10;
  return out;
}

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
