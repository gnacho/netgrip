/** Rate of a limit, which the router stores in decimal kbit/s. */
export function fmtKbps(kbps: number): string {
  if (kbps < 1000) return `${kbps} kbit/s`;
  return `${Number((kbps / 1000).toFixed(1))} Mbit/s`;
}

/** Router wall-clock time ("2026-10-07T22:00") in the reader's format. It is
 *  read and printed in the same zone on purpose: the browser may be in
 *  another one, and the hour to show is the router's. */
export function fmtRouterTime(at: string, locale?: string): string {
  const d = new Date(`${at}Z`);
  if (Number.isNaN(d.getTime())) return at;
  return d.toLocaleString(locale, {
    timeZone: "UTC", weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit",
  });
}
