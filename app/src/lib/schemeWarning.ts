/**
 * Which warning a panel scheme change deserves before it is applied.
 *
 * Moving the panel between HTTP and HTTPS always arms the 30 s confirmation
 * window (`armAndRespondHTTPS` in internal/server), but what the operator has
 * to do inside that window is not the same in both directions, and getting it
 * wrong costs them the change (#1311):
 *
 * - **Dropping HTTPS**: the session cookie carries the `__Secure-` prefix, so
 *   the browser will not send it over plain HTTP. The new address answers with
 *   the login screen, and the confirmation poll needs a session, so no
 *   countdown is shown there either. Unless they were told, the operator sits
 *   on a login form with no idea a clock is running.
 * - **Turning HTTPS on**: the session survives (the panel reissues it under
 *   the secure name), but the certificate is the device's own, so the browser
 *   shows an interstitial first. Time spent reading that is time off the
 *   window.
 * - **Certificate only**: the address does not move and the session is kept.
 *   A restart is all that happens.
 *
 * In every case a window that runs out puts the panel back where it was, which
 * is the part that turns this from a scare into a routine change. The texts
 * say so.
 */
export type SchemeChange = "drop-https" | "enable-https" | "certificate" | "none";

export function classifySchemeChange(opts: {
  /** HTTPS state currently applied on the device. */
  from: boolean;
  /** HTTPS state the operator is saving. */
  to: boolean;
  /** Whether the certificate selection changed too. */
  certChanged: boolean;
}): SchemeChange {
  if (opts.from && !opts.to) return "drop-https";
  if (!opts.from && opts.to) return "enable-https";
  if (opts.certChanged) return "certificate";
  return "none";
}

/** Translation key for the consequence shown in the confirmation dialog. */
export function schemeWarningKey(change: SchemeChange): string {
  switch (change) {
    case "drop-https":
      return "access.panelHttpsConfirmDrop";
    case "enable-https":
      return "access.panelHttpsConfirmEnable";
    default:
      // A certificate swap keeps the address and the session; the generic
      // "it will restart and move to {{url}}" text already covers it.
      return "access.panelHttpsConfirm";
  }
}
