/**
 * Path of the self-update check.
 *
 * The server caches the GitHub release check for 5 minutes and only looks
 * again when the request carries refresh=1 (`handleSelfUpdateCheck`). That
 * escape hatch existed from the start but nothing ever used it, so "Check
 * now" replayed the cached answer and looked like a dead button (#1336).
 *
 * Only the manual button passes refresh. The background poll runs in every
 * open tab every 15 minutes and on tab focus, so it stays on the cache.
 */
export function selfUpdatePath(refresh = false): string {
  return refresh ? "/api/selfupdate?refresh=1" : "/api/selfupdate";
}
