import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { Network, Router, Wifi } from "lucide-react";
import { deviceTypeIcon } from "../clients/catalog";
import type { Layout, NodeRole, TopoChip, TopoHub, TopoLink, TopoNode } from "./model";
import { COLOR, HUB_R, bandColor, truncate } from "./model";

/**
 * The fleet topology map (#1230): a round node per equipo, and a small round
 * HUB per port or Wi-Fi network — same family, a quarter the size, the count
 * written big inside. A hub starts collapsed; tapping it fans its devices
 * out underneath, each on its own short curved line, same gesture
 * throughout the map: tap a hub to expand.
 *
 * SVG only, no animation library: NetGrip does not ship one and the movement
 * here is a dot along a path, which SMIL does without a runtime. Reduced
 * motion turns the dots off and keeps the map static.
 */
export function TopologyMap({ layout, onToggleHub, onSelectChip }: {
  layout: Layout;
  onToggleHub: (key: string) => void;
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

      {/* Links under everything else. */}
      {layout.links.map((l) => (
        <LinkPath key={l.key} link={l} reduce={reduce} />
      ))}

      {layout.hubs.map((h) => (
        <Hub key={h.key} hub={h} onToggle={onToggleHub} />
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

function LinkPath({ link, reduce }: { link: TopoLink; reduce: boolean }) {
  const id = `topo-link-${link.key}`;
  const faint = link.tone !== "cable";
  return (
    <g>
      <path
        id={id}
        d={link.d}
        fill="none"
        stroke={link.stroke}
        strokeWidth={faint ? 1.3 : 1.7}
        strokeLinecap="round"
        strokeDasharray={link.dash}
        opacity={faint ? 0.7 : 0.9}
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

/**
 * A hub: round, minimal, the count written big inside — same family as the
 * equipo node, a quarter its size. Clicking it is the only way in or out of
 * its expanded state; keyboard-reachable like any other control.
 */
function Hub({ hub, onToggle }: { hub: TopoHub; onToggle: (key: string) => void }) {
  const { t } = useTranslation();
  const r = HUB_R;
  const canOpen = hub.count > 0;
  const stroke = hub.dim ? "var(--color-border)" : hub.tint;
  const kindLabel = t(hub.labelKey);
  const label = canOpen
    ? t(hub.kind === "cable" ? "topology.toggleCable" : "topology.toggleWifi", { count: hub.count, kind: kindLabel })
    : undefined;

  return (
    <g transform={`translate(${hub.x} ${hub.y})`}>
      <g
        role={canOpen ? "button" : undefined}
        tabIndex={canOpen ? 0 : undefined}
        aria-expanded={canOpen ? hub.expanded : undefined}
        aria-label={label}
        onClick={canOpen ? (e) => { e.stopPropagation(); onToggle(hub.key); } : undefined}
        onKeyDown={
          canOpen
            ? (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onToggle(hub.key); } }
            : undefined
        }
        style={canOpen ? { cursor: "pointer" } : undefined}
      >
        <circle
          r={r}
          fill={hub.expanded ? `color-mix(in srgb, ${hub.tint} 16%, var(--color-surface))` : "var(--color-surface)"}
          stroke={stroke}
          strokeWidth={hub.expanded ? 2 : 1.5}
          opacity={hub.dim ? 0.55 : 1}
        />
        <text
          textAnchor="middle"
          dominantBaseline="central"
          fontSize={hub.count >= 10 ? 16 : 18}
          fontWeight={800}
          fill={hub.dim ? "var(--color-faint)" : hub.tint}
        >
          {hub.count}
        </text>
      </g>
      <text
        y={r + 18}
        textAnchor="middle"
        fontSize={11}
        fontWeight={600}
        fill="var(--color-text)"
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(kindLabel, 15)}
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
      <circle r={half} fill="var(--color-surface)" stroke={stroke} strokeWidth={chip.wired ? 1.3 : 1.1} />
      <Icon
        x={-8}
        y={-8}
        width={16}
        height={16}
        style={{ color: chip.wired ? COLOR.ok : "var(--color-text)" }}
        strokeWidth={1.9}
        aria-hidden
      />
      {!chip.wired && (
        <circle
          cx={half - 1}
          cy={half - 1}
          r={3.6}
          fill={bandColor(chip.band, chip.weak)}
          stroke="var(--color-surface)"
          strokeWidth={1.4}
        />
      )}
      <text
        y={half + 12}
        textAnchor="middle"
        fontSize={8.5}
        fill="var(--color-faint)"
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(chip.name, 11)}
      </text>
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
