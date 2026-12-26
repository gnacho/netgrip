import test from "node:test";
import assert from "node:assert/strict";
import { warnsHardwareOffload } from "./rateOffload.ts";

test("el chip reenviando flujos por su cuenta: se avisa", () => {
  assert.equal(warnsHardwareOffload({ offload_hw: true, hw_offload_flows: true }), true);
});

test("config pedida pero el chip no ofrece nada: no se avisa (#1563)", () => {
  // Caso medido en ipq807x: flow_offloading_hw='1' con cero entradas
  // [HW_OFFLOAD] en conntrack y el límite cumpliéndose. Avisar aquí mandaba
  // desactivar la aceleración a cambio de nada.
  assert.equal(warnsHardwareOffload({ offload_hw: true, hw_offload_flows: false }), false);
});

test("aceleración apagada: no se avisa aunque conntrack traiga la marca", () => {
  assert.equal(warnsHardwareOffload({ offload_hw: false, hw_offload_flows: true }), false);
});

test("un panel viejo que no manda los campos no avisa", () => {
  assert.equal(warnsHardwareOffload({}), false);
  assert.equal(warnsHardwareOffload({ offload_hw: undefined, hw_offload_flows: undefined }), false);
});
