import type { UpgradeProgress } from "../types";

/**
 * What to say while a firmware update runs (#1430).
 *
 * `owut upgrade` spends its first minutes waiting in the ASU build queue,
 * which is shared by every OpenWrt user, so the wait is one minute or thirty
 * with no way to tell from outside. The card used to show the same
 * indefinite sentence the whole time, which made "queued behind two hundred
 * builds" and "wedged" look identical.
 *
 * The server now reports the real phase. This turns it into a key the panel
 * can translate, and returns null when there is nothing trustworthy to say
 * yet - the caller then keeps the old indefinite message, which is the
 * no-regression behaviour the issue asked for.
 */
export interface UpgradeProgressLine {
  key: string;
  /** Interpolation values; `count` also drives the plural form. */
  vars: Record<string, string | number>;
}

export function upgradeProgressLine(p: UpgradeProgress | undefined | null): UpgradeProgressLine | null {
  if (!p || !p.phase) return null;
  switch (p.phase) {
    case "queued":
      // A negative position means the ASU server sent no queue header. Say
      // only that it is queued rather than invent a number; zero is a real
      // answer and means next in line.
      return p.queue_ahead < 0
        ? { key: "update.phaseQueued", vars: {} }
        : { key: "update.phaseQueuedAhead", vars: { count: p.queue_ahead } };
    case "building":
      // The imagebuilder's own phase word comes from a server the panel does
      // not model, so it is shown verbatim or not at all.
      return p.builder_status
        ? { key: "update.phaseBuildingStatus", vars: { status: p.builder_status } }
        : { key: "update.phaseBuilding", vars: {} };
    case "built":
      return { key: "update.phaseBuilt", vars: {} };
    case "downloaded":
      return { key: "update.phaseDownloaded", vars: {} };
    case "installing":
      return { key: "update.phaseInstalling", vars: {} };
    case "build-failed":
      return { key: "update.phaseBuildFailed", vars: {} };
    default:
      // A phase this panel does not know about: an older or newer owut is
      // not a reason to show a wrong sentence.
      return null;
  }
}

/**
 * The queue/build split, as a line, or null while there is nothing measured.
 *
 * This is the part that answers "is it stuck?": twenty minutes queued and
 * thirty seconds building is a busy server, and the same twenty minutes all
 * in "build" is not.
 */
export function upgradeProgressTiming(p: UpgradeProgress | undefined | null): UpgradeProgressLine | null {
  if (!p || p.total_seconds <= 0) return null;
  return {
    key: "update.phaseTiming",
    vars: {
      total: formatDuration(p.total_seconds),
      queue: formatDuration(p.queue_seconds),
      build: formatDuration(p.build_seconds),
    },
  };
}

/** Seconds as "45 s" or "21:30", because "1284 s" is not a wait anybody can
 *  picture. Minutes and seconds only: an ASU build that takes over an hour
 *  has failed in some other way. */
export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "0 s";
  if (seconds < 60) return `${Math.round(seconds)} s`;
  const m = Math.floor(seconds / 60);
  const s = Math.round(seconds % 60);
  return `${m}:${String(s).padStart(2, "0")}`;
}
