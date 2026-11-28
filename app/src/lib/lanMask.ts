/** Convierte una máscara de red a su prefijo: "255.255.255.0" -> "/24".
 *  Devuelve "" si la máscara no es contigua, para no enseñar un prefijo
 *  inventado. Vive fuera del componente para poder probarla sin React (#823). */
export function maskPrefix(mask: string): string {
  const parts = mask.split(".");
  if (parts.length !== 4) return "";
  let bits = 0;
  let seenZero = false;
  for (const p of parts) {
    const n = Number(p);
    if (!Number.isInteger(n) || n < 0 || n > 255) return "";
    for (let b = 7; b >= 0; b--) {
      const one = (n >> b) & 1;
      if (one === 0) seenZero = true;
      else if (seenZero) return ""; // 1 después de un 0: no contigua
      else bits++;
    }
  }
  return `/${bits}`;
}
