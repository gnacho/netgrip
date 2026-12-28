# Contributing

NetGrip runs on the router: a Go backend reading `/proc`, `/sys`, ubus and
UCI, and a React frontend. If you have an OpenWrt device and have hit a rough
edge, that is the most valuable contribution there is - the best fixes in this
repo started as "on my board this page is empty".

## Reporting bugs

One issue per bug, with the shape of the problem rather than the diagnosis:

- What the panel showed, what you expected, what the router actually has
  (a stripped `uci show <pkg>` or ubus dump is worth more than a paragraph).
- Board, OpenWrt version and how NetGrip is installed (release binary,
  package, manual build).

## Development

```bash
# Backend (needs Go)
go build ./...
go test ./...

# Frontend (builds into internal/server/dist, embedded into the binary)
cd app
npm ci
npm run build
```

### Working against a lab device

Bench routers sit on one switch and their addresses come from DHCP, so the
box answering an address today may not be the one that answered it last week.
Before a script or a manual session sends a `sysupgrade`, a `uci commit` or a
reboot to a device, identify it:

```bash
ci/bench-check.sh <alias>
```

It reads `ci/bench-devices.conf` (one pipe-separated row per device: alias,
address, SSH host key fingerprint, model, target, interface), then checks, all
read only, that the route goes out the expected interface, that the SSH host
key matches the recorded fingerprint, and that the device reports the expected
model and target. A mismatch is a refusal with both values, not a warning. A
device missing from the inventory is refused too: an empty field skips a check,
a wrong one fails it.

Record the host key while you know which device it is:
`ssh-keyscan -t ed25519 <address> | ssh-keygen -lf - -E sha256`.

## Ground rules for code

- **Reads are cheap, forks are not.** The panel is polled every few seconds
  on hardware with four cores. Prefer one parse of a whole config over a
  fork per option, and `/proc` or `/sys` over any subprocess.
- **A missing tool is an empty state, not an error.** Routers differ; a
  feature that does not apply must disappear quietly, not fail red.
- **Writes go through the executor** as declarative ops with a snapshot, a
  health check and a rollback. Never shell out a config change directly.
- **Honest fallbacks.** Resolve names from live state (the bridge the LAN
  sits on, the uplink that carries traffic) instead of hardcoding `br-lan`
  or `wan`; fall back to the conventional name only when nothing resolves.
- Parsers are pure functions with fixtures from real router output. Tests
  run without a router.

## Commits and pull requests

- Conventional commits (`feat:`, `fix:`, `refactor:`...), one logical change
  per commit, subject in imperative mood, in English.
- Code and comments are in English; user-facing strings live in every
  language: a new key in `app/src/locales/en.ts` needs its entry in the other
  fourteen catalogs, and `npm run test` fails by name until it has them.
- PRs target `main` and merge as squash.
- Reproducible before/after beats a long description: if you measured
  something (CPU, latency, a failing check), include the number.
- No AI co-author trailers. History is attributable to people: CI rejects
  any commit carrying a `Co-Authored-By:` trailer from an AI assistant, and
  merge bodies are written clean.

## Translations

The panel speaks fifteen languages: English, German, Spanish, French,
Indonesian, Italian, Portuguese (European), Turkish, Vietnamese, Russian,
Chinese, Japanese, Korean, Hindi and Bengali. Each one is a
module in `app/src/locales/` and only the active one is downloaded, so there
is no fallback to another language: a key missing from the catalog in use is
rendered as the raw key, in front of a user.

That is why the key sets are a gate and not a guideline. `npm run test` runs
`src/locales/parity.test.mjs`, which fails with the exact key and language
when a catalog drifts from `en.ts`, plus `plurals.test.mjs`, which asks each
language for the plural forms its own grammar needs: three in Russian, two in
the European ones and in Hindi, Bengali and Turkish, one in Chinese, Japanese,
Korean, Indonesian and Vietnamese. `Intl.PluralRules` decides that, not
English.

`translated.test.mjs` is the other half: it fails when a catalog is still
mostly English. A catalog copied from `en.ts` as a placeholder passes every
other gate, because its keys are perfect, and ships English text to somebody
who chose another language.

**Adding a string:** write it in `en.ts` and in the other fourteen. If you do not
speak one of them, say so in the PR rather than leaving the key out; a
machine-translated string that reads badly is fixable, a missing key is a
visible bug.

**What's new cards:** a new card in
`app/src/components/whatsnew/releaseNotes.tsx` is only complete when its
`title` and its `body` are present under `whatsNew.notes.<id>` in all fifteen
catalogs. `releaseNotes.test.mjs` fails naming the card id and the language
until they are.

**Length is part of the translation.** `inline.test.mjs` caps at 220
characters the strings that sit next to a control, because prose glued to a
switch breaks the card. German and French run 15-30% longer than English, so a
sentence that fits in `en.ts` at 215 does not fit once translated: tighten the
wording instead of raising the cap. Anything longer than that belongs in a
`HelpTip`.

**Adding a language:** add it to `app/src/locales/langs.ts` (the one list
there is: the type, the switchers, the pre-paint script and the bundle budget
all read it), drop the catalog next to the others as `<code>.ts`, and add its
static `import()` to the map in `app/src/i18n.ts`. The tests will tell you
what is missing.

Conventions that are not obvious from the files: `pt` is European
Portuguese - "ecrã", "ficheiro", "telemóvel" - and formats as `pt-PT`.
Register follows what each language expects in a device panel: informal in
German, Italian and Portuguese, `vous` in French, lowercase `вы` in Russian,
plain polite forms in Chinese, Japanese and Korean, `आप` in Hindi, `আপনি` in
Bengali, `Anda` in Indonesian, the `siz` imperative in Turkish and `bạn` in
Vietnamese.

`{{machine}}` is the one to watch when adding a language. It interpolates a
device noun - router, access point, switch, device - so a sentence carrying it
has to read correctly with all four. That rules out agreement with it: no
adjective whose gender depends on the noun (#1633), and in Turkish no case
suffix glued to the placeholder, since vowel harmony differs between
`router'a` and `switch'e`. Product names, protocol
names, UCI paths and anything inside backticks stay in English.

## License

AGPL-3.0-only. See [LICENSE](LICENSE). Contributions are accepted under the
same terms.
