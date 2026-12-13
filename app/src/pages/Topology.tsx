import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, CloudOff, Network, RefreshCw } from "lucide-react";
import { api } from "../api";
import type { FleetTopologyReport } from "../types";
import { Button, Card, EmptyState, HelpTip, Pill, SkeletonRows } from "../components/ui";
import { IlluFleet } from "../components/ui/illustrations";
import { TopologyTree } from "../components/topology/TopologyTree";
import { BAND_HEX, buildTopologyTree, type Band } from "../components/topology/model";

/**
 * Fleet topology (#1230): the whole fleet as a tree of cards — the member on
 * top, its wired and wireless clients under it, and every extra SSID in its
 * own card, so guests and IoT are separate places.
 *
 * Read-only: it draws what every node reports about itself and never guesses
 * the link between two nodes, so nothing here can change a router.
 */
export function TopologyPage() {
  const { t } = useTranslation();
  const [report, setReport] = useState<FleetTopologyReport>();
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);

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

  // The tree is wider than the card on most screens: open it with the member
  // centred, so the first thing on screen is the device the rest hangs from.
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    el.scrollLeft = Math.max(0, (el.scrollWidth - el.clientWidth) / 2);
  }, [report]);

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

  const tree = buildTopologyTree(report);
  const unreachable = report.nodes.filter((n) => !n.reachable);

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <section className="flex flex-col gap-3">
        <header className="flex flex-wrap items-center gap-2">
          <Network size={16} className="text-accent" aria-hidden />
          <h2 className="text-h3">{t("topology.title")}</h2>
          <HelpTip title={t("help.topology.title")} body={t("help.topology.body")} />
          <div className="ml-auto flex items-center gap-2">
            <Button size="sm" variant="ghost" icon={RefreshCw} onClick={() => void refresh()} loading={busy}>
              {t("topology.refresh")}
            </Button>
          </div>
        </header>
        {tree.empty ? (
          <EmptyState small title={t("topology.emptyTitle")} body={t("topology.emptyBody")} />
        ) : (
          <>
            <div ref={scroller} className="overflow-x-auto pb-1">
              <div className="flex min-w-max justify-center">
                <TopologyTree tree={tree} />
              </div>
            </div>
            <Legend bands={tree.bands} />
          </>
        )}
      </section>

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
    </div>
  );
}

/** Legend: the mapping from colour to band, plus the two things the map
 *  cannot know (an unnamed band and the medium of a fleet uplink). */
function Legend({ bands }: { bands: Band[] }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(true);
  return (
    <div className="mt-4 border-t border-border pt-3">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className="flex items-center gap-1.5 text-[11px] font-semibold text-muted hover:text-text"
      >
        <ChevronDown size={12} className={open ? "rotate-180 transition-transform" : "transition-transform"} aria-hidden />
        {t("topology.legendTitle")}
      </button>
      {open && (
        <ul className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1.5">
          {bands.map((b) => (
            <li key={b} className="flex items-center gap-1.5 text-[11px] text-muted">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ background: BAND_HEX[b] }} aria-hidden />
              {b === "2g" ? t("topology.band.2g") : b === "5g" ? t("topology.band.5g") : b === "6g" ? t("topology.band.6g") : t("topology.band.unknown")}
            </li>
          ))}
          <li className="flex items-center gap-1.5 text-[11px] text-muted">
            <span className="h-2.5 w-2.5 rounded-sm" style={{ background: "var(--color-success)" }} aria-hidden />
            {t("topology.legend.cable")}
          </li>
        </ul>
      )}
    </div>
  );
}
