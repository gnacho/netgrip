import type { OVPNProbe } from "../types";

/**
 * How long before an expiry the card starts to warn. A new certificate means a
 * new profile on every device that uses it, which takes more than a few days.
 */
export const OVPN_EXPIRY_WARN_DAYS = 90;

export interface OvpnExpiry {
  /** Unix seconds. */
  notAfter: number;
  expired: boolean;
}

export interface OvpnExpiryWarnings {
  ca?: OvpnExpiry;
  server?: OvpnExpiry;
  crl?: OvpnExpiry;
  crlUnreadable: boolean;
  /** By client name, only the ones that are running out. */
  clients: Record<string, OvpnExpiry>;
}

function expiring(notAfter: number | undefined, now: number): OvpnExpiry | undefined {
  // No date is a router from before these fields or a file it could not
  // read: nothing to say, not an expiry at the epoch.
  if (!notAfter || notAfter - now > OVPN_EXPIRY_WARN_DAYS * 86400) return undefined;
  return { notAfter, expired: notAfter <= now };
}

/**
 * What the OpenVPN card has to warn about at `now` (unix seconds, on the
 * router's clock: it is the one OpenVPN checks the dates against).
 */
export function ovpnExpiryWarnings(probe: OVPNProbe, now: number): OvpnExpiryWarnings {
  const out: OvpnExpiryWarnings = { crlUnreadable: probe.crl_unreadable === true, clients: {} };
  const ca = expiring(probe.ca_not_after, now);
  const server = expiring(probe.server_not_after, now);
  const crl = expiring(probe.crl_not_after, now);
  if (ca) out.ca = ca;
  if (server) out.server = server;
  if (crl) out.crl = crl;
  for (const c of probe.clients) {
    const left = expiring(c.not_after, now);
    if (left) out.clients[c.name] = left;
  }
  return out;
}
