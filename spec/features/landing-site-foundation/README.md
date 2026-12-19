---
format: https://specscore.org/feature-specification
status: Amending
---

# Feature: Landing site foundation

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-site-foundation?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-site-foundation?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-site-foundation?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-site-foundation?op=request-change) |
**Status:** Amending
**Source Ideas:** —
**Grade:** B

## Summary

The Astro landing package, its merge into the competios-com Worker, locale routing and redirects, and the build-time i18n strictness gate.

## Problem

Competios' public marketing surface today is `landingPage()` in
`web/src/worker.ts` — a single HTML string, English-only, maintained inside the
Worker that also proxies the API. It serves `/` when the catalogue is empty and
whenever the projection is unavailable. It cannot carry the approved design, it
cannot be localised, and every copy change is a Worker deploy.

The approved design
([`spec/research/landing-design-2026-08-13.md`](../../research/landing-design-2026-08-13.md))
replaces it with a real landing site at the root, moving the catalogue to
`/competitions`. Standing that up is not page authoring — it is a hosting,
routing and localisation problem that must be solved *before* any page content
exists, and solved without disturbing the application:

- The Worker holds the API proxy binding, App Check fail-closed construction
  and a 30 KiB gzip budget enforced by `web/scripts/size-budget.mjs`. A
  marketing site must not be able to break the application path.
- `competios-com` claims `competios.com` and `www.competios.com` as
  `custom_domain: true`, which takes the whole hostname. A second Worker
  cannot take a path route on it, so the landing must be served by the same
  Worker.
- The Worker's historical alias route is a **catch-all over the entire
  single-segment namespace** minus five names (`web/src/worker.ts:517-521`).
  Every bare landing URL — `/pricing`, `/about` — currently lands in a backend
  alias lookup and 404s. Ordering alone does not fix this, because alias slugs
  are runtime data invisible at build time.
- The Worker canonicalises away trailing slashes with a 308
  (`web/src/worker.ts:560`), an invariant covered by
  `web/test/worker.test.ts`. The landing's URL scheme has to agree with it.
- `/` is itself an application route today, with an in-Worker outage fallback.
  The landing cannot own the root until that is explicitly released.
- Eight locales ship at launch with English copy only. Without a build-time
  gate a half-translated locale ships looking finished; without a fallback a
  missing key is a broken page; and eight locales serving identical English
  compete with each other as duplicate content in search.
- A missing page under a locale prefix must return that locale's 404, not the
  Worker's English one — otherwise a Ukrainian visitor's dead link answers in
  the wrong language.

This Feature covers that foundation only. Page composition, copy, artifacts and
photography are a separate Feature that depends on this one.

## Behavior

### Worker route inventory and ownership

#### REQ: route-inventory-and-ownership

The Feature is defined against the Worker's complete current route inventory.
Each route is explicitly **kept** by the Worker or **released** to the landing.
“After landing” describes this Feature's deployed isolation boundary, not a
permanent freeze on later application-domain routes. The coordinated
`event-and-tournament-model` cutover owns the next transition:

| Route | Today | After landing | After Event/Tournament cutover |
|---|---|---|---|
| `www.competios.com/*` | 308 to apex (`worker.ts:538-543`) | kept | kept |
| `/assets/*` | Worker-stamped asset passthrough (`worker.ts:545`) | kept | kept |
| `/api/v1/public/client-config` | Worker JSON (`worker.ts:553`) | kept | kept |
| `/api/*` | proxied to `COMPETIOS_API` | kept | kept with protected Event/Tournament commands |
| `/games`, `/games/:slug` | Worker-rendered HTML (`worker.ts:443-449`) | kept, unchanged | kept |
| `/series/:slug` | Worker-rendered | kept | canonical Series route |
| `/series/:slug/editions/:edition` | Worker-rendered | kept | visibility-safe registered `308` alias only |
| `/competitions/:slug` | Worker-rendered | kept | visibility-safe registered `308` alias only |
| `/events/:eventSlug`, `/events/:seriesSlug/<edition path>` and nested `/tournaments/:tournamentSlug` | absent | reserved for application use | canonical Event/Tournament routes |
| `/:competition` (single-segment alias) | catch-all minus 5 names (`worker.ts:517-521`) | kept, but **narrowed** — see REQ: alias-yields-to-landing-sections | registered aliases only; never identity or authority |
| `/competitions` | does not exist | new — the catalogue's new home | kept |
| `/` | Worker catalogue + `landingPage()` fallback | **released to the landing** | kept by landing |

The reserved-prefix set the landing must not claim is **derived from this
inventory in code**, not restated as a literal list in a second place. A
landing **section or root entry** equal to a reserved prefix fails the build.

Root entries are checked too, not just sections: anything in `landings/public/`
lands at the dist root, so a `public/games/` folder — plausible, since the
design's game door wants logos — would otherwise be exempted from the check and
then shadowed by the Worker's own `/games` route, leaving `/games/logo.png`
silently unreachable. That is the same failure this check exists to prevent.

#### REQ: root-released-to-landing

`/` is removed from the Worker's public routing. The in-Worker `landingPage()`
and its `LANDING_REVISION` are deleted rather than retained as an outage
fallback: the Astro home is a static asset and is therefore *more* available
than the fallback it replaces, and keeping it would permanently shadow the real
home. The Worker's `PublicNotFoundError` and
`PublicProjectionUnavailableError` handling for `/` is removed with it; those
paths keep their existing behaviour for `/competitions` and every other
projection-backed route.

#### REQ: application-routes-unchanged

Every route marked *kept* above is served exactly as it is today: the
`COMPETIOS_API` service binding to `sneat-api-proxy`, the forwarded
Bearer/App Check/idempotency headers, `private, no-store` on protected
responses, the `SECURITY_HEADERS` stamp, and the 30 KiB gzip budget on
`web/public/assets/site.js` enforced by `web/scripts/size-budget.mjs`.

Landing pages ship no application JavaScript and make no API calls, so they do
not consume that budget — but the merged distribution must not drop or
overwrite the entry point the budget check measures.

This unchanged guarantee isolates the landing release only. Once the
Event/Tournament writer-and-route cutover gate passes, the same Worker keeps the
transport, header, privacy and asset guarantees while serving canonical Event/
Tournament routes and resolving former Edition/Competition paths solely through
the visibility-preserving global alias registry.

`web/scripts/size-budget.mjs` currently hardcodes
`new URL("../public/assets/site.js", import.meta.url)` and runs inside `web`'s
build before any merged distribution exists. It gains an optional path argument
so the release can also run it against the merged distribution. "Unchanged"
describes the *budget and the entry point it measures* — 30 KiB gzip on
`assets/site.js` — not the script file.

#### REQ: landing-response-headers

Landing responses carry the same `SECURITY_HEADERS` the Worker stamps on its
own output, including the existing Content-Security-Policy **verbatim**.

That policy is longer than a summary suggests. As shipped at
`web/src/worker.ts:45` it is `default-src 'none'; style-src 'self'` plus
`script-src 'self'` **and Google reCAPTCHA origins**, `connect-src` for
Firebase identity, secure-token and App Check endpoints, `frame-src` for
Firebase auth and reCAPTCHA, `img-src 'self' https: data:`, `base-uri 'none'`,
`form-action 'self'` and `frame-ancestors 'none'`.

**"Unchanged" means the literal shipped header, byte for byte.** Narrowing it
to the first three directives would break App Check and Firebase sign-in on the
application routes — a real hazard, because the short form is what a summary of
this requirement tends to quote.

The landing build is therefore configured to emit **external** stylesheets and
scripts only — no inline `<style>`, `<script>` or style attributes — so the
policy needs no widening for the landing's own assets. Relaxing the CSP to accommodate inline assets is out of scope and
explicitly not done.

Cache-control is set per asset class, since the Worker's `/assets/*` branch
hardcodes `public, max-age=3600` and that is wrong for both of the landing's
classes:

| Class | Cache-control |
|---|---|
| Content-hashed build output (`/_astro/*`) | `public, max-age=31536000, immutable` |
| Landing HTML documents | `public, max-age=300` |
| Images, fonts and OG cards | `public, max-age=86400` |

`/assets/*` keeps its existing `max-age=3600` unchanged.

### URL and locale routing

#### REQ: slashless-canonical-urls

The site's canonical URLs carry **no trailing slash**, agreeing with the
Worker's existing 308 normalisation (`worker.ts:560`) rather than changing it.
The landing build emits slashless routes, and the Worker's asset handling is
configured to resolve them.

Canonical forms: `/`, `/en/pricing`, `/es/pricing`, `/competitions`. A request
carrying a trailing slash keeps its existing behaviour — a 308 to the slashless
form — and the existing normalisation test continues to pass unmodified.

`web/wrangler.jsonc` currently sets neither `html_handling` nor
`not_found_handling`, and both interact directly with this scheme. This Feature
sets `"html_handling": "drop-trailing-slash"` so asset resolution agrees with
the Worker's canonical form, and leaves `not_found_handling` at its default so
the Worker composes the 404 itself with an explicit `ASSETS` fetch. (The
sibling reaches locale-aware 404s *with* `404-page` set, via
`localizedNotFound`; both work. The Worker-composed route is chosen here
because the Worker already owns the single-segment rules and the 404 must
agree with them.)

Redirects and headers are applied in the Worker rather than through Cloudflare's
native `_redirects` and `_headers` files, because `run_worker_first: true` means
the Worker sees every request first and already owns the alias, locale and
security-header logic; splitting that across two mechanisms would put the
load-bearing ordering contract in two places.

#### REQ: locale-url-shape

Eight locales ship: `en`, `ru`, `es`, `pt`, `de`, `fr`, `uk`, `tr`. English is
the default and owns the bare root.

- `/` serves the English home and is its canonical URL.
- `/en` permanently redirects (308) to `/`, so the English home has exactly one
  URL.
- Every other page is locale-prefixed: `/en/pricing`, `/es/pricing`, and so on
  for all eight.

The home body is composed once and shared by the root route and the
locale-prefixed route; it is never duplicated per route.

#### REQ: route-manifest-shape

The build emits a route manifest whose contents are defined as data, not as
"the landing's top-level routes" — under the `src/pages/[locale]/*.astro`
layout this Feature borrows, the built top level is the *locale directories*,
so that phrase would name the wrong set:

```json
{
  "defaultLocale": "en",
  "locales": ["en", "ru", "es", "pt", "de", "fr", "uk", "tr"],
  "sections": ["pricing", "how-it-works", "about", "faq", "privacy", "terms", "…"],
  "rootEntries": ["robots.txt", "sitemap-index.xml", "sitemap-0.xml",
                  "manifest.webmanifest", "favicon.ico", "favicon.svg",
                  "404.html", "og", "og-card", "_astro"]
}
```

The manifest is the **single place** that answers "what does the landing claim
in the single-segment namespace". It carries three sets, because the build
produces three and they need different rules:

- `locales` — the locale codes.
- `sections` — the **route names under the default locale**, i.e. the pages
  themselves.
- `rootEntries` — every file and directory the build emits at the root that is
  neither of the above: `robots.txt`, the sitemaps, the web manifest, the
  favicons, the 404 document, and the `og`, `og-card` and `_astro` directories.
  This set is enumerated from the build output, never hand-written.

`rootEntries` exists because these paths are single-segment and would otherwise
reach the alias catch-all and 404 — taking `robots.txt` and the sitemap with
them, and with the sitemap, REQ: locale-indexing-flag's entire delivery
mechanism. `favicon.ico` survives today only because it is one of five names
hardcoded in the Worker's alias exclusion set (`worker.ts:518`); that accident
becomes deliberate here, so the next root file added does not silently 404.

A fourth slice appearing later is prevented by keeping all three sets in the
manifest rather than special-casing any of them in the Worker.

#### REQ: single-segment-routing

For a single-segment path the Worker applies four rules **in this order**:

1. **Locale code.** The segment is in `manifest.locales`.
   - The default locale (`/en`) permanently redirects (308) to `/`.
   - Any other locale (`/es`, `/uk`) **serves that locale's home page**. It is
     never redirected to `/es/es`.
2. **Section name.** The segment is in `manifest.sections` — `/pricing`
   permanently redirects (308) to `/en/pricing`. Because every single-segment
   landing path is by construction a bare section, a redirect is always the
   behaviour here; the landing document itself is served from the prefixed URL.
3. **Root entry.** The segment is in `manifest.rootEntries` — `/robots.txt`,
   `/sitemap-index.xml`, `/favicon.svg` and the rest are served from static
   assets with their own content types. No redirect.
4. **Otherwise.** The segment falls through to the alias catch-all, which
   behaves exactly as it does today.

Rules 1–3 together partition everything the landing build emits at the root, so
nothing the build produces can reach rule 4 by omission.

Adding a page adds it to `sections` automatically at build time, so its bare
URL is wired with no hand-edited list.

All redirects introduced by this Feature use **308**, matching every redirect
the Worker already issues.

#### REQ: alias-yields-to-landing-sections

The single-segment alias catch-all runs only after rules 1, 2 and 3 of
REQ: single-segment-routing have all missed. A segment in `manifest.locales`,
`manifest.sections` or `manifest.rootEntries` never reaches `api.alias()`.

Because alias slugs are backend data resolved at request time, a live alias can
collide with a landing locale or section after deploy. When that happens the
**landing wins** — the marketing URL is stable and public, while the
Competition remains reachable at its current pre-cutover canonical
`/competitions/:slug`; after Event/Tournament cutover its nested Tournament path
is canonical and that old path is a registered alias. The
collision is not silent: the Worker emits a structured warning naming the
shadowed slug, which surfaces through the observability already enabled at
`head_sampling_rate: 1` in `web/wrangler.jsonc`, so an organiser's alias can be
renamed.

#### REQ: locale-aware-not-found

A request for a missing page under a locale prefix returns **that locale's
landing 404 document** with status 404.

A single-segment path that reaches the alias catch-all and does not resolve
returns the **landing's English 404 document**, not the Worker's `document()`
404 — a mistyped URL is overwhelmingly a visitor, not an API caller, and it
should land on a page that offers the site's own navigation.

Every other route kept by the Worker keeps the Worker's own 404 unchanged.

### Localisation strictness

#### REQ: partial-overlays-with-fallback

Translatable strings live in one English source. Each non-default locale
supplies a partial overlay and may translate any subset of keys. A key absent
from a locale's overlay renders the English string. Structure — slugs, routes,
image references, ordering — is never duplicated per locale; only words are.

#### REQ: per-locale-strictness-gate

Strictness is per-locale configuration, not a property of the type system. Each
declared locale carries a `strict` flag, default `false`.

- `strict: true` and any translatable key missing → the build **fails**, naming
  the locale and each missing key.
- `strict: false` and keys missing → English is rendered, each gap is logged,
  and the build **succeeds**.

At launch every non-English locale is non-strict, because no translations
exist. A locale graduates by being translated and then having its flag flipped,
after which the build defends it.

#### REQ: translation-coverage-report

The build emits a per-locale coverage report listing untranslated keys, so
silent fallback is visible to maintainers and invisible to visitors.

### Search-engine correctness

#### REQ: locale-indexing-flag

Indexing is governed by an explicit per-locale `indexed` flag, default `false`
— **declared, not derived from coverage**, and independent of `strict`.

- `indexed: false` → every page in that locale is served with `noindex` and
  excluded from the sitemap, while remaining fully reachable by direct URL and
  from the language switcher.
- `indexed: true` → that locale's pages are indexable and present in the
  sitemap.
- English carries `hreflang x-default` in all cases.

Setting `indexed: true` on a locale whose coverage is below 100% is permitted
but **warns at build time**, naming the untranslated keys — publishing a
part-translated locale is a judgment call, not a build error.

### Catalogue relocation

#### REQ: catalogue-moves-off-root

The public competition catalogue moves from `/` to `/competitions`. `/` becomes
the landing home. The catalogue's origin-neutrality and its
`PRODUCT_NAME`-driven public label are preserved; only its mount point changes.
No projection, receipt, callback or link stores the new path or a hostname.

### Distribution and deployment

#### REQ: single-worker-distribution

A new `landings/` package builds a static Astro site to `landings/dist/`. A
build step merges `web/public` into that directory to produce the single
distribution the `competios-com` Worker serves as its `assets.directory`. The
Worker's `main` stays `web/src/worker.ts` and keeps `run_worker_first: true`.
Deployment is a single `wrangler deploy` producing one artifact with one
rollback.

`web/`'s Worker code is not copied into `dist/` — it is code, not static
output, which is why the fleet's `assemble-app.mjs` (which merges an Angular
SPA build) is adapted rather than reused verbatim.

## Architecture

| Unit | Does | Depends on |
|---|---|---|
| `landings/` (Astro package) | Renders static pages for eight locales; owns tokens, layout, nav, footer, i18n data and the OG pipeline; emits external CSS/JS only | `@sneat/astro`, Astro |
| `landings/src/i18n/languages.ts` | Declares the locale set with per-locale `strict` and `indexed` flags | `@sneat/astro/i18n` |
| i18n strictness build step | Computes per-locale coverage; fails the build for a strict locale with gaps; warns for an indexed locale below 100%; writes the coverage report | overlays + English source |
| route manifest emitter | Emits `{defaultLocale, locales[], sections[], rootEntries[]}` at build time — `sections` being the route names under the default locale, not the built top level; fails the build on a *section* **or root entry** equal to a reserved Worker prefix — `rootEntries` are exempt from the section-naming rules, never from the reserved-prefix check | Astro build output, the Worker's route inventory |
| assemble step | Merges `web/public` into `landings/dist/`, preserving the size-budget entry point | both builds |
| `web/src/worker.ts` | Resolves kept application routes, consults the route manifest before the alias catch-all, then serves static assets, then the locale-aware 404 | `COMPETIOS_API`, `ASSETS`, route manifest |

The Worker's request order is the load-bearing contract:

1. `www` → apex 308
2. `/assets/*`
3. `/api/v1/public/client-config`, then `/api/*`
4. method guard
5. trailing-slash 308
6. kept application routes — before Event/Tournament cutover, `/games`,
   `/games/:slug`, `/series/*`, `/competitions` (the catalogue) and
   `/competitions/:slug`; after cutover, the same application slot adds
   canonical `/events/*` and nested Tournament routes while old Edition/
   Competition paths are registry-backed aliases
7. **single-segment rules, in order** (REQ: single-segment-routing):
   a. segment ∈ `manifest.locales` → default locale 308s to `/`; any other
      locale serves that locale's home
   b. segment ∈ `manifest.sections` → 308 to `/<defaultLocale>/<segment>`
   c. segment ∈ `manifest.rootEntries` → served from static assets
   d. otherwise → alias catch-all, unchanged
8. static assets
9. locale-aware 404

Step 7 is the whole fix, and it must cover **all three** sets. Ordering alone was
insufficient because the alias catch-all owns the entire single-segment
namespace: a manifest carrying only section names leaves `/es` … `/tr` to the
alias, a manifest carrying only the built top level leaves `/pricing` to it,
and a manifest omitting root entries leaves `/robots.txt` and the sitemap to it.

## Data flow

1. `astro build` renders eight locales to `landings/dist/` and emits the
   route manifest — `locales`, `sections` and `rootEntries` per
   REQ: route-manifest-shape.
2. The strictness step validates coverage — failing, warning or reporting.
3. The manifest is checked against the Worker's reserved prefixes; a collision
   fails the build.
4. The assemble step merges `web/public` into `landings/dist/`.
5. `size-budget.mjs` runs against the merged distribution's
   `assets/site.js`.
6. `wrangler deploy` publishes `competios-com`.
7. At request time the Worker applies the order above.

## Error handling and failure modes

| Failure | Behaviour |
|---|---|
| A strict locale is missing keys | Build fails, naming locale and keys. Nothing deploys. |
| A non-strict locale is missing keys | Build succeeds; English renders; gap logged and reported. |
| A locale is `indexed: true` below 100% coverage | Build warns, naming untranslated keys; deploy proceeds. |
| A landing route equals a reserved Worker prefix | Build fails before deploy. |
| A runtime alias slug equals a landing section, locale code or root entry | Landing wins; before Event cutover the Competition stays reachable at `/competitions/:slug`; after cutover its canonical nested Tournament path remains reachable and the old path is registry-resolved. The Worker emits a structured warning naming the shadowed slug. |
| The merged build drops the size-budget entry point | The budget check fails; nothing deploys. |
| A page is missing under a locale | That locale's 404, status 404. |
| The upstream API is unavailable | Landing pages are unaffected — static, no API calls. Kept routes fail exactly as they do today. |

## Testing strategy

- Request-pipeline tests at the Worker level: `/en` → 308 `/`, `/pricing` → 308
  `/en/pricing`, and `/series/x`, `/competitions/x`, `/games`, `/games/x`,
  `/api/x`, `/assets/x` never redirected by this Feature.
- A single-segment routing test covering all four rules: every locale code
  (`/en` 308s to `/`; `/es` … `/tr` serve their locale home), a section name, a
  root entry (`/robots.txt`, `/sitemap-index.xml`), and a segment in none of
  the three sets.
- An alias-precedence test: with a landing section `pricing` in the manifest,
  `/pricing` 308s to `/en/pricing` and `api.alias()` is never called;
  with a segment absent from the manifest, the alias still resolves.
- The existing trailing-slash normalisation test is unmodified and still
  passes — the proof that this Feature agreed with the invariant instead of
  changing it.
- Build-step tests: a fixture locale marked strict with a missing key fails;
  the same locale non-strict succeeds and reports; an `indexed: true` locale
  below full coverage warns; a manifest entry equal to a reserved prefix fails.
- Catalogue relocation is covered by the existing `web/` tests, re-pointed
  from `/` to `/competitions`.
- The existing test "serves the initial landing when the public catalogue is
  not available" (`web/test/worker.test.ts`) asserts the in-Worker landing
  markup across four degraded-binding cases at `/`. Under
  REQ: root-released-to-landing it is **deleted**, not re-pointed — the
  cheapest way to keep it green would be to retain `landingPage()`, which
  `root-belongs-to-landing` forbids. the `root-belongs-to-landing` AC's projection-unavailable clause replaces it.

## Rehearse Integration

No Rehearse stubs are scaffolded. This repository has no Rehearse harness, and
every AC below is discharged by the Worker request-pipeline tests and
build-step tests named in `## Testing strategy`, which are the executable
surface this Feature actually ships. Recorded deliberately, not by omission.

## Not doing / out of scope

- Page composition, copy, artifacts, photography and OG card art — a separate
  Feature that depends on this one.
- Any change to `/games` or `/games/:slug`. This Feature also does not implement
  the later Event/Tournament application cutover: it only reserves/yields those
  Worker routes and records that `event-and-tournament-model`, not the landing,
  changes their canonical/alias behavior.
- Relaxing the Content-Security-Policy to permit inline styles or scripts.
- Any translation. Eight locales ship with English copy by design.
- Pricing, checkout or billing surfaces; analytics, consent banners, embeds.

## Dependencies

- `@sneat/astro` — i18n plumbing, worker helpers, OG pipeline.
- The existing `competios-com` Worker and its `sneat-api-proxy` service binding.
- Cloudflare Workers static assets with `run_worker_first`.
- `event-and-tournament-model` for the later application-route transition; it is
  not a prerequisite for the already-delivered landing isolation work.

## Acceptance Criteria

### AC: one-worker-one-artifact

**Given** the `landings/` package and `web/` both build
**When** the release command runs
**Then** a single distribution is produced in which the landing owns the root
document, `web/public`'s assets are present, and exactly one `wrangler deploy`
publishes `competios-com` with `main` set to the `web/` Worker entry point,
`assets.directory` set to the merged distribution, and `run_worker_first` true.

*Verifies REQ: single-worker-distribution.*

### AC: kept-routes-unchanged

**Given** the landing is deployed before the Event/Tournament domain cutover
**When** `/api/v1/public/client-config`, `/api/v1/...`, `/assets/site.css`,
`/games`, `/games/chess-raiders`, `/series/crcc` and
`/competitions/season-1` are requested
**Then** each is served by the Worker as it is today, with its existing status,
`SECURITY_HEADERS` and cache-control, protected responses remain
`private, no-store`, and none is redirected by this Feature.

**When** the release runs `size-budget.mjs` against the merged distribution
**Then** it measures the same `assets/site.js` entry point and passes within
the 30 KiB gzip budget.

*Verifies REQ: application-routes-unchanged, REQ: route-inventory-and-ownership.*

### AC: root-belongs-to-landing

**Given** the landing is deployed
**When** `/` is requested
**Then** the Astro landing home is returned with status 200, not the catalogue
and not the former in-Worker landing page.

**Given** the upstream projection is unavailable
**When** `/` is requested
**Then** the landing home is still returned with status 200, because it is a
static asset.

**When** the Worker source is inspected
**Then** `landingPage()` and `LANDING_REVISION` are gone.

*Verifies REQ: root-released-to-landing.*

### AC: english-home-single-url

**Given** all eight locales are built
**When** `/` is requested
**Then** the English home is returned with status 200 and marked canonical.

**When** `/en` is requested
**Then** the response is a 308 to `/`.

**When** `/es` is requested
**Then** the Spanish home page is returned with status 200 — not a redirect,
not `/es/es`, and `api.alias()` is never called.

**When** each of `/ru`, `/pt`, `/de`, `/fr`, `/uk` and `/tr` is requested
**Then** each returns that locale's home page with status 200.

**When** `/es/pricing` and `/uk/pricing` are requested
**Then** each returns that locale's page with status 200.

*Verifies REQ: locale-url-shape, REQ: single-segment-routing.*

### AC: slashless-canonical-preserved

**Given** the landing is deployed
**When** `/en/pricing/` is requested
**Then** the response is a 308 to `/en/pricing`, produced by the Worker's
existing trailing-slash normalisation.

**When** the existing trailing-slash test in `web/test/worker.test.ts` is run
unmodified
**Then** it passes.

*Verifies REQ: slashless-canonical-urls.*

### AC: bare-sections-and-alias-yield

**Given** `pricing` is in `manifest.sections`
**When** `/pricing` is requested
**Then** the response is a 308 to `/en/pricing` and `api.alias()` is never
called.

**Given** a single segment in none of the three manifest sets
**When** it is requested
**Then** the alias catch-all resolves it exactly as it does today.

**Given** before Event/Tournament cutover a live Competition alias whose slug
equals a landing section name
**When** that path is requested
**Then** the response is the section's 308 to `/en/<segment>`, the Competition
remains reachable at `/competitions/:slug`, and the Worker emits a structured
warning naming the shadowed slug.

**Given** a live competition alias whose slug equals a locale code
**When** that path is requested
**Then** the locale rule wins and the same warning is emitted.

**Given** a page is added under the default locale
**When** the site is rebuilt with no hand-edit to any list
**Then** it appears in `manifest.sections` and its bare URL redirects to its
`/en/` twin.

*Verifies REQ: route-manifest-shape, REQ: single-segment-routing, REQ: alias-yields-to-landing-sections.*

### AC: root-entries-reachable

**Given** the landing is deployed
**When** `/robots.txt` and `/sitemap-index.xml` are requested
**Then** each returns its document with status 200 and its own content type,
and `api.alias()` is never called for either.

**When** `/manifest.webmanifest`, `/favicon.ico` and `/favicon.svg` are
requested
**Then** each returns its document with status 200.

**Given** a locale declared `indexed: true`
**When** `/sitemap-index.xml` is fetched and followed
**Then** that locale's pages are listed in it — proving the sitemap that
REQ: locale-indexing-flag depends on is actually reachable.

**Given** a new root file is added to the build output
**When** the site is rebuilt with no hand-edit to any list
**Then** it appears in `manifest.rootEntries` and is served rather than
reaching the alias.

*Verifies REQ: route-manifest-shape, REQ: single-segment-routing.*

### AC: reserved-prefix-collision-refused

**Given** a landing section **or root entry** named `games`, `series`,
`competitions`, `api` or `assets`
**When** the build runs
**Then** it fails naming the collision, and no artifact is produced.

*Verifies REQ: route-inventory-and-ownership.*

### AC: locale-preserving-404

**Given** the site is deployed
**When** `/uk/does-not-exist` is requested
**Then** the Ukrainian 404 page is returned with status 404.

**When** `/does-not-exist` is requested and no alias resolves it
**Then** the **landing's** English 404 document is returned with status 404 —
identifiable by the landing's own navigation and markup, not the Worker's
`document()` shell.

*Verifies REQ: locale-aware-not-found.*

### AC: missing-translation-falls-back

**Given** a locale overlay translates some keys and omits others
**When** a page in that locale is rendered
**Then** translated keys render in that locale, omitted keys render the English
string, and the page renders with no error or empty slot.

**When** the built markup of two locales is compared structurally — element
tree, `href` paths after stripping the locale prefix, image references and
sibling order, ignoring text nodes
**Then** the structures are identical.

*Verifies REQ: partial-overlays-with-fallback.*

### AC: strictness-gates-the-build

**Given** a locale declared `strict: true` whose overlay is missing at least
one translatable key
**When** the build runs
**Then** it fails, naming the locale and each missing key, and produces no
artifact.

**Given** the same locale declared `strict: false` with the same missing key
**When** the build runs
**Then** it succeeds, the page renders the English string, and the gap is
logged.

**Given** every non-English locale is `strict: false`, as at launch
**When** the build runs with no translations present
**Then** it succeeds.

*Verifies REQ: per-locale-strictness-gate.*

### AC: coverage-reported

**Given** locales with differing translation coverage
**When** the build completes
**Then** a per-locale report lists the untranslated keys for each locale, and a
fully-translated locale is reported as complete.

*Verifies REQ: translation-coverage-report.*

### AC: indexing-explicit-flag

**Given** a locale declared `indexed: false`
**When** one of its pages is served
**Then** it carries `noindex`, is absent from the sitemap, and remains
reachable by direct URL and from the language switcher.

**Given** a locale declared `indexed: true`
**When** its pages are served
**Then** they carry no `noindex` and appear in the sitemap.

**Given** a locale declared `indexed: true` whose coverage is below 100%
**When** the build runs
**Then** it warns, naming the untranslated keys, and still produces an
artifact.

**When** any English page is served
**Then** it carries `hreflang x-default`.

*Verifies REQ: locale-indexing-flag.*

### AC: landing-headers-and-csp

**Given** the landing is deployed
**When** any landing page is requested
**Then** the response carries the Worker's `SECURITY_HEADERS`, and the
Content-Security-Policy is byte-identical to the shipped header — every
directive present, none removed or narrowed.

**When** the built landing markup is inspected
**Then** it contains no inline `<style>`, no inline `<script>` and no style
attribute, so the existing policy is satisfied without relaxation.

*Verifies REQ: landing-response-headers.*

### AC: catalogue-relocation

**Given** the landing is deployed
**When** `/competitions` is requested
**Then** the public catalogue is returned, still origin-neutral and still
labelled from `PRODUCT_NAME`.

**When** stored projections, receipts, callbacks and links are inspected
**Then** none contains the catalogue's path or a hostname.

*Verifies REQ: catalogue-moves-off-root.*

## Open Questions

1. Whether the route-manifest emitter lands in `@sneat/astro` — shared with
   ToGethered, which hand-maintains its section list — or starts local to
   Competios and is promoted later. Upstream is preferred; the sequencing is
   open.
2. Whether `www.competios.com` keeps its second Custom Domain or is replaced by
   a zone redirect rule. This is a configuration tidy-up rather than an SEO
   risk — the Worker already 308s `www` to the apex
   (`web/src/worker.ts:538-543`) — and is deliberately deferred.
3. Nav order, and whether `/how-it-works` earns a nav slot. Carried from the
   design; it affects the pages Feature, not this one.

---
*This document follows the https://specscore.org/feature-specification*
