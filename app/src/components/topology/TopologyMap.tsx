import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { Network, Router, Wifi } from "lucide-react";
import { deviceTypeIcon } from "../clients/catalog";
import type { Layout, NodeRole, TopoChip, TopoHub, TopoLink, TopoNode } from "./model";
import { BAND_LABEL, COLOR, HUB_R, bandColor, truncate } from "./model";

/**
 * The fleet topology map (#1230): a round node per equipo and, under it, big
 * round hubs - one for Cable, one per Wi-Fi band it broadcasts (2.4 / 5 /
 * 6 GHz) and, on the gateway's row, one for the rest of the fleet. Each hub
 * carries the count written big inside; tapping it fans its devices out
 * underneath on a full-width grid joined by a clean trunk and row rails,
 * and tapping one of those opens its read-only detail.
 *
 * SVG only, no animation library: NetGrip does not ship one and the movement
 * here is a dot along a path, which SMIL does without a runtime. Reduced
 * motion turns the dots off and keeps the map static.
 */
/** Where the user clicked a chip: its SVG group plus the offset inside it,
 *  so the inspector can sit next to the click even after scroll or resize. */
export interface ChipAnchor {
  el: SVGGElement;
  offsetX: number;
  offsetY: number;
}

export function TopologyMap({ layout, onToggleHub, onSelectChip }: {
  layout: Layout;
  onToggleHub: (key: string) => void;
  onSelectChip: (chip: TopoChip, anchor: ChipAnchor) => void;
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

      {/* Tinted boxes grouping each expanded hub's full-width fan. */}
      {layout.fans.map((f) => (
        <rect
          key={`fan-${f.key}`}
          x={f.x}
          y={f.y}
          width={f.w}
          height={f.h}
          rx={16}
          fill={`color-mix(in srgb, ${f.tint} 5%, var(--color-surface))`}
          stroke={`color-mix(in srgb, ${f.tint} 28%, transparent)`}
          strokeWidth={1}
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
  const faint = link.tone !== "cable";
  return (
    <g>
      <path
        id={`topo-link-${link.key}`}
        d={link.d}
        fill="none"
        stroke={link.stroke}
        strokeWidth={link.soft ? 1.15 : faint ? 1.4 : 1.9}
        strokeLinecap="round"
        strokeDasharray={link.dash}
        opacity={link.soft ? 0.55 : faint ? 0.75 : 0.95}
      />
      {!reduce &&
        link.packets > 0 &&
        Array.from({ length: link.packets }, (_, i) => (
          <circle key={i} r={2.8} fill={link.stroke} opacity={0.95}>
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
 * A hub: big round pill with the count inside. Tapping it is the only way in
 * or out of its expanded state; keyboard-reachable like any other control.
 * The fleet hub is not expandable (its devices are the other equipos, each
 * already drawn on this map) and says so by not being a button.
 */
function Hub({ hub, onToggle }: { hub: TopoHub; onToggle: (key: string) => void }) {
  const { t } = useTranslation();
  const r = HUB_R;
  const label = t(hub.labelKey);
  const count = String(hub.count);

  const inner = (
    <>
      <circle
        r={r}
        fill={hub.expanded ? `color-mix(in srgb, ${hub.tint} 16%, var(--color-surface))` : hub.dim ? "var(--color-surface)" : `color-mix(in srgb, ${hub.tint} 10%, var(--color-surface))`}
        stroke={hub.dim ? "var(--color-border)" : hub.tint}
        strokeWidth={hub.expanded ? 3 : hub.dim ? 1.5 : 2.5}
        opacity={hub.dim ? 0.55 : 1}
      />
      <text
        textAnchor="middle"
        dominantBaseline="central"
        y={1}
        fontSize={count.length >= 3 ? 18 : count.length === 2 ? 24 : 27}
        fontWeight={800}
        fill={hub.dim ? "var(--color-faint)" : hub.tint}
        style={{ fontVariantNumeric: "tabular-nums" }}
      >
        {count}
      </text>
    </>
  );

  return (
    <g transform={`translate(${hub.x} ${hub.y})`}>
      {hub.expandable ? (
        <g
          role="button"
          tabIndex={0}
          aria-expanded={hub.expanded}
          aria-label={t("topology.toggleHub", { count: hub.count, kind: label })}
          onClick={(e) => { e.stopPropagation(); onToggle(hub.key); }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onToggle(hub.key); }
          }}
          style={{ cursor: "pointer" }}
        >
          {inner}
        </g>
      ) : (
        <g role="img" aria-label={`${hub.count} · ${label}`}>{inner}</g>
      )}
      <text
        y={r + 20}
        textAnchor="middle"
        fontSize={11.5}
        fontWeight={600}
        fill="var(--color-text)"
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(label, 15)}
      </text>
    </g>
  );
}

function Chip({ chip, onSelect }: { chip: TopoChip; onSelect: (chip: TopoChip, anchor: ChipAnchor) => void }) {
  const { t } = useTranslation();
  const select = (el: SVGGElement, clientX?: number, clientY?: number) => {
    const rect = el.getBoundingClientRect();
    onSelect(chip, {
      el,
      offsetX: typeof clientX === "number" ? clientX - rect.left : rect.width / 2,
      offsetY: typeof clientY === "number" ? clientY - rect.top : rect.height / 2,
    });
  };
  // An equipo under the fleet hub is a label: it has no address, no band and
  // no detail sheet of its own — it is already drawn on this map.
  const roleIcon = chip.role ? ROLE_ICON[chip.role] : undefined;
  const Icon = roleIcon ?? deviceTypeIcon(chip.kind, chip.name);
  const half = chip.size / 2;
  const compact = chip.size <= 42;
  const iconSize = compact ? 22 : 27;
  const stroke = chip.role ? "var(--color-border-strong)" : chip.wired ? COLOR.ok : "var(--color-border-strong)";
  const bandTint = chip.band === "unknown" ? COLOR.info : bandColor(chip.band, chip.weak);
  return (
    <g
      transform={`translate(${chip.x} ${chip.y})`}
      role={chip.role ? "img" : "button"}
      tabIndex={chip.role ? undefined : 0}
      aria-label={chip.role ? chip.name : t("topology.inspect", { name: chip.name })}
      onClick={chip.role ? undefined : (e) => {
        e.stopPropagation();
        select(e.currentTarget as SVGGElement, e.clientX, e.clientY);
      }}
      onKeyDown={
        chip.role
          ? undefined
          : (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                select(e.currentTarget as SVGGElement);
              }
            }
      }
      style={chip.role ? undefined : { cursor: "pointer" }}
    >
      <circle r={half} fill="var(--color-surface)" stroke={stroke} strokeWidth={chip.wired ? 1.4 : 1.2} />
      <Icon
        x={-iconSize / 2}
        y={-iconSize / 2}
        width={iconSize}
        height={iconSize}
        style={{ color: chip.wired ? COLOR.ok : "var(--color-text)" }}
        strokeWidth={1.7}
        aria-hidden
      />
      {!chip.wired && !chip.role && (
        <circle
          cx={half - 2}
          cy={half - 2}
          r={5.5}
          fill={bandTint}
          stroke="var(--color-surface)"
          strokeWidth={1.4}
        />
      )}
      <text
        y={half + (compact ? 13 : 15)}
        textAnchor="middle"
        fontSize={compact ? 9.3 : 10}
        fill="var(--color-faint)"
        style={{ paintOrder: "stroke" }}
        stroke="var(--color-surface)"
        strokeWidth={3}
      >
        {truncate(chip.name, compact ? 9 : 11)}
      </text>
      <title>{`${chip.name}${chip.role || chip.wired ? "" : ` · ${chip.band === "unknown" ? "Wi-Fi" : BAND_LABEL[chip.band]}`}${chip.weak ? " · señal débil" : ""}`}</title>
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
