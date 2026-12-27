/** Quick filters and paging of the Clients page. Several filters can be on at
 *  once: those of one group widen the list (Wi-Fi or wired), and each group
 *  narrows it (Wi-Fi and blocked). */

export type ClientFilter = "wifi" | "cable" | "rules" | "blocked" | `net:${string}`;

/** What the filters read from a client. */
export interface FilterableClient {
  type: string;
  via?: string;
  network?: string;
  blocked?: boolean;
  blocked_on?: string[];
  parental_blocked?: boolean;
  parental_next?: string;
  quota_limit?: number;
}

export function matchesFilter(c: FilterableClient, filter: ClientFilter): boolean {
  switch (filter) {
    case "wifi": return c.type !== "cable" || c.via === "wireless-ap";
    case "cable": return c.type === "cable" && c.via !== "wireless-ap";
    // Any per-device rule: parental schedule, quota or a temporary block.
    case "rules": return Boolean(c.parental_next || c.parental_blocked || c.quota_limit);
    case "blocked": return Boolean(c.blocked || c.blocked_on?.length || c.parental_blocked);
    default: return c.network === filter.slice("net:".length);
  }
}

const groupOf = (f: ClientFilter) =>
  f === "wifi" || f === "cable" ? "link" : f.startsWith("net:") ? "network" : "state";

export function matchesFilters(c: FilterableClient, filters: readonly ClientFilter[]): boolean {
  return ["link", "network", "state"].every((group) => {
    const picked = filters.filter((f) => groupOf(f) === group);
    return picked.length === 0 || picked.some((f) => matchesFilter(c, f));
  });
}

/** Phone rows are tall cards, so a page holds fewer of them. */
export const PAGE_SIZE = { desktop: 25, phone: 10 };

/** The rows of one page. A page past the end (the list shrank between polls)
 *  falls back to the last one. */
export function paginate<T>(items: T[], page: number, size: number) {
  const pages = Math.max(1, Math.ceil(items.length / size));
  const current = Math.min(Math.max(page, 0), pages - 1);
  const start = current * size;
  return { page: current, pages, start, rows: items.slice(start, start + size) };
}
