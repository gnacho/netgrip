import test from "node:test";
import assert from "node:assert/strict";
import { defaultPort, planPanelApply } from "./panelApply.ts";

/** Estado de partida: panel en HTTP, puerto 8090, certificado propio. */
const base = {
  https: false,
  cert: "panel",
  port: 8090,
  appliedHttps: false,
  appliedCert: "panel",
  appliedPort: 8090,
};

test("nothing changed is nothing to apply", () => {
  assert.deepEqual(planPanelApply(base), { kind: "none" });
});

test("the scheme takes the port to its standard one", () => {
  assert.deepEqual(planPanelApply({ ...base, https: true, port: 443 }), { kind: "scheme", port: 443 });
  assert.deepEqual(
    planPanelApply({ ...base, https: false, appliedHttps: true, appliedPort: 443, port: 80 }),
    { kind: "scheme", port: 80 },
  );
});

test("a typed port is reported as discarded, not swallowed", () => {
  // #1378: escribir 8443 y mover el interruptor de HTTPS en el mismo guardado
  // dejaba el panel en 443 y el campo en 443, sin decir nada.
  assert.deepEqual(planPanelApply({ ...base, https: true, port: 8443 }), {
    kind: "scheme",
    port: 443,
    discardedPort: 8443,
  });
});

test("the standard port typed by hand is not a discard", () => {
  // Escribir 443 a mano y encender HTTPS pide lo mismo que el interruptor:
  // no hay nada que avisar.
  assert.deepEqual(planPanelApply({ ...base, https: true, port: 443 }), { kind: "scheme", port: 443 });
});

test("the certificate alone restarts without moving the port", () => {
  // La rama que hacia esto estaba escrita en el componente y era
  // inalcanzable: certChanged compartia el if con schemeChanged, asi que
  // cambiar de certificado forzaba el puerto estandar.
  const serving = { ...base, https: true, appliedHttps: true, port: 8443, appliedPort: 8443 };
  assert.deepEqual(planPanelApply({ ...serving, cert: "router" }), { kind: "cert" });
});

test("a certificate change is ignored while the panel is plain HTTP", () => {
  // En HTTP no se sirve certificado alguno, asi que elegir otro no aplica nada.
  assert.deepEqual(planPanelApply({ ...base, cert: "router" }), { kind: "none" });
});

test("the port alone moves the door", () => {
  assert.deepEqual(planPanelApply({ ...base, port: 8091 }), { kind: "port", port: 8091 });
});

test("defaultPort is the pair the scheme forces", () => {
  assert.equal(defaultPort(true), 443);
  assert.equal(defaultPort(false), 80);
});
