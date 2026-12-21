// Every device type in the catalog has to have a label in both languages and
// an icon. TypeScript already forces the catalog to cover DeviceType, but it
// cannot see the locales: a type added without its `clients.type.*` entry
// compiles, and then the picker renders the raw key as the name of a device
// type, which is what #1313 looked like in the Websites card.
import test from "node:test";
import assert from "node:assert/strict";
import { DEVICE_TYPES, DEVICE_TYPE_KEYS, deviceTypeIcon } from "./catalog.ts";
import es from "../../locales/es.ts";
import en from "../../locales/en.ts";

function labelOf(tree, key) {
  return key.split(".").reduce((node, part) => (node == null ? undefined : node[part]), tree);
}

test("every device type has a label in both languages", () => {
  for (const type of DEVICE_TYPE_KEYS) {
    const { labelKey } = DEVICE_TYPES[type];
    for (const [lang, tree] of [["es", es], ["en", en]]) {
      const label = labelOf(tree, labelKey);
      assert.equal(typeof label, "string", `${type}: ${labelKey} missing in ${lang}`);
      assert.notEqual(label.trim(), "", `${type}: ${labelKey} empty in ${lang}`);
    }
  }
});

test("every device type has an icon", () => {
  for (const type of DEVICE_TYPE_KEYS) {
    assert.ok(DEVICE_TYPES[type].icon, `${type} has no icon`);
    assert.equal(deviceTypeIcon(type), DEVICE_TYPES[type].icon, `${type} resolves to another icon`);
  }
});

// The catalog is also the picker's order, and "other" is the fallback: a type
// listed after it would sit below "Other" in the list.
test("other is the last entry", () => {
  assert.equal(DEVICE_TYPE_KEYS.at(-1), "other");
});

// The three added in #1365, named explicitly so a merge that drops one fails
// here rather than silently shrinking the catalog.
test("solar, intercom and alarm are in the catalog", () => {
  for (const type of ["solar", "intercom", "alarm"]) {
    assert.ok(DEVICE_TYPE_KEYS.includes(type), `${type} missing from the catalog`);
  }
});

// An unknown type falls back instead of throwing: the stored value comes from
// a JSON file on the router, which an older or newer panel may have written.
test("an unknown type falls back to the generic icon", () => {
  assert.equal(deviceTypeIcon("fusion-reactor"), DEVICE_TYPES.other.icon);
  assert.equal(deviceTypeIcon(undefined), DEVICE_TYPES.other.icon);
});
