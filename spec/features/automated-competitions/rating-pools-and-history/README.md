---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Rating pools and history

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/rating-pools-and-history?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/rating-pools-and-history?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/rating-pools-and-history?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/rating-pools-and-history?op=request-change) |
**Status:** Draft
**Source Ideas:** automated-competition-platform

## Summary

Maintain game-agnostic versioned rating pools and recalculable rating history separately from competition standings.

This Feature consumes accepted official results and materialises ratings; it
does not select opponents or schedule continuous matches. That later product
journey remains the
[continuous provider rating ladders Idea](../../../ideas/continuous-provider-rating-ladders.md).

## Problem

Competios can freeze a ranking snapshot for seeding but has no authority,
algorithm, event history or current materialisation for ratings. Reusing an
entry's seed rank would destroy history and conflate two questions: how strong
the platform estimates a participant to be over time, and how well one frozen
version performed in one Cup.

Hard-coded fields such as `starlarkRating` or one universal rating across
different rules/runtimes would make incompatible results look comparable and
would block future humans, teams and N-participant games.

**Mechanic:** immutable accepted results feed a versioned rating-pool ledger
whose snapshots can be deterministically rebuilt. **Real-world analogy:** Cup
standing is this tournament's table; rating is the longer-lived form guide for
competitors who keep returning.

## Behavior

### Pool identity and separation

A rating belongs to `(pool ID, participant ID)`. A pool freezes:

- provider/game and materially compatible ruleset/runtime family;
- participant/version eligibility selectors expressed as generic tags;
- algorithm ID and qualified algorithm version;
- all parameters, period policy, canonical result ordering and inactive-player
  policy; and
- publication/redaction policy.

Source/runtime/state categories are tags and pool selectors, not schema fields.
Examples include `runtime:starlark`, `runtime:http`, `source:public`,
`state:battle` and combinations intentionally configured as pools. Separate
pools do not imply comparable numeric scales.

Cup standing has its own configured points/tie-break ledger and never reads a
rating. Season 1 Cup results remain outside persistent ladder pools. A later
exact Event/Tournament may explicitly configure its mapped Competition result
to emit a rating event to a named
pool after it becomes effective; voided/superseded/adjudicated results follow
that pool's frozen correction policy.

### Immutable ledger and materialised snapshots

Each rating event references one immutable effective result/revision,
participant-version slots/ranks, event time, pool, algorithm configuration and
idempotency key. The ledger is append-only. Current rating, uncertainty and
history chart are materialised snapshots with source cursor/count and checksum;
they are disposable and reproducible from the ledger.

Result acceptance writes an outbox item, not a synchronous rating mutation.
The rating worker applies canonical batches idempotently. A rating outage never
blocks or rolls back an official result or Cup progression. Recalculation writes
a new algorithm/run namespace and compares checksums before any configured
publication switch; old history remains addressable.

### Chess Raiders ladder algorithm

Use Glicko-2 for the first persistent two-player Chess Raiders bot ladder:

- new participant defaults: rating 1500, rating deviation 350 and volatility
  0.06;
- battle result input is win `1`, draw `0.5`, loss `0`, independent of Cup
  league points;
- display rating plus uncertainty, recommended as `rating ± 2 × RD`, and mark
  a high-RD participant provisional;
- process versioned pool-wide synchronous periods: fixed UTC ladder windows
  sized during simulation to target roughly ten games per active participant;
  later explicitly rated Event/Tournament pairs may define their own named
  period; late results enter the next open period unless an audited correction
  rebuilds a new run; and
- freeze numeric tolerance, canonical opponent/result order and inactivity
  advancement so recalculation is byte-for-byte deterministic.

Glicko-2 is chosen over Elo because uncertainty and inactivity are first-class,
and over TrueSkill/OpenSkill for the first ladder because the known journey is
two-player and Glicko-2 is simpler to explain, implement and audit. Preserve a
pluggable algorithm boundary: OpenSkill's Weng–Lin family is the leading future
candidate when a real N-player/team rating journey exists. Do not invent a
Glicko-2 team extension.

The algorithm adapter owns only pure calculation. Competios owns pool policy,
ledger ordering, idempotency, snapshots and publication. Fake and real adapters
run the same reference-vector suite; a deliberately wrong adapter proves the
suite fails.

### Participant versus version display

The rating is attached to the reusable participant, while every event names the
version that played. A bot page shows current participant rating and a history
annotated with version changes. The Cup page shows the frozen entry's Cup
standing first and may label ladder rating separately; it never sorts the Cup by
rating.

If the follow-up continuous-ladder Idea is promoted, a new eligible active
version changes only its future matchmaking. This Feature still preserves prior
results and rating events against the historical version. Provisional browser
tests never enter the rating ledger.

### Greenfield delivery boundary

Replace provisional ranking-snapshot assumptions where they act as rating.
Seed input may reference a published rating snapshot, but stores its pool,
algorithm/run and snapshot checksum. No migration or dual representation ships.

## Acceptance Criteria

### AC: cup-standing-never-reads-rating

**Given** two entrants whose ladder ratings and Cup results imply opposite
orders<br>
**When** the Cup standing is calculated and rendered<br>
**Then** only frozen Cup results/points/tie-breaks determine placement and ladder
rating is separately labelled information.

### AC: glicko-reference-vectors

**Given** the published Glicko-2 example inputs, draws, inactivity and a new
high-deviation participant<br>
**When** the configured Chess Raiders ladder adapter runs<br>
**Then** rating, deviation and volatility match frozen reference vectors within
the specified tolerance; a deliberately wrong adapter fails the conformance
suite.

### AC: result-and-rating-failure-isolation

**Given** an official result accepted while the rating worker is down<br>
**When** Cup progression completes and the worker later retries the outbox<br>
**Then** Cup state was never blocked and exactly one rating event appears in the
named pool.

### AC: deterministic-recalculation

**Given** the same canonical result ledger, pool configuration and algorithm
version<br>
**When** two clean recalculations run<br>
**Then** every snapshot and final checksum are identical; changed algorithm or
parameters create a separate run and never rewrite old history.

### AC: compatible-pool-boundary

**Given** Starlark/public/battle-stateful and HTTP/private/stateless participants
under configured pool selectors<br>
**When** results are emitted<br>
**Then** only results compatible with each frozen pool enter it and no
source/runtime/state-specific rating column exists in the participant schema.

### AC: version-history-remains-visible

**Given** one participant plays rated matches with versions A, B and C<br>
**When** C becomes active and the participant page is read<br>
**Then** current participant rating, uncertainty and chronological rating events
remain linked to the exact versions that produced them; A/B history is not
relabelled as C.

## Open Questions

- Approve Glicko-2 and the proposed initial defaults/ten-game rating periods for
  the Chess Raiders ladder, subject to pool-wide window simulation and
  reference-vector review?
- If a future explicitly rated Event/Tournament enters the ladder, does each
  official
  battle count as one rating observation or does its two-battle pairing collapse
  into one win/draw/loss? The result unit and period boundary must freeze before
  calculation. Season 1 Cup results do not enter the ladder.
- Which rating deviation threshold and copy should mark a public rating
  `provisional` without misleading participants about statistical confidence?

---
*This document follows the https://specscore.org/feature-specification*
