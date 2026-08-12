---
format: https://specscore.md/plan-specification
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
then configure CRCC Season 1 as the first official Competios catalogue listing.
The journey starts with a public visitor while nobody has acted, crosses creator,
reviewer, organiser, community player, battle adapter and Telegram actors, and
ends with an immutable champion/history view plus a reusable next-edition path.

## Approach

First bind existing Space/link authority and evolve generic competition formats
without a second model. Then add programme facts and redacted projections, then
qualifier/roster composition, and finally configure surfaces and prove the
complete cross-actor journey. Each layer introduces durable contracts and
conformance before the next surface relies on it. A read-only inventory must
confirm the greenfield premise, then every provisional reader/writer/client
cuts over together.

## Tasks

### Task 1: Establish series capability and official discovery

**Id:** task-1
**Verifies:** tournament-series-and-creator-programme#ac:series-capability-and-public-crcc-discovery
**Depends-On:** —
**Status:** in_progress

Define `seriesSpaceID`, trusted capability/link/trust ports, catalogue rank and
typed qualifier relation reference. Verify the null journey: an empty catalogue
is safely readable and spoofed CRCC name/slug is never official.

### Task 2: Deliver competios.com public routes

**Id:** task-2
**Verifies:** tournament-series-and-creator-programme#ac:competios-route-and-cache-contract
**Depends-On:** 1
**Status:** in_progress

Implement catalogue, series, edition, general competition and historical short
alias routes from redacted projections in the Cloudflare root mount. Verify
canonical redirects, revision-safe public cache, no-store protected responses
and Telegram deep links that preserve no private context.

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

### Task 9: Prove and execute the greenfield contract cutover

**Id:** task-9
**Verifies:** tournament-series-and-creator-programme#ac:greenfield-contract-cutover
**Depends-On:** 1, 2, 7
**Status:** planning

Record zero deployed documents/production old clients and inventory every
provisional reader, writer, route and fixture. Cut them to the series and
bye-capable contract in one change, delete the superseded shapes, and verify no
old symbol, dual decoder or partially linked series/edition remains. Stop for a
founder decision if the zero-data evidence is false.

### Task 10: Configure CRCC and run both epilogues end to end

**Id:** task-10
**Verifies:** tournament-series-and-creator-programme#ac:completed-and-divergent-epilogues
**Depends-On:** 1, 2, 3, 4, 5, 6, 7, 8, 9
**Status:** planning

Bootstrap CRCC then execute public discovery → application/consent → review,
invite, accept, confirm → qualifier winner → duo → 8+ team bracket → battle →
champion/history. Separately close a community series and create its next
edition, proving it does not inherit CRCC trust, branding or creator data.

## Open Questions

None blocking. Task 1 uses an ordinary `space` Space with the `competios` module
enabled and a Competios-owned typed qualifier relation mirrored through Linkage.
Task 3 uses one series-programme application with edition-scoped commitments;
task 4 enforces immediate public hiding and the MVP's 90-day post-terminal
private-data redaction policy.

---
*This document follows the https://specscore.md/plan-specification*
