import { useEffect, useState } from "react";

/**
 * Open/close state for the in-app release notes (#996). A tiny store instead
 * of context so the announcement ribbon, the Settings card and the dialog do
 * not need to be in the same tree.
 */
let isOpen = false;
const listeners = new Set<() => void>();

function emit() {
  for (const fn of listeners) fn();
}

export function openWhatsNew() {
  isOpen = true;
  emit();
}

export function closeWhatsNew() {
  isOpen = false;
  emit();
}

export function useWhatsNewOpen(): boolean {
  const [, force] = useState(0);
  useEffect(() => {
    const fn = () => force((n) => n + 1);
    listeners.add(fn);
    return () => { listeners.delete(fn); };
  }, []);
  return isOpen;
}
