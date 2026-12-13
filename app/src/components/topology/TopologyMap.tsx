import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { EthernetPort, Network, Radio, Router, Wifi } from "lucide-react";
import { deviceTypeIcon } from "../clients/catalog";
import type { Band, Layout, NodeRole, TopoChip, TopoLink, TopoNetBlock, TopoNode, TopoPortBlock } from "./model";
import { BAND_LABEL, CHIP_LAYOUT, COLOR, bandColor, truncate } from "./model";

/**
 * The fleet topology map (#1230), drawn with NetPulse's visual language: a
 * round node per device with a status ring, one square chip per client with
 * its device icon and a band badge, a green line from the node to each wired
 * port block and a travelling dot on it.
 *
 * No line goes into a Wi-Fi block: a line there reads as a cable towards a
 * network that is wireless by definition. The band is told by the colour of
 * the badge, the block icon and the chip dot.
 *
 * Every port and every network starts collapsed behind a count badge — a map
 * with every device chip always on screen turns into noise the moment a
 * fleet has more than a handful of clients. Clicking the badge reveals that
 * one block; clicking a revealed device opens its read-only detail.
 *
 * SVG only, no animation library: NetGrip does not ship one and the movement
 * here is a dot along a path, which SMIL does without a runtime. Reduced
 * motion turns the dots off and keeps the map static.
 */
export function TopologyMap({ layout, onToggleBlock, onSelectChip }: {
  layout: Layout;
  onToggleBlock: (key: string) => void;
  onSelectChip: (chip: TopoChip) => void;
}) {
  const { t } = useTranslation();
  const reduce = usePrefersReducedMotion();

  if (layout.empty) {
    return null;
  }

  return (
    <svg
      role="img"
      aria-label={t("topology.mapLabel")}
      viewBox={`0 0 ${layout.width} ${layout.height}`}
      className="w-full h-auto"
    >
      <defs>
        <pattern id="topo-dots" width="22" height="22" patternUnits="userSpaceOnUse">
          <circle cx="1.5" cy="1.5" r="1.2" fill="var(--color-border)" />
        </pattern>
        <radialGradient id="topo-gw-grad" cx="50%" cy="35%" r="65%">
          <stop offset="0%" stopColor={COLOR.accent} stopOpacity="0.28" />
          <stop offset="100%" stopColor={COLOR.accent} stopOpacity="0.06" />
        </radialGradient>
        <filter id="topo-glow" x="-50%" y="-50%" width="200%" height="200%">
          <feGaussianBlur stdDeviation="3" result="blur" />
          <feComposite in="SourceGraphic" in2="blur" operator="over" />
        </filter>
      </defs>

      {/* Canvas: dotted grid and one faint band per fleet member. */}
      <rect x="0" y="0" width={layout.width} height={layout.height} fill="url(#topo-dots)" opacity="0.5" />
      {layout.bands.map((b) => (
        <rect
          key={`band-${b.id}`}
          x={b.x}
          y={b.y}
          width={b.w}
          height={b.h}
          rx={14}
          fill={b.alt ? "var(--color-fill)" : "var(--color-surface)"}
          opacity={b.alt ? 0.9 : 0.6}
        />
      ))}

      {/* Headings: network kinds as places on the canvas, sections when the
          map is stacked. */}
      {layout.headers.map((h) => (
        <text
          key={h.key}
          x={h.x}
          y={h.y}
          textAnchor={h.anchor}
          fill="var(--color-faint)"
          fontSize={10}
          fontWeight={700}
          letterSpacing="0.08em"
        >
          {t(h.labelKey).toUpperCase()}
        </text>
      ))}

      {/* Links under the boxes. */}
      {layout.links.map((l) => (
        <LinkPath key={l.key} link={l} reduce={reduce} />
      ))}

      {layout.ports.map((p) => (
        <PortBlock key={p.key} block={p} onToggle={onToggleBlock} />
      ))}

      {layout.nets.map((n) => (
        <NetBlock key={n.key} block={n} showOwner={layout.multi} onToggle={onToggleBlock} />
      ))}

      {layout.nodes.map((n) => (
        <NodeView key={n.id} node={n} reduce={reduce} />
      ))}

      {layout.chips.map((c) => (
        <Chip key={c.key} chip={c} onSelect={onSelectChip} />
      ))}
    </svg>
  );
}

function linkStroke(link: TopoLink) {
  return link.stroke;
}

function LinkPath({ link, reduce }: { link: TopoLink; reduce: boolean }) {
  const id = `topo-link-${link.key}`;
  return (
    <g>
      <path
        id={id}
        d={link.d}
        fill="none"
        stroke={linkStroke(link)}
        strokeWidth={link.tone === "uplink" ? 1.2 : 1.7}
        strokeLinecap="round"
        strokeDasharray={link.dash}
        opacity={link.tone === "uplink" ? 0.85 : 0.9}
      />
      {!reduce &&
        link.packets > 0 &&
        Array.from({ length: link.packets }, (_, i) => (
          <circle key={i} r={2.6} fill={linkStroke(link)} opacity={0.95}>
            <animateMotion
              dur={`${link.dur}s`}
              begin={`${-(link.dur / link.packets) * i}s`}
              repeatCount="indefinite"
              path={link.d}
            />
          </circle>
        ))}
    </g>
  );
}

const ROLE_ICON: Record<NodeRole, LucideIcon> = { router: Router, ap: Wifi, switch: Network };

function NodeView({ node, reduce }: { node: TopoNode; reduce: boolean }) {
  const { t } = useTranslation();
  const Icon = ROLE_ICON[node.role] ?? Router;
  const isGateway = node.role === "router";
  const stroke = !node.reachable
    ? COLOR.danger
    : isGateway
      ? COLOR.accent
      : "var(--color-border-strong)";
  const sub = node.reachable
    ? node.local
      ? t("topology.thisDevice")
      : node.address ?? ""
    : node.error || t("topology.unreachable");

  return (
    <g transform={`translate(${node.x} ${node.y})`}>
      {/* Gateway halo, the same pulse NetPulse puts behind its main unit. */}
      {isGateway && (
        <circle r={node.r + 12} fill={COLOR.accent} opacity={0.08}>
          {!reduce && <animate attributeName="opacity" values="0.07;0.2;0.07" dur="6s" repeatCount="indefinite" />}
        </circle>
      )}
      <circle
        r={node.r}
        fill={isGateway ? "url(#topo-gw-grad)" : "var(--color-surface)"}
        stroke={stroke}
        strokeWidth={isGateway || !node.reachable ? 2 : 1.5}
        filter="url(#topo-glow)"
      />
      <Icon
        x={-node.r * 0.44}
        y={-node.r * 0.44}
        width={node.r * 0.88}
        height={node.r * 0.88}
        style={{ color: isGateway ? COLOR.accent : "var(--color-muted)" }}
        strokeWidth={1.75}
        aria-hidden
      />
      <text
        y={node.r + 17}
        textAnchor="middle"
        fontSize={11.5}
        fontWeight={600}
        fill="var(--color-text)"
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(node.name, 18)}
      </text>
      <text
        y={node.r + 30}
        textAnchor="middle"
        fontSize={9.5}
        fill={node.reachable ? "var(--color-faint)" : COLOR.danger}
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(sub, 22)}
      </text>
    </g>
  );
}

/** Count badge: the collapsed state of a block is this pill, and clicking it
 *  is the only way in or out of the expanded state. Keyboard-reachable like
 *  any other control, not just a mouse target. */
function CountBadge({ x, y, count, open, onToggle, labelKey }: {
  x: number;
  y: number;
  count: number;
  open: boolean;
  onToggle: () => void;
  labelKey: string;
}) {
  const { t } = useTranslation();
  const w = Math.max(18, 9 + String(count).length * 6.5);
  return (
    <g
      role="button"
      tabIndex={0}
      aria-expanded={open}
      aria-label={t(labelKey, { count })}
      onClick={(e) => { e.stopPropagation(); onToggle(); }}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onToggle(); }
      }}
      style={{ cursor: "pointer" }}
      className="topo-badge"
    >
      <rect
        x={x - w}
        y={y - 7.5}
        width={w}
        height={15}
        rx={7.5}
        fill={open ? "var(--color-accent-soft)" : "var(--color-fill)"}
        stroke={open ? "var(--color-accent)" : "var(--color-border)"}
      />
      <text
        x={x - w / 2}
        y={y + 3}
        textAnchor="middle"
        fontSize={9.5}
        fontWeight={700}
        fill={open ? "var(--color-accent)" : "var(--color-text)"}
      >
        {count}
      </text>
    </g>
  );
}

function PortBlock({ block, onToggle }: { block: TopoPortBlock; onToggle: (key: string) => void }) {
  const { t } = useTranslation();
  const tone = block.up ? COLOR.ok : "var(--color-faint)";
  return (
    <g>
      <rect
        x={block.x}
        y={block.y}
        width={block.w}
        height={block.h}
        rx={10}
        fill="var(--color-surface)"
        stroke="var(--color-border)"
      />
      <EthernetPort x={block.x + 8} y={block.y + 5} width={11} height={11} style={{ color: tone }} aria-hidden />
      <text x={block.x + 23} y={block.y + 14} fontSize={10.5} fontWeight={600} fill="var(--color-text)">
        {block.name}
      </text>
      {block.count === 0 ? (
        <text x={block.x + 8} y={block.y + 30} fontSize={9.5} fill="var(--color-faint)">
          {t("topology.noDevices")}
        </text>
      ) : (
        <>
          <CountBadge
            x={block.x + block.w - 8}
            y={block.y + 14}
            count={block.count}
            open={block.expanded}
            onToggle={() => onToggle(block.key)}
            labelKey="topology.togglePort"
          />
          {block.expanded && (
            <Spine x={block.x + 5} y0={block.y + CHIP_LAYOUT.head - 4} rows={block.rows} rowH={CHIP_LAYOUT.row} />
          )}
        </>
      )}
    </g>
  );
}

/** Thin spine that ties the chips of a block together, so they read as "all
 *  of these hang from that port / that network" without a line each. */
function Spine({ x, y0, rows, rowH }: { x: number; y0: number; rows: number; rowH: number }) {
  if (rows < 1) return null;
  return (
    <line
      x1={x}
      y1={y0}
      x2={x}
      y2={y0 + 8 + (rows - 1) * rowH}
      stroke="var(--color-border-strong)"
      strokeWidth={1}
      opacity={0.8}
    />
  );
}

function NetBlock({ block, showOwner, onToggle }: {
  block: TopoNetBlock;
  showOwner: boolean;
  onToggle: (key: string) => void;
}) {
  const { t } = useTranslation();
  const accent = bandColor(block.band, false);
  const badgeX = showOwner ? block.x + block.w - 8 - Math.min(block.owner.length, 12) * 5.2 - 6 : block.x + block.w - 8;
  return (
    <g>
      <rect
        x={block.x}
        y={block.y}
        width={block.w}
        height={block.h}
        rx={10}
        fill="var(--color-surface)"
        stroke="var(--color-border)"
      />
      <Radio x={block.x + 10} y={block.y + 5} width={11} height={11} style={{ color: accent }} aria-hidden />
      <text x={block.x + 25} y={block.y + 14} fontSize={10.5} fontWeight={600} fill="var(--color-text)">
        {truncate(block.ssid, 17)}
      </text>
      <BandBadge x={block.x + 25 + Math.min(block.ssid.length, 17) * 6 + 8} y={block.y + 13} band={block.band} />
      {showOwner && (
        <text x={block.x + block.w - 8} y={block.y + 14} textAnchor="end" fontSize={9} fill="var(--color-faint)">
          {truncate(block.owner, 12)}
        </text>
      )}
      {block.count === 0 ? (
        <text x={block.x + 12} y={block.y + 32} fontSize={9.5} fill="var(--color-faint)">
          {t("topology.noClients")}
        </text>
      ) : (
        <>
          <CountBadge
            x={badgeX}
            y={block.y + 14}
            count={block.count}
            open={block.expanded}
            onToggle={() => onToggle(block.key)}
            labelKey="topology.toggleNetwork"
          />
          {block.expanded && (
            <Spine x={block.x + 5} y0={block.y + CHIP_LAYOUT.head - 4} rows={block.rows} rowH={CHIP_LAYOUT.row} />
          )}
        </>
      )}
    </g>
  );
}

/** Band pill, same shape as NetPulse's chip badge: colour + band, always. */
function BandBadge({ x, y, band }: { x: number; y: number; band: Band }) {
  const color = bandColor(band, false);
  const label = BAND_LABEL[band];
  const w = label.length * 5.2 + 6;
  return (
    <g>
      <rect x={x} y={y - 7} width={w} height={11} rx={5.5} fill={color} opacity={0.14} />
      <text x={x + w / 2} y={y + 1.2} textAnchor="middle" fontSize={8} fontWeight={800} fill={color} letterSpacing="0.02em">
        {label}
      </text>
    </g>
  );
}

function Chip({ chip, onSelect }: { chip: TopoChip; onSelect: (chip: TopoChip) => void }) {
  const { t } = useTranslation();
  const Icon = deviceTypeIcon(chip.kind, chip.name);
  const half = chip.size / 2;
  const stroke = chip.wired ? COLOR.ok : "var(--color-border-strong)";
  return (
    <g
      transform={`translate(${chip.x} ${chip.y})`}
      role="button"
      tabIndex={0}
      aria-label={t("topology.inspect", { name: chip.name })}
      onClick={(e) => { e.stopPropagation(); onSelect(chip); }}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onSelect(chip); }
      }}
      style={{ cursor: "pointer" }}
    >
      <rect
        x={-half}
        y={-half}
        width={chip.size}
        height={chip.size}
        rx={7}
        fill="var(--color-surface)"
        stroke={stroke}
        strokeWidth={chip.wired ? 1.3 : 1.1}
      />
      <Icon
        x={-7}
        y={-7}
        width={14}
        height={14}
        style={{ color: chip.wired ? COLOR.ok : "var(--color-text)" }}
        strokeWidth={1.9}
        aria-hidden
      />
      {!chip.wired && (
        <circle
          cx={half - 2}
          cy={half - 2}
          r={3.8}
          fill={bandColor(chip.band, chip.weak)}
          stroke="var(--color-surface)"
          strokeWidth={1.4}
        />
      )}
      <title>{`${chip.name}${chip.weak ? " · señal débil" : ""}`}</title>
    </g>
  );
}

/** Motion is decoration here: a reduced-motion preference keeps the map
 *  readable with the dots parked. */
function usePrefersReducedMotion(): boolean {
  const [reduce, setReduce] = useState(false);
  useEffect(() => {
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    setReduce(mq.matches);
    const on = () => setReduce(mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);
  return reduce;
}
