const BLOCK_FORWARD = /^(netgrip_(?:block|parental)_.+)_fwd$/;

/** The block of a wired client is two firewall rules that are removed together:
 *  the second one is left out when the first is listed. */
export function oneRowPerBlock<T extends { section: string }>(rules: T[]): T[] {
  const sections = new Set(rules.map((r) => r.section));
  return rules.filter((r) => {
    const base = BLOCK_FORWARD.exec(r.section)?.[1];
    return !base || !sections.has(base);
  });
}
