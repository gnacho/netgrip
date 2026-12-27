import type { ClientLimit, ClientLimitsProbe } from "../types";

/** Highest cap the router takes for one direction, in Mbit/s. */
export const LIMIT_MAX_MBPS = 100000;

/**
 * One direction of a per-device limit as typed in the modal, in Mbit/s.
 * Zero is "this direction is not capped", which is what an empty field means.
 *
 * Anything else has to be a whole number the router takes. A decimal used to
 * be floored, so 0.5 became 0 and saving it removed the limit (#1607):
 * undefined is "not a value", for the modal to say so instead of sending it.
 */
export function parseLimitField(raw: string): number | undefined {
  const text = raw.trim();
  if (text === "") return 0;
  if (!/^\d+$/.test(text)) return undefined;
  const mbps = Number(text);
  return mbps <= LIMIT_MAX_MBPS ? mbps : undefined;
}

/**
 * The limits that are saved but not in place on the router. Without tc none of
 * them can be, and the card already says what is missing.
 */
export function unappliedLimits(probe: Pick<ClientLimitsProbe, "tc_installed" | "limits">): ClientLimit[] {
  return probe.tc_installed ? probe.limits.filter((l) => !l.active) : [];
}
