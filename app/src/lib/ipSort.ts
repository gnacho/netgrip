/**
 * Orden real de direcciones IP para la tabla de clientes (#820). Comparar
 * los textos ponía 192.168.1.100 antes que 192.168.1.20 y que .9, que es
 * lo contrario de lo que espera quien pulsa la cabecera.
 *
 * Se comparan los octetos (32 bits) en IPv4 y los grupos de 16 bits en
 * IPv6, sin depender de Intl ni de APIs del navegador. IPv4 va antes que
 * IPv6, y un cliente sin dirección va siempre al final, en los dos
 * sentidos: la fila sin IP no informa de ningún orden.
 */

interface Parsed {
  v: 4 | 6;
  words: number[];
}

function parseIPv4(s: string): number[] | undefined {
  const parts = s.split(".");
  if (parts.length !== 4) return undefined;
  const out: number[] = [];
  for (const p of parts) {
    if (!/^\d{1,3}$/.test(p)) return undefined;
    const n = parseInt(p, 10);
    if (n > 255) return undefined;
    out.push(n);
  }
  return out;
}

/** Grupo de IPv6 con posible cola IPv4 embebida ("::ffff:192.168.1.5"). */
function parseIPv6(s: string): number[] | undefined {
  let text = s;
  if (text.includes(".")) {
    const idx = text.lastIndexOf(":");
    const v4 = parseIPv4(text.slice(idx + 1));
    if (!v4) return undefined;
    text = text.slice(0, idx + 1) + ((v4[0] << 8) | v4[1]).toString(16) + ":" + ((v4[2] << 8) | v4[3]).toString(16);
  }
  const halves = text.split("::");
  if (halves.length > 2) return undefined;
  const head = halves[0] ? halves[0].split(":") : [];
  const tail = halves.length === 2 && halves[1] ? halves[1].split(":") : [];
  const missing = 8 - head.length - tail.length;
  if (halves.length === 1 ? missing !== 0 : missing < 0) return undefined;
  const groups = [...head, ...Array(Math.max(missing, 0)).fill("0"), ...tail];
  const out: number[] = [];
  for (const g of groups) {
    if (!/^[0-9a-fA-F]{1,4}$/.test(g)) return undefined;
    out.push(parseInt(g, 16));
  }
  return out.length === 8 ? out : undefined;
}

function parse(s: string | undefined): Parsed | undefined {
  const text = (s ?? "").trim();
  if (!text) return undefined;
  const v4 = parseIPv4(text);
  if (v4) return { v: 4, words: v4 };
  const v6 = parseIPv6(text);
  if (v6) return { v: 6, words: v6 };
  return undefined;
}

/**
 * Compara dos direcciones. Devuelve <0, 0 o >0. Las entradas sin dirección
 * válida quedan después de cualquier dirección, en los dos sentidos (el
 * llamante aplica su propio signo solo al resultado de dos direcciones).
 */
export function compareIP(a: string | undefined, b: string | undefined): number {
  const pa = parse(a);
  const pb = parse(b);
  if (!pa && !pb) return 0;
  if (!pa) return 1; // sin IP al final
  if (!pb) return -1;
  if (pa.v !== pb.v) return pa.v - pb.v;
  for (let i = 0; i < pa.words.length; i++) {
    if (pa.words[i] !== pb.words[i]) return pa.words[i] - pb.words[i];
  }
  return 0;
}

/** true cuando la dirección se puede parsear (para no invertir su posición). */
export function hasIP(addr: string | undefined): boolean {
  return parse(addr) !== undefined;
}
