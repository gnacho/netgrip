// The button in the client editor clears the device type and nothing else: the
// name lives in the DHCP reservation and an empty name is ignored (#1799). Its
// label has to say so in every language, with the word the type field uses.
import test from "node:test";
import assert from "node:assert/strict";
import { catalogs } from "./shared.mjs";

const TYPE_WORD = {
  bn: "ধরন",
  de: "typ",
  en: "type",
  es: "tipo",
  fr: "type",
  hi: "प्रकार",
  id: "jenis",
  it: "tipo",
  ja: "種類",
  ko: "종류",
  pt: "tipo",
  ru: "тип",
  tr: "tür",
  vi: "loại",
  zh: "类型",
};

test("the button that clears the device type names the type in every language", async () => {
  const problems = [];
  for (const [lang, tree] of await catalogs()) {
    const word = TYPE_WORD[lang];
    if (!word) {
      problems.push(`${lang}: add its word for "type" to TYPE_WORD`);
      continue;
    }
    for (const key of ["typeLabel", "resetMeta"]) {
      const label = tree.clients[key];
      if (!label.toLowerCase().includes(word)) problems.push(`${lang}: clients.${key} is "${label}"`);
    }
  }
  assert.deepEqual(problems, [], problems.join("\n"));
});
