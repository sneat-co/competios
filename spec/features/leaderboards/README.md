---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Leaderboards

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/leaderboards?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/leaderboards?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/leaderboards?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/leaderboards?op=request-change) |
**Status:** Draft
**Source Ideas:** —

## Summary

Time-bounded standings from provider-authoritative ordinary game results.

## Problem

Players should be able to see how they stand after an ordinary game. Game
backends can supply final scores and finishes, while Competios can reuse one
ranking and publication contract across games with different seat counts and
award rules.

## Behavior

- An authorized game provider decides eligibility, final order and awarded
  points. It sends an immutable ordinary-game outcome after finalization.
  Competios validates, aggregates and serves standings for an explicitly
  configured board. Any number of boards may authorize the same provider.
- The board shows visible ranked players and the signed-in viewer's entry, if
  eligible and visible, for a UTC calendar week, month or year. The viewer can
  page through a consistent published snapshot and reopen it to see updates.
- The board counts shared places, played games, wins, drops and walkovers from
  effective results. Points determine public rank. Provider rules can differ
  across boards, including head-to-head and multiplayer games.
- Corrections and voids append revisions. Competios can replay accepted history
  to reproduce standings. Consent withdrawal and deletion take precedence
  over continuing to serve a stale snapshot.
- This is a separate ingress and projection from [bound contest results](../competitions/README.md#results-and-adjudication)
  and [skill ratings](../automated-competitions/rating-pools-and-history/README.md).
  Ordinary games require no competition, stage or contest records.

See the [technical and API design](design.md), [implementation plan](../../plans/leaderboards/README.md)
and [unapproved storage candidate](storage-candidate.md).

## Acceptance Criteria

### AC: provider-authority

An authorized provider can submit ordinary results after game finalization.
Client claims, unauthorized provider/board/ruleset combinations, cross-board
access and malformed inputs fail without creating a result or changing a board.
Existing contest progression and rating consumers see no ordinary-game input.

### AC: standings-semantics

The multiplayer and head-to-head fixtures produce the stated points, per-place
counts, shared points ranks, played games, wins, win percentages, drops and
walkovers. UTC boundary fixtures cover Monday, month and year rollover.
Anonymous seats still count when validating finishes.

### AC: durable-revisions

Retry after a lost response returns the original accepted receipt. Conflicting
reuse, missing revisions, concurrent replacement, void and replay converge
exactly as specified. A late correction changes the original finish periods.
An authorized provider can reconcile original receipts, the current effective
head and the three window states without obtaining any subject data. The
published checkpoint and deterministic rebuild agree at the same watermark.

### AC: viewer-privacy

Visitors see consecutive placement positions except for shared-rank gaps among
visible rows. The authenticated viewer's rank comes from the same publication.
Different viewers cannot reuse each other's cursor or fetch a private row.
After consent withdrawal or deletion acknowledgement, stale pages and
continuations cannot expose the old identity or its contribution to public ranks.
Only a verified viewer may opt in to visibility. A provider may revoke its own
binding. Test erasure before initial delivery, lost-ack replay and correction
with other seats preserved, and a response-drain race under a toggle burst.
No-op toggles leave epochs unchanged. A 24-hour positive re-opt-in cooldown
never delays a withdrawal or erasure. Safe ranked pages remain available
through a bounded suppression and display-replacement view or equivalent
while the base rebuilds. Renames update the public label without changing rank.
Each affected live window meets the rolling 24-hour availability budget
under staggered withdrawals and renames and a toggle burst. Unrelated windows remain
available.

### AC: efficient-reads

First and later pages and the signed-in viewer lookup meet the measured
[operation and latency budgets](design.md#capacity-and-acceptance-budgets)
under typical and 100,000-viewer scenarios. Display makes zero writes and
consults zero outcome history. Saturation tests measure ingest and read isolation.

### AC: end-to-end-conformance

The same contract suite passes against the reference and real ports and
rejects an intentionally incorrect implementation. An end-to-end run plays
ordinary games through both adapters, waits for automatic publication, reads
the board and viewer entry, then verifies a retry, correction and privacy
invalidation through the normal entry points.

## Open Questions

- Which physical storage and retention policy should the owner approve for
  the first deployment? The proposed layout is offered for review.
- Which board owners and providers should enter the limited initial rollout?
  The product configuration will set their allowlists and eligibility policies.

---
*This document follows the https://specscore.org/feature-specification*
