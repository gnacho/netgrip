/**
 * The router's clock, read off the Date header of its responses. Deadlines the
 * router hands out are times on that clock, and the browser's can be minutes
 * or years away from it: a router with no RTC boots with the build date (#1606).
 */

/** Router minus browser, in seconds; undefined until a response carried Date. */
let offset: number | undefined;

/** Takes the Date header of a response. The last one that can be read wins. */
export function noteServerDate(header: string | null) {
  const date = Date.parse(header ?? "");
  if (date > 0) offset = (date - Date.now()) / 1000;
}

/**
 * Seconds since the epoch on the router's clock, or on the browser's while no
 * response has said otherwise. Date is truncated to the second and spends the
 * trip back ageing, so this runs up to a second plus that trip late, never early.
 */
export function routerNow(): number {
  return Date.now() / 1000 + (offset ?? 0);
}

/**
 * Whole seconds left until `expires`. The router truncates that too, so the
 * window can stay open for the rest of that second: it reads as 1, not as 0.
 */
export function secondsLeft(expires: number): number {
  const left = expires - routerNow();
  if (offset !== undefined && left <= 0 && left > -1) return 1;
  return Math.max(0, Math.ceil(left));
}
