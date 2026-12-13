import { useEffect } from "react";
import { startPollLoop } from "./pollLoop";

/**
 * Runs `fn` now and then every `ms`, but only while the document is visible,
 * and never calls `fn` again before the previous call has settled (#1227).
 *
 * A panel left open on a phone kept polling and re-rendering the device lists
 * in the background, and kept asking the router for data nobody was looking
 * at. On visibility it refreshes once and carries on, so the list is current
 * again the moment it comes back (#815).
 */
export function usePolling(fn: () => void | Promise<void>, ms: number) {
  useEffect(() => {
    const loop = startPollLoop(fn, ms);
    const onVisibility = () => (document.hidden ? loop.pause() : loop.resume());

    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      loop.stop();
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [fn, ms]);
}
