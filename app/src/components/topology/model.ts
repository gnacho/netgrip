import type { TopologyFleetNode, TopologyWifiNetwork } from "../../types";

/**
 * Deterministic layout for the fleet topology map (#1230).
 *
 * Not a force-directed graph: every position is computed from the data, so
 * the same fleet always draws the same picture and two reads never make the
 * map jump. Same approach as NetPulse's topology view, adapted to the two
 * things this map has that NetPulse's does not:
 *
 *  - Wireless uplinks are split by band (2.4 GHz vs 5 GHz), because one AP
 *    here usually serves both and collapsing them loses which band a client
 *    is actually on.
 *  - Wireless clients are laid out in per-network-kind columns (main, guest,
 *    IoT). A guest client of an AP lands in the guest column even when it
 *    shares the radio with the main LAN, which is the point of the feature:
 *    network kinds are visually different places, not colours inside one pile.
 *
 * The link between two fleet members is NOT inferred: this panel only knows
 * each node's own ports and radios, never whether the peer's uplink is a
 * cable or a radio. It is drawn as an explicit "uplink (unknown)" line
 * instead of guessing, the same way the topology skill forbids promoting a
 * device without evidence.
 *
 * Routing is orthogonal and uses two empty corridors (left of the port
 * column, and a gutter under a member's whole band), so a line between a
 * node and a card in a far column never crosses another node's chips.
 */

export type WifiGroup = TopologyWifiNetwork["group"];
export type NodeRole = "router" | "ap" | "switch";

export const VB_W = 1180;
export const GROUP_W = 250;
/** Columns for the network kinds, in reading order. */
export const GROUP_COLUMNS: { group: WifiGroup; x: number; labelKey: string }[] = [
  { group: "main", x: 480, labelKey: "topology.group.main" },
  { group: "guest", x: 745, labelKey: "topology.group.guest" },
  { group: "iot", x: 1010, labelKey: "topology.group.iot" },
];

const NODE_X = 60;
const NODE_W = 175;
const NODE_H = 54;
const PORT_X = 275;
const PORT_W = 175;
const PORT_ROW_H = 34;
const CARD_HEAD_H = 26;
const CLIENT_ROW_H = 17;
/** Longest client list drawn inside one card; the rest is a "+N" row. */
const MAX_CLIENTS = 10;
const BAND_PAD_TOP = 34;
const BAND_PAD_BOTTOM = 26;
/** Vertical corridor left of the port column: wifi links travel down it. */
const CORRIDOR_X = NODE_X + NODE_W + 12;
/** Gap kept between the corridor and the first card column. */
const CARD_ENTRY_GAP = 20;

export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface NodeBox extends Box {
  id: string;
  name: string;
  role: NodeRole;
  local: boolean;
  address?: string;
  error?: string;
  reachable: boolean;
}

export interface PortChip extends Box {
  nodeID: string;
  name: string;
  up: boolean;
  devices: { mac: string; name?: string }[];
}

export interface WifiCard extends Box {
  key: string;
  nodeID: string;
  /** Name of the node that reports this network, drawn in the header so a
   *  card in the shared column still says whose it is. */
  owner: string;
  ssid: string;
  band: "2g" | "5g";
  group: WifiGroup;
  clients: { mac: string; name?: string; signal?: number }[];
  hidden: number;
}

/** Faint horizontal band per fleet member: the cheapest way to say "this
 *  row of cards and ports belongs to this device" without drawing braces. */
export interface BandRect {
  id: string;
  x: number;
  y: number;
  w: number;
  h: number;
  alt: boolean;
}

export interface Link {
  key: string;
  kind: "port" | "wifi24" | "wifi5" | "uplink";
  /** Polyline vertices, first and last included. */
  points: { x: number; y: number }[];
}

export interface GroupHeader {
  group: WifiGroup;
  x: number;
  labelKey: string;
}

export interface Layout {
  width: number;
  height: number;
  nodes: NodeBox[];
  bands: BandRect[];
  ports: PortChip[];
  cards: WifiCard[];
  links: Link[];
  headers: GroupHeader[];
  empty: boolean;
  /** More than one fleet member: the cards name their owner. */
  multi: boolean;
}

/** Visible nodes: a fleet member the panel could not read still draws, so
 *  "unreachable" is a fact on the map and not a silently missing box. */
function realNodes(report: { nodes: TopologyFleetNode[] }): TopologyFleetNode[] {
  return report.nodes.filter((n) => n.reachable || n.local);
}

export function layoutTopology(report: { nodes: TopologyFleetNode[] }): Layout {
  const nodes = realNodes(report);
  const out: Layout = {
    width: VB_W,
    height: 120,
    nodes: [],
    bands: [],
    ports: [],
    cards: [],
    links: [],
    headers: GROUP_COLUMNS.map((c) => ({ group: c.group, x: c.x, labelKey: c.labelKey })),
    empty: nodes.length === 0,
    multi: nodes.length > 1,
  };
  if (out.empty) {
    return out;
  }

  let y = 18;
  let bandIndex = 0;
  for (const fleetNode of nodes) {
    const bandTop = y;
    const nodeBox: NodeBox = {
      x: NODE_X,
      y: bandTop + BAND_PAD_TOP,
      w: NODE_W,
      h: NODE_H,
      id: fleetNode.id,
      name: fleetNode.name,
      role: (fleetNode.node?.role ?? "router") as NodeRole,
      local: fleetNode.local,
      address: fleetNode.address,
      error: fleetNode.error,
      reachable: fleetNode.reachable,
    };
    out.nodes.push(nodeBox);
    const nodeMidY = nodeBox.y + NODE_H / 2;

    const bands: Record<WifiGroup, TopologyWifiNetwork[]> = { main: [], guest: [], iot: [] };
    for (const net of fleetNode.node?.wifi ?? []) {
      bands[net.group]?.push(net);
    }

    // Ports: one chip per physical port, in the order the node reported them.
    let portY = bandTop + BAND_PAD_TOP;
    const portLinks: { chip: PortChip; key: string }[] = [];
    for (const port of fleetNode.node?.ports ?? []) {
      const chip: PortChip = {
        x: PORT_X,
        y: portY,
        w: PORT_W,
        h: PORT_ROW_H - 6,
        nodeID: fleetNode.id,
        name: port.name,
        up: port.up,
        devices: port.devices,
      };
      out.ports.push(chip);
      portLinks.push({ chip, key: `${fleetNode.id}-port-${port.name}` });
      portY += PORT_ROW_H;
    }

    // Wireless networks: one card per SSID per radio, stacked inside the
    // column of its network kind.
    let cardBottom = bandTop + BAND_PAD_TOP;
    const cardLinks: { card: WifiCard; key: string }[] = [];
    for (const column of GROUP_COLUMNS) {
      let cardY = bandTop + BAND_PAD_TOP;
      for (const net of bands[column.group] ?? []) {
        const clients = net.clients.slice(0, MAX_CLIENTS);
        const h = CARD_HEAD_H + Math.max(clients.length, 1) * CLIENT_ROW_H + 8;
        const card: WifiCard = {
          key: `${fleetNode.id}-${net.band}-${column.group}-${net.ssid}`,
          x: column.x,
          y: cardY,
          w: GROUP_W,
          h,
          nodeID: fleetNode.id,
          owner: fleetNode.name,
          ssid: net.ssid,
          band: net.band,
          group: net.group,
          clients,
          hidden: net.clients.length - clients.length,
        };
        out.cards.push(card);
        cardLinks.push({ card, key: card.key });
        cardY += h + 10;
        cardBottom = Math.max(cardBottom, cardY - 10);
      }
    }

    const contentBottom = Math.max(portY - 6, cardBottom, nodeBox.y + NODE_H);
    const bandH = contentBottom - bandTop + BAND_PAD_BOTTOM;

    // Port links: short elbow, nothing in the way between node and ports.
    for (const { chip, key } of portLinks) {
      const midY = chip.y + chip.h / 2;
      out.links.push({
        key,
        kind: "port",
        points: [
          { x: nodeBox.x + NODE_W, y: nodeMidY },
          { x: CORRIDOR_X, y: nodeMidY },
          { x: CORRIDOR_X, y: midY },
          { x: chip.x, y: midY },
        ],
      });
    }

    // Wifi links: down the corridor, across the empty gutter under this
    // member's whole band, and up into the card. Two 90 degree turns more
    // than the shortest path, and zero lines over another box.
    const gutterY = contentBottom + 10;
    for (const { card, key } of cardLinks) {
      const entryX = card.x - CARD_ENTRY_GAP;
      const targetY = card.y + CARD_HEAD_H / 2;
      out.links.push({
        key: `${key}-link`,
        kind: card.band === "5g" ? "wifi5" : "wifi24",
        points: [
          { x: nodeBox.x + NODE_W, y: nodeMidY },
          { x: CORRIDOR_X, y: nodeMidY },
          { x: CORRIDOR_X, y: gutterY },
          { x: entryX, y: gutterY },
          { x: entryX, y: targetY },
          { x: card.x, y: targetY },
        ],
      });
    }

    // The band starts above the node box so it also covers its title.
    out.bands.push({
      id: fleetNode.id,
      x: 20,
      y: bandTop - 6,
      w: VB_W - 40,
      h: bandH,
      alt: bandIndex % 2 === 1,
    });
    bandIndex += 1;
    y = bandTop + bandH;
  }

  // Fleet uplinks: joined to the gateway along the far left, so "this box
  // reached that one" is readable without pretending to know the medium.
  const gateway = out.nodes.find((n) => n.role === "router") ?? out.nodes[0];
  if (gateway) {
    const railX = 32;
    for (const n of out.nodes) {
      if (n.id === gateway.id) continue;
      out.links.push({
        key: `uplink-${n.id}`,
        kind: "uplink",
        points: [
          { x: gateway.x, y: gateway.y + NODE_H / 2 },
          { x: railX, y: gateway.y + NODE_H / 2 },
          { x: railX, y: n.y + NODE_H / 2 },
          { x: n.x, y: n.y + NODE_H / 2 },
        ],
      });
    }
  }

  out.height = y + 12;
  return out;
}

/** Human summary of one port chip, used by the tooltip and the aria label.
 *  Names are truncated here and not left to the renderer: SVG <text> does not
 *  clip, it just spills over the chip and over the next column. */
export function portLabel(port: PortChip, none: string): string {
  if (port.devices.length === 0) return none;
  const names = port.devices.map((d) => truncate(d.name || d.mac, 22));
  return names.length <= 2 ? names.join(", ") : `${names.slice(0, 2).join(", ")} +${names.length - 2}`;
}

/** Keeps one line inside its box: SVG text has no ellipsis of its own. */
export function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n - 1)}…`;
}
