# NetGrip landing page

Static marketing site served at https://netgrip.cloudless.club. No build step:
plain HTML + CSS + JS.

## Structure

- `index.html` - the whole page: hero with the 38 second promo, why switch,
  features, screenshots, install, Android, community
- `styles.css` - theme (light/dark via `data-theme`), canvas-based look
- `app.js` - ES/EN i18n dictionary (`data-i18n` attributes in the HTML),
  theme toggle, mobile nav, star count, reveal-on-scroll, hero video, install
  copy button and video modal
- `announcements.json` - in-app announcement channel; the NetGrip panel
  fetches this file and shows matching entries. Schema:
  `id`, `urgency` ("info" | "warn"), `title`/`body`/`urlLabel` as
  `{ "es": ..., "en": ... }`, `url`, `starts`, `expires` (YYYY-MM-DD)
- `assets/` - screenshots (`.webp` served, `.png` sources), the Android app
  screens, the hero video (`netgrip-promo-38s-v2.mp4`), its
  `promo-hero-poster-v2.webp` cover and `promo-hero-poster-v2.jpg` for the
  VideoObject metadata
- `assets/fonts/` - Plus Jakarta Sans and JetBrains Mono, served from here
  instead of a font CDN: one variable WOFF2 per family, latin subset, with
  its OFL licence next to it. A language outside that subset needs more files
- `og.png`, `robots.txt`, `sitemap.xml`

## Editing rules

- Both `es` and `en` strings always, in the same commit.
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
