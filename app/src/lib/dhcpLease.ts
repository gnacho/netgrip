/** DHCP lease presets. The API carries lease_time in minutes, both ways; UPnP
 *  has a lease_time of its own that is in seconds and does not use this. */
export const LEASES = [
  { value: "60", labelKey: "lan.lease1h" },
  { value: "720", labelKey: "lan.lease12h" },
  { value: "1440", labelKey: "lan.lease24h" },
  { value: "10080", labelKey: "lan.lease7d" },
];

/** 0 is an infinite lease, set by hand: it reads that way and cannot be chosen. */
export function fmtLease(t: (key: string) => string, minutes: number): string {
  if (minutes === 0) return t("lan.leaseInfinite");
  const hit = LEASES.find((l) => l.value === String(minutes));
  if (hit) return t(hit.labelKey);
  return minutes % 60 === 0 ? `${minutes / 60} h` : `${minutes} min`;
}
