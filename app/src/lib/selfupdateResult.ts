/** Parte el `lastResult` del programador de autoactualizacion en la clave de
 *  traduccion que lo nombra y el detalle que la acompaña.
 *
 *  El backend escribe cuatro formas (selfupdate_schedule.go:218-230):
 *
 *      "up-to-date"
 *      "applied 1.2.3"
 *      "error: check failed"
 *      "error: " + err.Error()
 *
 *  Partir por el espacio, que es lo que hacia la tarjeta, deja "error:" con
 *  los dos puntos dentro, y en i18next los dos puntos son el separador de
 *  namespace: `t("selfupdate.result_error:")` no devuelve la clave cruda sino
 *  la cadena VACIA, asi que el aviso se quedaba sin texto justo cuando la
 *  ultima comprobacion habia fallado (#1382).
 *
 *  Vive fuera del componente para poder probarla sin React, como lanMask. */
export type LastResult = { key: string; detail: string };

export function parseLastResult(lastResult: string): LastResult | undefined {
  const text = lastResult.trim();
  if (!text) return undefined;
  // Primer corte por ":" o por espacios: lo que queda delante nombra el
  // estado, lo de detras es el detalle (una version o un motivo).
  const at = text.search(/[:\s]/);
  const kind = at === -1 ? text : text.slice(0, at);
  const detail = at === -1 ? "" : text.slice(at).replace(/^[:\s]+/, "");
  return { key: `selfupdate.result_${kind}`, detail };
}
