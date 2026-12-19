---
format: https://specscore.org/decision-specification
status: Draft
---

# Decision: Automated contests use a separate provider execution policy

**Status:** Draft
**Date:** 2026-08-11
**Owner:** alex
**Tags:** architecture,automation,providers,scheduling
**Source Idea:** automated-competition-platform
**Supersedes:** —
**Superseded By:** —

## Context

Every current normal contest is safe by construction: scheduling and game
launch require a trusted ToGethered request and confirmed human start time.
Chess Raiders Bots Cup must instead run a complete official schedule after
freeze while no entrant takes another action. Fabricating confirmation or
making it optional would create a bypass on the human path.

Competios already models N-participant contests and trusted game result
bindings. Chess Raiders is the first automated provider and initially executes
two bots; Bidding Tic-Tac-Toe is the second design probe and must not require
Chess-specific fields.

## Decision

Competition terms choose one immutable execution policy:
`participant-scheduled` or `provider-executed`. The first retains every current
human scheduling/lineup gate. The second uses a bounded authorised worker and
the game-agnostic Competios automated execution contract v1; it never creates a
ToGethered request or human-confirmed time.

The generic contract is N-slot and provider configuration is opaque. A game
provider profile may narrow slot count and eligibility—Chess Raiders Season 1
requires exactly two frozen bot versions—without changing Competios types.

## Rationale

A closed policy union preserves a strong invariant: no caller can obtain
unattended launch by omitting a schedule field. It also makes automated run
window, retries and adjudication reviewable competition terms rather than an
implicit property of one game adapter.

The request/start/result protocol reuses existing durable business command and
trusted-result semantics. Competios remains the tournament authority; providers
remain game/runtime authorities. A second provider proves the vocabulary before
Chess implementation details harden into the contract.

**Mechanic:** freeze the launch policy with competition terms and route each
contest through exactly one lifecycle. **Real-world analogy:** a human match
books a court with the players, while an automated heat reserves a machine lane
run by the venue; neither uses a forged booking from the other system.

## Declined Alternatives

### Make schedule confirmation optional for bot entries

Small code change, but it turns a missing authority fact into ambient launch
permission and makes mixed human/provider contests ambiguous. Rejected.

### Let each game own its automated tournament worker

Games could batch themselves, but entry freeze, retries, standings and public
history would diverge per game. Rejected.

### Build a universal workflow engine

More flexible than one request/start/result lifecycle, but its complexity is
unsupported by the two known provider journeys. Rejected.

## Consequences at Decision Time

- Competition/contest persistence gains a discriminated execution policy and
  provider lifecycle; human schedule state is absent from provider-executed
  contests rather than nullable/forged.
- An external provider contract and conformance suite must prove N-slot
  identity, exact retries, start-before-result and typed failures.
- Competios needs a durable authorised worker with leases and bounded pages.
- Each provider owns slot bounds, side assignment, game seeds, runtime limits,
  failure semantics and public artifacts.
- There are no users/data, so provisional models cut over directly with no
  migration or compatibility mode.

## Observed Consequences

None observed yet.

## Affected Features

- [Automated competitions](../features/automated-competitions/README.md)
- [Game-agnostic competitions](../features/competitions/README.md)


---
*This document follows the https://specscore.org/decision-specification*
