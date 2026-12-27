/** Search box of the Clients page (#1463). */

/** What the search reads from a client; a subset of Client so the tests do
 *  not have to build a whole one. */
export interface SearchableClient {
  name: string;
  mac: string;
  ip?: string;
  device_type?: string;
  ssid?: string;
  network?: string;
}

/** Hex digits of a MAC or of a query, with the separators (":", "-", "."),
 *  spaces and case dropped. "E4-AE-E4", "e4:ae:e4", "e4ae.e4" and "e4aee4"
 *  all become "e4aee4". */
export function macDigits(s: string): string {
  return s.toLowerCase().replace(/[\s:.-]/g, "");
}

/** A query made only of digits and dots is an IPv4 address or part of one.
 *  Without this, "192.168" would lose its dots and match a MAC containing
 *  "192168". */
function looksLikeIPv4(q: string): boolean {
  return /^[0-9.]+$/.test(q) && q.includes(".");
}

/**
 * Whether a client matches the search box. Name, IP, device type, network and
 * SSID match as substrings, as before. The MAC also matches with or without separators and
 * in any case, because an address copied from a CLI log or another panel
 * usually comes as "e4aee4e56976" or "E4-AE-E4-E5-69-76".
 *
 * `typeLabel` is the device type as the page shows it, translated (#1472):
 * the key alone ("nas") is not what a user reads on the row ("Almacenamiento").
 */
export function clientMatchesQuery(c: SearchableClient, query: string, typeLabel?: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  if (c.name.toLowerCase().includes(q)) return true;
  if ((c.ip ?? "").includes(q)) return true;
  if ((c.device_type ?? "").includes(q)) return true;
  if (typeLabel && typeLabel.toLowerCase().includes(q)) return true;
  if (c.mac.toLowerCase().includes(q)) return true;
  if ((c.network ?? "").toLowerCase().includes(q)) return true;
  if ((c.ssid ?? "").toLowerCase().includes(q)) return true;
  if (looksLikeIPv4(q)) return false;
  const digits = macDigits(q);
  return digits !== "" && macDigits(c.mac).includes(digits);
}
