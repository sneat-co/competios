# @competios/landings

The Competios.com marketing landing site: a static Astro build served by the
existing `competios-com` Cloudflare Worker (`../web`), not by a Worker of its
own. `competios.com` and `www.competios.com` are Custom Domains on that Worker,
which takes the whole hostname, so a second Worker cannot take a path route on
it — the landing has to be part of the same artifact.

Specs: [`landing-site-foundation`](../spec/features/landing-site-foundation/README.md)
(the package, routing and i18n) and
[`landing-pages-and-copy`](../spec/features/landing-pages-and-copy/README.md)
(the pages, the copy, the photography and the OG cards).

## Commands

```sh
pnpm install
pnpm run build       # astro build → photos → OG cards → i18n gate → sitemap → route manifest
pnpm run test        # build-step, built-output and published-page tests
pnpm run check:types # astro check
pnpm run verify      # build, then test, then check:types
pnpm run og:make     # regenerate public/og/*.jpg (see "Photography and OG cards")
```

`pnpm run build` is six steps, and their order is load-bearing:

1. `astro build` renders eight locales to `dist/`.
2. `scripts/photo-credits.mjs` fails the build if a page references an image
   that is missing from the build, or missing a row in `PHOTO_CREDITS.md`.
3. `@sneat/astro`'s `check-og.mjs` fails the build if a page points at an Open
   Graph card that does not exist.
4. `scripts/i18n-coverage.mjs` measures each locale against the English source,
   fails the build for a strict locale with gaps, and writes
   `.reports/i18n-coverage.json`.
5. `scripts/sitemap.mjs` writes `dist/sitemap-0.xml` and
   `dist/sitemap-index.xml` from the per-locale `indexed` flags — **before**
   step 6, so those two documents are present when root entries are enumerated.
6. `scripts/route-manifest.mjs` enumerates the build output into
   `src/routing/route-manifest.json` and refuses a reserved-prefix collision.

A failed gate in step 4 or 6 removes `dist/`, because "the build fails" has to
mean no artifact survives to be deployed.

## Adding a page

Three edits, and the URL wires itself:

1. the `.astro` file under `src/pages/[locale]/`;
2. an entry in `SECTIONS` in `src/site/structure.ts` (that is also the nav);
3. its words in `src/i18n/strings/en.ts`, under a key matching the section's
   `copyKey`.

Then add its OG card slug to `OG_CARDS`, run `pnpm run build && pnpm run og:make`,
and commit the regenerated `src/routing/route-manifest.json` and the new
`public/og/<slug>.jpg`. CI runs `node scripts/route-manifest.mjs --check` and
fails on drift.

## Copy discipline

Every product claim on these pages traces to a row in
[`landing-copy-reconciliation-2026-08-14.md`](../spec/research/landing-copy-reconciliation-2026-08-14.md)
and is treated by that row's verdict: `shipped` may be present tense, `partial`
carries its caveat in the adjacent sentence, `not built` appears only in
forward-looking form, and `unverified` appears only as policy, never as a
working mechanism. The founder's 2026-08-15 organiser-first pricing decision
supersedes the reconciliation's four monthly-active-participant rows; the
amended `landing-pages-and-copy` Feature is their current source.

Two consequences worth knowing before editing a sentence:

- **The primary CTA creates a competition.** Organiser self-service creation
  is live at `/events/new`, so header and hero CTAs use "Create competition"
  (or an equivalent) and resolve there. Participant registration stays on
  published Events via `/events`. `test/pages.test.mjs` asserts the primary
  CTA target.
- **The pricing page publishes a founder-approved subscription policy, not an
  automated billing claim.** Founding access and any large-event/custom scope
  are agreed and manually invoiced after the readiness gate. No checkout,
  automatic renewal or metering code exists.

## Photography and OG cards

Photographs live in `public/img/`, are credited in `PHOTO_CREDITS.md`, and come
from the vetted picks in
[`landing-photo-shortlist-2026-08-14.md`](../spec/research/landing-photo-shortlist-2026-08-14.md).
Unsplash candidates are checked for Unsplash+ status before use; the check and
its result are recorded in the credits file.

Open Graph cards are rendered from real pages at `/og-card/<slug>/`, so a card
uses the site's own tokens and cannot drift from the brand. The JPEGs are
committed and only the **check** runs on every build; generation is a laptop
task:

```sh
pnpm add -D playwright sharp && npx playwright install chromium
pnpm run build && pnpm run og:make
pnpm remove playwright sharp     # keep the lockfile CI installs lean
```

Those two packages are deliberately not committed devDependencies:
`landings/pnpm-lock.yaml` is installed on every `web` CI run — the Worker's
build builds the landing — and CI has no use for a browser automation stack or
a native image toolchain. `scripts/og-make.mjs` prints the lines above if they
are missing.

The eight locales share one card per page for as long as no locale is
translated: a card carries words, and there are no other words yet.

## URL scheme

Canonical URLs carry **no trailing slash**, agreeing with the Worker's existing
308 normalisation rather than changing it.

| URL | Serves |
|---|---|
| `/` | the English home — its one canonical URL |
| `/en` | 308 to `/` (Worker rule) |
| `/es`, `/uk`, … | that locale's home |
| `/en/pricing`, `/es/pricing` | that locale's page |
| `/pricing` | 308 to `/en/pricing` (Worker rule) |
| `/robots.txt`, `/sitemap-index.xml`, `/favicon.svg`, … | root entries, served from assets |

The Worker learns all of that from one file — `src/routing/route-manifest.json`
— which the build emits. Nothing about the landing's namespace is hand-written
in the Worker.

## Reserved prefixes

`src/routing/worker-route-inventory.json` is the single place the Worker's own
single-segment prefixes are written down. The landing build fails if a section
**or a root entry** equals one of them, and `web/src/worker.ts` reads the same
file, so the two cannot drift.

Root entries are checked as well as sections because anything in `public/`
lands at the dist root: a `public/games/` folder would otherwise be shadowed by
the Worker's `/games` route and become silently unreachable.

## Localisation

Eight locales ship: `en`, `ru`, `es`, `pt`, `de`, `fr`, `uk`, `tr`. English is
the source; every other locale supplies a **partial** overlay in
`src/i18n/strings/` and may translate any subset of keys. A missing key renders
the English string, and the gap is reported rather than hidden.

Two per-locale flags in `src/i18n/languages.ts` govern the rest:

- `strict` — a strict locale missing any key fails the build. Every non-English
  locale ships `false`, because no translations exist yet. A locale graduates by
  being translated and then having this flag flipped.
- `indexed` — an indexed locale is crawlable and appears in the sitemap.
  English ships `true` because its complete page inventory and direct-email
  contact path are live. The seven untranslated overlays remain `false`.

Structure — slugs, routes, ordering, image references — lives once in
`src/site/structure.ts` and is never duplicated per locale. Only words are
translated, which is what keeps two locales structurally identical.

## Content-Security-Policy

The Worker stamps `default-src 'none'; style-src 'self'; script-src 'self' …`
on landing responses and this Feature keeps that policy unrelaxed, so the build
emits **external** stylesheets and scripts only:

- `astro.config.mjs` sets `build.inlineStylesheets: 'never'` and
  `vite.build.assetsInlineLimit: 0`;
- the page shell is `src/layouts/LandingLayout.astro` rather than
  `@sneat/astro`'s `BaseLayout`, whose `SeoHead` emits JSON-LD through an
  `is:inline` script. The shared `Header`, `Footer`, `LangSwitcher` and token
  contract are used unchanged — only the head is local.

`test/built-output.test.mjs` asserts this against the real `dist/`, so a future
component that inlines something fails the build rather than the deploy.
