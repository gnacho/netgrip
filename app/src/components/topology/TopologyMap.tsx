import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { EthernetPort, Network, Radio, Router, Wifi } from "lucide-react";
import { deviceTypeIcon } from "../clients/catalog";
import type {
  Band, Layout, NodeRole, TopoBandRow, TopoChip, TopoLink, TopoNetGroup, TopoNode, TopoPortRow, TopoSection,
} from "./model";
import { BAND_HEX, BAND_LABEL, COLOR, ROW_LABEL_W, bandColor, truncate } from "./model";

/**
 * The fleet topology map (#1230), drawn with NetPulse's visual language.
 *
 * The member sits on top; under it the two columns of its own traffic — cable
 * on the left, Wi-Fi on the right — and inside Wi-Fi the main network first
 * (one row per band, each band in its own colour) followed by the extra SSIDs
 * the member broadcasts.
 *
 * SVG only, no animation library: the movement here is a dot along a path,
 * which SMIL does without a runtime. Reduced motion parks the dots.
 */
export function TopologyMap({ layout }: { layout: Layout }) {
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
      style={{ minWidth: 900 }}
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
          rx={16}
          fill={b.alt ? "var(--color-fill)" : "var(--color-surface)"}
          opacity={b.alt ? 0.9 : 0.55}
        />
      ))}

      {layout.links.map((l) => (
        <LinkPath key={l.key} link={l} reduce={reduce} />
      ))}

      {layout.sections.map((s) => (
        <Section key={s.key} section={s} />
      ))}

      {layout.ports.map((p) => (
        <PortRow key={p.key} row={p} />
      ))}

      {layout.nets.map((n) => (
        <NetGroup key={n.key} group={n} showOwner={layout.multi} />
      ))}

      {layout.bandRows.map((b) => (
        <BandRow key={b.key} row={b} />
      ))}

      {layout.nodes.map((n) => (
        <NodeView key={n.id} node={n} reduce={reduce} />
      ))}

      {layout.chips.map((c) => (
        <Chip key={c.key} chip={c} />
      ))}
    </svg>
  );
}

function LinkPath({ link, reduce }: { link: TopoLink; reduce: boolean }) {
  const id = `topo-link-${link.key}`;
  return (
    <g>
      <path
        id={id}
        d={link.d}
        fill="none"
        stroke={link.stroke}
        strokeWidth={link.tone === "uplink" ? 1.2 : 1.7}
        strokeLinecap="round"
        strokeDasharray={link.dash}
        opacity={link.tone === "uplink" ? 0.85 : 0.9}
      />
      {!reduce &&
        link.packets > 0 &&
        Array.from({ length: link.packets }, (_, i) => (
          <circle key={i} r={2.6} fill={link.stroke} opacity={0.95}>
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
        {truncate(node.name, 20)}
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
        {truncate(sub, 24)}
      </text>
    </g>
  );
}

function Section({ section }: { section: TopoSection }) {
  const { t } = useTranslation();
  const label = section.kind === "cable" ? t("topology.section.cable") : t("topology.section.wifi");
  const Icon: LucideIcon = section.kind === "cable" ? EthernetPort : Wifi;
  const tone = section.kind === "cable" ? COLOR.ok : BAND_HEX["5g"];
  return (
    <g>
      <rect
        x={section.x}
        y={section.y}
        width={section.w}
        height={section.h}
        rx={12}
        fill="var(--color-surface)"
        stroke="var(--color-border)"
      />
      <circle cx={section.x + 16} cy={section.y + 15} r={9} fill={tone} opacity={0.14} />
      <Icon x={section.x + 10} y={section.y + 9} width={12} height={12} style={{ color: tone }} aria-hidden />
      <text x={section.x + 32} y={section.y + 18} fontSize={11} fontWeight={700} fill="var(--color-text)">
        {label}
      </text>
      <text x={section.x + section.w - 10} y={section.y + 18} textAnchor="end" fontSize={9.5} fill="var(--color-faint)">
        {section.count === 0
          ? t("topology.none")
          : t("topology.clientsCount", { count: section.count })}
      </text>
      <line
        x1={section.x + 8}
        y1={section.y + SECTION_RULE}
        x2={section.x + section.w - 8}
        y2={section.y + SECTION_RULE}
        stroke="var(--color-border)"
        strokeWidth={1}
      />
    </g>
  );
}
const SECTION_RULE = 24;

function PortRow({ row }: { row: TopoPortRow }) {
  const { t } = useTranslation();
  const tone = row.up ? COLOR.ok : "var(--color-faint)";
  return (
    <g>
      <EthernetPort x={row.x + 12} y={row.y + 5} width={12} height={12} style={{ color: tone }} aria-hidden />
      <text x={row.x + 30} y={row.y + 15} fontSize={10.5} fontWeight={600} fill="var(--color-text)">
        {row.name}
      </text>
      <text x={row.x + ROW_LABEL_W - 6} y={row.y + 15} textAnchor="end" fontSize={9.5} fill="var(--color-faint)">
        {row.count === 0 ? t("topology.none") : row.count}
      </text>
    </g>
  );
}

function NetGroup({ group, showOwner }: { group: TopoNetGroup; showOwner: boolean }) {
  const { t } = useTranslation();
  const tone = group.group === "main" ? COLOR.accent : group.group === "guest" ? COLOR.warn : COLOR.tunnel;
  // One soft box per SSID: the extra networks are separate places, not just
  // another line inside the Wi-Fi column.
  return (
    <g>
      <rect
        x={group.x + 6}
        y={group.y - 2}
        width={group.w - 12}
        height={group.h - 2}
        rx={9}
        fill={group.primary ? "var(--color-surface)" : "var(--color-fill)"}
      />
      <rect x={group.x + 6} y={group.y - 2} width={3} height={group.h - 2} rx={1.5} fill={tone} opacity={0.75} />
      <Radio x={group.x + 16} y={group.y + 3} width={11} height={11} style={{ color: tone }} aria-hidden />
      <text x={group.x + 31} y={group.y + 12} fontSize={10.5} fontWeight={600} fill="var(--color-text)">
        {truncate(group.ssid, 24)}
      </text>
      <GroupTag
        x={group.x + 36 + Math.min(group.ssid.length, 24) * 5.9}
        y={group.y + 11}
        label={t(`topology.group.${group.group}`)}
        color={tone}
      />
      {showOwner && (
        <text x={group.x + group.w - 10} y={group.y + 12} textAnchor="end" fontSize={9} fill="var(--color-faint)">
          {truncate(group.owner, 14)}
        </text>
      )}
    </g>
  );
}

function GroupTag({ x, y, label, color }: { x: number; y: number; label: string; color: string }) {
  const w = label.length * 5.2 + 12;
  return (
    <g>
      <rect x={x} y={y - 8} width={w} height={12} rx={6} fill={color} opacity={0.14} />
      <text x={x + w / 2} y={y + 1.2} textAnchor="middle" fontSize={8} fontWeight={800} fill={color} letterSpacing="0.02em">
        {label.toUpperCase()}
      </text>
    </g>
  );
}

function BandRow({ row }: { row: TopoBandRow }) {
  const color = BAND_HEX[row.band];
  return (
    <g>
      <rect x={row.x + ROW_LABEL_W - 4} y={row.y + 2} width={3} height={row.h - 10} rx={1.5} fill={color} />
      <text x={row.x + 12} y={row.y + 15} fontSize={9.5} fontWeight={700} fill={color}>
        {BAND_LABEL[row.band]}
      </text>
      <text x={row.x + 12} y={row.y + 27} fontSize={9} fill="var(--color-faint)">
        {row.count}
      </text>
    </g>
  );
}

function Chip({ chip }: { chip: TopoChip }) {
  const Icon = deviceTypeIcon(chip.kind, chip.name);
  const half = chip.size / 2;
  const stroke = chip.wired ? COLOR.ok : "var(--color-border-strong)";
  return (
    <g transform={`translate(${chip.x} ${chip.y})`}>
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
          fill={bandColor(chip.band as Band, chip.weak)}
          stroke="var(--color-surface)"
          strokeWidth={1.4}
        />
      )}
      <title>{chip.name}</title>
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
