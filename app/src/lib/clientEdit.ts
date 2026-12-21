/** Whether saving the edit modal has to call POST /api/clients/reserve. */
export type ReservationState = { reserved?: boolean; ip?: string };

/**
 * Renaming an unreserved client already creates a name-only DHCP host entry
 * through /api/clients/meta. Sending reserve(false) afterwards deletes that
 * entry and wipes the name, so only call reserve when the checkbox or the
 * reserved IP actually changed.
 */
export function reservationChanged(client: ReservationState, reserved: boolean, ip: string): boolean {
  const wasReserved = Boolean(client.reserved);
  if (reserved !== wasReserved) return true;
  return reserved && ip.trim() !== (client.ip ?? "").trim();
}
