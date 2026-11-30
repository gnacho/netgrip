/**
 * Propuesta de servidor NTP a partir de la zona horaria (#911).
 *
 * Solo pools públicos de voluntarios de ntp.org. Nada de servidores de
 * empresas: el router no tiene por qué hablar con un tercero con nombre
 * comercial para saber la hora.
 */

/** Zonas cuyo país ya conocemos, con su pool de país de ntp.org. */
const COUNTRY_POOLS: Record<string, string> = {
  "Europe/Madrid": "es",
  "Atlantic/Canary": "es",
  "Europe/Lisbon": "pt",
  "Europe/Paris": "fr",
  "Europe/Berlin": "de",
  "Europe/Rome": "it",
  "Europe/London": "uk",
};

/** Subzonas de `America/` que ntp.org sirve desde el pool de Sudamérica. */
const SOUTH_AMERICA = new Set([
  "Araguaina", "Argentina", "Asuncion", "Bahia", "Belem", "Boa_Vista",
  "Bogota", "Campo_Grande", "Caracas", "Cayenne", "Cuiaba", "Eirunepe",
  "Fortaleza", "Guayaquil", "Guyana", "La_Paz", "Lima", "Maceio",
  "Manaus", "Montevideo", "Noronha", "Paramaribo", "Porto_Velho",
  "Recife", "Rio_Branco", "Santarem", "Santiago", "Sao_Paulo", "Stanley",
  "Suriname", "Uruguay",
]);

/**
 * Pool público de ntp.org para una zona IANA, o "" si no hay uno razonable
 * (UTC, `Etc/*`, zonas sin continente conocido).
 */
export function ntpPoolForZone(zone: string): string {
  const id = zone.trim();
  if (!id) return "";
  const country = COUNTRY_POOLS[id];
  if (country) return `${country}.pool.ntp.org`;

  const slash = id.indexOf("/");
  if (slash <= 0) return "";
  const area = id.slice(0, slash);
  const sub = id.slice(slash + 1).split("/")[0];

  switch (area) {
    case "Europe":
      return "europe.pool.ntp.org";
    case "Africa":
      return "africa.pool.ntp.org";
    case "Asia":
      return "asia.pool.ntp.org";
    case "Australia":
    case "Pacific":
      return "oceania.pool.ntp.org";
    case "America":
      return SOUTH_AMERICA.has(sub) ? "south-america.pool.ntp.org" : "north-america.pool.ntp.org";
    // Islas del Atlántico de soberanía europea (Azores, Madeira, Feroe,
    // Reikiavik). Canarias ya sale arriba con el pool español.
    case "Atlantic":
      return "europe.pool.ntp.org";
    default:
      return "";
  }
}
