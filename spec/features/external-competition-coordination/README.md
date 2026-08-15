---
format: https://specscore.md/feature-specification
status: Draft
---

# Feature: External competition coordination

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=request-change) |
**Status:** Draft
**Source Ideas:** —

## Summary

Define game-agnostic handoffs for Team and League Spaces, external bookings and append-only downstream curation facts.

## Contents

| Child | Description |
|---|---|
| [gameboard-live-contest-scoring](gameboard-live-contest-scoring/README.md) | Create one pre-populated GameBoard.live game from a supported contest and submit its authenticated final result so the Competios bracket progresses exactly once. |

## Problem

Chess Raiders community features, persistent organisations and bookable matches
cross several domain authorities. Without an explicit handoff contract,
Competios can accidentally duplicate memberships, treat a League as a
competition, infer eligibility from a booking or payment, or make a
game-specific market decision from generic competition facts.

## Behavior

### Team, Guild and League identity

`Guild` is Chess Raiders UI vocabulary for the same canonical Team Space, not a
second entity. A League is a separate member-organisation Space. Both may have
human members, identity and skins. Team-to-League affiliation is many-to-many
and remains owned by the platform linkage authority.

Competios may reference a Team Space as a contestant and a League Space as
organiser, sponsor or series owner. It never duplicates either membership graph
and never models a League itself as a competition. Competitions, stages and
contests remain Competios records.

### External booking and occurrence handoff

Calendarius owns the Happening and its occurrence. Bookius owns the separately
identified bookable slot offered against that occurrence, including capacity,
booking, deposit, payment, refund and no-show state. Spaces/People own team and
player identity and authority. Competios owns the eventual competition, contest,
contestant snapshots and progression. The game backend owns the game session
and authoritative result.

The minimum coordinator handoff is an idempotent create-or-link command after
the booking is confirmed and, separately, all required participants have
accepted. Method names may evolve, but its semantics bind:

- a durable business command ID;
- opaque Calendarius Happening and occurrence references;
- distinct opaque Bookius slot and booking references;
- the independently authorised organiser;
- accepted contestant snapshots;
- the immutable Competios competition or contest terms.

The matching Competios fact exposes those separately typed opaque external
references, linked competition and contest IDs, the accepted Calendarius and
Bookius source revisions, and linkage status. Competios does not infer booking
status itself and does not duplicate Bookius or Calendarius lifecycle state.

Booking, RSVP, attendance, deposit and payment facts do not establish
competition eligibility, result, membership, rank or Community Passage. They
never qualify an army set or affect progression.

### Game-agnostic curation facts

Competios may emit an append-only `CompetitionCurationAttestation` for downstream
game communities. It is a fact projection, never a command that mutates game
validation or ranking. Each attestation binds:

- competition ID and game ID;
- an immutable subject reference `{type, id, version}`;
- the selecting organiser-authority snapshot;
- the selection method and version published before selection;
- distinct qualified-human participant count;
- independent confirming subject IDs and count;
- event dates, status or revocation, and source revision.

Competios supplies those facts only. The game domain decides whether they
satisfy its adoption policy and whether to create a time-boxed placement such
as Chess Raiders `Tournament Favourite`. A game may require eight qualified
humans, an independent organiser and three independent confirmations, but those
thresholds and creator, collaborator or risk-link exclusions are game policy.

Participant confirmations reported in a curation attestation are evidence for
that competition selection only. A downstream game may reject their reuse for
its own minimum Field Test or endorsement evidence. Purchases, Gold, paid
eligibility and service payments have zero effect on curation attestations,
game validation or default market rank.

## Dependencies

- competitions

## Acceptance Criteria

### AC1 — Organisation boundaries

**Given** a Chess Raiders Guild, Team or League participates in a competition
**When** Competios stores organiser, sponsor, series-owner or contestant
references
**Then** Guild resolves to its Team Space, League resolves to its separate
Space, and Competios stores no duplicate membership or Team-to-League
affiliation.

### AC2 — Booking boundary stays external

**Given** Bookius reports a confirmed booking and the required participants
have separately accepted
**When** an authorised coordinator creates or links the Competios contest
**Then** Competios stores only opaque external references and immutable
contestant and competition terms, while booking capacity, money, attendance
and no-show state remain external.

**Given** only a payment, booking or RSVP fact
**When** eligibility, progression, result, rank or community adoption is
evaluated
**Then** Competios derives none of them from that fact.

### AC3 — Curation attestation is factual and append-only

**Given** a competition selects an immutable versioned game-community subject
under a predeclared method
**When** Competios emits or revokes its curation attestation
**Then** it preserves the organiser snapshot, distinct-human and independent
confirmation facts, event dates and source revision without deciding game
qualification, placement or market rank.

### AC4 — Stable cross-domain references

**Given** a tournament livery, collection, booking or downstream placement
references a Competios record
**When** it is persisted or replayed
**Then** it uses stable opaque game, competition, contest, set and revision
identifiers rather than copied mutable names or inferred membership.

## Open Questions

None at this time.

---
*This document follows the https://specscore.md/feature-specification*
