import type { WifiUI } from "../types";

/**
 * The networks this router broadcasts, as the fleet Wi-Fi form offers them
 * (#1435).
 *
 * The apply path selects interfaces by SSID, so a network carried on two
 * radios is one choice and not two: picking it propagates on both, which is
 * the behaviour the user wants and the reason the row names its radios
 * instead of splitting them.
 */
export type NetworkChoice = {
  ssid: string;
  ifaces: WifiUI[];
  encryption: string;
  hidden: boolean;
  /** True only when every interface with this name is down. */
  disabled: boolean;
};

/** Radio bands arrive as the driver spells them ("2.4", "5g", "6"), so the
 *  label is looked up and never guessed; an unknown band renders nothing
 *  rather than a wrong number. */
export function bandKey(band: string): "2g" | "5g" | "6g" | undefined {
  // 60 GHz (802.11ad) is checked first: a plain "6" prefix would label it
  // 6 GHz, which is a different band on a different radio.
  if (band.startsWith("60")) return undefined;
  if (band.startsWith("2")) return "2g";
  if (band.startsWith("5")) return "5g";
  if (band.startsWith("6")) return "6g";
  return undefined;
}

/**
 * The security mode to preselect for a network, or undefined when the radio
 * reports something the form does not offer.
 *
 * Returning undefined matters: the alternative is defaulting the select to
 * sae-mixed and silently rewriting a network with a mode nobody picked, on
 * every node, which is exactly what this form must not do.
 */
export function encryptionChoice(raw: string): string | undefined {
  if (raw.startsWith("sae-mixed")) return "sae-mixed";
  if (raw.startsWith("sae")) return "sae";
  if (raw.startsWith("psk2")) return "psk2";
  if (raw === "none" || raw === "") return "none";
  return undefined;
}

/**
 * Groups the interfaces of GET /api/wifi by broadcast name.
 *
 * Live networks come first and then alphabetically. A disabled network is
 * still listed, with its state, so its absence is never mistaken for the
 * panel failing to see it. Interfaces with no SSID are not networks anyone
 * can pick and are dropped.
 */
export function groupBySSID(list: WifiUI[]): NetworkChoice[] {
  const byName = new Map<string, NetworkChoice>();
  for (const iface of list) {
    if (!iface.ssid) continue;
    const found = byName.get(iface.ssid);
    if (found) {
      found.ifaces.push(iface);
      found.disabled = found.disabled && iface.disabled;
      continue;
    }
    byName.set(iface.ssid, {
      ssid: iface.ssid,
      ifaces: [iface],
      encryption: iface.encryption,
      hidden: iface.hidden,
      disabled: iface.disabled,
    });
  }
  return [...byName.values()].sort((a, b) =>
    a.disabled === b.disabled ? a.ssid.localeCompare(b.ssid) : a.disabled ? 1 : -1,
  );
}
