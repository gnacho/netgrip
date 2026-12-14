import test from "node:test";
import assert from "node:assert/strict";
import {
  prettifyOption,
  uciChangeCategoryKey,
  uciChangeFieldKey,
} from "./uciChangeLabels.ts";

test("uciChangeCategoryKey maps known config/section_type pairs", () => {
  assert.equal(uciChangeCategoryKey("wireless", "wifi-iface"), "uciChanges.category.wifiNetwork");
  assert.equal(uciChangeCategoryKey("firewall", "redirect"), "uciChanges.category.portForward");
  assert.equal(uciChangeCategoryKey("dhcp", "host"), "uciChanges.category.dhcpReservation");
  assert.equal(uciChangeCategoryKey("network", "interface"), "uciChanges.category.networkInterface");
});

test("uciChangeCategoryKey returns undefined for an unmapped or missing section_type", () => {
  assert.equal(uciChangeCategoryKey("network", undefined), undefined);
  assert.equal(uciChangeCategoryKey("network", "some-new-type-nobody-mapped-yet"), undefined);
  assert.equal(uciChangeCategoryKey("a-config-nobody-mapped", "interface"), undefined);
});

test("uciChangeFieldKey maps the common options", () => {
  assert.equal(uciChangeFieldKey("ipaddr"), "uciChanges.field.ipAddress");
  assert.equal(uciChangeFieldKey("ssid"), "uciChanges.field.ssid");
  assert.equal(uciChangeFieldKey("dest_port"), "uciChanges.field.destPort");
});

test("uciChangeFieldKey returns undefined for an unmapped or missing option", () => {
  assert.equal(uciChangeFieldKey(undefined), undefined);
  assert.equal(uciChangeFieldKey("some_option_nobody_mapped"), undefined);
});

test("prettifyOption turns snake_case into a readable fallback", () => {
  assert.equal(prettifyOption("dest_port"), "Dest port");
  assert.equal(prettifyOption("ipaddr"), "Ipaddr");
  assert.equal(prettifyOption(""), "");
});
