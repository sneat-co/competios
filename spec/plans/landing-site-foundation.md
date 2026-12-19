---
format: https://specscore.org/plan-specification
status: Implemented
---
# Plan: Landing Site Foundation

**Status:** Implemented
**Source Feature:** landing-site-foundation
**Date:** 2026-08-14
**Owner:** alex
**Supersedes:** —

## Summary

Stands up the `landings/` Astro package, merges it into the existing
`competios-com` Worker, and rewires that Worker's single-segment namespace so a
marketing site can own the root without disturbing the application. Touches two
subsystems: the new `landings/` package, and `web/` (the Worker, its tests and
its size-budget script).

All fifteen acceptance criteria are covered; none is deferred.

## Approach

The order is driven by one safety rule: **`/` is not released from the Worker
until the merged distribution demonstrably serves a home page.** Releasing it
earlier would 404 the site's front door in production.

That gives four phases:

1. **Build the landing** (tasks 1–5). The package, its i18n overlays and gates,
   and its 404 documents. Only one line touches `web/` — task 1 sets
   `html_handling` in `web/wrangler.jsonc`, which the Feature places there — and
   `web/public` holds a single stylesheet, so the blast radius is one asset
   path. Nothing is served from the landing yet.
2. **Emit the contract** (task 6). The route manifest is the interface between
   the two subsystems — `{defaultLocale, locales, sections, rootEntries}` — and
   the reserved-prefix guard fails the build before a collision can reach
   production.
3. **Serve it** (tasks 7–10). One merged distribution; then the static-asset
   fallthrough, which is what actually makes any landing document resolve under
   `run_worker_first: true`; then the single-segment rules; then headers and
   caching.
4. **Release the root and prove nothing moved** (tasks 11–12). Only once the
   landing is genuinely being served does `/` change hands, and the last task is
   a regression suite over every route the Feature promised to leave alone.

**Where the deployment risk actually sits: task 7.** It swaps
`assets.directory` from `./public` to the merged directory under the live
`/assets/*` route, and `web`'s own `verify` script runs `wrangler deploy
--dry-run` and `wrangler check startup` against that config — both of which fail
in a `web`-only checkout where `landings/dist/` was never built. Task 7 owns
that build-ordering fix. Tasks 8–10 add the asset tail after the alias
catch-all, insert the single-segment rules ahead of it, and stamp headers; no
kept route moves, so each stays deployable.

## Tasks

### Task 1: Scaffold the `landings/` Astro package

**Id:** task-1
**Verifies:** landing-site-foundation#ac:slashless-canonical-preserved
**Depends-On:** —
**Status:** complete

Create `landings/` on Astro 7 with `@sneat/astro`: tokens, base layout, nav and
footer shell, and `src/i18n/languages.ts` declaring the eight locales with
per-locale `strict` and `indexed` flags (both `false` for every non-English
locale). Configure the build to emit slashless routes and external CSS/JS only —
no inline `<style>`, `<script>` or style attributes — and set
`"html_handling": "drop-trailing-slash"` in `web/wrangler.jsonc` so asset
resolution agrees with the Worker's existing 308 normalisation rather than
fighting it. The AC's second clause (the existing trailing-slash test still
passes unmodified) is checkable here; its first clause is proven once the site
is served.

### Task 2: English source and partial locale overlays

**Id:** task-2
**Verifies:** landing-site-foundation#ac:missing-translation-falls-back
**Depends-On:** 1
**Status:** complete

Put every translatable string in one English source and give each non-default
locale a partial overlay typed to permit any subset of keys. A key absent from
an overlay renders the English string. Structure — slugs, routes, image
references, ordering — lives once and is never duplicated per locale.

### Task 3: Strictness gate and coverage report

**Id:** task-3
**Verifies:** landing-site-foundation#ac:strictness-gates-the-build, landing-site-foundation#ac:coverage-reported
**Depends-On:** 2
**Status:** complete

Add the build step that computes per-locale coverage: a `strict: true` locale
missing any key fails the build naming locale and keys; a non-strict locale logs
each gap and succeeds; an `indexed: true` locale below 100% coverage warns. Emit
the per-locale coverage report so silent fallback is visible to maintainers.

### Task 4: Indexing flag — noindex, sitemap and hreflang

**Id:** task-4
**Verifies:** landing-site-foundation#ac:indexing-explicit-flag
**Depends-On:** 1, 3
**Status:** complete

Honour the declared `indexed` flag: `false` serves `noindex` and omits the
locale from the sitemap while leaving it reachable by URL and from the switcher;
`true` makes it indexable and present in the sitemap. English carries
`hreflang x-default` in all cases.

### Task 5: Locale-aware 404 documents

**Id:** task-5
**Verifies:** landing-site-foundation#ac:locale-preserving-404
**Depends-On:** 1, 2
**Status:** complete

Author a 404 document per locale, plus the English default, so a dead link can
answer in the language the visitor was reading. These are inert files until task
9 wires the selection — that task is where this AC is discharged; this one
supplies what it selects between.

### Task 6: Route manifest emitter and reserved-prefix guard

**Id:** task-6
**Verifies:** landing-site-foundation#ac:reserved-prefix-collision-refused
**Depends-On:** 1
**Status:** complete

Emit `{defaultLocale, locales, sections, rootEntries}` at build time —
`sections` being the route names under the default locale, `rootEntries`
enumerated from the build root so new root files are claimed automatically.
Derive the reserved-prefix set from the Worker's route inventory in code and
fail the build when a section *or root entry* collides with one, since anything
in `landings/public/` also lands at the dist root.

### Task 7: Assemble one distribution and keep the size budget honest

**Id:** task-7
**Verifies:** landing-site-foundation#ac:one-worker-one-artifact, landing-site-foundation#ac:kept-routes-unchanged
**Depends-On:** 1, 6
**Status:** complete

Add the assemble step that merges `web/public` into `landings/dist/`, and give
`web/scripts/size-budget.mjs` an optional path argument — it currently hardcodes
`../public/assets/site.js` — so the release measures the merged output. Point
`competios-com` at the merged directory, keeping `main` and `run_worker_first`
as they are. Fix the build ordering so `web`'s standalone `verify`
(`wrangler deploy --dry-run`, `wrangler check startup`) stays green in a
checkout where `landings/dist/` has not been built. This task proves the AC's
size-budget clause; task 12 proves its route clauses.

### Task 8: Static-asset fallthrough in the Worker

**Id:** task-8
**Verifies:** landing-site-foundation#ac:english-home-single-url
**Depends-On:** 7
**Status:** complete

`handlePublic` has no `ASSETS.fetch` path today — it ends at
`return notFound(env, head)` — and `handleRequest` touches `ASSETS` only under
`/assets/*`. With `run_worker_first: true` the Worker must serve every landing
document explicitly, so add that fallthrough **at the Feature's step 8**: after
the kept application routes and after the single-segment rules, before the
locale-aware 404.

Separately, narrow the `!binding` guard — do **not** make it fall through
blanket-style. It currently returns `unavailable(env, head)` for every non-`/`,
non-`/games` path, which would take landing pages to 503 whenever
`COMPETIOS_API` is absent. But a blanket fallthrough goes too far the other way:
it would turn every kept projection-backed route's 503 into a landing 404, and
it would resolve `/` from `index.html` — releasing the root three tasks early
through a different door than the placement rule below fences off.

The guard short-circuits before any matcher runs, which is exactly why it cannot
tell a kept route from a landing document. Move the binding check into the
kept-route handlers (or run the kept-route matchers first and return
`unavailable(env, head)` on a match with no binding), continuing to the
fallthrough only when no kept route matched. Leave
`if (path === "/") return … landingPage(env)` in place until task 11 deletes it.

The Feature requires this: *"Kept routes fail exactly as they do today."*
`web/test/worker.test.ts` already asserts both halves — a 503 with "Public
listings are catching up" for `/series/:slug` without a binding, and the
in-Worker landing markup for `/` — and both stay unmodified until task 11, so a
blanket fallthrough fails them in this same commit.

**Do not move the fallthrough ahead of the kept routes.** Placing it before the
`/` catalogue branch would serve the Astro home at `/` three tasks early, while
`/competitions` does not yet exist and the reserved-prefix guard forbids the
landing from claiming that segment — leaving the catalogue reachable at no URL
at all until task 11.

This task's honest deliverable is that **multi-segment** landing documents
resolve — the `/es/pricing` and `/uk/pricing` clause of the English-home AC.
The single-segment clauses land in task 9, and `/` itself in task 11, which is
where the AC discharges.

### Task 9: Worker single-segment routing

**Id:** task-9
**Verifies:** landing-site-foundation#ac:bare-sections-and-alias-yield, landing-site-foundation#ac:locale-preserving-404, landing-site-foundation#ac:root-entries-reachable
**Depends-On:** 6, 8
**Status:** complete

Implement the four single-segment rules, reading the manifest and sitting
between the kept application routes and the alias catch-all: locale code
(default 308s to `/`, every other locale serves its home), section name (308 to
`/en/<section>`), root entry (served from assets), otherwise the alias
unchanged. Emit a structured warning when a live alias slug is shadowed, and
wire the locale-aware 404 selection over the documents task 5 authored. Rule 3
is what makes the root entries reachable: they are single-segment, so until this
task they reach the alias catch-all and 404.

Between this task and task 11, rule 1's `/en` → 308 → `/` lands on the Worker
catalogue rather than the English home. That is not a regression — `/en` reaches
the alias and 404s today — and it must **not** be "fixed" by releasing `/`
early, which is what the phase order exists to prevent.

### Task 10: Landing response headers and cache policy

**Id:** task-10
**Verifies:** landing-site-foundation#ac:landing-headers-and-csp
**Depends-On:** 8, 9
**Status:** complete

Stamp the Worker's existing `SECURITY_HEADERS` — including the unrelaxed CSP —
on landing responses, and set cache-control per asset class: immutable for
content-hashed `/_astro/*`, short for HTML documents, a day for images, fonts
and OG cards, with `/assets/*` left at its current hour.

### Task 11: Release the root and move the catalogue

**Id:** task-11
**Verifies:** landing-site-foundation#ac:root-belongs-to-landing, landing-site-foundation#ac:catalogue-relocation, landing-site-foundation#ac:english-home-single-url
**Depends-On:** 9, 10
**Status:** complete

Remove `/` from the Worker's public routing — the catalogue branch, the
`!binding` root branch, and the `PublicNotFoundError` /
`PublicProjectionUnavailableError` handling for `/` — and delete `landingPage()`
and `LANDING_REVISION` with the existing test that asserts their markup across
four degraded-binding cases. Serve the catalogue at `/competitions` with its
origin-neutrality and `PRODUCT_NAME` label intact. This is the task that makes
`/` return the English home, so it discharges the English-home AC. Watch `web`'s
vitest statement floor of 35.9: this deletes both a large test and the code it
covered, and the net direction is not obvious.

### Task 12: Kept-routes regression suite

**Id:** task-12
**Verifies:** landing-site-foundation#ac:kept-routes-unchanged, landing-site-foundation#ac:slashless-canonical-preserved
**Depends-On:** 11
**Status:** complete

Author the request-pipeline regression suite the Feature's testing strategy
names — new tests, not merely a re-run — proving `/api/*`,
`/api/v1/public/client-config`, `/assets/*`, `/games`, `/games/:slug`,
`/series/*` and `/competitions/:slug` serve exactly as before with their
existing statuses, security headers and cache-control; that protected responses
stay `private, no-store`; and that the existing trailing-slash normalisation
test passes unmodified. This proves isolation of the landing rollout at its
pre-Event-cutover baseline; it does not make Edition/Competition routes the
target model or prevent their later conversion to visibility-safe aliases under
`event-and-tournament-model`.

## Open Questions

1. Whether the route-manifest emitter (task 6) lands in `@sneat/astro` or starts
   local to Competios. `{defaultLocale, locales, sections, rootEntries}` with a
   derived `rootEntries` is exactly the shape ToGethered needs to retire its
   hand-maintained `LEGACY_SECTIONS`, so upstream is the better home — but it
   couples this plan to a package release. Local first, promoted after, is the
   safer sequencing.
2. Bare-section redirects are single-segment only, so a nested landing route
   would have no bare twin. That is correct for Competios, which has no legacy
   unprefixed URLs to keep alive, but the dependent pages Feature should know it
   before adding a nested section.

---
*This document follows the https://specscore.org/plan-specification*
