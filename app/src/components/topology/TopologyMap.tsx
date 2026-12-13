import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { Network, Radio, Router, Wifi } from "lucide-react";
import type { Layout, Link, NodeRole, WifiCard } from "./model";
import { portLabel, truncate } from "./model";

/**
 * The fleet topology map (#1230): one SVG, deterministic coordinates, no
 * force simulation. Every fact drawn here was read from the node it belongs
 * to; the only line that is not derived from data is the fleet uplink, which
 * is drawn as "unknown" instead of guessed.
 *
 * Colour code, stated in the legend so the map never depends on remembering
 * it: solid = cable, amber dashed = 2.4 GHz, blue dashed = 5 GHz, grey dotted
 * = uplink of unknown kind. Network kinds get their own column, not a colour
 * only, so a guest device is in a different place, not merely a different
 * shade.
 */

const ROLE_ICON: Record<NodeRole, LucideIcon> = { router: Router, ap: Wifi, switch: Network };

/** Tailwind-free colours: SVG needs the resolved value, and the palette lives
 *  in CSS variables so dark mode follows without a second definition. */
const C = {
  line: "var(--color-border-strong)",
  cable: "var(--color-muted)",
  wifi24: "var(--color-warn)",
  wifi5: "var(--color-accent)",
  uplink: "var(--color-faint)",
  text: "var(--color-text)",
  muted: "var(--color-muted)",
  faint: "var(--color-faint)",
  surface: "var(--color-surface)",
  fill: "var(--color-fill)",
  border: "var(--color-border)",
  accentSoft: "var(--color-accent-soft)",
  ok: "var(--color-success)",
  danger: "var(--color-danger)",
};

function linkProps(kind: Link["kind"]) {
  switch (kind) {
    case "port":
      return { stroke: C.cable, strokeWidth: 1.4, strokeDasharray: undefined };
    case "wifi24":
      return { stroke: C.wifi24, strokeWidth: 1.3, strokeDasharray: "5 4" };
    case "wifi5":
      return { stroke: C.wifi5, strokeWidth: 1.3, strokeDasharray: "5 4" };
    default:
      return { stroke: C.uplink, strokeWidth: 1.2, strokeDasharray: "2 3" };
  }
}

export function TopologyMap({ layout }: { layout: Layout }) {
  const { t } = useTranslation();

  if (layout.empty) {
    return null;
  }

  return (
    <svg
      role="img"
      aria-label={t("topology.mapLabel")}
      viewBox={`0 0 ${layout.width} ${layout.height}`}
      className="w-full h-auto"
      style={{ minWidth: 720 }}
    >
      {/* One faint band per fleet member: which cards and ports belong to
          which device, without drawing braces across the map. */}
      {layout.bands.map((b) => (
        <rect
          key={`band-${b.id}`}
          x={b.x}
          y={b.y}
          width={b.w}
          height={b.h}
          rx={10}
          fill={b.alt ? C.fill : C.surface}
          opacity={b.alt ? 1 : 0.55}
        />
      ))}

      {/* Column headers: the network kinds are places, not colours. */}
      {layout.headers.map((h) => (
        <text
          key={`h-${h.group}`}
          x={h.x}
          y={12}
          fill={C.faint}
          fontSize={11}
          fontWeight={600}
          letterSpacing="0.04em"
        >
          {t(h.labelKey).toUpperCase()}
        </text>
      ))}

      {/* Links first, boxes on top. */}
      {layout.links.map((l) => {
        const p = linkProps(l.kind);
        const d = l.points
          .map((pt, i) => `${i === 0 ? "M" : "L"} ${pt.x} ${pt.y}`)
          .join(" ");
        return <path key={l.key} d={d} fill="none" strokeLinecap="round" strokeLinejoin="round" {...p} />;
      })}

      {layout.nodes.map((n) => {
        const Icon = ROLE_ICON[n.role] ?? Router;
        return (
          <g key={n.id}>
            <rect
              x={n.x}
              y={n.y}
              width={n.w}
              height={n.h}
              rx={10}
              fill={n.reachable ? C.surface : C.fill}
              stroke={n.local ? C.accentSoft : C.border}
              strokeWidth={n.local ? 2 : 1}
            />
            <foreignObject x={n.x + 8} y={n.y + 8} width={n.w - 16} height={n.h - 14}>
              <div className="w-full overflow-hidden">
                <div className="flex items-center gap-1.5 overflow-hidden">
                  <Icon size={14} style={{ color: n.reachable ? C.wifi5 : C.danger, flexShrink: 0 }} />
                  <span
                    className="truncate text-[12px] font-medium leading-tight"
                    style={{ color: n.reachable ? C.text : C.danger }}
                    title={n.name}
                  >
                    {n.name}
                  </span>
                </div>
                <span
                  className="block truncate text-[10px] leading-tight"
                  style={{ color: C.faint }}
                  title={n.error ?? n.address ?? n.name}
                >
                  {n.reachable ? (n.local ? t("topology.thisDevice") : n.address) : n.error || t("topology.unreachable")}
                </span>
              </div>
            </foreignObject>
          </g>
        );
      })}

      {layout.ports.map((p) => (
        <g key={`${p.nodeID}-${p.name}`}>
          <rect x={p.x} y={p.y} width={p.w} height={p.h} rx={6} fill={C.fill} stroke={C.border} />
          <circle cx={p.x + 10} cy={p.y + p.h / 2} r={3} fill={p.up ? C.ok : C.faint} />
          <text x={p.x + 19} y={p.y + 12} fill={C.text} fontSize={10} fontWeight={600}>
            {p.name}
          </text>
          <text x={p.x + 19} y={p.y + 23.5} fill={C.muted} fontSize={9.5}>
            {portLabel(p, t("topology.noDevices"))}
          </text>
        </g>
      ))}

      {layout.cards.map((c) => (
        <WifiCardBox key={c.key} card={c} showOwner={layout.multi} />
      ))}
    </svg>
  );
}

function WifiCardBox({ card, showOwner }: { card: WifiCard; showOwner: boolean }) {
  const { t } = useTranslation();
  const accent = card.band === "5g" ? C.wifi5 : C.wifi24;
  return (
    <g>
      <rect
        x={card.x}
        y={card.y}
        width={card.w}
        height={card.h}
        rx={8}
        fill={C.surface}
        stroke={C.border}
      />
      <rect x={card.x} y={card.y} width={3} height={card.h} rx={1.5} fill={accent} />
      <foreignObject x={card.x + 10} y={card.y + 4} width={card.w - 20} height={20}>
        <div className="flex items-center gap-1.5 overflow-hidden">
          <Radio size={11} style={{ color: accent, flexShrink: 0 }} />
          <span className="truncate text-[11px] font-semibold" style={{ color: C.text }} title={card.ssid}>
            {card.ssid}
          </span>
          <span className="text-[9.5px] shrink-0" style={{ color: C.faint }}>
            {card.band === "5g" ? "5G" : "2.4G"}
          </span>
          {showOwner && (
            <span className="ml-auto truncate text-[9px] shrink-0" style={{ color: C.faint }} title={card.owner}>
              {truncate(card.owner, 12)}
            </span>
          )}
        </div>
      </foreignObject>
      {card.clients.map((cl, i) => (
        <text
          key={cl.mac}
          x={card.x + 12}
          y={card.y + 26 + 12 + i * 17}
          fill={C.muted}
          fontSize={10}
        >
          {truncate(cl.name || cl.mac, 26)}
          {cl.signal ? ` · ${cl.signal} dBm` : ""}
        </text>
      ))}
      {card.hidden > 0 && (
        <text x={card.x + 12} y={card.y + 26 + 12 + card.clients.length * 17} fill={C.faint} fontSize={10}>
          {t("topology.moreClients", { count: card.hidden })}
        </text>
      )}
      {card.clients.length === 0 && (
        <text x={card.x + 12} y={card.y + 30} fill={C.faint} fontSize={10}>
          {t("topology.noClients")}
        </text>
      )}
    </g>
  );
}


