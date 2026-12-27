/**
 * State machine behind the firmware update watcher (#1354).
 *
 * `owut upgrade` builds the image on the ASU server (minutes) and only then
 * downloads it and reboots. The router answers every request until the very
 * end, so "the panel is reachable" says nothing about the update being done:
 * only the owut process state and the reboot tell the story.
 */
export interface UpgradeWatchState {
  /**
   * Two polls in a row could not reach the router: taken for the reboot
   * until the next answer says whether it really was one.
   */
  sawDown: boolean;
  /** Consecutive polls that could not reach the router. */
  failures: number;
  /** When owut exited cleanly (0), still waiting for the reboot it asked for. */
  exitedAt: number;
}

export type UpgradeWatchEvent =
  | { reachable: false }
  | { reachable: true; status: { upgrade_started: boolean; upgrade_error?: string } };

export type UpgradeDecision = "wait" | "installing" | "reboot" | "done" | "failed" | "verify";

export interface UpgradeWatchResult {
  state: UpgradeWatchState;
  decision: UpgradeDecision;
  error?: string;
}

export const initialUpgradeWatch: UpgradeWatchState = { sawDown: false, failures: 0, exitedAt: 0 };

export function observeUpgrade(
  prev: UpgradeWatchState,
  event: UpgradeWatchEvent,
  now: number,
  graceMs: number,
): UpgradeWatchResult {
  if (!event.reachable) {
    const failures = prev.failures + 1;
    const state = { ...prev, failures };
    if (failures >= 2) {
      state.sawDown = true;
      return { state, decision: "reboot" };
    }
    return { state, decision: "wait" };
  }

  const base = { ...prev, failures: 0 };
  const { status } = event;
  if (base.sawDown) {
    // The upgrade record lives in /tmp, so the reboot wipes it and the first
    // answer after one is clean. An answer that still says owut is running,
    // or carries its error, comes from a router that never went down: the
    // missed polls were a busy router, and the status decides as usual.
    if (!status.upgrade_started && !status.upgrade_error) {
      return { state: base, decision: "done" };
    }
    base.sawDown = false;
  }
  if (status.upgrade_started) {
    return { state: { ...base, exitedAt: 0 }, decision: "wait" };
  }
  if (status.upgrade_error) {
    return { state: base, decision: "failed", error: status.upgrade_error };
  }
  // owut exited 0: sysupgrade is about to reboot. Give the reboot a grace
  // window before calling it a failure; if it never comes, re-check the
  // update so a real version change still counts as done.
  const exitedAt = base.exitedAt || now;
  const state = { ...base, exitedAt };
  if (now - exitedAt > graceMs) {
    return { state, decision: "verify" };
  }
  return { state, decision: "installing" };
}
