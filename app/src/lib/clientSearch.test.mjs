import test from "node:test";
import assert from "node:assert/strict";
import { clientMatchesQuery, macDigits } from "./clientSearch.ts";

const nas = { name: "Synology", mac: "e4:ae:e4:e5:69:76", ip: "192.168.1.20", device_type: "nas" };

test("la MAC encaja sin separadores (el caso de #1463)", () => {
  assert.equal(clientMatchesQuery(nas, "e4aee4e56976"), true);
});

test("la MAC encaja con guiones, puntos, mayúsculas o un trozo", () => {
  for (const q of ["E4-AE-E4-E5-69-76", "e4ae.e4e5.6976", "E4:AE:E4", "e56976", "  e4aee4  "]) {
    assert.equal(clientMatchesQuery(nas, q), true, q);
  }
});

test("la forma con dos puntos sigue encajando como antes", () => {
  assert.equal(clientMatchesQuery(nas, "e4:ae:e4:e5:69:76"), true);
});

test("nombre, IP y tipo siguen encajando", () => {
  assert.equal(clientMatchesQuery(nas, "synol"), true);
  assert.equal(clientMatchesQuery(nas, "192.168.1.20"), true);
  assert.equal(clientMatchesQuery(nas, "nas"), true);
});

test("una MAC distinta no encaja", () => {
  assert.equal(clientMatchesQuery(nas, "e4aee4e56977"), false);
  assert.equal(clientMatchesQuery(nas, "aa-bb-cc"), false);
});

test("un trozo de IP no se confunde con dígitos de una MAC", () => {
  // Sin la guarda, "192.168" perdería los puntos y encajaría con esta MAC.
  const tricky = { name: "x", mac: "00:19:21:68:00:01", ip: "10.0.0.5" };
  assert.equal(clientMatchesQuery(tricky, "192.168"), false);
});

test("un texto que no es hexadecimal no encaja por la MAC", () => {
  assert.equal(clientMatchesQuery(nas, "zz"), false);
});

test("una búsqueda vacía lo deja pasar todo", () => {
  assert.equal(clientMatchesQuery(nas, "   "), true);
});

test("macDigits quita separadores y mayúsculas", () => {
  assert.equal(macDigits("E4-AE:e4.E5 69"), "e4aee4e569");
});

test("el tipo encaja por su etiqueta traducida, no solo por la clave (#1472)", () => {
  assert.equal(clientMatchesQuery(nas, "almacen", "Almacenamiento"), true);
  assert.equal(clientMatchesQuery(nas, "ALMACEN", "Almacenamiento"), true);
  assert.equal(clientMatchesQuery(nas, "nas", "Almacenamiento"), true);
  assert.equal(clientMatchesQuery(nas, "impresora", "Almacenamiento"), false);
});

test("sin etiqueta se comporta como antes", () => {
  assert.equal(clientMatchesQuery(nas, "almacen"), false);
});

test("la red y el SSID también encajan", () => {
  const plug = { name: "plug", mac: "aa:bb:cc:dd:ee:ff", network: "iot", ssid: "Casa-Things" };
  for (const q of ["iot", "IoT", "things"]) assert.equal(clientMatchesQuery(plug, q), true, q);
  assert.equal(clientMatchesQuery(plug, "guest"), false);
});
