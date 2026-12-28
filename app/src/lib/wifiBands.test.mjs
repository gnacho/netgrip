import test from "node:test";
import assert from "node:assert/strict";
import en from "../locales/en.ts";
import { bandLabelKey } from "./wifiBands.ts";

const label = (key) => key.split(".").reduce((node, part) => node?.[part], en);

test("a 6 GHz band is not labelled as 2.4 GHz", () => {
  assert.equal(label(bandLabelKey("6g")), "6 GHz");
  assert.equal(label(bandLabelKey("2g")), "2.4 GHz");
  assert.equal(label(bandLabelKey("5g")), "5 GHz");
  assert.equal(label(bandLabelKey("60g")), "60 GHz");
});

test("a missing band falls back to 2.4 GHz as before", () => {
  assert.equal(bandLabelKey(""), "wifi.band24");
});
