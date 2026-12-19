---
format: https://specscore.org/plan-specification
status: Implemented
---
# Plan: Tournament format explorer delivery

**Status:** Implemented
**Reconciled:** 2026-08-14
**Source Feature:** tournament-format-explorer
**Date:** 2026-08-14
**Owner:** codex
**Supersedes:** —

## Summary

Deliver the first Angular SSR/hydration proof as a public tournament-format
explorer. It introduces `/tournament-formats` and canonical detail routes without
claiming them as Event routes or changing Event/Tournament identity. The Angular
pilot remains responsible for mounting Angular in the existing Worker and for the
event/tournament detail cutover; this Plan supplies reusable public components,
typed scenarios and route-level evidence for that work.

The Event/Series route decision is recorded for integration planning only:
Series has `/series/:seriesSlug`; recurring Event editions use
`/events/:seriesSlug/<immutable-edition-path>`; child Tournaments append
`/tournaments/:tournamentSlug`; one-off Events use `/events/:eventSlug`.
The explorer creates none of these records and exposes no speculative mutation.

## Approach

### Journey and observable results

1. A visitor follows public navigation to `/tournament-formats`.
   **Good result:** the gallery response is meaningful before JavaScript runs:
   each format has its description, a compact middle-of-progress semantic demo
   and a detail link.
2. The visitor selects “Learn this format” or opens a shared detail link.
   **Good result:** `/tournament-formats/:formatSlug` reconstructs from the URL,
   shows rules and trade-offs, and starts at an informative middle state.
3. The visitor chooses Previous, Next or Play/Pause.
   **Good result:** the deterministic snapshot changes, its hint explains who
   advances or is eliminated, and the accessible live description changes with it.
4. At a terminal snapshot, one visitor returns to formats while another shares
   the URL. **Good result:** both routes are real destinations; the shared URL
   opens to the same default scenario without client-only state.

The gallery and detail components use one immutable, typed registry. Each
snapshot has semantic fixtures and optional standings. The visual projection is
format appropriate: no Swiss, round-robin, group or double-elimination graph is
forced through a single-elimination tree adapter. CSS transitions are an optional
enhancement and are disabled by `prefers-reduced-motion`.

## Tasks

### Task 1: Define the public scenario contract and content

**Id:** task-1
**Verifies:** tournament-format-explorer#ac:every-format-has-a-shareable-scenario, tournament-format-explorer#ac:format-shapes-remain-truthful
**Depends-On:** —
**Status:** complete

Create a typed registry covering the five initial formats, with deterministic
competitors, middle-start snapshots and truthfully shaped semantic fixtures or
standings. Unit test transitions and invariants, including unknown format lookup.

### Task 2: Build SSR-readable gallery and detail routes

**Id:** task-2
**Verifies:** tournament-format-explorer#ac:public-gallery-is-useful-before-hydration, tournament-format-explorer#ac:progression-is-explained-accessibly, tournament-format-explorer#ac:availability-is-explicit-and-honest
**Depends-On:** 1
**Status:** complete

Build shared mini and full scenario components, wire the gallery and detail route
flow, and provide keyboard controls, visible focus, aria-live summaries and
reduced-motion styles. Deep-link and control component tests prove the entry and
exit arrows in the flow.

### Task 3: Join the existing Worker SSR route slice and prove delivery

**Id:** task-3
**Verifies:** tournament-format-explorer#ac:public-gallery-is-useful-before-hydration, tournament-format-explorer#ac:every-format-has-a-shareable-scenario
**Depends-On:** 1, 2
**Status:** complete

The Angular hydration pilot mounts the built routes into the single Worker
artifact, preserving route headers, assets, fallback and cache semantics. Add
Worker integration assertions for SSR markup and browser hydration evidence in
that route-slice task; no second host or static-only parallel presentation is
introduced.

## Open Questions

See the source Feature's Open Questions. This Plan completes the format-explorer
Worker mount; later Angular pilot tasks own the Competition/Tournament cutover.

---

## Resolution

**Reconciled Draft → Implemented outside the tracked `change-status` flow** (3 task(s) marked complete; this did not walk the legal-transition matrix).

Angular route slice, Worker mount, scenario controls and targeted verification completed on angular-hydration-spike.

Evidence: frontend:pnpm-test, web:pnpm-test, web:pnpm-build
*This document follows the https://specscore.org/plan-specification*

---
*This document follows the https://specscore.org/plan-specification*
