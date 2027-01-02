import type { WanAvailSegment, WanAvailUplink } from "../types.generated";

/** 31-day availability bars (#1932): the segments the router keeps per uplink,
 *  cut into local calendar days in the browser's time zone. A gap between two
 *  segments is "no data" (router off, panel stopped), never "down". */

export type DayStatus = "ok" | "partial" | "down" | "nodata";

export interface Outage {
  start: number;
  end: number;
  /** Still down at the last sample. */
  ongoing: boolean;
}

export interface AvailDay {
  /** Local midnight, unix seconds. */
  start: number;
  end: number;
  upSec: number;
  downSec: number;
  status: DayStatus;
  /** The down stretches that fall on this day, clipped to it. */
  outages: Outage[];
}

export interface AvailSummary {
  days: AvailDay[];
  upSec: number;
  downSec: number;
  /** up / (up + down) over the window, 0..1; null with no data at all. */
  ratio: number | null;
  /** Down segments inside the window. */
  outages: number;
}

/** The last segment is live when its last sample is recent: it then runs up
 *  to now instead of stopping at the sample. */
function liveSegments(segs: WanAvailSegment[], now: number, interval: number): { segs: WanAvailSegment[]; liveIdx: number } {
  const out = segs.map((s) => ({ ...s }));
  let liveIdx = -1;
  const last = out[out.length - 1];
  if (last && now - last.end <= 2 * interval && now >= last.end) {
    last.end = now;
    liveIdx = out.length - 1;
  }
  return { segs: out, liveIdx };
}

/** Local midnights of the last `count` days, oldest first, the last one being
 *  today. Built with the calendar, not by subtracting 86400, so a DST change
 *  does not shift the bars. */
export function dayStarts(now: number, count = 31): number[] {
  const d = new Date(now * 1000);
  d.setHours(0, 0, 0, 0);
  const res: number[] = [];
  for (let i = count - 1; i >= 0; i--) {
    const x = new Date(d);
    x.setDate(d.getDate() - i);
    res.push(Math.floor(x.getTime() / 1000));
  }
  return res;
}

/** Red needs real downtime as well as most of the measured time: on a day with
 *  only minutes of data (panel just installed, router back from a long
 *  stop), a 2-minute drop would otherwise paint the day as mostly down. */
export const DOWN_DAY_MIN_SEC = 3600;

export function classifyDay(upSec: number, downSec: number): DayStatus {
  const covered = upSec + downSec;
  if (covered <= 0) return "nodata";
  if (downSec <= 0) return "ok";
  return downSec * 2 >= covered && downSec >= DOWN_DAY_MIN_SEC ? "down" : "partial";
}

export function summarize(u: WanAvailUplink, now: number, interval: number, count = 31): AvailSummary {
  const { segs, liveIdx } = liveSegments(u.segments, now, interval);
  const starts = dayStarts(now, count);
  const days: AvailDay[] = starts.map((start, i) => {
    const end = i + 1 < starts.length ? starts[i + 1] : Math.max(now, start);
    let upSec = 0;
    let downSec = 0;
    const outages: Outage[] = [];
    segs.forEach((s, idx) => {
      const from = Math.max(s.start, start);
      const to = Math.min(s.end, end);
      if (to <= from) return;
      if (s.up) {
        upSec += to - from;
      } else {
        downSec += to - from;
        outages.push({ start: from, end: to, ongoing: idx === liveIdx && to === s.end });
      }
    });
    return { start, end, upSec, downSec, status: classifyDay(upSec, downSec), outages };
  });
  const windowStart = starts[0] ?? now;
  let upSec = 0;
  let downSec = 0;
  let outages = 0;
  for (const s of segs) {
    const from = Math.max(s.start, windowStart);
    const to = Math.min(s.end, now);
    if (to <= from) continue;
    if (s.up) upSec += to - from;
    else {
      downSec += to - from;
      outages++;
    }
  }
  const covered = upSec + downSec;
  return { days, upSec, downSec, ratio: covered > 0 ? upSec / covered : null, outages };
}

/** 0.99712 -> "99.71 %"; never rounds a real outage up to 100. */
export function fmtRatio(ratio: number, locale?: string): string {
  const pct = ratio * 100;
  const shown = pct < 100 && pct > 99.99 ? 99.99 : pct;
  return `${shown.toLocaleString(locale, { minimumFractionDigits: shown === 100 ? 0 : 2, maximumFractionDigits: 2 })} %`;
}
