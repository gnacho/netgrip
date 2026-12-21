/** The self-update check used to be fetched three times and remembered three
 *  times: the ribbon in the Shell, the card in Settings and the identity card
 *  each kept their own copy. Only the ribbon revalidated (#891/#977), so an
 *  update applied outside the open tab (the nightly scheduler, `apk add` from
 *  a shell, NetPulse, the fleet page of another node) left the card offering
 *  an update that was already running, next to a ribbon that had gone quiet
 *  (#1440).
 *
 *  Both halves of that answer live here, free of React so they can be tested
 *  on their own: whether an update is actually pending, and the single shared
 *  copy of the check that every consumer reads.
 */
import type { SelfUpdateCheck } from "../types";

const stripV = (v: string) => v.replace(/^v/, "");

/** selfUpdatePending reports whether there is an update left to install.
 *  `available` alone is not enough: a check taken before the update was
 *  applied still says yes, and the version that is actually serving the panel
 *  is the tie-breaker. The tag carries a leading v and the build string does
 *  not, so both are compared without it. */
export function selfUpdatePending(check: SelfUpdateCheck | undefined): boolean {
  if (!check || !check.available || !check.latest || !check.current) return false;
  return stripV(check.current) !== stripV(check.latest);
}

export interface SelfUpdateStore {
  getCheck(): SelfUpdateCheck | undefined;
  /** subscribe returns the unsubscribe function, the shape useSyncExternalStore wants. */
  subscribe(listener: () => void): () => void;
  /** refresh fetches a fresh check and hands the same object to every
   *  subscriber. `force` asks the server to bypass its own 5 minute cache,
   *  which is what the "check now" button needs. It resolves to false when the
   *  read failed, so a caller can tell a real answer from a dropped one. */
  refresh(options?: { force?: boolean }): Promise<boolean>;
}

/** coalesceMs collapses the burst of a page load, where the Shell and both
 *  Settings cards mount at once, into a single request. It is short on
 *  purpose: coming back to the tab after an update has to see the new version
 *  right away, and the server answers those reads from its own cache anyway. */
const coalesceMs = 10_000;

export function createSelfUpdateStore(opts: {
  fetchCheck: (refresh?: boolean) => Promise<SelfUpdateCheck>;
  now?: () => number;
  coalesceMs?: number;
}): SelfUpdateStore {
  const now = opts.now ?? (() => Date.now());
  const coalesce = opts.coalesceMs ?? coalesceMs;
  const listeners = new Set<() => void>();
  let check: SelfUpdateCheck | undefined;
  let fetchedAt = 0;
  let inFlight: Promise<boolean> | null = null;

  const refresh = (options: { force?: boolean } = {}): Promise<boolean> => {
    if (inFlight) return inFlight;
    if (!options.force && fetchedAt > 0 && now() - fetchedAt < coalesce) {
      return Promise.resolve(true);
    }
    const pending = opts
      .fetchCheck(options.force === true)
      .then((fresh) => {
        check = fresh;
        fetchedAt = now();
        for (const listener of [...listeners]) listener();
        return true;
      })
      .catch(() => {
        // A failed check keeps the previous answer: a dropped request is not
        // news about the version that is running.
        return false;
      })
      .finally(() => {
        inFlight = null;
      });
    inFlight = pending;
    return pending;
  };

  return {
    getCheck: () => check,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    refresh,
  };
}
