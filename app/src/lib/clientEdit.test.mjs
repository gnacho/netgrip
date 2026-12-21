import test from "node:test";
import assert from "node:assert/strict";
import { reservationChanged } from "./clientEdit.ts";

test("renombrar un cliente sin reserva no llama a reserve", () => {
  // Unreserved client: meta creates the name-only host entry; reserve(false)
  // must not run or it deletes that entry (#1363).
  assert.equal(reservationChanged({ reserved: false, ip: "10.0.0.5" }, false, "10.0.0.5"), false);
});

test("marcar reservar IP sí llama a reserve", () => {
  assert.equal(reservationChanged({ reserved: false, ip: "10.0.0.5" }, true, "10.0.0.5"), true);
});

test("cambiar la IP de una reserva sí llama a reserve", () => {
  assert.equal(reservationChanged({ reserved: true, ip: "10.0.0.5" }, true, "10.0.0.6"), true);
});

test("guardar con la misma reserva e IP no llama a reserve", () => {
  assert.equal(reservationChanged({ reserved: true, ip: "10.0.0.5" }, true, "10.0.0.5"), false);
});

test("desmarcar reservar IP sí llama a reserve", () => {
  assert.equal(reservationChanged({ reserved: true, ip: "10.0.0.5" }, false, "10.0.0.5"), true);
});
