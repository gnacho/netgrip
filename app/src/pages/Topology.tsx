import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { CloudOff, EthernetPort, Network, RefreshCw, Wifi, X } from "lucide-react";
import { api } from "../api";
import type { FleetTopologyReport } from "../types";
import { Button, Card, EmptyState, IconTile, KeyValue, Pill, SkeletonRows } from "../components/ui";
import { IlluFleet } from "../components/ui/illustrations";
import { DEVICE_TYPES, deviceTypeIcon } from "../components/clients/catalog";
import { type ChipAnchor, TopologyMap } from "../components/topology/TopologyMap";
import {
  BAND_LABEL, COLOR, HUB_HEX, type Band, type TopoChip, bandColor, layoutTopology,
} from "../components/topology/model";

/**
 * Fleet topology (#1230): the whole fleet on one page — one equipo per band
 * with its Cable, 2.4, 5 and 6 GHz counts and, on the gateway, the rest of
 * the fleet. Tapping a hub fans its devices out on the map; tapping one of
 * those opens its read-only detail.
 *
 * Read-only: it draws what every node reports about itself and never guesses
 * the link between two nodes, so nothing here can change a router.
 */
export function TopologyPage() {
  const { t } = useTranslation();
  const [report, setReport] = useState<FleetTopologyReport>();
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);
  // The map is laid out at the width it has, so it never shrinks into an
  // unreadable thumbnail nor forces a sideways scroll.
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  // Every hub starts collapsed; a hub's key joins this set while its devices
  // are fanned out. The inspector is separate: picking a device never
  // collapses its hub.
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [selected, setSelected] = useState<{ chip: TopoChip; anchor: ChipAnchor }>();
  const closeInspector = useCallback(() => setSelected(undefined), []);
  // One hub open at a time: opening another replaces the previous one, so
  // the map never grows into a pile of every device of every band at once.
  const toggleHub = useCallback((key: string) => {
    setExpanded((prev) => (prev.has(key) ? new Set() : new Set([key])));
  }, []);

  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => {
      const w = Math.round(entry.contentRect.width);
      if (w > 0) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [report]);

  const load = useCallback(async () => {
    setError(false);
    try {
      setReport(await api.fleetTopology());
    } catch {
      setError(true);
      setReport(undefined);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const refresh = async () => {
    setBusy(true);
    await load();
    setBusy(false);
  };

  if (error) {
    return (
      <EmptyState
        illustration={<IlluFleet />}
        title={t("topology.errorTitle")}
        body={t("topology.errorBody")}
        action={<Button icon={RefreshCw} onClick={() => void refresh()} loading={busy}>{t("topology.retry")}</Button>}
      />
    );
  }

  if (!report) {
    return <Card index={0} icon={Network} title={t("topology.title")}><SkeletonRows rows={4} /></Card>;
  }

  const layout = layoutTopology(report, width || 1240, expanded);
  const unreachable = report.nodes.filter((n) => !n.reachable);

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <Card
        index={0}
        icon={Network}
        title={t("topology.title")}
        help="topology"
        action={
          <Button size="sm" variant="ghost" icon={RefreshCw} onClick={() => void refresh()} loading={busy}>
            {t("topology.refresh")}
          </Button>
        }
      >
        {layout.empty ? (
          <EmptyState small title={t("topology.emptyTitle")} body={t("topology.emptyBody")} />
        ) : (
          <>
            <div ref={box} className="-mx-1 px-1">
              {width > 0 && (
                <TopologyMap
                  layout={layout}
                  onToggleHub={toggleHub}
                  onSelectChip={(chip, anchor) => setSelected({ chip, anchor })}
                />
              )}
            </div>
            <Legend bands={layout.bands_used} multi={layout.multi} />
          </>
        )}
      </Card>

      {unreachable.length > 0 && (
        <Card index={1} icon={CloudOff} title={t("topology.unreachableTitle")} help="topologyUnreachable">
          <p className="mb-2 text-small text-muted">{t("topology.unreachableBody")}</p>
          <ul className="flex flex-col gap-1.5">
            {unreachable.map((n) => (
              <li key={n.id} className="flex flex-wrap items-center gap-2 text-small">
                <Pill tone="danger">{n.name}</Pill>
                <span className="text-muted">{n.error || t("topology.unreachable")}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}

      <DeviceInspector selection={selected} onClose={closeInspector} />
    </div>
  );
}

/**
 * Device inspector: read-only, same spirit as the map itself ("nothing here
 * can change a router"). It shows exactly what the map already knows about
 * that one chip — which equipo it hangs from, how (a port or an SSID), its
 * address and its band — nothing fetched separately, so it never claims more
 * than the fleet reported.
 *
 * It opens as a popover anchored to the clicked chip, without a backdrop, so
 * the map stays visible and the chip keeps its place on screen. The panel is
 * clamped to the viewport and scrolls internally when there is not enough
 * room.
 */
function DeviceInspector({ selection, onClose }: {
  selection?: { chip: TopoChip; anchor: ChipAnchor };
  onClose: () => void;
}) {
  if (!selection) return null;
  return (
    <DeviceInspectorPopover
      key={selection.chip.key}
      chip={selection.chip}
      anchor={selection.anchor}
      onClose={onClose}
    />
  );
}

interface InspectorPosition {
  left: number;
  top: number;
  width: number;
  maxHeight: number;
}

function DeviceInspectorPopover({ chip, anchor, onClose }: {
  chip: TopoChip;
  anchor: ChipAnchor;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const panel = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<InspectorPosition>();
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const Icon = deviceTypeIcon(chip.kind, chip.name);
  const typeLabel = chip.kind && chip.kind in DEVICE_TYPES
    ? t(DEVICE_TYPES[chip.kind as keyof typeof DEVICE_TYPES].labelKey)
    : t("clients.type.other");
  const bandLabel = chip.band !== "unknown" ? BAND_LABEL[chip.band] : t("topology.bandUnknown");

  const items = [
    { label: t("topology.inspector.owner"), value: chip.owner },
    {
      label: t("topology.inspector.connection"),
      value: chip.wired ? (
        <span className="inline-flex items-center gap-1.5">
          <EthernetPort size={13} style={{ color: HUB_HEX.cable }} />
          {t("topology.inspector.cableVia", { port: chip.via })}
        </span>
      ) : (
        <span className="inline-flex items-center gap-1.5">
          <Wifi size={13} style={{ color: chip.band === "unknown" ? COLOR.info : bandColor(chip.band, chip.weak) }} />
          {chip.via} · {bandLabel}
        </span>
      ),
    },
    ...(chip.ip ? [{ label: t("topology.inspector.ip"), value: chip.ip, mono: true, pii: true }] : []),
    ...(!chip.wired ? [{ label: t("topology.inspector.signal"), value: chip.weak ? t("topology.inspector.weak") : t("topology.inspector.good") }] : []),
    { label: t("topology.inspector.type"), value: typeLabel },
    { label: t("topology.inspector.mac"), value: chip.mac, mono: true, pii: true },
  ];

  // Place the popover next to the chip, preferring the side with room and
  // clamping both axes to the viewport. It follows the chip on scroll/resize.
  useLayoutEffect(() => {
    const place = () => {
      const el = panel.current;
      if (!el || !anchor.el.isConnected) return;
      const rect = anchor.el.getBoundingClientRect();
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const margin = 12;
      const gap = 10;
      const width = Math.min(340, vw - margin * 2);
      const naturalCap = Math.min(460, vh - margin * 2);
      const contentH = Math.min(el.scrollHeight || 0, naturalCap);
      const spaceBelow = vh - rect.bottom - gap - margin;
      const spaceAbove = rect.top - gap - margin;
      let below: boolean;
      let maxHeight = naturalCap;
      if (spaceBelow >= contentH) below = true;
      else if (spaceAbove >= contentH) below = false;
      else {
        below = spaceBelow >= spaceAbove;
        maxHeight = Math.min(naturalCap, Math.max(160, below ? spaceBelow : spaceAbove));
      }
      const height = Math.min(contentH, maxHeight);
      const rawTop = below ? rect.bottom + gap : rect.top - gap - height;
      const top = Math.max(margin, Math.min(rawTop, vh - margin - height));
      const centerX = rect.left + anchor.offsetX;
      const left = Math.max(margin, Math.min(centerX - width / 2, vw - margin - width));
      setPos((prev) =>
        prev && prev.left === left && prev.top === top && prev.width === width && prev.maxHeight === maxHeight
          ? prev
          : { left, top, width, maxHeight },
      );
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [anchor]);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | SVGElement | null;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onCloseRef.current();
      }
    };
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (panel.current?.contains(target) || anchor.el.contains(target)) return;
      onCloseRef.current();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointer, true);
    const timer = window.setTimeout(() => {
      const target = panel.current?.querySelector<HTMLElement>(
        "button, [href], input, select, textarea, [tabindex]:not([tabindex='-1'])",
      );
      (target ?? panel.current)?.focus();
    }, 20);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointer, true);
      window.clearTimeout(timer);
      if (previous && typeof previous.focus === "function" && previous.isConnected) previous.focus();
    };
  }, [anchor]);

  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-label={t("topology.inspector.title")}
      tabIndex={-1}
      data-topology-inspector=""
      style={pos
        ? { left: pos.left, top: pos.top, width: pos.width, maxHeight: pos.maxHeight }
        : {
            left: 0,
            top: 0,
            width: "min(340px, calc(100vw - 24px))",
            maxHeight: "min(460px, calc(100vh - 24px))",
            visibility: "hidden",
          }}
      className="fixed z-50 overflow-y-auto rounded-lg border border-border bg-surface p-4 shadow-elevated outline-none"
    >
      <div className="mb-3 flex items-center gap-2">
        <h2 className="text-h2 min-w-0 flex-1">{t("topology.inspector.title")}</h2>
        <button
          type="button"
          onClick={onClose}
          aria-label={t("common.close")}
          className="ml-auto shrink-0 rounded-sm text-muted hover:text-text ring-focus"
        >
          <X size={18} />
        </button>
      </div>
      <div className="mb-4 flex items-center gap-3">
        <IconTile icon={Icon} tone={chip.wired ? "success" : "accent"} size={40} />
        <div className="min-w-0">
          <p className="truncate text-body font-semibold">{chip.name}</p>
          <p className="truncate font-mono pii text-small text-muted">{chip.mac}</p>
        </div>
      </div>
      <KeyValue items={items} />
      <p className="mt-4 text-small text-muted">{t("topology.inspector.readonly")}</p>
    </div>,
    document.body,
  );
}

/** Legend: the mapping from style to meaning, always on screen. Same colour
 *  code as the map, so it never depends on remembering it. Bands are dots
 *  because no band is drawn as a line: only cables and the fleet uplink are. */
function Legend({ bands, multi }: { bands: Band[]; multi: boolean }) {
  const { t } = useTranslation();
  // Only the bands the fleet actually uses: a legend entry for 6 GHz on a
  // network without radios there is noise.
  const bandItems = bands.map((b) => ({
    key: `band-${b}`,
    label: t(`topology.band.${b}`),
    color: HUB_HEX[b],
    dot: true,
    dash: undefined as string | undefined,
  }));
  const items = [
    { key: "cable", label: t("topology.legend.cable"), color: HUB_HEX.cable, dot: false, dash: undefined as string | undefined },
    ...bandItems,
    ...(multi ? [{ key: "fleet", label: t("topology.section.fleet"), color: HUB_HEX.fleet, dot: true, dash: undefined as string | undefined }] : []),
    { key: "uplink", label: t("topology.legend.uplink"), color: COLOR.info, dot: false, dash: "2 6" },
  ];
  return (
    <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border pt-3">
      {items.map((it) => (
        <span key={it.key} className="flex items-center gap-1.5 text-small text-muted">
          <svg width="26" height="8" aria-hidden="true">
            {it.dot ? (
              <circle cx="13" cy="4" r="3.4" fill={it.color} />
            ) : (
              <line
                x1="0" y1="4" x2="26" y2="4"
                stroke={it.color} strokeWidth="1.8"
                strokeDasharray={it.dash}
                strokeLinecap="round"
              />
            )}
          </svg>
          {it.label}
        </span>
      ))}
    </div>
  );
}
