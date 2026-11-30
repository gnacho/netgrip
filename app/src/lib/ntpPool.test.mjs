import test from "node:test";
import assert from "node:assert/strict";
import { ntpPoolForZone } from "./ntpPool.ts";

test("zonas con país conocido usan el pool del país", () => {
  assert.equal(ntpPoolForZone("Europe/Madrid"), "es.pool.ntp.org");
  assert.equal(ntpPoolForZone("Atlantic/Canary"), "es.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/Lisbon"), "pt.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/Paris"), "fr.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/Berlin"), "de.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/Rome"), "it.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/London"), "uk.pool.ntp.org");
});

test("el resto de Europa cae al pool europeo", () => {
  assert.equal(ntpPoolForZone("Europe/Amsterdam"), "europe.pool.ntp.org");
  assert.equal(ntpPoolForZone("Europe/Warsaw"), "europe.pool.ntp.org");
});

test("América se parte entre norte y sur", () => {
  assert.equal(ntpPoolForZone("America/New_York"), "north-america.pool.ntp.org");
  assert.equal(ntpPoolForZone("America/Mexico_City"), "north-america.pool.ntp.org");
  assert.equal(ntpPoolForZone("America/Sao_Paulo"), "south-america.pool.ntp.org");
  assert.equal(ntpPoolForZone("America/Argentina/Buenos_Aires"), "south-america.pool.ntp.org");
  assert.equal(ntpPoolForZone("America/Santiago"), "south-america.pool.ntp.org");
});

test("Asia, África, Oceanía y Atlántico", () => {
  assert.equal(ntpPoolForZone("Asia/Tokyo"), "asia.pool.ntp.org");
  assert.equal(ntpPoolForZone("Africa/Ceuta"), "africa.pool.ntp.org");
  assert.equal(ntpPoolForZone("Australia/Sydney"), "oceania.pool.ntp.org");
  assert.equal(ntpPoolForZone("Pacific/Auckland"), "oceania.pool.ntp.org");
  assert.equal(ntpPoolForZone("Atlantic/Azores"), "europe.pool.ntp.org");
});

test("sin zona o sin continente no hay propuesta", () => {
  assert.equal(ntpPoolForZone(""), "");
  assert.equal(ntpPoolForZone("UTC"), "");
  assert.equal(ntpPoolForZone("Etc/GMT+3"), "");
  assert.equal(ntpPoolForZone("  "), "");
});

test("ningún servidor de empresa", () => {
  const zones = ["Europe/Madrid", "America/New_York", "Asia/Tokyo", "Pacific/Auckland"];
  for (const zone of zones) {
    const pool = ntpPoolForZone(zone);
    assert.ok(pool.endsWith(".pool.ntp.org"), `${zone} → ${pool}`);
    assert.ok(!/google|cloudflare|windows|apple|amazon|facebook/i.test(pool));
  }
});
