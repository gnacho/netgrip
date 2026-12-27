/**
 * Whether a polled page shows its load error instead of its content.
 *
 * Only while there is nothing to show. Once a read has succeeded, a failed
 * poll keeps what is on screen and the poller tries again: one missed poll
 * used to replace the whole client list with the error screen (#1607).
 */
export function showLoadError(error: boolean, loaded: boolean): boolean {
  return error && !loaded;
}
