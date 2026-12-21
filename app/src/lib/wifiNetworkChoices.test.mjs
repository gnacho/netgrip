import test from "node:test";
import assert from "node:assert/strict";
import { bandKey, encryptionChoice, groupBySSID } from "./wifiNetworkChoices.ts";

const iface = (over) => ({
  section: "wifinet0", radio: "radio0", ifname: "phy0-ap0", band: "2g", ssid: "Casa",
  encryption: "sae-mixed", has_key: true, hidden: false, mac: "", bssid: "", disabled: false,
  clients: [], ...over,
});

test("una red emitida en dos radios es una sola opción", () => {
  // The apply path selects by SSID, so offering it twice would let the user
  // think they are propagating only one band (#1435).
  const out = groupBySSID([
    iface({ section: "wifinet0", radio: "radio0", band: "2g", channel: "6" }),
    iface({ section: "wifinet1", radio: "radio1", band: "5g", channel: "44" }),
  ]);
  assert.equal(out.length, 1);
  assert.equal(out[0].ssid, "Casa");
  assert.equal(out[0].ifaces.length, 2);
  assert.deepEqual(out[0].ifaces.map((i) => i.channel), ["6", "44"]);
});

test("cada SSID distinto es su propia opción", () => {
  const out = groupBySSID([
    iface({ ssid: "Casa" }),
    iface({ ssid: "Casa-IoT", section: "iot_principal", encryption: "psk2" }),
  ]);
  assert.deepEqual(out.map((c) => c.ssid), ["Casa", "Casa-IoT"]);
  assert.equal(out[1].encryption, "psk2");
});

test("las redes activas salen antes que las desactivadas", () => {
  const out = groupBySSID([
    iface({ ssid: "Apagada", disabled: true }),
    iface({ ssid: "Zeta" }),
  ]);
  assert.deepEqual(out.map((c) => c.ssid), ["Zeta", "Apagada"]);
  assert.equal(out[0].disabled, false);
  assert.equal(out[1].disabled, true);
});

test("una red solo está desactivada si lo están todas sus interfaces", () => {
  const out = groupBySSID([
    iface({ ssid: "Casa", radio: "radio0", disabled: true }),
    iface({ ssid: "Casa", radio: "radio1", disabled: false }),
  ]);
  assert.equal(out.length, 1);
  assert.equal(out[0].disabled, false);
});

test("una interfaz sin SSID no es una red que nadie pueda elegir", () => {
  assert.deepEqual(groupBySSID([iface({ ssid: "" })]), []);
});

test("la banda se traduce por clave y nunca se inventa", () => {
  assert.equal(bandKey("2g"), "2g");
  assert.equal(bandKey("2.4"), "2g");
  assert.equal(bandKey("5g"), "5g");
  assert.equal(bandKey("6"), "6g");
  assert.equal(bandKey(""), undefined);
  assert.equal(bandKey("60g"), undefined);
});

test("un cifrado que el formulario no ofrece no preselecciona nada", () => {
  assert.equal(encryptionChoice("sae-mixed"), "sae-mixed");
  assert.equal(encryptionChoice("sae"), "sae");
  assert.equal(encryptionChoice("psk2+ccmp"), "psk2");
  assert.equal(encryptionChoice("none"), "none");
  assert.equal(encryptionChoice(""), "none");
  // WEP and plain WPA are not in the select: leaving the current choice
  // alone beats rewriting the network with a mode nobody picked.
  assert.equal(encryptionChoice("wep"), undefined);
  assert.equal(encryptionChoice("psk"), undefined);
});
