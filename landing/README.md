# NetGrip landing page

Static marketing site served at https://netgrip.cloudless.club. No build step:
plain HTML + CSS + JS.

## Structure

- `index.html` - the whole page: hero with the 38 second promo, why switch,
  features, screenshots, install, Android, community
- `styles.css` - theme (light/dark via `data-theme`), canvas-based look
- `app.js` - ES and EN i18n dictionaries (`data-i18n` attributes in the
  HTML), the language picker (same fifteen languages as the panel: `?lang=`,
  then the saved choice, then the browser, then English), theme toggle, mobile nav, star count, reveal-on-scroll, hero video, install
  copy button and video modal
- `i18n/<code>.json` - the other thirteen languages (de fr id it pt tr vi ru
  zh ja ko hi bn), same keys as `en`, fetched only when picked
- `announcements.json` - in-app announcement channel; the NetGrip panel
  fetches this file and shows matching entries. Schema:
  `id`, `urgency` ("info" | "warn"), `title`/`body`/`urlLabel` as
  `{ "es": ..., "en": ... }`, `url`, `starts`, `expires` (YYYY-MM-DD)
- `assets/` - screenshots (`.webp` served, `.png` sources), the Android app
  screens, the hero video (`netgrip-promo-38s-v2.mp4`), its
  `promo-hero-poster-v2.webp` cover and `promo-hero-poster-v2.jpg` for the
  VideoObject metadata
- `assets/fonts/` - Plus Jakarta Sans and JetBrains Mono, served from here
  instead of a font CDN: one variable WOFF2 per family and subset (latin,
  latin-ext, vietnamese, and cyrillic for JetBrains Mono), with the OFL
  licences next to them. `unicode-range` means a subset is only downloaded
  when the page uses it. Plus Jakarta Sans has no basic Cyrillic, so Russian,
  like Chinese, Japanese, Korean, Hindi and Bengali, uses the system font
- `og.png`, `robots.txt`, `sitemap.xml`

## Editing rules

- A new key goes into `es`, `en` and every `i18n/*.json` in the same commit.
- No em dashes; plain hyphens.
- Voice: direct, honest, no hype (see the existing copy).
- Never put real IPs, SSIDs, hostnames or credentials in this folder.

## Deploy

The site is a folder of static files behind a web server. Deploying is a
file copy: no build and no service restart. The host, how to reach it and
the exact commands are kept out of this repository, as the rule above
requires.

1. Copy only the files that changed (for example `index.html`, `app.js`
   and `styles.css`) into the web root, after backing up the ones being
   replaced. The copies must stay readable by the web server.
2. Bump the `?v=N` cache buster on `styles.css` and `app.js` in
   `index.html` whenever either changes, or browsers keep the old copy for
   an hour.
3. Verify from outside: the new `?v=N` is served, the title and the new
   section are in `curl https://netgrip.cloudless.club/`, and
   `announcements.json` still parses.
