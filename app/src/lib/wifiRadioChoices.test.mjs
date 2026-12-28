import test from "node:test";
import assert from "node:assert/strict";
import en from "../locales/en.ts";
import { radioChoices } from "./wifiRadioChoices.ts";

const label = (key) => key.split(".").reduce((node, part) => node?.[part], en);

test("a 6 GHz radio is offered 6 GHz channels and widths", () => {
  const c = radioChoices("6g");
  assert.equal(c.channels[0], "auto");
  const numbers = c.channels.slice(1).map(Number);
  // 6 GHz numbers its 20 MHz channels 1, 5, 9 ... 233.
  assert.equal(numbers.length, 59);
  for (const n of numbers) {
    assert.ok(n >= 1 && n <= 233 && (n - 1) % 4 === 0, `channel ${n} is not a 6 GHz channel`);
  }
  assert.ok(numbers.includes(37) && numbers.includes(233));
  // HT and VHT do not exist in 6 GHz.
  assert.deepEqual(c.htmodes, ["HE20", "HE40", "HE80", "HE160"]);
  assert.equal(c.defaultHtmode, "HE80");
  assert.equal(label(c.bandLabel), "6 GHz");
});

test("the 2.4 and 5 GHz lists are what they were", () => {
  assert.deepEqual(radioChoices("2g"), {
    channels: ["auto", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"],
    htmodes: ["HT20", "HT40", "HE20", "HE40"],
    defaultHtmode: "HE20",
    bandLabel: "wifi.band24",
  });
  assert.deepEqual(radioChoices("5g"), {
    channels: ["auto", "36", "40", "44", "48", "52", "56", "60", "64", "100", "104", "108", "112", "116",
      "120", "124", "128", "132", "136", "140", "144", "149", "153", "157", "161", "165"],
    htmodes: ["VHT20", "VHT40", "VHT80", "VHT160", "HE20", "HE40", "HE80", "HE160"],
    defaultHtmode: "HE80",
    bandLabel: "wifi.band5",
  });
  assert.equal(label("wifi.band24"), "2.4 GHz");
  assert.equal(label("wifi.band5"), "5 GHz");
});

test("a radio that reports no band keeps the lists it always got", () => {
  assert.deepEqual(radioChoices(""), radioChoices("2g"));
});

test("a 60 GHz radio is not offered the 2.4 GHz lists", () => {
  const c = radioChoices("60g");
  assert.deepEqual(c.channels, []);
  assert.deepEqual(c.htmodes, []);
  assert.equal(c.defaultHtmode, "");
  assert.equal(label(c.bandLabel), "60 GHz");
});

test("no list offers a Wi-Fi 7 mode", () => {
  for (const band of ["2g", "5g", "6g", ""]) {
    for (const mode of radioChoices(band).htmodes) {
      assert.ok(!mode.startsWith("EHT"), `${band || "no band"} offers ${mode}`);
    }
  }
});
