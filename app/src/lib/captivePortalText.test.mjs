// The portal title and message cannot carry what the UCI writer refuses
// (reBadChars: ; newline CR backtick), and the card has to know it before
// sending (#1679).
import test from "node:test";
import assert from "node:assert/strict";
import { portalTextBad } from "./captivePortalText.ts";

for (const text of ["Hola; adiós", "dos\nlíneas", "dos\rlíneas", "`codigo`", "fin;"]) {
  test(`refuses ${JSON.stringify(text)}`, () => {
    assert.equal(portalTextBad(text), true);
  });
}

for (const text of ["", "Bienvenidos a Casa García", "Wifi para visitas, gratis", "50% de descuento (hoy)", "a-b_c"]) {
  test(`accepts ${JSON.stringify(text)}`, () => {
    assert.equal(portalTextBad(text), false);
  });
}
