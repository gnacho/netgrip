import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { RadioTower } from "lucide-react";
import { api } from "../../api";
import type { RadarReport } from "../../types";
import { Card } from "../ui";

/** Card "Radar (DFS)" (#1052): a 5 GHz radio on a DFS channel stops
 *  transmitting when the driver hears a radar pulse and moves elsewhere. Until
 *  now the panel showed the AP going quiet with no explanation, so this lists
 *  what the drivers logged, newest first. Read-only: nothing is applied here. */
export function RadarCard({ index = 4 }: { index?: number }) {
  const { t } = useTranslation();
  const [report, setReport] = useState<RadarReport>();

  const load = useCallback(() => {
    api.wifiRadar().then(setReport).catch(() => setReport({ events: [], log_read: false }));
  }, []);

  useEffect(() => { load(); }, [load]);

  if (!report) return null;

  return (
    <Card index={index} title={t("wifi.radarCardTitle")} help="wifiRadar" icon={RadioTower} iconTone="accent">
      {!report.log_read ? (
        <p className="text-small text-muted">{t("wifi.radarUnavailable")}</p>
      ) : report.events.length === 0 ? (
        <p className="text-small text-muted">{t("wifi.radarEmpty")}</p>
      ) : (
        <ul className="divide-y divide-border/60">
          {report.events.map((e, i) => (
            <li key={i} className="py-2 text-small">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                {e.time && <span className="text-muted">{e.time}</span>}
                {e.device && <span className="font-medium">{e.device}</span>}
                {e.channel ? (
                  <span>{t("wifi.radarChannel", { channel: e.channel })}</span>
                ) : e.freq_mhz ? (
                  <span>{t("wifi.radarFreq", { freq: e.freq_mhz })}</span>
                ) : null}
              </div>
              <div className="mt-1 truncate text-muted" title={e.line}>{e.line}</div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
