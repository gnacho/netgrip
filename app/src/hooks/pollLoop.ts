/**
 * Self-rescheduling poll loop, decoupled from React so it can be tested
 * without a DOM or a component tree (#1227).
 *
 * The bug this replaces: `setInterval(fn, ms)` fires on a fixed wall-clock
 * cadence, so a call that is still in flight when the next tick arrives
 * overlaps with it. rpcd on the router answers one ubus call at a time, so
 * two polls in flight race for the same socket and one of them waits behind
 * the other anyway, for no benefit and one extra outstanding request.
 *
 * This loop never schedules the next call before the previous one settles:
 * it awaits `fn()`, *then* waits `ms`, so the gap between two calls is always
 * at least `ms`, never less, regardless of how long `fn()` took.
 */
export interface PollClock {
  setTimeout: (cb: () => void, ms: number) => unknown;
  clearTimeout: (handle: unknown) => void;
}

const realClock: PollClock = {
  setTimeout: (cb, ms) => setTimeout(cb, ms),
  clearTimeout: (handle) => clearTimeout(handle as ReturnType<typeof setTimeout>),
};

export interface PollLoop {
  /** Stops scheduling further calls; a call already in flight is left to finish. */
  pause(): void;
  /** Resumes scheduling. Ticks immediately if nothing is in flight and no timer is pending. */
  resume(): void;
  /** Pauses and marks the loop as unusable; call once, on cleanup. */
  stop(): void;
}

export function startPollLoop(fn: () => void | Promise<void>, ms: number, clock: PollClock = realClock): PollLoop {
  let destroyed = false;
  let paused = false;
  let inFlight = false;
  let timer: unknown;

  const clearTimer = () => {
    if (timer !== undefined) clock.clearTimeout(timer);
    timer = undefined;
  };

  const scheduleNext = () => {
    if (destroyed || paused) return;
    timer = clock.setTimeout(tick, ms);
  };

  const tick = () => {
    timer = undefined;
    if (destroyed || paused || inFlight) return;
    inFlight = true;
    // `fn()` runs synchronously here (not inside a `.then()`), so a caller
    // that pushes into a list or sets busy state on call sees it update in
    // the same tick it was invoked, not one microtask later.
    let result: void | Promise<void>;
    try {
      result = fn();
    } catch {
      result = undefined;
    }
    void Promise.resolve(result)
      .catch(() => {
        // Callers own their own error state; the loop only owns scheduling.
      })
      .finally(() => {
        inFlight = false;
        scheduleNext();
      });
  };

  const kick = () => {
    if (!destroyed && !paused && timer === undefined && !inFlight) tick();
  };

  kick();

  return {
    pause() {
      paused = true;
      clearTimer();
    },
    resume() {
      paused = false;
      kick();
    },
    stop() {
      destroyed = true;
      clearTimer();
    },
  };
}
