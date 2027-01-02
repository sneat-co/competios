---
format: https://specscore.org/plan-specification
status: Draft
---
# Plan: Ordinary-game leaderboards

**Status:** Draft
**Source Feature:** leaderboards
**Date:** 2027-01-02
**Owner:** competios
**Supersedes:** —

## Summary

I finish an eligible ordinary game. Without entering a competition or
confirming a result again, I can open my game's board and see the standings
for this week, month or year.

| Step | Observable good result |
| --- | --- |
| Play and finish | Finalizing one ordinary game produces one durable provider outcome with the provider's final places and points. |
| Wait for publication | With no additional player action, the provider delivers the outcome and the board publishes the matching period totals. |
| Open and explore | The public table shows visible ranks, and a signed-in player sees their entry even outside the first page. Paging preserves the selected snapshot and period. |
| Recover and correct | A lost acknowledgement, provider reconciliation and automatic retry leave totals unchanged. A provider correction or void updates the original finish periods once. |
| Withdraw visibility | A previously valid page cursor stops returning the old row and old public ranks. Reopening after publication shows the newly ranked view. |

## Approach

Prove both game schedules and unauthorized calls in a reference adapter
first. Keep production storage work gated on explicit owner approval of
the layout and retention. Use one controlled end-to-end rollout after the
durable and privacy paths pass conformance.

## Tasks

### Task 1: Prove the provider and ranking contract

**Id:** task-1
**Verifies:** leaderboards#ac:provider-authority, leaderboards#ac:standings-semantics
**Depends-On:** —
**Status:** planning

Test an ordinary game under each award schedule with a fake provider. Assert
UTC windows, tie math, played-count invariants and separation from bound
contests and skill ratings. Reuse the contract suite for real provider ports,
including the deliberately failing fixture.

### Task 2: Prove durable delivery and rebuild

**Id:** task-2
**Verifies:** leaderboards#ac:durable-revisions
**Depends-On:** 1
**Status:** planning

After owner approval, implement durable submission, publication work and
revision compensation with authenticated outcome status and per-window projection state. Inject a lost acknowledgement, concurrent replacements, worker crashes, voids, and admission at the pilot deadline. Compare the rebuilt view to published results at the
same cut and identity epoch.

### Task 3: Prove serving, privacy and budgets

**Id:** task-3
**Verifies:** leaderboards#ac:viewer-privacy, leaderboards#ac:efficient-reads
**Depends-On:** 2
**Status:** planning

Exercise signed-out, signed-in and delegated proxy reads. Verify authority-only binding and label changes, viewer-only
consent and provider-scoped erasure, durable fences, stale response drain and
republication. Verify the 24-hour positive re-opt-in cooldown and no-op
idempotency. Prove overlay ranks, paging and viewer results against a clean
rebuild, including held builds, out-of-order display replacements, exclusion
dominance, and overlay overflow. Run staggered withdrawals and renames, plus
toggle bursts with reserved withdrawal capacity. Verify rolling 24-hour
success and blocked-time budgets for each affected live window, unaffected
serving and bounded recovery without stale data. Profile typical load and the 100,000-viewer burst with the
approved persistence adapter. Record read and write counts and timings.

### Task 4: Run the full journey and stage rollout

**Id:** task-4
**Verifies:** leaderboards#ac:end-to-end-conformance, leaderboards#ac:provider-authority
**Depends-On:** 3
**Status:** planning

Run both ordinary-game journeys with their distinct providers in staging
through the normal finalize, submit and read surfaces. Verify automatic
delivery without a second player action, one durable accepted outcome after
an injected lost acknowledgement, and the correct historical window after
revision. Exercise provider reconciliation and cursor invalidation after
withdrawal. Test erasure before delivery, after a lost acknowledgement and
during correction. Run the conformance
suite and regression checks against existing contest and rating entry points.

Open a single opted-in board to a limited audience, verify provider delivery
lag, replay behavior, publication age, privacy fencing and operation counts,
then add a second provider or board after those measurements pass. Pause new
ingest or close reads on authority, privacy or integrity failure. Recover
from retained outcomes by rebuilding and switching only to a current approved
generation. Backfill, schema changes and broadened access require separate
approval.

## Open Questions

- Which first board and audience should the owner approve for rollout?
- Which physical layout, operation limits and retention should the owner approve?

---
*This document follows the https://specscore.org/plan-specification*
