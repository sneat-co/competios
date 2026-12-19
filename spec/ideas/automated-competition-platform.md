---
format: https://specscore.org/idea-specification
status: Specifying
---

# Idea: Automated Competition Platform

**Status:** Specifying
**Date:** 2026-08-11
**Owner:** alex
**Promotes To:** automated-competitions, automated-competitions/prizes-and-sponsorship, automated-competitions/provider-security-and-federated-identity, automated-competitions/rating-pools-and-history
**Supersedes:** —
**Related Ideas:** extends:crcc-tournament-series

## Problem Statement

How might Competios run trustworthy, game-agnostic automated competitions while each game remains the authority for gameplay and executable participants?

## Context

Competios already owns game-agnostic competition structure, immutable contest
results and progression, while games own rules and authoritative play. Its
current lifecycle deliberately assumes humans confirm a start time before a
game launches, and its public entrant projection is shaped around the Chess
Raiders Creators Cup. Neither can truthfully run an unattended bot round robin.

Chess Raiders now has one Starlark runtime on the server and in browser WASM,
a local Bot Lab, append-only battle events and a reliable Competios
launch/start/result adapter. It does not yet have creator bot identities,
immutable submitted versions, GitHub source binding, official headless
execution or public replay authority.

The inaugural Chess Raiders Bots Cup is the first proving journey. Bidding
Tic-Tac-Toe is the second-provider design probe: it must fit the same Competios
contract without Competios learning bids, boards, colours or Chess Raiders
commands. It is not an implementation deliverable for Season 1.

## Recommended Direction

Add a first-class automated execution policy beside participant-scheduled
contests. A reusable Competios participant has immutable versions; an entry
selects one version until the deadline and freezes it for that edition. A
version may carry a generic source/artifact reference and presentation facts,
but the owning game provider validates game-specific manifests, compatibility
and runtime eligibility.

Competios creates N-slot execution requests through a versioned provider
contract, schedules them with durable leases and accepts authenticated generic
start/result attestations. The Chess Raiders provider initially accepts exactly
two bot slots and executes platform-controlled Starlark. Human login federation
and service execution grants use separate OAuth/OIDC token families.

Ship the complete public loop: `/cups`, a Creators Cup Season 1 page and a Bots
Cup Season 1 page; repository connection and submission; frozen/disclosed
eligibility; entrants, schedule, live status, results, standings, prizes,
sponsors and permanent game links. Browser tests and a continuous rating ladder
remain development products, never sources of Cup standing.

## Alternatives Considered

- **Reuse the human scheduling gate for bots.** Lost because inventing a
  ToGethered confirmation would weaken a guard that is correct for humans and
  would still not provide a durable unattended worker.
- **Build a Chess Raiders tournament subsystem.** Lost because it duplicates
  Competios entries, seasons, standings and audit state and cannot serve a
  second game.
- **Make every game implement competition orchestration.** Lost because games
  should execute and attest; only Competios can provide consistent entry,
  deadline, rating, prize and public-history semantics.
- **Generalise into a universal workflow engine.** Lost because one bounded
  request/start/result lifecycle serves the known games and keeps failure modes
  explainable.

## MVP Scope

One developer can create or connect a GitHub-backed Chess Raiders Starlark bot,
test it locally without consuming server compute, submit an immutable version,
disclose the frozen source, receive an official two-sided match against every
other eligible entrant, see a trustworthy final standing and share a permanent
source/result page. An organiser can configure and operate that journey without
editing a database, while a spectator can follow it without an account.

## Not Doing (and Why)

- Chess Raiders mechanics in Competios — every game remains behind a provider contract
- Universal workflow engine — Season 1 needs one bounded execution lifecycle
- Payment rails — MVP prizes are configured and fulfilled manually

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | The Chess Raiders provider can run two frozen Starlark bots headlessly with deterministic limits and record a replayable event log. | Run hostile-script, seed-replay, parity and throughput spikes against the real server runtime before approving implementation limits. |
| Must-be-true | A game-issued scoped token can authorise Competios to request a bot match without a shared permanent bearer secret. | Build a contract spike with token issuance, audience/scope validation, key rotation and replay tests across two fake providers. |
| Must-be-true | The provider contract contains no Chess Raiders vocabulary. | Make a deliberately different Bidding Tic-Tac-Toe fake satisfy the same conformance suite without adding game-specific fields. |
| Should-be-true | Four to six weeks is enough for a credible first development window. | Recruit a small private cohort and measure template-to-valid-submission time before dates are published. |
| Should-be-true | A complete two-sided round robin completes reliably at the likely Season 1 field size. | Exercise official execution, queue recovery and terminal replay under the intended concurrency and game-owned resource limits. |
| Might-be-true | Public bot repositories and creator coverage produce durable acquisition and useful backlinks. | Track template creations, eligible public repositories, referral traffic, replay views and next-season retention without promising SEO outcomes. |


## SpecScore Integration

- **New Features this would create:** automated-competitions, automated-competitions/provider-security-and-federated-identity, automated-competitions/rating-pools-and-history, automated-competitions/prizes-and-sponsorship
- **Existing Features affected:** competitions, competition-drafts-and-presentation, tournament-series-and-creator-programme
- **Dependencies:** Chess Raiders Starlark runtime and Competios Cup integration; the external Competios contract; Sneat platform identity and host composition

## Open Questions

This Idea's active product decisions have moved to the owning
[Automated competitions Feature](../features/automated-competitions/README.md#open-questions)
and its provider-security, rating and prize child Features. The promoted Idea
retains no duplicate decision owner.

---
*This document follows the https://specscore.org/idea-specification*
