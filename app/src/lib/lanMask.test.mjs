import test from "node:test";
import assert from "node:assert/strict";
import { maskPrefix } from "./lanMask.ts";

test("maskPrefix convierte las máscaras contiguas habituales", () => {
  assert.equal(maskPrefix("255.255.255.0"), "/24");
  assert.equal(maskPrefix("255.255.0.0"), "/16");
  assert.equal(maskPrefix("255.0.0.0"), "/8");
  assert.equal(maskPrefix("255.255.255.252"), "/30");
  assert.equal(maskPrefix("255.255.255.255"), "/32");
  assert.equal(maskPrefix("0.0.0.0"), "/0");
});

test("maskPrefix rechaza lo que no es una máscara contigua", () => {
  assert.equal(maskPrefix("255.0.255.0"), "");
  assert.equal(maskPrefix("255.255.255"), "");
  assert.equal(maskPrefix("hola"), "");
  assert.equal(maskPrefix("256.0.0.0"), "");
});
