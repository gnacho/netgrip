import type * as T from "../types";

const pad = (n: number) => String(n).padStart(2, "0");
const stamp = (d: Date) =>
  `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;

/** Same window rules as the router: an end before the start crosses midnight. */
function blocks(rule: T.ParentalRule, d: Date): boolean {
  const mins = (s: string) => Number(s.slice(0, 2)) * 60 + Number(s.slice(3));
  const [start, end, cur] = [mins(rule.start), mins(rule.end), d.getHours() * 60 + d.getMinutes()];
  const today = rule.days.includes(d.getDay());
  if (start === end) return today;
  if (start < end) return today && cur >= start && cur < end;
  return (today && cur >= start) || (rule.days.includes((d.getDay() + 6) % 7) && cur < end);
}

/** The demo answer for one client, from the same demo state the cards edit. */
export function demoRestrictions(
  client: T.Client | undefined, at: string,
  rule: T.ParentalRule | undefined, quota: T.Quota | undefined, usage: T.QuotaUsage | undefined,
  limit: T.ClientLimit | undefined,
): T.ClientRestrictions {
  const now = new Date();
  const when = at ? new Date(at) : now;
  const isNow = !at || at === stamp(now);
  const out: T.ClientRestriction[] = [];
  if (client?.blocked || client?.blocked_on?.length) {
    out.push({ type: "manual_block", effect: "block", status: "active", bands: client.type === "cable" ? undefined : client.blocked_on, page: "clients" });
  }
  if (rule?.paused) {
    out.push({ type: "parental", effect: "block", status: "active", paused: true, page: "parental" });
  } else if (rule?.enabled && blocks(rule, when)) {
    const end = new Date(when);
    end.setSeconds(0, 0);
    for (let i = 0; i < 8 * 24 * 60 && blocks(rule, end); i++) end.setMinutes(end.getMinutes() + 1);
    out.push({ type: "parental", effect: "block", status: "active", until: blocks(rule, end) ? undefined : stamp(end), page: "parental" });
  }
  if (quota?.action === "throttle" && (!isNow || usage?.throttled)) {
    const end = quota.period === "monthly"
      ? new Date(now.getFullYear(), now.getMonth() + 1, 1)
      : new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    out.push({
      type: "quota", effect: "slow", page: "clients", down_kbps: quota.throttle_kbps, up_kbps: quota.throttle_kbps,
      ...(isNow ? { status: "active", until: stamp(end) } : { status: "unknown", reason: "usage" }),
    });
  }
  if (limit) {
    out.push({ type: "client_limit", effect: "slow", status: "active", down_kbps: limit.down * 1000, up_kbps: limit.up * 1000, page: "ports" });
  }
  return { mac: client?.mac ?? "", at: stamp(when), now: isNow, clock_ok: true, suspended: false, restrictions: out };
}
