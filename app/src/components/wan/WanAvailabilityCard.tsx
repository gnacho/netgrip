import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Activity } from "lucide-react";
import { api } from "../../api";
import { appLocale } from "../../i18n";
import type { WanAvailability, WanAvailUplink } from "../../types";
import { fmtDay, fmtTime, fmtUptime } from "../../lib/format";
import { fmtRatio, summarize, type AvailDay, type DayStatus } from "../../lib/wanAvailability";
import { Button, Card, Pill, SkeletonRows } from "../ui";

/** 31-day availability of each uplink (#1932): one bar per local day, from
 *  the up/down record the router keeps. Grey is no data (router off, panel
 *  stopped), which is not an outage. A bar is a button: on a phone there is
 *  no hover, so the day's outages open below the row. */

const BAR: Record<DayStatus, string> = {
  ok: "var(--color-ok)",
  partial: "var(--color-warn)",
  down: "var(--color-danger)",
  nodata: "var(--color-border-strong)",
};

function statusText(t: TFunction, s: DayStatus): string {
  switch (s) {
    case "ok": return t("wanAvail.statusOk");
    case "partial": return t("wanAvail.statusPartial");
    case "down": return t("wanAvail.statusDown");
    default: return t("wanAvail.statusNoData");
  }
}

/** Downtime reads in minutes at least: a 20 s drop is "1 min", not "0 min". */
const dur = (t: TFunction, secs: number) => fmtUptime(t, Math.max(60, secs));

function DayDetail({ day }: { day: AvailDay }) {
  const { t } = useTranslation();
  return (
    <div className="mt-2 rounded-md bg-surface-2 px-3 py-2 text-caption" aria-live="polite">
      <p className="font-medium">{fmtDay(day.start)} · {statusText(t, day.status)}</p>
      {day.outages.length > 0 && (
        <ul className="mt-1 space-y-0.5 tabular-nums">
          {day.outages.map((o) => (
            <li key={o.start}>
              {fmtTime(o.start)} - {o.ongoing ? t("wanAvail.ongoing") : fmtTime(o.end)} ({dur(t, o.end - o.start)})
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function UplinkRow({ u, data }: { u: WanAvailUplink; data: WanAvailability }) {
  const { t } = useTranslation();
  const s = useMemo(() => summarize(u, data.now, data.interval), [u, data.now, data.interval]);
  const [picked, setPicked] = useState<number | null>(null);
  const day = picked === null ? null : s.days[picked];
  return (
    <div>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="font-mono font-medium">{u.name}</span>
        {!u.current && <Pill tone="muted">{t("wanAvail.gone")}</Pill>}
        <span className="text-caption text-muted tabular-nums">
          {s.ratio !== null && <>{t("wanAvail.available", { pct: fmtRatio(s.ratio, appLocale()) })} · </>}
          {t("wanAvail.outages", { n: s.outages })}
          {s.downSec > 0 && <> · {t("wanAvail.downtime", { dur: dur(t, s.downSec) })}</>}
        </span>
      </div>
      <div className="mt-2 flex h-8 gap-[2px]" role="group" aria-label={u.name}>
        {s.days.map((d, i) => (
          <button
            key={d.start}
            type="button"
            className="flex-1 rounded-sm transition-opacity hover:opacity-80 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-1"
            style={{ background: BAR[d.status], opacity: picked !== null && picked !== i ? 0.55 : 1 }}
            aria-label={`${fmtDay(d.start)}: ${statusText(t, d.status)}`}
            aria-pressed={picked === i}
            title={`${fmtDay(d.start)}: ${statusText(t, d.status)}`}
            onClick={() => setPicked(picked === i ? null : i)}
          />
        ))}
      </div>
      <div className="mt-1 flex justify-between text-caption text-muted tabular-nums">
        <span>{fmtDay(s.days[0].start)}</span>
        <span>{fmtDay(s.days[s.days.length - 1].start)}</span>
      </div>
      {day && <DayDetail day={day} />}
      <p className="mt-1 text-caption text-muted">{u.source === "mwan3" ? t("wanAvail.sourceMwan") : t("wanAvail.sourceLink")}</p>
    </div>
  );
}

export function WanAvailabilityCard({ index = 4 }: { index?: number }) {
  const { t } = useTranslation();
  const [data, setData] = useState<WanAvailability | null>(null);
  const [failed, setFailed] = useState(false);
  const load = () => {
    setFailed(false);
    api.wanAvailability().then(setData).catch(() => setFailed(true));
  };
  useEffect(load, []);

  return (
    <Card index={index} icon={Activity} title={t("wanAvail.title")}>
      {!data && !failed && <SkeletonRows rows={2} />}
      {!data && failed && (
        <div className="flex items-center gap-3 text-caption">
          <span className="text-muted">{t("common.loadError")}</span>
          <Button variant="ghost" onClick={load}>{t("common.retry")}</Button>
        </div>
      )}
      {data && data.uplinks.length === 0 && <p className="text-caption text-muted">{t("wanAvail.empty")}</p>}
      {data && data.uplinks.length > 0 && (
        <div className="space-y-5">
          {data.uplinks.map((u) => <UplinkRow key={u.name} u={u} data={data} />)}
          <p className="text-caption text-muted">{t("wanAvail.hint")}</p>
        </div>
      )}
    </Card>
  );
}
