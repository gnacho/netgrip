/**
 * Whether a bridge port in a port probe is a wireless netdev and not an
 * ethernet port. OpenWrt names the AP netdevs `phy0-ap0`, `phy0-ap1` and the
 * older ones `wlan0`, which is how the VLAN editor skips them and how the
 * traffic view labels them "wifi".
 *
 * The per-port cards used to filter the other way round, keeping only names
 * that start with `lan`. That hid every real LAN port on a board that names
 * them differently (`eth1` on x86, `swp1`, `port3`) while doing nothing more
 * than hiding the APs here (#1700).
 */
export function isWirelessPort(port: string): boolean {
  return port.startsWith("phy") || port.startsWith("wlan");
}

/** The wired ports of a port probe, in the order they came. */
export function wiredPorts<T extends { port: string }>(ports: readonly T[]): T[] {
  return ports.filter((p) => !isWirelessPort(p.port));
}
