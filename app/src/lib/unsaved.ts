import { useEffect, useSyncExternalStore } from "react";

/** Registry of forms with edits that are not saved to the router yet.
 *
 *  NetGrip saves per action, so an unsaved edit only lives in the component
 *  that holds it. Navigating away used to discard it silently. Every editor
 *  with a local draft registers here while it is dirty, the shell blocks the
 *  navigation with a dialog, and a browser unload asks before losing it. */
const entries = new Set<string>();
const listeners = new Set<() => void>();

function emit() {
  for (const fn of listeners) fn();
}

export function setUnsaved(id: string, dirty: boolean) {
  const had = entries.has(id);
  if (dirty === had) return;
  if (dirty) entries.add(id);
  else entries.delete(id);
  emit();
}

export function clearUnsaved() {
  if (entries.size === 0) return;
  entries.clear();
  emit();
}

export function hasUnsaved(): boolean {
  return entries.size > 0;
}

export function unsavedCount(): number {
  return entries.size;
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => { listeners.delete(fn); };
}

/** Live count for the shell (0 on the server and in tests). */
export function useUnsavedCount(): number {
  return useSyncExternalStore(subscribe, unsavedCount, () => 0);
}

/** Registers `id` as dirty while `dirty` is true, and clears it on unmount. */
export function useUnsavedWhen(id: string, dirty: boolean) {
  useEffect(() => {
    setUnsaved(id, dirty);
  }, [id, dirty]);
  useEffect(() => () => { setUnsaved(id, false); }, [id]);
}
