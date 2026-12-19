---
format: https://specscore.org/plan-specification
status: Executing
---
# Plan: Angular hydration pilot

**Status:** Executing
**Source Feature:** angular-web-application
**Date:** 2026-08-14
**Owner:** codex
**Supersedes:** —

## Summary

Cut over the existing canonical public Competition detail route to an Angular
v21 SSR application that hydrates PrimeNG components in the browser. For
knockout data, the route evaluates PrimeNG OrganizationChart behind a typed
view-model adapter; every projection retains a readable round-group fallback.

This is a route slice, not permanent dual presentation. There is no preview
alias. `/competitions/:slug` changes renderer in place, while its public API,
URL, cache semantics and failure behavior stay fixed. The educational route slice
is `/tournament-formats` and `/tournament-formats/:formatSlug`; it is not an
Event list. The future public model keeps separate IDs: `/events/:eventSlug` is
the Event, `/events/:eventSlug/tournaments/:tournamentSlug` is a child Tournament,
and a single-tournament Event embeds its `primaryTournamentId` without making the
two IDs identical.

## Approach

### Journey and observable results

1. A visitor opens `/competitions` and follows an existing competition link.
   **Good result:** `/competitions/:slug` returns meaningful Angular SSR HTML
   before anybody does anything else.
2. Angular hydrates that DOM. **Good result:** a knockout bracket node can be
   selected or collapsed without a hydration mismatch or root replacement;
   non-knockout fixtures remain fully visible in the fallback presentation.
3. The visitor opens a battle/series link or returns to `/competitions`.
   **Good result:** the existing canonical destination opens and a refresh of
   either URL reconstructs the same state.
4. The competition completes. **Good result:** the terminal projection shows
   its champion and authoritative results to every visitor.
5. Divergent epilogues: one visitor closes the page with no further action;
   another shares the canonical URL. **Good result:** closing requires no
   cleanup action, and the shared/deep-linked page returns the same terminal
   server-rendered projection.

### Cutover boundary

The pilot replaces and removes only the Competition detail renderer and the
view helpers used solely by it. It intentionally retains these consumers for
later route-slice Plans: Astro `/` and locale/marketing routes; the
`/competitions` catalogue; `/games*`; `/series*`; protected application,
reviewer and organiser routes; and the legacy browser controller while those
protected forms still call it.

Rollback is one release rollback to the immediately preceding Worker artifact.
No database or API contract changes, migrations or dual-written records occur.
The retained renderers must be removed before the `angular-web-application`
Feature reaches Stable; each subsequent route slice names its own replacement
task. The 30 KiB legacy script budget remains until its final caller is removed.

The build uses the repository-standard Angular v21.2 line with TypeScript
v5.9 and PrimeNG v21 in unstyled mode; CSP-required PrimeNG base rules live in
the external application stylesheet. Angular browser and server bundles join
the existing single Worker artifact. Public projection data is supplied
as request context and an inert escaped bootstrap value; Angular never fetches
the same projection a second time merely to hydrate.

## Tasks

### Task 1: Add the isolated Angular build boundary

**Id:** task-1
**Verifies:** angular-web-application#ac:budgets-remain-load-bearing
**Depends-On:** —
**Status:** in_progress

Add the Angular/PrimeNG application build, compatible TypeScript compiler,
external browser assets and server entry to the existing `web` package. Keep a
separate Angular gzip budget and copy its output into the one assembled Worker
distribution.

### Task 2: Build the typed Competition page and format adapter

**Id:** task-2
**Verifies:** angular-web-application#ac:public-page-hydrates-without-replacement, angular-web-application#ac:formats-keep-their-shape
**Depends-On:** 1
**Status:** planning

Render overview, entrants, fixtures, standings and champion from the existing
`PublicCompetitionProjection`. Convert only unambiguous knockout fixture graphs
to OrganizationChart nodes; keep semantic round groups as the fallback and
provide a visible hydrated selection/collapse result.

### Task 3: Cut over the canonical Worker route

**Id:** task-3
**Verifies:** angular-web-application#ac:worker-contract-survives-cutover, angular-web-application#ac:every-route-is-deep-linkable, angular-web-application#ac:private-data-never-enters-html
**Depends-On:** 1, 2
**Status:** planning

Pass the already-fetched public projection into the request-scoped Angular SSR
engine, replace the old Competition detail renderer, and preserve GET/HEAD,
ETag, cache, redirect, 404/503 and CSP behavior. Remove renderer code that has
no remaining caller.

### Task 4: Prove SSR, hydration and navigation end to end

**Id:** task-4
**Verifies:** angular-web-application#ac:public-page-hydrates-without-replacement, angular-web-application#ac:worker-contract-survives-cutover, angular-web-application#ac:every-route-is-deep-linkable
**Depends-On:** 3
**Status:** planning

Add isolation tests for view-model shapes and Worker contract parity, then run
a browser journey against the local Worker. Assert meaningful initial HTML,
Angular hydration metadata, no hydration warning/root replacement, interactive
PrimeNG behavior, direct refresh and both exit links.

### Task 5: Review, release and terminalize the pilot

**Id:** task-5
**Verifies:** angular-web-application#ac:budgets-remain-load-bearing
**Depends-On:** 4
**Status:** planning

Run the full web pre-push path, obtain independent code/spec review, land the
route slice on `origin/main`, verify target CI, and remove the task branch and
worktree through WB.

## Deferred AC Coverage

- angular-web-application#ac:full-cutover-leaves-one-renderer — this pilot
  removes the legacy renderer for one canonical route; later route-slice Plans
  remove the explicitly retained Astro, Worker-string and browser-controller
  consumers before the Feature can become Stable.
- angular-web-application#ac:product-language-does-not-drift — Event
  registration, sport lookup and child Tournament creation remain deferred
  until their owning domain Feature and API contract are approved; this pilot
  consumes the existing read-only Competition projection without renaming it.

## Open Questions

- The OrganizationChart decision remains open until Task 4 measures its
  keyboard behavior, hydration stability and mobile overflow. Failure keeps
  the accessible round-group renderer and removes OrganizationChart rather
  than weakening the route.

---
*This document follows the https://specscore.org/plan-specification*
