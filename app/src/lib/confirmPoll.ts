/**
 * Which answers of the confirm poll still count (#1677). Polls overlap when
 * the router is slow, and an old one must not overwrite a newer one, nor what
 * the user did in the meantime. Waiting for one before sending the next is not
 * an option: a request to an address that moved can hang for minutes.
 */
export function createPollGuard() {
  let started = 0;
  let answered = 0;
  let epoch = 0;
  return {
    /** Starts a poll. The function returned says whether its answer counts. */
    start(): () => boolean {
      const turn = ++started;
      const mine = epoch;
      return () => {
        if (mine !== epoch || turn < answered) return false;
        answered = turn;
        return true;
      };
    },
    /** Drops the answers of every poll on its way: the user changed the window. */
    invalidate() {
      epoch += 1;
    },
  };
}

/**
 * Whether a poll that found nothing pending closes the window on screen. Only
 * the source that reported it can say so: a request that failed says nothing.
 */
export function closesWindow(
  kind: "config" | "port" | undefined,
  answered: { status: boolean; access: boolean },
): boolean {
  if (!kind) return false;
  return kind === "config" ? answered.status : answered.access;
}
