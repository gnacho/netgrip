/* global URL */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const panel = readFileSync(new URL("./CaptivePortalPanel.tsx", import.meta.url), "utf8");

// The stored code and page are write-only: once removed the panel cannot bring
// them back, so the button only asks and the dialog is what removes (#1832).
for (const [name, label, handler] of [
  ["access code", "codeRemove", "removeCode"],
  ["custom page", "customRemove", "removePage"],
]) {
  test(`removing the ${name} asks for confirmation first`, () => {
    const button = panel.match(new RegExp(`<Button\\b[^\\n]*>\\s*\\{t\\("captiveportal\\.${label}"\\)\\}`))?.[0];
    assert.ok(button, `no button labelled captiveportal.${label}`);
    assert.ok(!button.includes(handler), `the button calls ${handler} on the first click`);

    const dialog = panel.split("<ConfirmDialog").slice(1).map((s) => s.split("/>")[0])
      .find((s) => s.includes(handler));
    assert.ok(dialog, `no ConfirmDialog calls ${handler}`);
    assert.ok(dialog.includes(`t("captiveportal.${label}Consequence")`), "the dialog does not explain the consequence");

    const opener = button.match(/onClick=\{\(\) => (\w+)\(true\)\}/)?.[1];
    assert.ok(opener, "the button does not open a dialog");
    assert.ok(dialog.includes(`onClose={() => ${opener}(false)}`), "the button opens a different dialog");
    assert.equal(panel.split(`${handler}()`).length - 1, 1, `${handler} is called outside the dialog`);
  });
}
