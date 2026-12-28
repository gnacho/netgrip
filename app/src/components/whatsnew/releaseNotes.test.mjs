// A What's new card is only complete when its title and body exist in every
// catalog (#1874). The parity test catches missing keys only after the card
// has been declared in en.ts; this test speaks in card ids, which is what a
// contributor adding a card has in front of them.
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { catalogs } from "../../locales/shared.mjs";
import { vite } from "../mountHarness.mjs";

const { RELEASE_NOTES } = await vite.ssrLoadModule("/src/components/whatsnew/releaseNotes.tsx");
after(() => vite.close());

const trees = await catalogs();
const ids = RELEASE_NOTES.map((note) => note.id);

test("the release notes list is not empty and has unique ids", () => {
  assert.ok(ids.length > 0);
  assert.equal(new Set(ids).size, ids.length);
});

test("every release note has a title and a body in every catalog", () => {
  const missing = [];
  for (const [lang, tree] of trees) {
    const notes = tree.whatsNew?.notes ?? {};
    for (const id of ids) {
      const note = notes[id];
      if (typeof note?.title !== "string" || note.title.trim() === "") {
        missing.push(`${lang}: whatsNew.notes.${id}.title`);
      }
      if (typeof note?.body !== "string" || note.body.trim() === "") {
        missing.push(`${lang}: whatsNew.notes.${id}.body`);
      }
    }
  }
  assert.deepEqual(
    missing,
    [],
    `${missing.length} card text(s) missing:\n${missing.join("\n")}`,
  );
});

test("every whatsNew.notes key belongs to a release note card", () => {
  const known = new Set(ids);
  const extra = [];
  for (const [lang, tree] of trees) {
    for (const id of Object.keys(tree.whatsNew?.notes ?? {})) {
      if (!known.has(id)) extra.push(`${lang}: whatsNew.notes.${id}`);
    }
  }
  assert.deepEqual(
    extra,
    [],
    `${extra.length} key(s) without a card:\n${extra.join("\n")}`,
  );
});
