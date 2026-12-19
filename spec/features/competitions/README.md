---
format: https://specscore.org/feature-specification
status: Amending
---

# Feature: Game-agnostic competitions

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competitions?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competitions?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competitions?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competitions?op=request-change) |
**Status:** Amending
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

Competios is the authority for competition structure and lifecycle:

- competitions, stages, contests, enrolment, seeding and waitlists;
- schedules and scheduling deadlines;
- ordered results, qualification slots, progression and final standings;
- explicit administrative adjudication and its audit trail.

Organisation-like entities remain Spaces. A League is a persistent Space-backed
organisation which may host many competitions. A standalone competition instead
belongs to its creator's personal Space. Competios does not own team membership,
gameplay, game scoring, wallet balances or Telegram presentation:

- Sportius/Spaces own teams, membership, roles and current rosters;
- each game backend owns rules, gameplay and authoritative ordered results;
- ToGethered owns availability collection and scheduling negotiation;
- the shared wallet and Paymentus own value movement and payment rails;
- `sneat-bots` and Mini Apps are clients of Competios contracts;
- `sneat-go` only wires adapters and configuration.

### Competition identity and rules

Every competition:

- is bound to exactly one game and immutable ruleset version;
- declares exactly one participant policy whose allowed reusable participant
  kinds are `person`, `team` and/or `provider-entity`;
- optionally references a hosting League Space;
- has independent visibility (`public` or `unlisted`) and enrolment policy
  (`open`, `approval-required` or `invite-only`);
- uses an approved format template whose generated structure is frozen when
  enrolment locks.

Different games share Competios but never share a ruleset inside one
competition. A future multi-game championship composes several game-specific
competitions rather than mixing rules within one competition.

### Participants, rosters and lineups

A reusable participant is a person, Team Space or provider-owned external
entity. A person participant references one application user. A team
participant references one existing Team Space and requires confirmation by an
authorised team captain or manager; a competition organiser cannot commit
another team's roster or treasury. A provider-entity participant has one owner
principal and opaque provider identity. Its immutable versions are specified by
[Automated competitions](../automated-competitions/README.md); Competios never
interprets game-specific executable content.

Every entry's participant kind must be allowed by its competition policy. Team acceptance
records the accepting actor, role/authority evidence and timestamp; a free-form
actor string is not sufficient authority. Competios validates this evidence
through a team-authority port before accepting the entry.

The game/ruleset declares permitted roster bounds. A team of one is valid when
the ruleset permits it. The eligible competition roster freezes at enrolment
lock. Members added to the underlying Team Space after lock are ineligible
unless an explicit substitution is approved under the competition policy.
One person cannot appear on more than one team's eligible roster in the same
competition.

Teams may select different lineups between contests. A contest locks and stores
the actual lineup when it starts. Historical roster and lineup snapshots are
immutable and are never reconstructed from current Team Space membership.

Ruleset-specific roster and ordered-result validation is supplied through a
narrow game adapter. Competios owns generic invariants and progression but does
not infer whether a game's ranks, statuses or lineup composition are legal.

### Stages, contests and qualification

The domain is not a binary winner/loser bracket. A competition contains ordered
stages. Each stage contains contests with two or more participant slots and
explicit qualification-slot mappings to a following stage.

A game backend completes a bound execution with an ordered result, optionally
including tied ranks and non-finishing statuses. Competios validates that
result against the pinned ruleset contract, computes qualifiers using the
stage's advancement policy and fills the mapped qualification slots. A contest
may produce zero, one or many qualifiers.

Before it calls a game, Competios freezes one immutable
`ExecutionRequest`—including the selected execution profile—and asks the
configured `ExecutionProvider` for a sealed raw launch envelope. The game
issues the opaque scoped token and canonically binds it to the exact method,
resource, content type and raw request bytes; Competios forwards that envelope
unchanged. The accepted `ExecutionReceipt` identifies the exact request,
provider, adapter and provider instance. It is the durable execution binding:
a different game, provider or receipt fails closed, and one provider instance
cannot bind any contest (including historical replay) twice.

The profile is the sole source of launch truth. A `participant-scheduled`
request contains generic ordered confirmed-lineup slots and its confirmed time.
A `provider-executed` request instead contains frozen ordered
participant-version/artifact slots, provider configuration, not-before and
deadline facts; it never has a ToGethered request, human confirmation or
lineups. Completion evidence is discriminated by that same profile, so an
automated result proves its frozen artifact/configuration provenance and a
human result cannot borrow automated evidence. Mechanically, these immutable
facts make both launch paths auditable without adding game-specific sides,
colours, bots or runtime vocabulary. In everyday terms, the tournament record
keeps either a signed court booking or a sealed machine-job ticket, never a
mixture of both.

The only game-to-Competios lifecycle boundary is `ExecutionEventIngress`.
Its raw JSON endpoint first bounds the body, verifies the opaque bearer token,
then validates the configured method/resource/content type and exact raw-body
digest before it decodes an event or reads/mutates a competition. A valid event
is bound to its request, receipt, provider, adapter, instance, command and
event identities. Started, completed, failed and cancelled events are appended
atomically; exact redelivery is acknowledged as a replay, while changed event
or command reuse fails closed. Event sequence, terminal state and monotonic
time are validated. Scheduling, launch, administration and public application
APIs cannot mark actual play as started or completed; they cannot bypass this
opaque-token event boundary.

If a tie crosses a qualification cutoff, progression remains unresolved until
the game reports a tie-break result, a replay completes, or an authorised
adjudication resolves it. Competios never chooses a qualifier arbitrarily.

Initial approved format templates are:

- **Fixed single elimination:** the organiser chooses 1–8 knockout rounds,
  requiring exactly 2, 4, 8, 16, 32, 64, 128 or 256 entrants. The bracket is
  fixed after seeding and is not reseeded between rounds. This exact-capacity
  descriptor remains available and preserves its published cancellation rule.
- **Bye-capable fixed single elimination:** a versioned extension of the fixed
  knockout descriptor accepts a configured non-power-of-two entrant count within
  the same round bound. It generates the next power-of-two graph and explicit
  seeded bye advances without fabricating a contest, launch or game result.
  Byes and resulting positions are immutable and auditable at enrolment lock;
  a bye never bypasses a qualification-slot mapping or creates a mutable
  reseeding rule. The exact-capacity descriptor does not silently acquire byes.
- **Preferans 9:** nine entrants form three three-player semifinal contests;
  the top one from each advances to a three-player final.

The model supports more approved templates without schema changes. An arbitrary
stage-graph editor is deferred.

Generated graphs must be acyclic and forward-only. Every qualification source,
destination contest and slot must exist; a destination slot has exactly one
source; a qualifier cannot fill multiple destinations unless the approved
template explicitly declares that fan-out; and the same entry cannot occupy
two slots in one contest. Persisted references use stable contest identifiers;
array indexes may be derived projection details but are not durable identity.

### Persistence and transaction boundary

The owning Competios backend ships both the repository contract and its
production DALgo implementation. A competition is one aggregate transaction
boundary: create is insert-only, reads return isolated snapshots, and every
update runs as one serializable read-write transaction. Callback failure leaves
the stored aggregate unchanged; concurrent successful updates cannot lose a
committed transition.

The persisted envelope carries an explicit schema version in a manifest plus
bounded, checksummed `json+gzip` payload chunks. The chunks preserve one
aggregate transaction while keeping every document below Firestore's one-MiB
limit at the supported 256-entry/eight-round scale. Unsupported future schema
versions fail closed. The repository conformance suite runs against the
in-memory implementation on every test run and against the DALgo Firestore
adapter in CI using a credential-free Firestore emulator. CI also validates the
adapter's supported DALgo version, exact public Firestore manifest/chunk paths
and field shapes.

Competition IDs are opaque Competios identities of 1–128 ASCII letters, digits,
hyphens or underscores. Every repository rejects empty, ambiguous or
storage-unsafe IDs before constructing a database key. Decoded aggregates are
revalidated against the current schema-v1 domain invariants; a matching ID and
schema number alone are not sufficient.

### Seeding, enrolment lock and waitlist

An approved format declares its compatible seeding policies. Initial policies
are random draw, ranked distribution and administrator-assigned placement.
Competios records the selected policy, inputs and resulting placements. Placement
is frozen and audited when the stage is generated.

The seeding snapshot stores the policy, random seed or administrator placement,
supplied ranking snapshot identifier, final bracket positions, actor and frozen
timestamp. Replaying the lock command returns the original snapshot.

Entries beyond exact capacity join an ordered waitlist. Before enrolment lock,
a withdrawal receives a full competition-value refund (when applicable) and
the next eligible waitlisted entry is promoted. After lock and frozen seeding,
replacements are prohibited; withdrawal follows the published forfeit/refund
policy.

Every withdrawal appends an immutable record containing the command ID,
withdrawn entry/roster acceptance snapshot, waitlist/post-lock flags and
timestamp, even when the active pre-lock entry is removed from the current
enrolment projection.

The first-slice post-lock policy is explicitly `forfeit`. Withdrawal marks the
entry historically withdrawn and moves each affected unresolved contest to
`awaiting-adjudication`; it never removes seeded slots or promotes the waitlist.
An authorised administrator then appends the forfeit decision. Two-participant
contests derive the other entry as rank one. Contests with more participants
require the administrator to supply the complete audited ordered placements,
including the withdrawn entry with `forfeited` status, so Competios never
guesses the order of the remaining players. A forfeited or otherwise
non-finishing placement cannot occupy a qualification slot.

The initial policy supports one unresolved post-lock withdrawal per contest. A
later withdrawal affecting the same contest fails with an explicit conflict
before mutating the aggregate; multi-withdrawal resolution requires a future
published policy. Both direct schedule confirmation and scheduling
adjudication reject a withdrawal-associated contest, preventing an old
schedule from bypassing the forfeit workflow.

If exact capacity is not reached by lock, the competition does not start. All
entry-value reservations and the organiser contribution are released
idempotently, and no platform service fee is charged.

### Scheduling and execution policy

Every competition freezes one execution policy. A `participant-scheduled`
competition gives each contest a scheduling window and deadline. Individuals
negotiate for themselves; teams act through captains or managers. Lineup
members may contribute availability without each receiving veto authority.
ToGethered is used through an injected scheduling port.

A `provider-executed` competition instead uses the unattended lifecycle in
[Automated competitions](../automated-competitions/README.md). It stores a run
window and provider configuration and never creates a ToGethered request or
human-confirmed time. The two policies are a closed discriminated union: a
caller cannot skip schedule confirmation on the human path or attach a fake
schedule to the provider path.

Only a `participant-scheduled` contest stores a scheduling request identifier,
current scheduling state, confirmed start time and deadline. When that contest
starts it also stores an immutable lineup snapshot for every participant;
future roster or lineup changes cannot alter that history.

Schedule confirmation is accepted only after the trusted scheduling port
authorises the command, contest/request and proposed time. A caller-supplied
time without ToGethered/representative evidence cannot mutate the contest.

Scheduling uses the same reserve-then-bind durability as execution. Competios
persists a pending request containing the command ID and payload hash before
calling the scheduling port. The port must return the same request ID for an
identical command retry and reject conflicting payload reuse. Competios binds
that ID in a second transaction. A process failure at any boundary therefore
retries without creating an orphan or duplicate ToGethered request.

While a scheduling or execution reservation is pending, withdrawal and
adjudication transitions affecting that contest fail with an explicit
in-progress outcome. This short exclusion window prevents an external resource
from being created after the aggregate has moved into a state where its
matching reservation can no longer be bound.

If participants do not agree before the deadline, the contest enters
`awaiting-adjudication`; the initial release never auto-eliminates a participant
for failure to agree. Competition templates may introduce explicit automatic
forfeit policies later.

A `provider-executed` contest instead stores ordered frozen participant-version
slots, run window, execution command/payload digest, provider receipt and
lifecycle. It has no scheduling request, confirmed human time or mutable lineup.
Cancellation/adjudication race with the execution reservation through the same
reserve-then-bind invariant without pretending that an external scheduling
resource exists.

### Results and adjudication

The game backend is the source of the played result. Competios is the source of
progression and competition standing derived from that result.

Competition administrators cannot edit a game's submitted score or ranking.
They may issue explicit, audited decisions such as `confirm`, `void`, `replay`
or `forfeit`, each recording actor, timestamp, reason and affected contest
revision.

Submitted results and adjudications are separate append-only records.
Adjudication derives a new effective contest revision without overwriting prior
results. Commands persist their type, payload hash, semantic outcome and
aggregate version so an identical retry returns the same result after restart;
conflicting command reuse fails closed.

The first implementation exposes four authorised actions with explicit state
transitions:

- `confirm` records a mutually agreed start time after a scheduling deadline
  was missed and returns the contest to `ready`;
- `forfeit` records the forfeited entry, effective result identity and ordered
  placements, then applies normal progression;
- `replay` preserves the tied result and confirmed schedule but clears the
  prior execution binding so a new authoritative game execution can be
  launched; and
- `void` closes a contest without progression.

Every action records its decision ID, actor, reason and expected affected
revision. Decisions and game results remain separate append-only histories.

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

## Implementation Plan

Delivery proceeds in independently testable layers:

1. **Pure domain engine:** validate competition creation and enrolment, freeze
   exact-capacity formats, generate deterministic stage graphs, accept
   authoritative ordered results idempotently, fail closed on qualification
   ties, and progress zero-to-many qualifiers without game-specific logic.
2. **Ports and conformance:** define repository, team-authority, adjudication
   authority, scheduling, `ExecutionProvider` and opaque
   `ExecutionEventIngress` ports; ship an in-memory repository; require
   persistent adapters and every real/test game provider to pass the same
   positive and negative transactional/contract conformance suites.
3. **Chess Raiders provider:** map a free four-Team-Space Cup onto the generic
   engine, pin the Chess Raiders ruleset, issue and receive sealed execution
   envelopes, then submit ordered lifecycle events through the ingress.
4. **Telegram-first workflow:** use the existing chat-scoped wizard machinery
   for creation, invitation/acceptance, lock, scheduling and progress updates.
   Every command carries a durable business command ID so callbacks and retries
   cannot duplicate enrolment, progression or launches.
5. **Mini App parity and host wiring:** expose the same application commands and
   projections to a Mini App, then bind adapters and configuration in
   `sneat-go` without placing domain logic in the host.

Each layer must pass unit tests plus failure-path tests before the next layer is
connected. The first release gate is the complete free four-team Chess Raiders
Cup lifecycle; Gold and paid eligibility remain separate dependent Features.

## Acceptance Criteria

### AC1 — Four-team fixed knockout

**Given** four eligible team entries and a two-round single-elimination template  
**When** enrolment locks and the selected seeding policy runs  
**Then** Competios creates two semifinal contests and one final with immutable
qualification-slot mappings.

### AC2 — N-participant progression

**Given** the Preferans 9 template  
**When** each three-player semifinal submits an ordered result  
**Then** exactly its top qualifier fills the corresponding final slot and the
final contains three participants.

### AC3 — Cutoff tie is fail-closed

**Given** a contest whose result ties participants across the qualification
cutoff  
**When** Competios evaluates progression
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
**Then** Competios rejects the conflicting entry before seeding.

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
**Then** Competios marks it `awaiting-adjudication` without selecting a winner or
qualifier.

### AC9 — Authoritative game lifecycle boundary

**Given** a scheduled contest bound to an execution request and receipt
**When** the configured game sends an opaque-token-authorised `started` event
to `ExecutionEventIngress`
**Then** Competios verifies the exact raw route/body grant, stored provider,
adapter, instance and confirmed schedule, records the durable event exactly
once, and returns an accepted or replayed acknowledgement.

**Given** any caller without the bound raw event grant, including a schedule,
launch or administrative workflow
**When** it attempts to mark that bound contest as actually started or completed
**Then** Competios rejects the attempt without changing the contest lifecycle.

**Given** a game sends a valid opaque-token-authorised `completed` event with
an ordered result for the pinned ruleset
**When** Competios accepts it idempotently through `ExecutionEventIngress`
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
**Then** Competios rejects the change and requires a new competition.

### AC11 — Visibility is not enrolment

**Given** a public competition with approval-required enrolment  
**When** an unauthenticated visitor opens its public projection  
**Then** they can view permitted public details but cannot become enrolled
without the required authenticated approval flow.

### AC12 — Conformance

Every real game provider and fake used by tests MUST run a shared execution
conformance suite, including a negative implementation proving the suite rejects
invalid ordering, unknown participants, duplicate ranks where forbidden,
wrong raw route/body grants and replayed event IDs with conflicting payloads.

### AC13 — Durable repository parity

**Given** the same repository conformance suite is run against the in-memory
implementation and the production DALgo Firestore adapter through its emulator

**When** it exercises duplicate creation, isolated reads, rollback and
concurrent updates

**Then** both adapters preserve the same aggregate semantics, the production
adapter stores a versioned envelope, and unsupported persisted schema versions
fail closed.

### AC14 — Bye-capable knockout is explicit and compatible

**Given** nine confirmed entrants select the approved bye-capable fixed
single-elimination descriptor
**When** enrolment locks and deterministic seeding generates the bracket
**Then** Competios records explicit immutable bye advances into the same
forward-only qualification graph, creates no fake game or result, and launches
only actual contests.

### AC: automated-execution-preserves-human-scheduling

**Given** one `participant-scheduled` contest without a trusted confirmed time
and one eligible `provider-executed` contest in its run window
**When** each is offered for launch<br>
**Then** the human contest remains blocked, the automated contest may enter its
provider outbox without a ToGethered fact, and neither policy can be changed
after competition terms freeze.

## Open Questions

- Which approved post-lock withdrawal policies should be offered after the
  first free Cup proves the lifecycle? The engine models the policy explicitly;
  the first slice uses forfeiture with no replacement.
- Which configured rating pools may supply a ranked seeding snapshot? The
  domain records the pool, algorithm/run and snapshot checksum but never
  calculates a rating while locking enrolment.
- Which participant-scheduled window presets and provider-executed run-window
  presets should be approved beyond each product's first configured Cup?
- What are the first approved roster bounds, lineup-selection rules and
  substitution policy for each game? The first Chess Raiders Cup freezes the
  full accepted roster as its eligible roster and validates contest lineups
  through the pinned ruleset adapter.
- Should a future cross-game Championship be a Competios parent record containing
  child game-specific competitions, or a separate product projection over
  independent competitions? This does not block a game-specific Cup.
- None of these greenfield models needs a deployed-data migration or
  reader-before-writer compatibility fence. Before launch, every provisional
  caller must cut over together and the superseded shapes must be removed.

---
*This document follows the https://specscore.org/feature-specification*
