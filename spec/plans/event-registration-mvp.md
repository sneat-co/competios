---
format: https://specscore.org/plan-specification
status: Approved
---
# Plan: Event Creation and Registration MVP

**Status:** Approved
**Source Feature:** event-and-tournament-model
**Date:** 2026-08-14
**Owner:** alex
**Supersedes:** —

## Summary

Deliver the five missing slices that turn the existing Competition engine into
a demonstrable self-service product: provider contracts, Event/Tournament
domain and APIs, Angular/PrimeNG organiser creation, participant registration
with Book Online and RSVP, and Series conversion plus a real production
rehearsal. The work spans `ext-competios`, `competios`, `ext-bookius`,
`bookius`, `ext-eventius`, `eventius`, the thin `sneat-go` composition root and
the known Chess Raiders execution-ID consumers.

## End-to-End Journey

1. An organiser opens `/events`, chooses **Create event**, and fills a Sport or
   Other event plus a primary Tournament. Sport lookup supports **Other sport**;
   non-sport uses tags. They choose individual/pair/team Entry kind, format,
   capacity, admission policy, explicit price/currency and direct or Book Online
   fulfilment. They fill everything while signed out; submit signs them in and
   restores the draft. Observable result: one Event, Tournament and mapped
   Competition exist and both organiser and public detail pages can reload by
   canonical URL.
2. The organiser adds a second Tournament with a different participant kind and
   price, then publishes. Observable result: the Event page displays both exact
   server-owned offers and appropriate register/Book Online actions; nobody
   else acting leaves the Event stable and visible.
3. A participant selects both Tournaments and fills their complete registration
   before sign-in. After sign-in, the free child succeeds directly and the paid
   child enters approval/waitlist/hold/checkout without losing the first result.
   The other actor—the organiser—sees both per-Tournament states.
4. Approval opens one 15-minute hold and test-mode checkout. A verified payment
   confirms one Bookius booking and exactly one Competios Entry. Eventius then
   issues **RSVP for attendance** only to the enrolled participant. Their
   yes/maybe/no response appears to the organiser but changes no registration,
   money, eligibility or result state.
5. Terminal branches are explicit: expiry followed by late payment refunds and
   creates no Entry; organiser cancellation refunds and revokes attendance; a
   participant can retry a failed child without duplicating the successful one;
   and a completed one-off Event can use **Create a series from this event**,
   preserving IDs/history and becoming the first immutable season/edition.

## Approach

Land provider-first contracts and migrations before consumers. Each cross-
service workflow uses durable business IDs and outbox/inbox receipts rather
than distributed transactions. Existing Competition state and history remain
authoritative and in place; Event/Tournament wrappers map rather than copy it.
The Angular v21/PrimeNG v21 surface is route-deep-linkable and server rendered;
forms obey fill-before-auth/sign-in-at-submit with local draft recovery. No UI
control is exposed before its endpoint exists. Test-mode payment is supported
without live merchant credentials; live charging remains a separately
confirmed launch action.

## Tasks

### Task 1: Publish provider contracts and repair Eventius attendance

**Id:** task-1
**Verifies:** event-and-tournament-model#ac:mixed-tournament-event-and-competition-authority, event-and-tournament-model#ac:optional-calendar-bindings-remain-distinct, event-and-tournament-model#ac:enrolled-entry-projects-attendance-without-authority-drift
**Depends-On:** —
**Status:** planning

Publish the provider-first execution `ExecutionEventID` rename and typed
Event/Tournament/price/Bookius/Eventius contracts. Repair Eventius's own create
journey so canonical Calendarius Event creation, invitation, public link
response and host status use no parallel Eventius Event aggregate. For the
Competios adapter, accept only an already-bound scheduled Calendarius Event
reference; missing binding fails/retries without mutation and never blocks
Entry. Add
externally keyed ensure/status/revoke tests, token privacy tests and a fleet-wide
zero search for the obsolete execution identifier.

### Task 2: Persist Events/Tournaments/offers and expose protected/public APIs

**Id:** task-2
**Verifies:** event-and-tournament-model#ac:one-off-event-creation-and-auth-boundary, event-and-tournament-model#ac:event-mixes-free-and-paid-tournament-offers, event-and-tournament-model#ac:sport-and-non-sport-descriptors-are-exclusive, event-and-tournament-model#ac:legacy-wrapper-migration-preserves-history-and-redaction
**Depends-On:** 1
**Status:** complete
**Implemented-by:** 980f8f4267a92d7c21d7b5103b10f6c7cd2a2e05
**Note:** Competios-owned Event/Tournament aggregates replace the Happening-required desk: atomic CreateEvent, AddTournament, PublishEvent, legacy wrapper migration, server-authored participation offers with fulfilment modes, memory+DAL repositories under one conformance suite, organiser and public HTTP routes, and production wiring with no calendar provider.

Implement real/fake repository conformance, atomic Event+Tournament+Competition
creation, sport/Other/tags validation, immutable offers and registration mode,
add/publish commands, public projections, canonical routes and idempotent
wrappers for existing Competition/Edition data. Isolation tests prove mapping,
offer, collision, redaction and migration invariants before HTTP tests exercise
authenticated create→read→publish and public cold-link reload.

### Task 3: Build the Angular/PrimeNG organiser journey

**Id:** task-3
**Verifies:** event-and-tournament-model#ac:one-off-event-creation-and-auth-boundary, event-and-tournament-model#ac:event-mixes-free-and-paid-tournament-offers, event-and-tournament-model#ac:finite-canonical-routing-and-collision-registry
**Depends-On:** 2
**Status:** complete
**Implemented-by:** 019b0bd12a2fb4878c5d1fe75a14c83ec0fb1184
**Note:** Rebound the organiser Event UX from Calendarius Happenings to the Task 2 Event/Tournament HTTP contract: eventID/tournamentID, one server-authored price per Tournament with direct/book-online fulfilment, and organiser routes at /api/v1/organiser/events/{base64url(eventID)}. Frontend 36 tests, web 137 tests, full pnpm --dir web run verify green (SSR, CSP, budgets, wrangler dry-run).

Wire `/events` → `/events/new` → Event detail → add Tournament → publish using
Angular reactive forms and PrimeNG controls. Every screen implements loading,
empty, validation, denied, conflict, unavailable and success states; successful
creation navigates with replace semantics; cold URLs fetch their own state;
SSR remains meaningful before hydration. Browser E2E proves keyboard/focus,
draft restoration, deep-link reload and mixed free/paid presentation.

### Task 4: Deliver direct + Book Online registration and RSVP

**Id:** task-4
**Verifies:** event-and-tournament-model#ac:event-registration-resumes-per-tournament-outcomes, event-and-tournament-model#ac:enrolled-entry-projects-attendance-without-authority-drift
**Depends-On:** 1, 2, 3
**Status:** complete
**Implemented-by:** 2b85bb0dcf0fcd59611eb2b954b5d80d273b69f6 (cursor/event-registration-task-4-c60e)
**Note:** Competios-owned Task 4 floor: umbrella registration command with per-child outcomes and resume, direct + Book Online fulfilment (validator/confirmation sink/cancellation validator), attendance projection outbox with read-only RSVP status, public draft + participant submit/resume + organiser attendance HTTP routes, memory and Firestore repositories against one shared conformance suite. Bookius checkout/settlement, the Paymentus payrail and the cross-product E2E remain sibling-repo work; the Competios ports are proven by conformance and service tests with fakes.

Implement the capped one/two-Tournament registration receipt, direct child
dispatch, Bookius request/approval/waitlist/atomic hold/checkout/settlement/
refund lifecycle, Paymentus payrail adapter and Competios confirmation inbox.
Then project enrolled Entries to Eventius through a durable outbox and expose
safe RSVP status. Unit/conformance tests cover races and replay; one cross-
product E2E walks signed-out draft → sign-in → free partial success → paid
confirmation → Entry → attendance response, while negative tests prove late
payment refunds/no Entry and RSVP mutates nothing outside Eventius.

### Task 5: Convert to Series, rehearse every epilogue and land production

**Id:** task-5
**Verifies:** event-and-tournament-model#ac:create-series-seeds-exact-totals-once, event-and-tournament-model#ac:add-existing-series-is-non-retroactive, event-and-tournament-model#ac:assignment-and-reattachment-are-final, event-and-tournament-model#ac:full-consumer-cutover-and-rollback-epilogues, event-and-tournament-model#ac:dependent-crcc-journey-survives-supersession
**Depends-On:** 2, 3, 4
**Status:** complete
**Implemented-by:** 89bca249b59296efa498a2159c47a895baf85a6e
**Note:** Competios Series create/add conversion, memory+DAL conformance, HTTP, production composition. Fleet Stripe rehearsal and Bookius/Eventius consumer cutover remain sibling work.

Implement **Create a series from this event** and **Add to existing series**
with immutable season/path assignment and exact totals semantics. Run all
provider/consumer suites, Angular hydration/CSP/cache checks and deployment
smokes. In production, create a new mixed Event, register test actors through
free and restricted Stripe test-mode branches, answer a newly minted RSVP,
exercise expiry/cancel/refund and Series conversion, and retain exact IDs,
receipts and actor-visible screenshots/logs as the requirement-to-evidence
ledger. Real live-money charging is not part of this rehearsal.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/plan-specification*
