---
format: https://specscore.md/feature-specification
status: Approved
---

# Feature: Game-agnostic competitions

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competitions?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competitions?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competitions?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competitions?op=request-change) |
**Status:** Approved
**Source Ideas:** —

## Summary

Own competitions, stages, N-participant contests, ordered results, qualification, seeding, scheduling, visibility and immutable competition terms across Chess Raiders, GreedGame, Poker and Preferans.

## Problem

Games and clubs need one reusable competition authority between organisation
membership and an individual game. Without it, every game reimplements
enrolment, seeding, schedules, brackets, standings, progression, disputes and
prize eligibility—and most implementations assume two participants and one
winner, which does not serve Poker, Preferans or GreedGame.

## Behavior

### Ownership and boundaries

MatchUps is the authority for competition structure and lifecycle:

- competitions, stages, contests, enrolment, seeding and waitlists;
- schedules and scheduling deadlines;
- ordered results, qualification slots, progression and final standings;
- explicit administrative adjudication and its audit trail.

Organisation-like entities remain Spaces. A League is a persistent Space-backed
organisation which may host many competitions. A standalone competition instead
belongs to its creator's personal Space. MatchUps does not own team membership,
gameplay, game scoring, wallet balances or Telegram presentation:

- Sportius/Spaces own teams, membership, roles and current rosters;
- each game backend owns rules, gameplay and authoritative ordered results;
- ToGethered owns availability collection and scheduling negotiation;
- the shared wallet and Paymentus own value movement and payment rails;
- `sneat-bots` and Mini Apps are clients of MatchUps contracts;
- `sneat-go` only wires adapters and configuration.

### Competition identity and rules

Every competition:

- is bound to exactly one game and immutable ruleset version;
- declares exactly one participant kind: `individual` or `team`;
- optionally references a hosting League Space;
- has independent visibility (`public` or `unlisted`) and enrolment policy
  (`open`, `approval-required` or `invite-only`);
- uses an approved format template whose generated structure is frozen when
  enrolment locks.

Different games share MatchUps but never share a ruleset inside one
competition. A future multi-game championship composes several game-specific
competitions rather than mixing rules within one competition.

### Participants, rosters and lineups

An individual entry references one application user. A team entry references
one existing Team Space and requires confirmation by an authorised team
captain or manager; a competition organiser cannot commit another team's
roster or treasury.

The game/ruleset declares permitted roster bounds. A team of one is valid when
the ruleset permits it. The eligible competition roster freezes at enrolment
lock. Members added to the underlying Team Space after lock are ineligible
unless an explicit substitution is approved under the competition policy.
One person cannot appear on more than one team's eligible roster in the same
competition.

Teams may select different lineups between contests. A contest locks and stores
the actual lineup when it starts. Historical roster and lineup snapshots are
immutable and are never reconstructed from current Team Space membership.

### Stages, contests and qualification

The domain is not a binary winner/loser bracket. A competition contains ordered
stages. Each stage contains contests with two or more participant slots and
explicit qualification-slot mappings to a following stage.

The authoritative game adapter submits an ordered result, optionally including
tied ranks and non-finishing statuses. MatchUps validates that result against
the pinned ruleset contract, computes qualifiers using the stage's advancement
policy and fills the mapped qualification slots. A contest may produce zero,
one or many qualifiers.

If a tie crosses a qualification cutoff, progression remains unresolved until
the game reports a tie-break result, a replay completes, or an authorised
adjudication resolves it. MatchUps never chooses a qualifier arbitrarily.

Initial approved format templates are:

- **Fixed single elimination:** the organiser chooses 1–8 knockout rounds,
  requiring exactly 2, 4, 8, 16, 32, 64, 128 or 256 entrants. The bracket is
  fixed after seeding and is not reseeded between rounds. Automatic byes are
  out of the initial release.
- **Preferans 9:** nine entrants form three three-player semifinal contests;
  the top one from each advances to a three-player final.

The model supports more approved templates without schema changes. An arbitrary
stage-graph editor is deferred.

### Seeding, enrolment lock and waitlist

An approved format declares its compatible seeding policies. Initial policies
are random draw, ranked distribution and administrator-assigned placement.
MatchUps records the selected policy, inputs and resulting placements. Placement
is frozen and audited when the stage is generated.

Entries beyond exact capacity join an ordered waitlist. Before enrolment lock,
a withdrawal receives a full competition-value refund (when applicable) and
the next eligible waitlisted entry is promoted. After lock and frozen seeding,
replacements are prohibited; withdrawal follows the published forfeit/refund
policy.

If exact capacity is not reached by lock, the competition does not start. All
entry-value reservations and the organiser contribution are released
idempotently, and no platform service fee is charged.

### Scheduling

Each contest has a scheduling window and deadline. Individuals negotiate for
themselves; teams act through captains or managers. Lineup members may
contribute availability without each receiving veto authority. ToGethered is
used through an injected scheduling port.

If participants do not agree before the deadline, the contest enters
`awaiting-adjudication`; the initial release never auto-eliminates a participant
for failure to agree. Competition templates may introduce explicit automatic
forfeit policies later.

### Results and adjudication

The game backend is the source of the played result. MatchUps is the source of
progression and competition standing derived from that result.

Competition administrators cannot edit a game's submitted score or ranking.
They may issue explicit, audited decisions such as `confirm`, `void`, `replay`
or `forfeit`, each recording actor, timestamp, reason and affected contest
revision.

Before any contest starts, cancellation is automatic under the immutable
published policy. After the first contest starts, cancellation requires
authorised adjudication. Progression and value settlement are frozen until an
explicit resolution—resume, partial refund, full refund or awarded finish—is
recorded.

### First delivery slice

The first vertical slice is a free four-team Chess Raiders Cup:

1. select four existing Team Spaces, including teams of one;
2. lock eligible rosters and seed a fixed two-round bracket;
3. schedule each contest through the scheduling port;
4. launch a Chess Raiders game using the pinned ruleset;
5. accept its authoritative ordered result;
6. advance one qualifier per contest;
7. publish the champion and immutable participation history.

Gold, paid verification, real-money service fees and larger formats follow
after this free lifecycle is proven.

## Acceptance Criteria

### AC1 — Four-team fixed knockout

**Given** four eligible team entries and a two-round single-elimination template  
**When** enrolment locks and the selected seeding policy runs  
**Then** MatchUps creates two semifinal contests and one final with immutable
qualification-slot mappings.

### AC2 — N-participant progression

**Given** the Preferans 9 template  
**When** each three-player semifinal submits an ordered result  
**Then** exactly its top qualifier fills the corresponding final slot and the
final contains three participants.

### AC3 — Cutoff tie is fail-closed

**Given** a contest whose result ties participants across the qualification
cutoff  
**When** MatchUps evaluates progression  
**Then** no affected qualification slot is filled and the contest remains
unresolved pending a tie-break, replay or adjudication.

### AC4 — Team authority and roster history

**Given** an organiser invites a Team Space  
**When** no authorised captain or manager accepts  
**Then** the team is not enrolled and no team value is reserved.

**Given** an accepted team entry whose eligible roster is locked  
**When** the current Team Space membership later changes  
**Then** the competition roster and all completed contest lineups remain
unchanged.

### AC5 — No duplicate person across teams

**Given** a person already present on one enrolled team's eligible roster  
**When** another team attempts to lock a roster containing that person  
**Then** MatchUps rejects the conflicting entry before seeding.

### AC6 — Exact capacity and waitlist

**Given** a full competition with a waitlist and enrolment still open  
**When** an enrolled participant withdraws  
**Then** the withdrawal is recorded, refundable reservations are released once,
and the next eligible waitlisted entry is promoted.

**Given** enrolment has locked  
**When** a participant withdraws  
**Then** no waitlisted replacement is promoted and the configured
post-lock policy applies.

### AC7 — Underfilled cancellation

**Given** fewer eligible entries than the template requires at lock time  
**When** the lock deadline passes  
**Then** the competition becomes cancelled, all entry and organiser
reservations are released idempotently, and no platform fee is created.

### AC8 — Scheduling deadline

**Given** a contest whose representatives have not confirmed a time  
**When** its scheduling deadline passes  
**Then** MatchUps marks it `awaiting-adjudication` without selecting a winner or
qualifier.

### AC9 — Authoritative result boundary

**Given** a game adapter submits a valid ordered result for the pinned ruleset  
**When** MatchUps accepts it idempotently  
**Then** the original result is immutable and progression is derived exactly
once.

**Given** an administrator disputes that result  
**When** they act  
**Then** they can only append an audited adjudication action and cannot rewrite
the original result.

### AC10 — Rules and format immutability

**Given** enrolment has opened  
**When** an administrator attempts to change the game, ruleset version or
generated format structure  
**Then** MatchUps rejects the change and requires a new competition.

### AC11 — Visibility is not enrolment

**Given** a public competition with approval-required enrolment  
**When** an unauthenticated visitor opens its public projection  
**Then** they can view permitted public details but cannot become enrolled
without the required authenticated approval flow.

### AC12 — Conformance

Every real game adapter and fake used by tests MUST run a shared result-adapter
conformance suite, including a negative implementation proving the suite rejects
invalid ordering, unknown participants, duplicate ranks where forbidden and
replayed result IDs with conflicting payloads.

## Open Questions

None at this time. Product decisions made during the 2026-07 Chess Raiders
planning session are incorporated above; later changes belong here before
implementation.

---
*This document follows the https://specscore.md/feature-specification*
