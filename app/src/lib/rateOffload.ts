import type { RateProbe } from "../types";

/**
 * Si la tarjeta de banda ancha por boca debe avisar de que el límite no se
 * cumple por culpa de la aceleración por hardware.
 *
 * Hacen falta las dos cosas: que esté pedida en la config y que el chip esté
 * reenviando flujos por su cuenta de verdad. El valor de la config por sí
 * solo no prueba nada, porque `flow_offloading_hw` es un no-op en los
 * targets sin offload de hardware, y ahí el aviso mandaba desactivarla (y
 * perder rendimiento de enrutado) a cambio de nada (#1563). Con el offload
 * por software el límite se cumple, medido (#1047).
 */
export function warnsHardwareOffload(
  probe: Pick<RateProbe, "offload_hw" | "hw_offload_flows">,
): boolean {
  return probe.offload_hw === true && probe.hw_offload_flows === true;
}
