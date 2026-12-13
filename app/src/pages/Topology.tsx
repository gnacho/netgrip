import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { CloudOff, Network, RefreshCw } from "lucide-react";
import { api } from "../api";
import type { FleetTopologyReport } from "../types";
import { Button, Card, EmptyState, Pill, SkeletonRows } from "../components/ui";
import { IlluFleet } from "../components/ui/illustrations";
import { TopologyMap } from "../components/topology/TopologyMap";
import { BAND_HEX, COLOR, type Band, layoutTopology } from "../components/topology/model";

/**
 * Fleet topology (#1230): the whole fleet on one map. Each member shows its
 * wired ports and its Wi-Fi apart, every band in its own colour (2.4, 5 and
 * 6 GHz), and each extra SSID in its own box, so guests and IoT are separate
 * places instead of one pile. Nothing is joined with a line: the map says
 * where things are, it does not claim a cable that was never read.
 *
 * Read-only: it draws what every node reports about itself and never guesses
 * the link between two nodes, so nothing here can change a router.
 */
export function TopologyPage() {
  const { t } = useTranslation();
  const [report, setReport] = useState<FleetTopologyReport>();
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);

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

  const layout = layoutTopology(report);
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
            <div className="overflow-x-auto -mx-1 px-1">
              <TopologyMap layout={layout} />
            </div>
            <Legend bands={layout.bands_used} />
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
    </div>
  );
}

/** Legend: the mapping from style to meaning, always on screen. Same colour
 *  code as the map, so it never depends on remembering it. */
function Legend({ bands }: { bands: Band[] }) {
  const { t } = useTranslation();
  // Only the bands the fleet actually uses: a legend line for 6 GHz on a
  // network without radios there is noise.
  const bandItems = bands
    .filter((b) => b !== "unknown")
    .map((b) => ({
      key: `band-${b}`,
      label: b === "2g" ? t("topology.legend.wifi24") : b === "5g" ? t("topology.legend.wifi5") : t("topology.legend.wifi6"),
      color: BAND_HEX[b],
      dash: "7 5",
    }));
  const items = [
    { key: "cable", label: t("topology.legend.cable"), color: COLOR.ok, dash: undefined },
    ...bandItems,
  ];
  return (
    <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border pt-3">
      {items.map((it) => (
        <span key={it.key} className="flex items-center gap-1.5 text-small text-muted">
          <svg width="26" height="8" aria-hidden="true">
            <line
              x1="0" y1="4" x2="26" y2="4"
              stroke={it.color} strokeWidth="1.8"
              strokeDasharray={it.dash}
              strokeLinecap="round"
            />
          </svg>
          {it.label}
        </span>
      ))}
    </div>
  );
}
