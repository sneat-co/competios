---
format: https://specscore.org/plan-specification
status: Executing
---
# Plan: CRCC tournament series MVP

**Status:** Executing
**Source Feature:** tournament-series-and-creator-programme
**Date:** 2026-08-05
**Owner:** codex
**Supersedes:** —

## Summary

Deliver a reusable Competios tournament-series and creator-programme capability,
then configure CRCC Season 1 as the first official Competios catalogue listing
on the required Calendarius Happening and standard Linkage model.
The journey starts with a public visitor while nobody has acted, crosses creator,
reviewer, organiser, community player, battle adapter and Telegram actors, and
ends with an immutable champion/history view plus a reusable next-Event path.

## Approach

First bind existing Space/link authority and evolve generic competition formats
without a second model. Then add programme facts and redacted projections, then
qualifier/roster composition, and finally configure surfaces and prove the
complete cross-actor journey. Each layer introduces durable contracts and
conformance before the next surface relies on it. The shipped
Series→Edition→Competition model is migration input, not a greenfield premise.
`event-and-tournament-model` owns the provider-first Happening/Linkage contract,
profile migration, route registry, writer fence and aliases. Every hierarchy
node is a Happening: Series/Cup root → Edition → Tournament → Contest; standard
Sneat Linkage reciprocal roles are sole parent/child authority, while
Competios owns only Competition/Contest-Battle execution profiles. Each node
resolves its canonical Calendarius price. `SeriesHappeningID` keys the root
profile/scoring/totals and `SeriesSpaceID` is owning Space only; no task may add
a Competios parent field/table or price amount/currency. This Plan retains
already-valid creator programme, consent, qualification, roster and battle
scope, but its canonical route and final end-to-end work cannot complete until
that Feature's cutover gate is satisfied.

The provider-owned Calendarius transaction creates or attaches Happenings and
reciprocal Linkage/`RelatedIDs` only. A receipt-keyed, durable Competios phase
then commits mappings, profiles, routes, scoring and totals; it is not a shared
cross-module transaction. Task 9 must prove a failure between phases leaves the
new or newly attached Edition draft, non-public and non-commandable, that an
identical retry completes each receipt exactly once, and that no partial route,
registration state or Competios parent authority appears.

## Tasks

### Task 1: Establish series capability and official discovery

**Id:** task-1
**Verifies:** tournament-series-and-creator-programme#ac:series-capability-and-public-crcc-discovery
**Depends-On:** —
**Status:** in_progress

Define typed `SeriesHappeningID` as the canonical root Series/Cup Happening
identity and key for profile/scoring/totals, with `SeriesSpaceID` (wire field
`seriesSpaceID`) retained only as the validated owning Space; add trusted
Happening/capability/link/trust ports, catalogue rank and
typed qualifier relation reference. Verify the null journey: an empty catalogue
is safely readable and spoofed CRCC name/slug is never official.

### Task 2: Deliver competios.com public routes

**Id:** task-2
**Verifies:** tournament-series-and-creator-programme#ac:competios-route-and-cache-contract, tournament-series-and-creator-programme#ac:exact-node-rsvp-booking-and-recurrence-boundaries
**Depends-On:** 1, 9
**Status:** planning

Implement catalogue and Series/Cup, Edition and nested Tournament Happening
routes from redacted projections in the Cloudflare root mount. Resolve
hierarchy only from Linkage and price only from the exact target Happening
boundary. Verify Eventius receives `{spaceID, happeningID}` and Bookius resolves
`{spaceID, happeningID, priceID, happeningVersion}`, never a parent price; prove
RSVP/booking/payment cannot create eligibility or progression.
Register shipped
Edition/Competition paths as visibility-safe permanent aliases. Verify the
global route grammar/registry, revision-safe public cache, no-store protected
responses and Telegram deep links that preserve no private context. Existing
Edition route work is retained as migration input, never the final canonical
contract.

### Task 3: Build creator programme and commitment lifecycle

**Id:** task-3
**Verifies:** tournament-series-and-creator-programme#ac:full-creator-to-champion-journey
**Depends-On:** 1
**Status:** in_progress

Implement application/review and separate invitation, acceptance and
confirmation state machines with one current application and atomic capacity
reservation. Prove the creator and reviewer cross-actor path, including that
approval does not consume capacity.

### Task 4: Enforce null-action and private-data branches

**Id:** task-4
**Verifies:** tournament-series-and-creator-programme#ac:null-action-and-privacy-branches
**Depends-On:** 3
**Status:** in_progress

Add separate consents, moderator hide, withdrawal and redacted projections.
Verify hidden, declined, unconsented and unaccepted creators neither leak
private data nor consume a public metric/count or confirmed capacity slot.

### Task 5: Make public creator metrics reproducible

**Id:** task-5
**Verifies:** tournament-series-and-creator-programme#ac:honest-metrics-and-moderation
**Depends-On:** 3, 4
**Status:** in_progress

Persist primary-channel observations with source, freshness and verification
state, then calculate consented public aggregates from a rule-versioned receipt.
Verify a recomputation, moderator hide and self-reported label without
cross-platform double counting.

### Task 6: Compose qualifier provenance and event-local parties

**Id:** task-6
**Verifies:** tournament-series-and-creator-programme#ac:qualifier-correction-and-roster-integrity
**Depends-On:** 1, 3
**Status:** in_progress

Add created/linked/manual qualifier evidence, append-only champion correction
and exact creator/community-champion entry roster. Add the Competios-owned,
deployment/job/purpose-authorised bounded qualification-link outbox repair
worker with a pending-only index and at-least-once acknowledgement. Verify safe
correction races, mirror retry/crash/concurrency repair, distinct role
cardinality, one main slot and the post-play adjudication fence. Verify every
writer maintains the pending-only index from its first write and that a
deliberately unindexed implementation fails conformance; no backfill or
migration cursor is created.

### Task 7: Extend existing knockout and battle adapter paths

**Id:** task-7
**Verifies:** tournament-series-and-creator-programme#ac:bye-capable-bracket-and-battle-boundary
**Depends-On:** 1, 6
**Status:** in_progress

Extend the existing graph/seeding engine with audited explicit byes and bind
actual pairings to the authenticated battle adapter. Verify a non-power-of-two
bracket, unauthorised result rejection and manual result adjudication.

### Task 8: Prove cross-surface retry and authority safety

**Id:** task-8
**Verifies:** tournament-series-and-creator-programme#ac:cross-actor-surface-concurrency
**Depends-On:** 2, 3, 4, 5, 6, 7
**Status:** planning

Run web/Telegram duplicate-callback, stale-version, conflicting-command-ID and
authority-loss conformance against the programme, qualifier and public-surface
operations. Verify current authorisation precedes replay detail.

### Task 9: Prove and execute the Event/Tournament contract cutover

**Id:** task-9
**Verifies:** tournament-series-and-creator-programme#ac:event-tournament-contract-cutover, tournament-series-and-creator-programme#ac:exact-node-rsvp-booking-and-recurrence-boundaries
**Depends-On:** 1
**Status:** planning

Regenerate the complete Series/Edition, Competition create/enrollment and
execution-event consumer inventory. Execute this provider-first release order:

1. in `ext-competios`, rename execution-lifecycle `EventID` to
   `ExecutionEventID`, update `contract4competios` package tests and
   `contract4competiostest/{fixtures.go,event_conformance.go,canonical_fixtures_test.go}`,
   then publish the provider contract without an aggregate-facing `HappeningID`;
2. update Competios execution consumers/tests and
   `chessraiders/server-go/facade4chess/{competition.go,types.go,competios_execution_e2e_test.go}`
   plus `chessraiders/server-go/dal4chess/store.go` to consume that release;
3. update `sneat-go/pkg/modules/competios/{execution_grants_test.go,production_composition_test.go}`
   and prove host grant/ingress/composition wiring against the consumed release;
4. require a fleet-wide zero-result search for the exact reference
   `contract4competios.EventID`; only then may `ext-competios` publish
   `HappeningID` and the additive Happening/Linkage contracts.

After that gate, add Happening profile/Linkage/mapping/route/migration
conformance; fence old writers; migrate shipped records without copying results
or changing totals/redaction; then switch domain, application, host, Telegram
and route consumers in order. Conformance must prove same-Space, one-parent,
acyclic reciprocal Linkage, immutable first-release attachment, derived
projection non-authority, independent canonical price resolution, and rejection
of every Competios parent or price store. It must also prove that any edition
which registers, prices, routes or contains child Tournaments is a durable
Edition Happening with reciprocal Linkage and never only a recurrence
occurrence. The inventory must also name
`chessraiders/server-go/series4chess/{config.go,series_test.go}`, whose current
`ReferenceBootstrapConfig.EditionSpec` and card `EditionSlug` are pre-cutover
consumers. After the provider release, its bootstrap must emit the validated
owning `SeriesSpaceID`, canonical `SeriesHappeningID`, Edition and Tournament
Happenings, reciprocal
Linkage receipts, Competition, immutable Tournament-Happening↔Competition
mapping and season descriptor, and its card/navigation must target Happening
routes. Keep permanent public aliases, and require
a zero-caller scan before retiring Edition storage or indexes. Prove
provider-first ordering, execution/Happening-ID non-interchange, plus both
pre-switch and post-switch rollback branches.

### Task 10: Configure CRCC and run both epilogues end to end

**Id:** task-10
**Verifies:** tournament-series-and-creator-programme#ac:completed-and-divergent-epilogues
**Depends-On:** 1, 2, 3, 4, 5, 6, 7, 8, 9
**Status:** planning

Bootstrap CRCC as a Series/Cup Happening tree then execute public discovery →
application/consent → review, invite, accept, confirm → qualifier winner → duo
→ 8+ team bracket → Contest Happening/Battle → champion/history. Separately
close a community series and create its next Edition Happening, proving it does
not inherit CRCC trust, branding or creator data.

## Open Questions

None blocking. Task 1 uses an ordinary `space` Space with the `competios` module
enabled and a Competios-owned typed qualifier relation mirrored through Linkage.
Task 3 uses one Series-programme application with Event-scoped commitments;
task 4 enforces immediate public hiding and the MVP's 90-day post-terminal
private-data redaction policy.

---
*This document follows the https://specscore.org/plan-specification*
