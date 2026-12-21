/** Decide que hace el boton Guardar de la seccion del panel en Acceso.
 *
 *  Tres interruptores (esquema, certificado, puerto) y cuatro salidas, que
 *  hasta #1378 estaban mezcladas en una cadena de `if` dentro del componente:
 *
 *  - `scheme`: cambia HTTP<->HTTPS. Manda sobre el puerto, y a proposito: con
 *    TLS en 8090 hay que escribir el puerto a mano, y HTTP en ese mismo puerto
 *    contesta "Client sent an HTTP request to an HTTPS server". Asi que va al
 *    estandar (443 o 80) en el mismo reinicio y el puerto escrito se descarta.
 *  - `cert`: cambia solo el certificado. Reinicia, pero **no mueve el puerto**
 *    ni la URL. Antes caia en la misma rama que `scheme` porque compartian el
 *    `if`, asi que cambiar de certificado podia mover el panel al 443 sin
 *    decirlo; la rama que lo hacia bien estaba escrita y era inalcanzable.
 *  - `port`: solo el puerto. Reinicia y la URL se mueve a ese puerto.
 *  - `none`: no hay nada que aplicar (el TTL de sesion se guarda aparte).
 *
 *  Vive fuera del componente para poder probarla sin React, como lanMask. */
export type PanelPlan =
  | { kind: "scheme"; port: number; discardedPort?: number }
  | { kind: "cert" }
  | { kind: "port"; port: number }
  | { kind: "none" };

export type PanelState = {
  /** Lo que pide el formulario. */
  https: boolean;
  cert: string;
  port: number;
  /** Lo que ya esta aplicado. */
  appliedHttps: boolean;
  appliedCert: string;
  appliedPort: number;
};

/** El puerto estandar de cada esquema. */
export const defaultPort = (https: boolean): number => (https ? 443 : 80);

export function planPanelApply(s: PanelState): PanelPlan {
  const schemeChanged = s.https !== s.appliedHttps;
  // El certificado solo cuenta con HTTPS puesto: en HTTP no se sirve ninguno.
  const certChanged = s.https && s.cert !== s.appliedCert;
  const portChanged = s.port !== s.appliedPort;

  if (schemeChanged) {
    const port = defaultPort(s.https);
    // Se informa de que el puerto escrito se queda fuera para que la tarjeta
    // pueda decirlo en vez de cambiar el numero en silencio (#1378).
    return portChanged && s.port !== port
      ? { kind: "scheme", port, discardedPort: s.port }
      : { kind: "scheme", port };
  }
  // Sin cambio de esquema el puerto manda sobre el certificado solo si ambos
  // cambiaron: mover la puerta es lo que obliga a reconfirmar la sesion.
  if (portChanged) return { kind: "port", port: s.port };
  if (certChanged) return { kind: "cert" };
  return { kind: "none" };
}
