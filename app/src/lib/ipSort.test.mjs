import test from "node:test";
import assert from "node:assert/strict";
import { compareIP } from "./ipSort.ts";

const sortIps = (list) => [...list].sort(compareIP);

test("IPv4 ordena por octetos, no por texto", () => {
  assert.deepEqual(
    sortIps(["192.168.1.100", "192.168.1.9", "192.168.1.20", "10.0.0.5"]),
    ["10.0.0.5", "192.168.1.9", "192.168.1.20", "192.168.1.100"],
  );
});

test("IPv4 cruza la frontera de subred", () => {
  assert.deepEqual(sortIps(["192.168.2.1", "192.168.10.1", "192.168.1.254"]),
    ["192.168.1.254", "192.168.2.1", "192.168.10.1"]);
});

test("IPv6 ordena por grupos de 16 bits", () => {
  assert.deepEqual(sortIps(["fe80::10", "fe80::2", "fe80::1"]), ["fe80::1", "fe80::2", "fe80::10"]);
});

test("IPv6 comprimido equivale a su forma completa", () => {
  assert.equal(compareIP("fd00:0:0:0:0:0:0:1", "fd00::1"), 0);
});

test("IPv4 antes que IPv6", () => {
  assert.deepEqual(sortIps(["::1", "192.168.1.1", "fe80::1"]), ["192.168.1.1", "::1", "fe80::1"]);
});

test("IPv4 embebida en IPv6 se parsea", () => {
  assert.deepEqual(sortIps(["::ffff:192.168.1.20", "::ffff:192.168.1.5"]),
    ["::ffff:192.168.1.5", "::ffff:192.168.1.20"]);
});

test("sin dirección va al final", () => {
  assert.deepEqual(sortIps(["", "192.168.1.9", "", "192.168.1.100"]),
    ["192.168.1.9", "192.168.1.100", "", ""]);
});

test("comparaciones inconsistentes no rompen", () => {
  assert.deepEqual(sortIps(["192.168.1.300", "0.0.0.0"]), ["0.0.0.0", "192.168.1.300"]);
  assert.equal(compareIP("no es una ip", "tampoco"), 0);
});
