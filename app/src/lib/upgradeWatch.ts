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
  /** When the watch started: the overall limit runs from here (#1678). */
  startedAt: number;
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

export const initialUpgradeWatch: UpgradeWatchState = { sawDown: false, failures: 0, exitedAt: 0, startedAt: 0 };

/**
 * Overall limit of one watch. A router that never comes back used to leave
 * the card waiting for ever; past this point the outcome is verified (#1678).
 */
export const UPGRADE_TOTAL_MS = 45 * 60 * 1000;

/**
 * Step the overlay shows for a decision, or undefined to leave it alone.
 * The step follows the decision in both directions: a false alarm took it
 * to "rebooting" and a busy router never brought it back (#1678).
 */
export function upgradeStep(decision: UpgradeDecision): number | undefined {
  switch (decision) {
    case "wait": return 0;
    case "installing": return 1;
    case "reboot": return 2;
    case "verify": return 3;
  }
  return undefined;
}

export function observeUpgrade(
  prev: UpgradeWatchState,
  event: UpgradeWatchEvent,
  now: number,
  graceMs: number,
  totalMs: number = UPGRADE_TOTAL_MS,
): UpgradeWatchResult {
  const startedAt = prev.startedAt === 0 ? now : prev.startedAt;
  const result = (state: UpgradeWatchState, decision: UpgradeDecision, error?: string): UpgradeWatchResult => {
    if ((decision === "wait" || decision === "reboot" || decision === "installing") && now - startedAt > totalMs) {
      return { state, decision: "verify" };
    }
    return error === undefined ? { state, decision } : { state, decision, error };
  };

  if (!event.reachable) {
    const failures = prev.failures + 1;
    const state = { ...prev, failures, startedAt };
    if (failures >= 2) {
      state.sawDown = true;
      return result(state, "reboot");
    }
    return result(state, "wait");
  }

  const base = { ...prev, failures: 0, startedAt };
  const { status } = event;
  if (base.sawDown) {
    // The upgrade record lives in /tmp, so the reboot wipes it and the first
    // answer after one is clean. An answer that still says owut is running,
    // or carries its error, comes from a router that never went down. And
    // if owut had already exited 0 (exitedAt set), the record reads clean
    // before the reboot too: two missed polls on a busy router are not the
    // reboot (#1678).
    if (!status.upgrade_started && !status.upgrade_error && base.exitedAt === 0) {
      return result(base, "done");
    }
    base.sawDown = false;
  }
  if (status.upgrade_started) {
    return result({ ...base, exitedAt: 0 }, "wait");
  }
  if (status.upgrade_error) {
    return result(base, "failed", status.upgrade_error);
  }
  // owut exited 0: sysupgrade is about to reboot. Give the reboot a grace
  // window before calling it a failure; if it never comes, re-check the
  // update so a real version change still counts as done.
  const exitedAt = base.exitedAt || now;
  const state = { ...base, exitedAt };
  if (now - exitedAt > graceMs) {
    return result(state, "verify");
  }
  return result(state, "installing");
}
