/**
 * Redes del modo "split" de WireGuard. Se escriben como una lista separada por
 * comas, saltos de línea o espacios, y se validan en el navegador con la misma
 * forma que exige el backend (`net.ParseCIDR`): una lista vacía o un CIDR mal
 * escrito son un error, y verlo al escribir evita un viaje al router (#1357).
 */
export function parseWGNetworks(text: string): string[] {
  return text.split(/[\s,]+/).map((n) => n.trim()).filter(Boolean);
}

/** Un CIDR válido: dirección IPv4/IPv6 con prefijo dentro de rango. */
export function isValidCIDR(value: string): boolean {
  const [addr, prefix, ...rest] = value.split("/");
  if (!addr || !prefix || rest.length > 0) return false;
  if (!/^\d+$/.test(prefix)) return false;
  const bits = Number(prefix);
  if (addr.includes(":")) {
    return bits <= 128 && /^[0-9a-fA-F:]+$/.test(addr) && (addr.match(/::/g) ?? []).length <= 1;
  }
  const parts = addr.split(".");
  if (parts.length !== 4) return false;
  return bits <= 32 && parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255);
}

/** El primer CIDR inválido de la lista, o undefined si están todos bien. */
export function firstInvalidCIDR(networks: string[]): string | undefined {
  return networks.find((n) => !isValidCIDR(n));
}
