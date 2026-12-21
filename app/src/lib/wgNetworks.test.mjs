import test from "node:test";
import assert from "node:assert/strict";
import { firstInvalidCIDR, isValidCIDR, parseWGNetworks } from "./wgNetworks.ts";

test("parseWGNetworks acepta comas, espacios y saltos de línea", () => {
  assert.deepEqual(parseWGNetworks("192.168.1.0/24, 10.0.0.0/8"), ["192.168.1.0/24", "10.0.0.0/8"]);
  assert.deepEqual(parseWGNetworks("192.168.1.0/24 10.0.0.0/8"), ["192.168.1.0/24", "10.0.0.0/8"]);
  assert.deepEqual(parseWGNetworks("192.168.1.0/24\n10.0.0.0/8\n"), ["192.168.1.0/24", "10.0.0.0/8"]);
});

test("parseWGNetworks descarta vacíos y separadores sueltos", () => {
  assert.deepEqual(parseWGNetworks(""), []);
  assert.deepEqual(parseWGNetworks("   "), []);
  assert.deepEqual(parseWGNetworks(",,"), []);
  assert.deepEqual(parseWGNetworks("192.168.1.0/24,,"), ["192.168.1.0/24"]);
});

test("isValidCIDR acepta IPv4 e IPv6 bien formados", () => {
  assert.equal(isValidCIDR("192.168.1.0/24"), true);
  assert.equal(isValidCIDR("10.0.0.0/8"), true);
  assert.equal(isValidCIDR("0.0.0.0/0"), true);
  assert.equal(isValidCIDR("192.168.1.5/32"), true);
  assert.equal(isValidCIDR("fd00::/64"), true);
});

test("isValidCIDR rechaza lo que el backend rechazaría", () => {
  // Sin prefijo: una dirección suelta no es una red.
  assert.equal(isValidCIDR("192.168.1.0"), false);
  // Prefijo fuera de rango para su familia.
  assert.equal(isValidCIDR("192.168.1.0/33"), false);
  assert.equal(isValidCIDR("fd00::/129"), false);
  // Octetos fuera de rango o incompletos.
  assert.equal(isValidCIDR("192.168.1.256/24"), false);
  assert.equal(isValidCIDR("192.168.1/24"), false);
  // Basura varia.
  assert.equal(isValidCIDR(""), false);
  assert.equal(isValidCIDR("/24"), false);
  assert.equal(isValidCIDR("192.168.1.0/"), false);
  assert.equal(isValidCIDR("192.168.1.0/24/8"), false);
  assert.equal(isValidCIDR("192.168.1.0/abc"), false);
});

test("firstInvalidCIDR señala el primer fallo y nada más", () => {
  assert.equal(firstInvalidCIDR(["192.168.1.0/24", "10.0.0.0/8"]), undefined);
  assert.equal(firstInvalidCIDR([]), undefined);
  assert.equal(firstInvalidCIDR(["192.168.1.0/24", "nope", "tampoco"]), "nope");
});
