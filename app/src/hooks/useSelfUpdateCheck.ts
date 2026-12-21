/** useSelfUpdateCheck is the only way the panel reads the self-update check.
 *  Before #1440 the ribbon, the Settings card and the identity card each had
 *  their own copy, and only the ribbon revalidated, so the card went on
 *  offering an update that had already been installed from somewhere else.
 */
import { useEffect, useSyncExternalStore } from "react";
import { api } from "../api";
import { createSelfUpdateStore, selfUpdatePending } from "../lib/selfUpdateState";

const store = createSelfUpdateStore({
  fetchCheck: (refresh) => api.selfUpdateCheck(refresh),
});

/** revalidateMs matches what the ribbon has done since #977: an update can be
 *  applied from the scheduler, a shell or another tab, and the panel has to
 *  notice without a manual reload. */
const revalidateMs = 15 * 60 * 1000;

// One listener and one timer for the whole window, however many cards are
// mounted. They are torn down when the last consumer unmounts.
let consumers = 0;
let teardown: (() => void) | null = null;

function startWatching(): () => void {
  consumers += 1;
  if (consumers === 1 && typeof document !== "undefined") {
    const onVisible = () => {
      if (!document.hidden) void store.refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    const timer = window.setInterval(() => void store.refresh({ force: true }), revalidateMs);
    teardown = () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.clearInterval(timer);
    };
  }
  return () => {
    consumers -= 1;
    if (consumers === 0 && teardown) {
      teardown();
      teardown = null;
    }
  };
}

export function useSelfUpdateCheck() {
  const check = useSyncExternalStore(store.subscribe, store.getCheck, store.getCheck);

  useEffect(() => {
    void store.refresh();
    return startWatching();
  }, []);

  return {
    check,
    /** pending is what decides whether an update is offered, in one place. */
    pending: selfUpdatePending(check),
    /** refresh asks the server for a fresh answer, skipping its cache. */
    refresh: () => store.refresh({ force: true }),
  };
}
