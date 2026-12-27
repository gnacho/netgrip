/**
 * The MTU to send for what the field holds, or undefined for nothing to
 * apply: the field is untouched, holds the MTU the port already has, or does
 * not hold a whole number.
 *
 * An empty field used to be NaN, which travels as null. The router reads
 * null as "leave the MTU alone" and answers "applied" (#1607). The range is
 * left to the router, which refuses it with its own message.
 */
export function mtuToApply(draft: string | undefined, current: number): number | undefined {
  const text = draft?.trim() ?? "";
  if (!/^-?\d+$/.test(text)) return undefined;
  const mtu = Number(text);
  return Number.isSafeInteger(mtu) && mtu !== current ? mtu : undefined;
}
