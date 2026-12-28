// Band names shared by every view that lists radios or clients. Treating
// everything that is not 5 GHz as 2.4 GHz made a 6 GHz radio read as 2.4
// GHz (#1671).
export function bandLabelKey(band: string): string {
  if (band === "2g") return "wifi.band24";
  if (band === "5g") return "wifi.band5";
  if (band === "6g") return "clients.band6g";
  if (band === "60g") return "wifi.band60g";
  return "wifi.band24";
}
