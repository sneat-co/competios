---
format: https://specscore.org/feature-specification
status: Approved
---

# Feature: Angular web application

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/angular-web-application?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/angular-web-application?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/angular-web-application?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/angular-web-application?op=request-change) |
**Status:** Approved
**Date:** 2026-08-14
**Owner:** alex
**Source Ideas:** —
**Supersedes:** —

## Summary

Replace every Competios.com presentation surface with one Angular and PrimeNG application using route-appropriate SSR, prerendering, hydration and client rendering on the existing Cloudflare Worker.

## Problem

Competios.com is presently three presentation systems in one deployment:
static Astro marketing pages, HTML strings rendered by the Cloudflare Worker,
and a small browser script that owns protected forms. Navigation, design,
accessibility and application state must therefore be implemented repeatedly,
while the shipped competition-draft and entry capabilities have no complete
web journey at all.

Adding Angular only for a new organiser console would preserve this split. It
would also make future Event registration and child Tournament entry flows look
like a separate product from discovery, brackets and results. The web surface
needs one application architecture without giving up meaningful first-response
HTML, the existing security headers, public cacheability or the single
Cloudflare deployment.

## Behavior

### End-to-end journey

A visitor follows an existing catalogue, search or shared link to a public
competition. The first response already contains its title, entrants and
results, so the page remains useful before JavaScript runs. Angular then
hydrates that exact DOM; the visitor can inspect a knockout bracket, open a
contest, return to the catalogue or continue through the related series
without a page being replaced during hydration.

An organiser enters through the same application, completes an Event or
Tournament form without signing in, signs in only on submit, and sees the
created record's detail screen. A direct link or refresh reconstructs every
screen from URL identifiers rather than router state. Those creation journeys
activate only after their Event-registration and Tournament-entry contracts
are approved and exposed by the backend; this Feature does not invent them in
the browser.

At the terminal state, every participant and organiser sees the completed
Tournament, authoritative standings and champion. One visitor closes the page
without any further action; another shares or revisits its canonical URL and
receives the same terminal projection.

### Route-by-route cutover

#### REQ: one-angular-surface

All Competios.com presentation routes use one Angular and PrimeNG application.
The migration is route-by-route, but the terminal state is a full cutover:

- the Astro renderer and its duplicate layout/navigation are removed;
- Worker HTML-string page renderers and their dedicated browser DOM controller
  are removed;
- no public, registration, organiser or administration route retains a caller
  of either former renderer;
- `/api/*` remains the application boundary and `/assets/*` remains the static
  asset namespace.

During route-by-route delivery, each Plan names every retained legacy route,
its rollback control and the task that removes the coexistence. The Feature
cannot become Stable while any legacy presentation caller or temporary preview
route remains.

#### REQ: route-appropriate-rendering

The Angular application selects rendering per route: stable marketing content
may be prerendered; public projection-backed pages are server-rendered;
authenticated workspaces use client rendering or a server-rendered public
shell that contains no private projection. Server-rendered and prerendered
pages hydrate into the same DOM and subsequent navigation uses the Angular
router.

Every route remains directly refreshable. An SSR failure returns the same
explicit 404 or 503 class the route previously returned; it never silently
falls through to a marketing page or an empty client shell.

#### REQ: single-cloudflare-release

Angular browser assets and the server renderer ship in the existing
`competios-com` Cloudflare Worker artifact. The service binding, Custom
Domains, route order, canonical redirects and one-deploy/one-rollback property
remain intact. No Firebase Hosting target or second path Worker is introduced.

#### REQ: hydration-integrity

The first response contains real page content and Angular hydration metadata.
Hydration reuses that DOM without mismatch warnings or visible replacement.
All executable JavaScript and CSS are same-origin external assets; server and
browser render the same structure. Direct DOM manipulation is not used inside
Angular-owned markup.

Public projection data may be transferred to the browser only in an inert,
escaped representation. Authorisation headers, cookies, private responses and
`private` or `no-store` data are never serialized into HTML or Angular's
transfer cache.

#### REQ: prime-components-behind-view-models

PrimeNG supplies the shared interactive components and theme on every Angular
route, but domain projections do not depend on PrimeNG types. A view-model
adapter selects a renderer by competition format.

PrimeNG OrganizationChart may render a validated single-elimination
qualification tree. Round-robin, Swiss, group, double-elimination and custom
formats must use their own compatible renderer rather than being coerced into
an organization tree. If a knockout projection lacks enough progression links
to build an unambiguous tree, the page renders accessible round groups instead.

#### REQ: measurable-performance-boundary

The existing 30 KiB gzip budget for the legacy `assets/site.js` remains
unchanged while any caller remains. Angular has a separate explicit initial
browser budget, reports its lazy chunks, and imports PrimeNG components
individually. A route cutover cannot make an existing budget pass by deleting
approved behavior.

#### REQ: current-domain-language

The Angular foundation consumes current public Competition projections without
renaming stored entities. The future product journey uses the founder's terms:
an Event is the umbrella and owns registration; an Event contains one or more
Tournaments; a Tournament owns individual, pair or team Entries. A sport Event
requires a sport lookup, including `Other sport` with a required free-text
name; a non-sport Event uses free-form tags. One Event may contain both
individual and team Tournaments.

Those terms become interactive creation fields only through an approved domain
contract. Until then, the Angular route labels current Competition projections
truthfully and does not persist a speculative Event model.

## Architecture

The existing Worker remains the outer request handler and API proxy. It fetches
public projections through the service binding and passes request-scoped,
public data to Angular's web-standard server engine. Angular returns a complete
`Response`; the Worker preserves canonical ETags, cache policy and security
headers before responding. Browser bundles are emitted under `/assets/` and
merged into the same static-assets directory as every other release asset.

Angular application code depends on typed presentation contracts. Format
adapters translate those contracts into PrimeNG-facing view models, keeping
the domain and API packages independent of component-library types.

## Dependencies

- competition-drafts-and-presentation
- landing-site-foundation

## Acceptance Criteria

### AC: public-page-hydrates-without-replacement

**Given** a public knockout Competition projection with entrants and fixtures
**When** its canonical URL is requested with JavaScript disabled
**Then** the returned HTML visibly contains the title, entrants, fixtures and
navigation back to the catalogue.

**When** JavaScript loads
**Then** Angular reports successful hydration, the original root DOM node is
reused, and selecting or collapsing an eligible bracket node updates the page.

*Verifies REQ: hydration-integrity; REQ: prime-components-behind-view-models.*

### AC: every-route-is-deep-linkable

**Given** an Angular-owned public or protected route
**When** a visitor opens it directly or refreshes it without router state
**Then** the screen reconstructs from URL identifiers and returns its explicit
success, not-found, unavailable or unauthorised state.

*Verifies REQ: route-appropriate-rendering.*

### AC: worker-contract-survives-cutover

**Given** a route immediately before and after its Angular cutover
**When** its GET, HEAD, conditional GET, trailing-slash and failure cases run
**Then** status, canonical location, ETag behavior, public/private cache policy
and security headers remain equivalent except for reviewed presentation bytes.

**When** the deploy artifact is inspected
**Then** the Angular server renderer and browser assets are in the one
`competios-com` Worker release and no second host or Firebase Hosting target
exists.

*Verifies REQ: single-cloudflare-release; REQ: hydration-integrity.*

### AC: formats-keep-their-shape

**Given** knockout, round-robin and unsupported/custom projections
**When** their bracket or standings area renders
**Then** only an unambiguous knockout uses OrganizationChart, round-robin uses
authoritative standings, and every unsupported shape gets an accessible
non-tree fallback without losing fixtures.

*Verifies REQ: prime-components-behind-view-models.*

### AC: private-data-never-enters-html

**Given** an authenticated organiser route or any upstream response marked
`private`, `no-store` or carrying credentials
**When** the server response and Angular transfer state are inspected
**Then** no token, cookie, private projection or protected command result is
present in the HTML or a shared cache entry.

*Verifies REQ: route-appropriate-rendering; REQ: hydration-integrity.*

### AC: budgets-remain-load-bearing

**Given** both legacy and Angular browser entry points during the cutover
**When** the production build runs
**Then** each is measured against its own declared gzip budget and lazy chunks
are reported separately.

*Verifies REQ: measurable-performance-boundary.*

### AC: full-cutover-leaves-one-renderer

**Given** every listed route has reached parity
**When** this Feature is proposed for Stable
**Then** repository search and end-to-end navigation prove there are no callers
of Astro pages, Worker HTML-string page renderers or the legacy DOM controller,
and their packages, build steps and temporary preview routes are removed.

*Verifies REQ: one-angular-surface.*

### AC: product-language-does-not-drift

**Given** an Event with a sport selected from lookup or entered through `Other
sport`, and child Tournaments with different entrant structures
**When** creation support is enabled by its approved backend contract
**Then** registration belongs to the Event, each individual/pair/team
participation belongs to its Tournament as an Entry, and the same Event can
show both individual and team Tournaments.

**Given** the backend contract is not yet approved or available
**When** the Angular foundation renders current data
**Then** it does not submit or persist speculative Event fields.

*Verifies REQ: current-domain-language.*

## Rehearse Integration

No Rehearse stubs are scaffolded. This repository has no Rehearse harness, and
the pilot ACs are discharged by Angular unit tests, Worker request-pipeline
tests and the browser hydration journey named in the source Plan. Recorded
deliberately, not by omission.

## Open Questions

- Does PrimeNG OrganizationChart remain the knockout renderer after the pilot,
  or does its top-down hierarchy/mobile behavior require a dedicated bracket
  component? The pilot decides; other formats are unaffected.
- Which approved Feature will own the Event aggregate and sport lookup contract
  before the creation journey is activated? This is a domain ownership
  decision, not a frontend inference.

---
*This document follows the https://specscore.org/feature-specification*
