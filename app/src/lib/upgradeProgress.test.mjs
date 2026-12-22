import test from "node:test";
import assert from "node:assert/strict";
import es from "../locales/es.ts";
import en from "../locales/en.ts";
import { isDeclared } from "../locales/shared.mjs";
import { upgradeProgressLine, upgradeProgressTiming, formatDuration } from "./upgradeProgress.ts";

/** Un progreso completo al que cada caso cambia solo lo suyo. */
const base = {
  phase: "queued",
  queue_ahead: 7,
  builder_status: "",
  total_seconds: 24,
  queue_seconds: 24,
  build_seconds: 0,
};

test("la posicion en la cola llega con su recuento", () => {
  const line = upgradeProgressLine({ ...base, queue_ahead: 7 });
  assert.equal(line.key, "update.phaseQueuedAhead");
  assert.equal(line.vars.count, 7);
});

test("sin cabecera de cola se dice solo que esta encolada, no 'cero por delante'", () => {
  // Criterio de aceptacion de #1430: el servidor del ASU no siempre manda
  // x-queue-position. Inventar un 0 seria decirle al usuario que es el
  // siguiente cuando no se sabe.
  const line = upgradeProgressLine({ ...base, queue_ahead: -1 });
  assert.equal(line.key, "update.phaseQueued");
  assert.equal(line.vars.count, undefined);
});

test("cero por delante es una respuesta real: el siguiente de la cola", () => {
  const line = upgradeProgressLine({ ...base, queue_ahead: 0 });
  assert.equal(line.key, "update.phaseQueuedAhead");
  assert.equal(line.vars.count, 0);
});

test("la fase del imagebuilder se muestra tal cual, y si no la hay no se inventa", () => {
  assert.equal(
    upgradeProgressLine({ ...base, phase: "building", builder_status: "setup" }).key,
    "update.phaseBuildingStatus",
  );
  assert.equal(
    upgradeProgressLine({ ...base, phase: "building", builder_status: "setup" }).vars.status,
    "setup",
  );
  assert.equal(upgradeProgressLine({ ...base, phase: "building", builder_status: "" }).key, "update.phaseBuilding");
});

test("cada fase tiene su frase", () => {
  const want = {
    built: "update.phaseBuilt",
    downloaded: "update.phaseDownloaded",
    installing: "update.phaseInstalling",
    "build-failed": "update.phaseBuildFailed",
  };
  for (const [phase, key] of Object.entries(want)) {
    assert.equal(upgradeProgressLine({ ...base, phase }).key, key, phase);
  }
});

test("sin progreso no se dice nada y la tarjeta vuelve al mensaje de siempre", () => {
  // La no-regresion que pide la issue: owut viejo, log aun vacio o una fase
  // que este panel no conoce no pueden producir una frase equivocada.
  assert.equal(upgradeProgressLine(undefined), null);
  assert.equal(upgradeProgressLine(null), null);
  assert.equal(upgradeProgressLine({ ...base, phase: "" }), null);
  assert.equal(upgradeProgressLine({ ...base, phase: "teleporting" }), null);
});

test("el reparto cola/compilacion es lo que distingue 'ocupado' de 'colgado'", () => {
  const line = upgradeProgressTiming({ ...base, total_seconds: 1284, queue_seconds: 1254, build_seconds: 30 });
  assert.equal(line.key, "update.phaseTiming");
  assert.equal(line.vars.total, "21:24");
  assert.equal(line.vars.queue, "20:54");
  assert.equal(line.vars.build, "30 s");
});

test("sin tiempo medido no hay linea de tiempos", () => {
  assert.equal(upgradeProgressTiming({ ...base, total_seconds: 0 }), null);
  assert.equal(upgradeProgressTiming(undefined), null);
});

test("formatDuration no pinta '1284 s' a nadie", () => {
  assert.equal(formatDuration(0), "0 s");
  assert.equal(formatDuration(45), "45 s");
  assert.equal(formatDuration(59), "59 s");
  assert.equal(formatDuration(60), "1:00");
  assert.equal(formatDuration(1284), "21:24");
  // Entradas imposibles no deben producir "NaN s" en pantalla.
  assert.equal(formatDuration(-1), "0 s");
  assert.equal(formatDuration(Number.NaN), "0 s");
});

test("todas las claves que devuelve existen en los dos idiomas", () => {
  // Una clave sin declarar la pinta i18next cruda: "update.phaseQueued" en
  // mitad de la tarjeta. Las plurales se comprueban por su base, que es lo
  // que mira i18next para elegir _one/_other.
  const lines = [
    upgradeProgressLine({ ...base, queue_ahead: -1 }),
    upgradeProgressLine({ ...base, queue_ahead: 3 }),
    upgradeProgressLine({ ...base, phase: "building", builder_status: "setup" }),
    upgradeProgressLine({ ...base, phase: "building", builder_status: "" }),
    upgradeProgressLine({ ...base, phase: "built" }),
    upgradeProgressLine({ ...base, phase: "downloaded" }),
    upgradeProgressLine({ ...base, phase: "installing" }),
    upgradeProgressLine({ ...base, phase: "build-failed" }),
    upgradeProgressTiming(base),
  ];
  for (const line of lines) {
    assert.ok(line, "cada caso debe producir una linea");
    for (const [name, tree] of [["es", es], ["en", en]]) {
      assert.ok(isDeclared(tree, line.key), `${line.key} no esta declarada en ${name}.ts`);
    }
  }
});
