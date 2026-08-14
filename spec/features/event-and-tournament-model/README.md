---
format: https://specscore.md/feature-specification
status: Approved
---

# Feature: Event and Tournament model

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=request-change) |
**Status:** Approved
**Source Ideas:** —

## Summary

Define Events as registration umbrellas for one or more Tournaments, recurring Series identity, canonical routing, and the safe cutover from the current Series Edition Competition model.

## Problem

The shipped model calls a recurring container a `Series`, its occurrence an
`Edition`, and the competitive activity a single `Competition`. That makes a
one-off activity and a recurring occurrence look unrelated, prevents one
registration umbrella from containing both an individual and a team
Tournament, and exposes implementation vocabulary in public URLs.

Organisers need to start with one Event, publish and register it without a
cadence commitment, then deliberately organise future occurrences together.
Players need stable public links and history while competition terms, Entries,
fixtures and results remain governed by the existing game-agnostic Competition
authority. This Feature establishes the durable model and migration contract;
it does not implement a parallel browser-only Event model or silently rename
deployed records.

## Behavior

### Domain model and ownership

An **Event** is the registration and public-information umbrella. It contains
one or more **Tournaments**. A Tournament owns its format, individual, pair or
team Entries, fixtures, progression, standings and results. An Event may
therefore contain an individual Tournament and a team Tournament together;
neither Event nor Series determines a Tournament's entrant kind or game rules.
The existing Competition capability remains the authoritative implementation
for those Tournament responsibilities until it is cut over under this Feature.

Event and Tournament always have distinct opaque IDs. A single-Tournament Event
stores `primaryTournamentId` and embeds that Tournament on the Event page for a
compact experience, but it never reuses the Event ID as the Tournament ID.
Creation may atomically create the Event and its primary Tournament. The
transaction writes a durable command receipt and returns the same result on an
identical retry; conflicting command-ID reuse fails closed.

A **Series** is the long-lived recurring identity. An Event edition may belong
to zero or one Series. Cadence (annual, quarterly or another organiser label)
is optional Series metadata; neither it nor a calendar-shaped field is required
to create a Series. A **Season** is not a synonym for an Event edition. It is a
separate entity only when it owns multiple Events or cumulative standings, with
its own future Feature and explicit aggregation rules.

### Event classification and descriptor boundary

A Sport Event selects a sport through a stable descriptor/lookup boundary.
The lookup supports `Other sport`, for which a non-empty free-text sport name
is required and retained with its lookup selection. A non-sport Event uses
free-form tags instead. The creation and read contracts expose typed descriptor
references, labels and validation results through a server-owned boundary; a
browser may render or cache choices but must not be the authority that decides
what is a sport, accepts `Other sport`, or normalises persisted data.

Sport classification describes the Event. Each Tournament still pins its own
game, ruleset and participant/Entry configuration through the Competition
ruleset boundary. This preserves the PlayHex research distinction between
generic Tournament structure and game-owned pacing, rules and result shape:
Competios continues to accept ordered, N-participant results and adapters rather
than adopting a two-player/no-draw game model.

### Identity, public routes and aliases

Public routing uses immutable, stored path vocabulary, not hard-coded `year`,
`season` or another assumed domain field. A recurring Event stores an ordered
set of immutable edition path segments that are unique within its Series; the
segments can represent a year, quarter, named edition, or another approved
public vocabulary. Route slugs are public identifiers, never authorisation.

The canonical public paths are:

| Resource | Canonical path |
|---|---|
| Series | `/series/:seriesSlug` |
| One-off Event | `/events/:eventSlug` |
| Recurring Event edition | `/events/:seriesSlug/<immutable edition path segments>` |
| Tournament within either Event | the Event path plus `/tournaments/:tournamentSlug` |

Examples of recurring Event paths are `/events/chess-raiders-creators-cup/2026/winter`,
`/events/world-cup/2026`, and `/events/quarterly-open/2026/q1`. Canonical paths
omit a trailing slash. `tournaments` is reserved and cannot be an Event or
edition-path segment where it would make the resource tree ambiguous. Aliases
from superseded paths respond with permanent `308` redirects to their canonical
path; canonicalisation validates collisions and never creates an alias that
shadows a reserved path.

### Start once, then organise regularly

An organiser can create a one-off Event without a Series. On its Event page the
primary action is exactly **`Create a series from this event`** with the helper
text **`Use this event as the first edition and organise future editions together.`**
The journey asks for the new Series name and slug, retains the Event's labels,
atomically creates the Series and attaches this Event as its first edition, then
lands on the Series page. From there the organiser can create or clone the next
Event. The secondary action is **`Add to existing series`**.

The attach/create command requires a durable command ID and the Event's
expected version. It is idempotent: a retry attaching the Event to the same
Series returns the original outcome without changing history. Before attaching,
the service validates the Event against the target Series's eligibility rules,
entry rules and any configured cumulative-scoring policy. A failure leaves both
records unchanged. Moving an Event from one Series to another is not an attach
retry: it is a separate, explicitly authorised and audited operation. The
initial implementation may reject cross-Series moves; it must never infer one
from a stale attachment command.

The conversion preserves Event ID, Tournament IDs, registration, Entries,
fixtures, results and audit facts exactly. The former one-off Event URL remains
a permanent `308` alias to the new recurring Event path; no historical result,
Entry or audit record is copied, rewritten or made to point at a replacement
aggregate.

### Authentication and form continuity

Create-Event, Create-Series and attachment forms are fillable without
authentication. Sign-in is required when submitting a mutation; the completed
draft is retained across sign-in and submitted with the authenticated principal.
There is no anonymous authentication and an unauthenticated browser cannot
assert organiser authority, Series eligibility or descriptor validity.

### Current-state migration, cutover and rollback

The current shipped truth is **Series → Edition → exactly one Competition**:
`backend/series/edition.go` has a write-once `Edition.Target` Competition
binding; `backend/api4competiosapp/production_adapters.go` materialises public
series and editions by resolving that target; organiser operations join Edition
to Competition; API routes use `/series/:slug/editions/:editionSlug`; and the
Worker renders `/series/:slug/editions/:editionSlug` and `/competitions/:slug`.
The existing Tournament series Feature also calls a Competition exactly one
edition. This Feature replaces that model deliberately rather than treating
`Edition` as a cosmetic Event rename.

The implementation plan must inventory and cut over every current consumer,
including at minimum:

| Retained consumer/surface | Current dependency | Required cutover |
|---|---|---|
| `backend/series/edition.go` and repository adapters | Edition's one write-once Competition target | replace with Event identity, optional Series attachment, 1..N Tournament links and primary-Tournament invariant |
| `backend/api4competiosapp/production_adapters.go` | configured Edition/Competition joins and public DTOs | project Event/Series/Tournament records and canonical route metadata without leaking opaque IDs |
| `backend/api4competiosapp/organiser_operations.go` and `backend/api4competios/api.go` | Series/Edition route resolution for protected operations | resolve Event then Tournament and preserve expected-version/authority fences |
| `web/src/worker.ts`, `web/src/public-api.ts`, `web/src/contracts.ts` and Event/Tournament views | `/series/.../editions/...` and `/competitions/...` pages | render canonical Event and nested Tournament routes, embeds and 308 aliases |
| `spec/features/tournament-series-and-creator-programme` and its CRCC plan | Series Edition equals one Competition | amend the dependent Feature/Plan to refer to Event/Tournament capabilities and retain its creator-programme guarantees |
| bootstrap, Firestore, contract, test fixtures, catalogue/deep-link and legacy aliases | Edition IDs/slugs and direct Competition projections | migrate records, contract consumers and test fixtures together; prove no reader or writer remains on the retired shape |

For every legacy one-off Competition, migration atomically creates an Event
wrapper and adopts the unchanged Competition as the Event's primary Tournament.
The legacy Competition ID, Entries, fixtures, results and audit history remain
unchanged. Its public legacy URL becomes a permanent `308` alias to the Event
and primary-Tournament canonical route as applicable. Each current Series and
Edition becomes a Series and attached Event using immutable routing segments;
the unchanged Competition becomes that Event's primary Tournament. Migration
receipts are idempotent, version-checked and auditable, with stable mapping
indexes so reruns neither create duplicates nor alter historical facts.

Cutover is staged behind a server-owned migration state, never a browser flag:

1. add Event, Tournament, Series-attachment, descriptor and immutable-route
   storage/commands plus read projections, migration receipts and conformance
   tests;
2. backfill and verify every existing Series/Edition/Competition and standalone
   Competition mapping, including public aliases, counts and audit closure;
3. switch all writers atomically to Event/Tournament commands, then all route,
   API, catalogue, deep-link and organiser-operation readers to the new
   projection; reject new writes to the old Edition shape;
4. retain only explicitly registered read aliases and migration evidence for
   the approved retention period, remove old writers/readers and prove no
   consumers remain before deleting the retired storage shape.

Before the writer switch, rollback disables new Event/Tournament writes and
uses the verified mapping to serve the old projections without altering any
Competition history. After the writer switch, rollback is forward-only: freeze
new mutations, repair from durable mapping/receipt records, and restore a
compatible Event/Tournament projection. It must not attempt to reconstruct or
rewrite old Edition records from changed Event history. Once permanent aliases
are published they remain resolvable; rollback changes the serving projection,
not historical URLs or opaque IDs.

### Non-goals

This Feature does not add a Season aggregate, cumulative standings, cross-Series
moves, new pairing algorithms, game-specific rules, anonymous auth, or a
second Event implementation in a client. Those are separate decisions/features
after the Event/Tournament boundary exists.

## Dependencies

- competitions
- competition-drafts-and-presentation
- tournament-series-and-creator-programme
- external-competition-coordination

## Acceptance Criteria

### AC: single-event-first-and-series-conversion-journey

**Given** an organiser opens a blank Event form while nobody else acts<br>
**When** they complete Event details and a primary Tournament draft, authenticate
only on submit, and submit the creation command<br>
**Then** one Event and one distinct-ID primary Tournament exist atomically, the
Event page embeds that Tournament, and the organiser's completed draft survived
sign-in without anonymous authentication.

**Given** that unchanged one-off Event and its public URL<br>
**When** the organiser selects `Create a series from this event`, sees `Use this
event as the first edition and organise future editions together.`, supplies a
Series name/slug and submits<br>
**Then** the Event is the first attached edition, all Event/Tournament IDs,
registration, Entries, fixtures, results and audit facts are unchanged, the old
one-off URL gives a permanent `308` to its canonical recurring Event path, and
the organiser lands on the Series page able to create or clone the next Event.

### AC: mixed-tournament-event-and-stable-identities

**Given** an organiser creates a Sport Event with a valid sport descriptor<br>
**When** they add one individual Tournament and one team Tournament<br>
**Then** the Event contains two distinct opaque Tournament IDs, each Tournament
owns its respective format, Entries, fixtures, progression and standings, and
the Event has neither a participant-kind rule nor a reused Tournament ID.

**Given** a single-Tournament Event<br>
**When** a visitor opens its canonical Event path<br>
**Then** the primary Tournament is embedded by `primaryTournamentId`, while its
canonical nested Tournament path addresses the separate Tournament ID and no
client assumes the two IDs are equal.

### AC: descriptor-validation-and-non-sport-branch

**Given** an organiser fills a Sport Event form and a non-sport Event form<br>
**When** the Sport Event selects `Other sport` without a free-text name, then
with one, and the non-sport Event supplies free-form tags<br>
**Then** the first Sport submission fails with a field error from the stable
descriptor boundary; the second persists the lookup selection plus required
name; the non-sport Event persists tags without a sport lookup; and no browser
normalisation can bypass the same server validation.

### AC: canonical-routing-and-immutable-vocabulary

**Given** recurring Events configured with route segments `2026/winter`, `2026`
and `2026/q1`, a one-off Event and child Tournaments<br>
**When** visitors request canonical paths, trailing-slash forms and registered
legacy aliases<br>
**Then** the canonical resources are respectively reachable at
`/events/chess-raiders-creators-cup/2026/winter`, `/events/world-cup/2026`,
`/events/quarterly-open/2026/q1`, `/events/:eventSlug` and each appended
`/tournaments/:tournamentSlug`; canonical paths have no trailing slash;
`tournaments` is reserved; and every superseded route gives a permanent `308`
without changing immutable stored segment vocabulary.

### AC: attach-idempotency-compatibility-and-audit

**Given** an unattached Event, an eligible Series and one command ID with the
Event's expected version<br>
**When** the command is delivered twice, races another command, or is reused
with a different Series/payload<br>
**Then** the equal retry is a no-op returning the original attachment; one valid
attachment wins; stale-version or conflicting reuse fails closed; eligibility,
entry and cumulative-scoring rules were validated before the attachment; and no
past result changed.

**Given** an Event already attached to one Series<br>
**When** an actor tries to attach it to another Series through the ordinary
command<br>
**Then** the service rejects it and records no implicit move; only a separately
authorised, explicitly audited cross-Series move may be introduced after its
policy is approved.

### AC: legacy-migration-full-cutover-and-divergent-epilogues

**Given** a legacy standalone Competition and a legacy Series/Edition with its
single target Competition, including registrations, Entries, fixtures, results,
audit facts and public links<br>
**When** the idempotent migration runs, the complete consumer inventory cuts
over, and two visitors follow an old URL while another opens the canonical Event
and Tournament pages<br>
**Then** each legacy Competition is adopted unchanged as an Event's primary
Tournament, each legacy Edition becomes an attached Event, old links permanently
`308` to canonical paths, all current readers and writers use Event/Tournament
projections, and no legacy Edition writer/reader remains outside an explicit
alias or migration-evidence path.

**Given** a verified migration before new-model writers switch, and separately a
post-switch projection incident<br>
**When** rollback is invoked<br>
**Then** the pre-switch rollback serves verified old projections without
rewriting Competition history; the post-switch rollback freezes mutation and
repairs forward from durable mappings/receipts; permanent aliases and opaque
IDs remain stable in both branches.

## Open Questions

- **Season aggregate threshold.** Which first product requires a Season that
  owns multiple Events or cumulative standings, and what exact aggregation and
  correction policy makes that a separate entity rather than optional Series
  metadata?
- **Started Event compatibility.** After registrations, Entries or a Tournament
  has started, which Series eligibility/rule changes remain compatible for
  attachment, and which must reject before any historical result can be exposed
  in a new Series context?
- **Cross-Series move initial policy.** Should the first release reject every
  cross-Series move, or permit a narrowly defined, audited move only before an
  Event opens registrations? Until decided, ordinary attachment never moves an
  Event.

---
*This document follows the https://specscore.md/feature-specification*
