// Headless browser check of the panel over the QEMU instance (#1159).
//
// The Go tests and the smoke install never drive a page: a broken form, a
// missing button or an uncaught exception ships unnoticed. This does three
// things against a real booted router and fails on any of them breaking:
//
//   1. the login accepts the injected password and the shell renders,
//   2. the LAN card refuses an invalid address, with a visible message and
//      without sending the change,
//   3. no page throws and no console error appears while doing it.
//
// Network status noise ("Failed to load resource") is ignored: on a fresh
// router many optional probes answer 404/500 and the browser logs every one.
// Uncaught exceptions are always fatal.
//
// Usage: node ci/e2e/panel.mjs --url http://127.0.0.1:PORT --password SECRET

import { chromium } from "playwright";

function arg(name, fallback) {
  const i = process.argv.indexOf(`--${name}`);
  return i >= 0 && process.argv[i + 1] ? process.argv[i + 1] : fallback;
}

const url = arg("url", "http://127.0.0.1:8090").replace(/\/$/, "");
const password = arg("password", "");
const budgetMs = Number(arg("budget-ms", "120000"));

const failures = [];
const pageErrors = [];
const fail = (msg) => {
  failures.push(msg);
  console.log(`e2e: FAIL: ${msg}`);
};
const pass = (msg) => console.log(`e2e: ok: ${msg}`);

const browser = await chromium.launch();
const context = await browser.newContext({ locale: "en-US" });
// The panel picks the language from localStorage; pinning it makes the copy
// this script asserts on deterministic.
await context.addInitScript(() => localStorage.setItem("netgrip-lang", "en"));
const page = await context.newPage();
page.on("pageerror", (e) => pageErrors.push(e.message));
page.on("console", (m) => {
  if (m.type() !== "error") return;
  const text = m.text();
  if (text.startsWith("Failed to load resource")) return;
  pageErrors.push(text);
});

const deadline = Date.now() + budgetMs;
const left = () => Math.max(1000, deadline - Date.now());

try {
  // 1. Login.
  await page.goto(url, { waitUntil: "domcontentloaded", timeout: 30000 });
  const field = page.locator('input[type="password"]');
  await field.waitFor({ state: "visible", timeout: left() });
  if (!password) throw new Error("no password given");
  await field.fill(password);
  await page.locator('form button[type="submit"]').first().click();
  // A fresh router opens the first-run wizard before the shell. ci/smoke.py
  // marks it as done; if that flag is ever missing, the skip link is the
  // documented bypass and the suite keeps testing what it was written for.
  const skip = page.getByText("I know my way, take me to the panel", { exact: true });
  await Promise.race([
    page.locator("nav[aria-label]").first().waitFor({ state: "visible", timeout: left() }),
    skip.waitFor({ state: "visible", timeout: left() }).then(() => skip.click()).catch(() => {}),
  ]);
  await page.locator("nav[aria-label]").first().waitFor({ state: "visible", timeout: left() });
  // The shell replaces the login form. Which overview layout renders depends
  // on the role the probe detects (router, AP, switch), so the check accepts
  // any of the three known anchors instead of assuming router.
  await page.locator("nav[aria-label]").first().waitFor({ state: "visible", timeout: left() });
  await Promise.any([
    page.getByText("Device resources", { exact: true }).waitFor({ timeout: left() }),
    page.getByText("Access point mode", { exact: true }).waitFor({ timeout: left() }),
    page.getByText("Down", { exact: true }).waitFor({ timeout: left() }),
  ]);
  pass("login accepted, Overview rendered");

  // 2. LAN: an invalid address is refused before anything is applied.
  let lanPosts = 0;
  page.on("request", (r) => {
    if (r.method() === "POST" && /\/api\/lan(\/|$)/.test(r.url())) lanPosts++;
  });
  // The shell reads the route when it mounts; changing the hash afterwards
  // does not navigate. Loading the deep link is how a user opens it from a
  // bookmark, and it exercises the same route parsing.
  await page.goto(`${url}/#/lan`, { waitUntil: "domcontentloaded", timeout: 30000 });
  await page.getByText("Your home addresses", { exact: true }).waitFor({ timeout: left() });
  const pencil = page.locator('button[aria-label^="Change the"]').first();
  await pencil.waitFor({ state: "visible", timeout: left() });
  await pencil.click();
  const ipInput = page.locator('input[inputmode="decimal"]').first();
  await ipInput.waitFor({ state: "visible", timeout: left() });
  await ipInput.fill("999.1.1.1");
  await page.getByText("That doesn't look like a valid address").waitFor({ timeout: left() });
  const save = page.getByRole("button", { name: /^Save/ }).first();
  if (!(await save.isDisabled())) {
    fail("the Save button is enabled with an invalid address");
  } else {
    pass("invalid address refused with a message and Save disabled");
  }
  if (lanPosts > 0) fail(`an invalid address still sent ${lanPosts} POST to /api/lan`);
  else pass("nothing was sent to the server");

  // 3. Console and uncaught exceptions across both pages.
  if (pageErrors.length > 0) {
    for (const e of pageErrors.slice(0, 5)) fail(`page error: ${e}`);
  } else {
    pass("no console errors or uncaught exceptions");
  }
} catch (err) {
  fail(`aborted: ${err.message}`);
} finally {
  await browser.close();
}

if (failures.length > 0) {
  console.log(`e2e: ${failures.length} failure(s)`);
  process.exit(1);
}
console.log("e2e: OK: login, Overview, LAN validation, no console errors");
