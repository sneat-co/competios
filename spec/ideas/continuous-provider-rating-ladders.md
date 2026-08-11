---
format: https://specscore.md/idea-specification
status: Draft
---
# Idea: Continuous provider rating ladders

**Status:** Draft
**Date:** 2026-08-11
**Owner:** alex
**Promotes To:** —
**Supersedes:** —
**Related Ideas:** extends:automated-competition-platform

## Problem Statement

How might Competios continuously compare active, immutable provider versions
after a seasonal Cup without treating browser tests, every Git commit or a
mutable endpoint as an official rated match?

## Context

The Chess Raiders Bots Cup needs a rating ledger and history, but the bounded
Season 1 launch does not need a perpetual matchmaking service. Conflating those
two jobs would make every source change an operational event, give prolific
authors disproportionate rating opportunities and blur the distinction between
local testing and official evidence.

The Cup should therefore prove provider-neutral result ingestion and one named
rating pool. Continuous matchmaking, re-evaluation and activation policy remain
a separately promotable product capability. The same split will let Bidding
Tic-Tac-Toe or a future HTTP bot provider join without inheriting Chess-specific
cadence or artifact rules.

## Recommended Direction

Promote this Idea only after the first Cup supplies measured match duration,
failure, cost and rating-volatility data. An author explicitly activates one
immutable eligible version in one rating pool. Repository webhooks may mark a
newer version as available, but rapid commits are coalesced and never schedule
an official match until the author activates the latest retained artifact.

A bounded Competios queue chooses opponents under published diversity,
recency, quota and anti-farming rules. The game provider still owns safe
execution and supplies authenticated fresh results; Competios owns the rating
period, ledger and public history. Hosted Starlark bots are the first candidate.
HTTP bots require their own security and equivalence Feature before joining a
rated pool.

**Mechanic:** an author activates one retained version and a budgeted queue
schedules authenticated provider matches whose results feed a pool-wide rating
period. **Real-world analogy:** a boxer names the licensed fighter entering the
ranking circuit; gym sparring and every training edit do not change the table.

## Alternatives Considered

- **Rate every push immediately:** loses because commits can be spammed, bad
  intermediate revisions consume budget and webhook delivery is not a fair
  competition cadence.
- **Count browser Bot Lab results:** loses because the client is not an
  authoritative executor and can replay, fabricate or selectively omit games.
- **Reuse only seasonal Cups:** loses because ratings would become too sparse
  for an ongoing discovery ladder, although Cup results may still be an
  explicitly configured input.
- **Point at one mutable bot endpoint:** loses reproducibility and makes result
  evidence impossible to audit after the endpoint changes.

## MVP Scope

Within one timeboxed pilot after the Bots Cup, an author activates a retained
hosted-bot version, a bounded provider-executed queue gives it a published set
of diverse opponents, authenticated results settle in one pool-wide rating
period, and the public history identifies the exact version behind every
change.

## Not Doing (and Why)

- **Not part of Chess Raiders Bots Cup Season 1:** the Cup proves the ledger and
  result boundary; it does not silently commit the launch to a 24/7 scheduler.
- **No rating from local/browser tests:** those runs are private development
  evidence, not official competition evidence.
- **No automatic execution for every commit:** activation, coalescing, quotas
  and a budget gate are part of the product promise.
- **No general HTTP-bot ladder:** endpoint identity, availability, network
  policy and reference equivalence require a separate Feature.

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | A rating change can cite an authenticated fresh match and immutable participant versions. | Reuse the Cup provider/event conformance suite and audit a reconstructed period. |
| Must-be-true | Queue cost and completion stay inside an approved per-participant budget. | Replay the Cup measurements against proposed cadence, quotas and concurrency before promotion. |
| Should-be-true | Authors prefer explicit activation over rating every commit. | Interview Cup entrants and prototype the activation/version-history journey. |
| Should-be-true | Published opponent selection resists self-play and repeated-opponent farming. | Simulate adversarial entrants and compare diversity/volatility policies. |
| Might-be-true | Cup results should seed or update the same public ladder pool. | Compare a Cup-only period with a separate-placement-period model using Season 1 data. |

## SpecScore Integration

- **New Features this would create:** continuous provider matchmaking and
  version activation; exact split is decided at promotion.
- **Existing Features affected:** [rating pools and history](../features/automated-competitions/rating-pools-and-history/README.md)
  would receive official ladder-result periods but would continue not to own
  match scheduling.
- **Dependencies:** [automated competitions](../features/automated-competitions/README.md),
  provider execution measurements, immutable artifact retention and one proven
  rating-ledger adapter from the Bots Cup.

## Open Questions

- What queue and opponent-selection policy is fair across new, inactive and
  highly rated versions?
- What per-version daily/weekly evaluation quota and whole-pool budget is
  sustainable from measured provider cost?
- Does one official battle or one paired side-swapped encounter form the
  rating observation?
- Do Cup results enter the continuous pool, a placement pool or a separate
  seasonal pool?
- How long is activation retained when a repository becomes private, is
  deleted or publishes a newer version?
- Which additional provider classes may share a pool, and what equivalence
  evidence must each class supply?

---
*This document follows the https://specscore.md/idea-specification*
