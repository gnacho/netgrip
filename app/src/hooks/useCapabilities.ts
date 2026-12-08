import { useEffect, useState } from "react";
import { api } from "../api";
import type { Capabilities } from "../types";

// One probe for the whole session: the answer only changes when a package is
// installed, and several cards ask for it (#1157). A module-level cache keeps
// a page with five consumers to one request.
let cache: Capabilities | undefined;
let inflight: Promise<Capabilities | undefined> | undefined;

/** Drops the cache so a package install is visible without reloading. */
export function resetCapabilitiesCache() {
  cache = undefined;
  inflight = undefined;
}

export function useCapabilities(): Capabilities | undefined {
  const [caps, setCaps] = useState<Capabilities | undefined>(cache);
  useEffect(() => {
    if (cache) {
      setCaps(cache);
      return;
    }
    if (!inflight) {
      inflight = api
        .capabilities()
        .then((c) => {
          cache = c;
          return c;
        })
        .catch(() => undefined);
    }
    let alive = true;
    void inflight.then((c) => {
      if (alive) setCaps(c);
    });
    return () => {
      alive = false;
    };
  }, []);
  return caps;
}
