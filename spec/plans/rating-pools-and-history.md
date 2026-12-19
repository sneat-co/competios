---
format: https://specscore.org/plan-specification
status: Draft
---
# Plan: Rating pools and history

**Status:** Draft
**Source Feature:** automated-competitions/rating-pools-and-history
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —
**Parent:** automated-competitions-mvp

## Summary

Deliver game-agnostic rating pools, immutable result events, pool-wide Glicko-2
periods, recalculable snapshots/history and public uncertainty without allowing
rating to affect Cup standing.

## End-to-end journey

| Stage | Action or null action | Observable good result | Isolation proof |
|---|---|---|---|
| Configure | An organiser freezes one compatible pool/algorithm/period policy. | Visitors can identify the pool; incompatible source/runtime/state results cannot enter it. | Selector and immutable-config tests. |
| Accept result | Cup or ladder accepts a configured rateable result. | Cup state completes immediately and one rating outbox fact names exact participant versions. | Rating-worker-down transaction test. |
| Calculate | The pool-wide period closes. | Rating/RD/volatility match reference vectors and current/history snapshots expose their source cursor/checksum. | Glicko-2 vectors and deterministic ordering tests. |
| Fail/rebuild | The worker fails or an audited correction requires recalculation. | Old history remains; retry applies once; a new run rebuilds byte-identically without replaying a game. | Bad adapter, retry and clean rebuild tests. |
| Revisit | A bot changes version or enters another Cup. | Its participant rating continues with version-annotated events; Cup table remains ordered only by Cup results. | Public projection and opposite-order standing/rating test. |

## Approach

Freeze the pool identity, rating observation unit and pool-wide period boundary
through simulation first. Implement append-only events/outbox before the pure
algorithm adapter, then disposable materialisations and public projections.
Use reference vectors and a deliberately wrong adapter. No per-game rating
columns, synchronous result mutation or participant-local period ambiguity.

## Tasks

### Task 1: Simulate and freeze pool/period/result-unit policy

**Id:** task-1
**Verifies:** automated-competitions/rating-pools-and-history#ac:cup-standing-never-reads-rating, automated-competitions/rating-pools-and-history#ac:compatible-pool-boundary
**Depends-On:** —
**Status:** planning

Model compatible game/rules/runtime/source/state selectors, initial defaults,
pool-wide UTC/Cup periods, late-result/correction order and whether Cup input is
each battle or one paired outcome. Prove opposite Cup/rating orders and freeze
the selected policy before schema or UI work.

### Task 2: Build the immutable rating ledger and result outbox

**Id:** task-2
**Verifies:** automated-competitions/rating-pools-and-history#ac:result-and-rating-failure-isolation, automated-competitions/rating-pools-and-history#ac:compatible-pool-boundary
**Depends-On:** 1
**Status:** planning

Persist idempotent events from immutable effective results with pool, exact
versions, ranks/scores, algorithm configuration and canonical order. Result
acceptance writes only an outbox item; outage/retry/void/supersession cannot
block Cup completion or duplicate rating input.

### Task 3: Implement and conform the pure Glicko-2 adapter

**Id:** task-3
**Verifies:** automated-competitions/rating-pools-and-history#ac:glicko-reference-vectors
**Depends-On:** 1
**Status:** planning

Implement rating/RD/volatility calculation with frozen tolerance, draws,
inactivity and pool-wide batches using published vectors. Run the same suite
against the real adapter and a deliberately wrong order/formula implementation.

### Task 4: Materialise, recalculate and preserve version history

**Id:** task-4
**Verifies:** automated-competitions/rating-pools-and-history#ac:deterministic-recalculation, automated-competitions/rating-pools-and-history#ac:version-history-remains-visible
**Depends-On:** 2, 3
**Status:** planning

Build disposable current/history snapshots with source cursor/count/checksum.
Clean recalculations create a run namespace, compare byte-identical checksums
and switch publication only by configured action; old runs and version-labelled
events remain addressable.

### Task 5: Publish clearly separated rating projections

**Id:** task-5
**Verifies:** automated-competitions/rating-pools-and-history#ac:cup-standing-never-reads-rating, automated-competitions/rating-pools-and-history#ac:version-history-remains-visible
**Depends-On:** 4
**Status:** planning

Expose participant rating, uncertainty/provisional label and version-annotated
history under one named pool. Cup pages label rating separately and never sort,
seed retroactively or resolve a Cup tie with it. Redact hidden pools/events.

### Task 6: Prove failure isolation, rebuild and release

**Id:** task-6
**Verifies:** automated-competitions/rating-pools-and-history#ac:result-and-rating-failure-isolation, automated-competitions/rating-pools-and-history#ac:deterministic-recalculation
**Depends-On:** 5
**Status:** planning

Run result-accepted/worker-down/retry, late result, correction, algorithm-change,
incompatible pool and opposite-order public journeys. Verify one ledger event,
unchanged Cup, reproducible checksum and observable backlog, then deploy and
clean the WB lifecycle after remote receipt.

## Open Questions

No plan-local questions. The rating result unit for a future explicitly rated
Event/Tournament or ladder, and the public provisional threshold, remain in the
source Feature. Season 1 Cup results remain separate from the persistent ladder.

---
*This document follows the https://specscore.org/plan-specification*
