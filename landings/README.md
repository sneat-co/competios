# @competios/landings

The Competios.com marketing landing site: a static Astro build served by the
existing `competios-com` Cloudflare Worker (`../web`), not by a Worker of its
own. `competios.com` and `www.competios.com` are Custom Domains on that Worker,
which takes the whole hostname, so a second Worker cannot take a path route on
it — the landing has to be part of the same artifact.

Spec: [`spec/features/landing-site-foundation`](../spec/features/landing-site-foundation/README.md).

## Commands

```sh
pnpm install
pnpm run build       # astro build → i18n gate → sitemap → route manifest
pnpm run test        # build-step and built-output tests
pnpm run check:types # astro check
pnpm run verify      # build, then test, then check:types
```

`pnpm run build` is four steps, and their order is load-bearing:

1. `astro build` renders eight locales to `dist/`.
2. `scripts/i18n-coverage.mjs` measures each locale against the English source,
   fails the build for a strict locale with gaps, and writes
   `.reports/i18n-coverage.json`.
3. `scripts/sitemap.mjs` writes `dist/sitemap-0.xml` and
   `dist/sitemap-index.xml` from the per-locale `indexed` flags — **before**
   step 4, so those two documents are present when root entries are enumerated.
4. `scripts/route-manifest.mjs` enumerates the build output into
   `src/routing/route-manifest.json` and refuses a reserved-prefix collision.

A failed gate in step 2 or 4 removes `dist/`, because "the build fails" has to
mean no artifact survives to be deployed.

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
  **Every locale, English included, ships `false`.** These pages are a
  foundation, not finished content; flipping English to `true` is part of going
  live with the pages Feature.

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
