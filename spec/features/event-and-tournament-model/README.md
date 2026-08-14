---
format: https://specscore.md/feature-specification
status: Amending
---

# Feature: Event and Tournament model

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=request-change) |
**Status:** Amending
**Source Ideas:** —

## Summary

Define Events as registration umbrellas for one or more Tournaments, with optional immutable season descriptors, recurring Series identity, canonical routing, exact Series-total attachment semantics and safe cutover from the current Series/Edition/Competition model.

## Problem

The shipped model calls a recurring container a `Series`, its occurrence an
`Edition`, and the competitive activity a single `Competition`. It binds every
Edition to exactly one Competition. That makes a one-off activity and a
recurring occurrence look unrelated, prevents one registration umbrella from
containing both an individual and a team Tournament, and exposes implementation
vocabulary in public URLs.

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
one or more **Tournaments**. An Event may contain individual, pair and team
Tournaments together; neither Event nor Series determines a Tournament's Entry
kind, format or game rules.

At the product boundary, a Tournament owns its format, individual/pair/team
Entries, fixtures, progression, standings and results. In the first slice that
ownership is implemented exclusively by its 1:1 mapped Competition authority;
the Tournament wrapper neither duplicates those facts nor permits another
Tournament to share them.

Event, Tournament and Competition are three explicit identities:

- `EventID` is an opaque Event identity.
- `TournamentID` is a separately allocated opaque Tournament identity and is
  never an Event ID.
- In the first slice, every Tournament has one immutable `CompetitionID`, and
  every Competition ID maps to at most one Tournament ID. The mapping is
  globally unique in both directions and write-once. Neither side derives its
  ID from the other or relies on string equality.

Competition remains the sole authority for immutable terms, participant/Entry
kind, format, Entries, fixtures, progression, standings, results and audit
history. Tournament owns Event membership, its parent-scoped public slug and
the immutable Competition mapping; it does not copy Competition state. A
single-Tournament Event stores `primaryTournamentId` and embeds the mapped
Competition projection on the Event page, but the Event, Tournament and
Competition remain independently addressable. Creation may atomically create
all three records and their mapping. Repository conformance must reject an Event
ID reused as a Tournament ID, a Tournament mapped twice, a Competition adopted
twice, a primary Tournament outside its Event, or any attempted remap.

A **Series** is the long-lived recurring identity. An Event belongs to zero or
one Series, and that assignment is write-once. Series cadence (annual,
quarterly or another organiser label) is optional metadata and is not required
to create a Series.

An attached Event has exactly one of these immutable route vocabularies:

- `season` is present as `{key, label, pathSegments}`. Its stable key, display
  label and route segments are committed once with Series attachment. The key
  and path are each unique within the Series.
- `season` is absent. Absence is the sole non-seasonal representation: there is
  no `hasSeason` boolean, empty Season object or Season aggregate. The Event
  instead stores separate non-empty immutable `editionPathSegments`.

The attach command requires an explicit choice between a complete season
descriptor and no season. `season` and `editionPathSegments` are mutually
exclusive. Series assignment, season choice and route vocabulary are committed
atomically and cannot later be reassigned. A future aggregate that owns
multiple Events or cumulative standings is outside this Feature; the optional
Event descriptor does not create such an aggregate.

Competios Event identity remains distinct from Calendarius identity. An Event
may hold a write-once opaque Happening binding for calendar projection, while
Calendarius continues to own calendar identity/visibility and Competios owns
registration and Tournament composition. Event, Tournament, Competition,
Contest and Happening IDs are never interchangeable.

### Event classification and descriptor boundary

A Sport Event selects a sport through a stable descriptor/lookup boundary.
The lookup supports `Other sport`, for which a non-empty free-text sport name
is required and retained with its lookup selection. A non-sport Event uses
free-form tags instead. The two classifications are mutually exclusive: a
Sport Event cannot persist non-sport tags, and a non-sport Event cannot persist
a sport descriptor or `Other sport` name. Missing classification and mixed
payloads fail validation. The creation and read contracts expose typed
descriptor references, labels and validation results through a server-owned
boundary; a browser may render or cache choices but must not be the authority
that decides what is a sport, accepts `Other sport`, or normalises persisted
data.

Sport classification describes the Event. Each Tournament still pins its own
game, ruleset and participant/Entry configuration through the Competition
ruleset boundary. This preserves the PlayHex research distinction between
generic Tournament structure and game-owned pacing, rules and result shape:
Competios continues to accept ordered, N-participant results and adapters rather
than adopting a two-player/no-draw game model.

### Identity, public routes and aliases

Public routing uses immutable stored path vocabulary, not hard-coded `year`,
`season` or another assumed domain field. For a seasonal Event the route uses
`season.pathSegments`; for an attached non-seasonal Event it uses
`editionPathSegments`. Both are unique within the Series and committed with
attachment. Route slugs are presentation identifiers, never authority.

The canonical public paths are:

| Resource | Canonical path |
|---|---|
| Series | `/series/:seriesSlug` |
| One-off Event | `/events/:eventSlug` |
| Recurring Event edition | `/events/:seriesSlug/<immutable edition path segments>` |
| Tournament within either Event | the Event path plus `/tournaments/:tournamentSlug` |

Examples of recurring Event paths are `/events/chess-raiders-creators-cup/2026/winter`,
`/events/world-cup/2026`, and `/events/quarterly-open/2026/q1`. Canonical paths
omit a trailing slash.

The finite route grammar is:

- every Series, one-off Event and Tournament slug, season segment and
  non-seasonal edition segment is 1–63 ASCII bytes matching
  `[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?`;
- a seasonal or non-seasonal recurring Event has 1–4 edition path segments;
  the complete canonical path is at most 255 bytes;
- `/events/:eventSlug` has exactly one Event segment for a one-off Event;
  `/events/:seriesSlug/<1..4 edition segments>` is recurring. Either may append
  exactly `/tournaments/:tournamentSlug`, where the Tournament slug is unique
  only within that parent Event and may be reused by another Event;
- `tournaments` is reserved from all Series slugs, Event slugs, Tournament
  slugs and edition/season segments. It appears only as the terminal collection
  marker immediately before one Tournament slug. Empty, `.`/`..`, backslash,
  slash-containing, over-limit or otherwise non-grammar segments are invalid.

Stored canonical vocabulary is already lowercase and unescaped. Request
normalisation decodes percent escapes once. A resolvable request differing only
by ASCII case, percent-encoding of an unreserved ASCII character, or one
trailing slash receives a `308` to the canonical spelling. Encoded slash or
backslash, double encoding, invalid UTF-8, repeated/empty path segments,
dot-segments, excess segments and any other decoded non-grammar value fail with
the same not-found response used for an unavailable resource; they are never
redirected or partially decoded.

A single internal route registry atomically reserves every normalised canonical
path and alias across Series, one-off Event, recurring Event, Tournament and
legacy Edition/Competition route kinds. A value cannot be both an alias and a
canonical path, aliases cannot chain, and no two resources can reserve the same
normalised path. Creation, attachment and migration fail without mutation on a
collision. Conformance exercises canonical-versus-canonical,
canonical-versus-alias and alias-versus-alias collisions across every route
kind, including case, percent-normalisation, the `tournaments` marker and
parent-scoped Tournament reuse.

Registered superseded paths respond with permanent `308` redirects only when
the caller may resolve the target. The registry and alias lists are never
enumerable from a public projection. Public aliases may redirect publicly;
unlisted aliases resolve only by an exact non-enumerated request under the same
unlisted policy as the canonical target; private or unauthorised aliases return
the same not-found response as the private canonical target. Redirects,
canonical lookup and cache keys preserve the target's redaction and visibility
policy and never reveal opaque IDs or the existence of a hidden resource.

### Start once, then organise regularly

An organiser can create a one-off Event without a Series. On its Event page the
primary action is exactly **`Create a series from this event`** with the helper
text **`Use this event as the first edition and organise future editions together.`**
The form asks for the new Series name and slug, an explicit season-or-no-season
choice, and the corresponding route vocabulary. It retains all existing Event
labels. Submission fences the expected Event version, expected absence of the
new Series identity/slug (`expectedSeriesVersion = 0`) and every route-registry
reservation. One transaction creates the Series, attaches this unchanged Event
as edition one, assigns its immutable season/route vocabulary and writes the
command, attachment, season-key, route and totals receipts. The organiser lands
on the Series page and can create or clone the next Event.

For `Create a series from this event`, the new Series begins with exact totals
seeded once from the Event's eligible existing immutable Competition results.
The totals contribution receipt is unique by `(SeriesID, EventID)`, binds the
Event and Competition/result revisions, scoring-policy version, exact delta and
checksum, and is committed atomically with attachment. An identical command
retry returns the same Series, attachment and totals receipt. It cannot apply
the Event contribution again, even after a timeout or concurrent delivery.

The secondary action is exactly **`Add to existing series`**. Its form selects
the target Series and also requires an explicit season-or-no-season choice and
route vocabulary. Submission fences both `expectedEventVersion` and
`expectedSeriesVersion`, target-Series identity, season key and route
uniqueness. It attaches the Event as a historical edition but leaves the
Series's pre-existing totals byte-for-byte unchanged. The attachment records an
immutable `excluded-historical` totals disposition; the first release does not
retroactively import, recompute or later apply that Event's existing results to
Series totals.

Both commands are authorised, durable-ID idempotent and fail closed on stale
versions, changed payload, incompatibility or uniqueness conflict. Before
attachment the service validates the Event against target Series eligibility,
entry and scoring rules without rewriting past results. An identical retry of
the original successful command returns its receipt without mutation. Any new
command for an already attached Event—including a same-Series reattachment,
cross-Series move, season change or route reassignment—is rejected in the first
release. The rejection produces a durable audited rejection outcome but changes
neither Event, Series, routes nor totals. There is no cross-Series move command
or season-reassignment command in this release.

Both conversions preserve Event ID, Tournament IDs, Competition IDs,
registration, Entries, fixtures, results and audit facts exactly. The former
one-off Event URL remains a permanent `308` alias to the new recurring Event
path; no historical result, Entry or audit record is copied, rewritten or made
to point at a replacement aggregate.

### Authentication and form continuity

Create-Event, `Create a series from this event` and `Add to existing series`
forms are fully fillable without authentication, including sport/tag,
season/no-season and route vocabulary choices. Sign-in is required only on
submit. Each surface persists its completed typed draft before handoff and
restores that same draft after sign-in; a cancelled or failed sign-in leaves it
resumable. The authenticated submit revalidates current descriptors, both
aggregate versions, authority, compatibility, totals policy and route
uniqueness. There is no anonymous authentication and an unauthenticated browser
cannot assert organiser authority, Series eligibility, visibility or descriptor
validity.

### Current-state migration, cutover and rollback

The current shipped truth is **Series → Edition → exactly one Competition**:
`backend/series/edition.go` has a write-once `Edition.Target` Competition
binding; `backend/api4competiosapp/production_adapters.go` materialises public
series and editions by resolving that target; organiser operations join Edition
to Competition; API routes use `/series/:slug/editions/:editionSlug`; and the
Worker renders `/series/:slug/editions/:editionSlug` and `/competitions/:slug`.
The existing Tournament series Feature also says a Competition is exactly one
edition. This Feature replaces that shape deliberately rather than treating
`Edition` as a cosmetic Event rename.

A repository-wide baseline search on 2026-08-14 found 122 files with direct
Series/Edition identity or route vocabulary, including 89 backend files. The
implementation Plan must regenerate the inventory from the cutover commit and
account for every result. The known retained consumers are:

| Consumer group | Current dependency and required cutover |
|---|---|
| `backend/series/{bootstrap,bootstrap_adapters,model,edition,ports,projection,repository,service,bound_application,command_receipt}.go` and tests | Replace Edition identity/one-target binding with Event attachment, season/route choice and 1..N Tournament mappings; migrate application, commitment, capacity, terms and receipt keys from Edition ID through a stable Edition→Event mapping. |
| `backend/dal4competios/{series_repository,reference_bootstrap_repository,repository,series_interaction_repository}.go` and Firestore/qualification/interaction/bootstrap tests | Add Event, Tournament, bidirectional Competition mapping, route registry, attachment/totals receipts and migration ledgers; retire Edition target/slug indexes only after parity and no-caller proof. |
| `backend/seriesmemory/{repository,edition_repository,bootstrap_ledger}.go` and tests | Implement the same constraints and failure semantics as production; no permissive fake may accept remaps, duplicate totals or route collisions. |
| `backend/seriestest/{fixtures,series_catalogue_repository,edition_repository_conformance,bootstrap_ledger_conformance}.go` and tests | Replace Edition fixtures/conformance with Event/Tournament identity, mapping, attachment, totals, visibility and migration-negative implementations. |
| `backend/production/{factory,edition_policy}.go` and boundary/tests | Replace configured current/history Edition policy and one Competition lookup with Event/Tournament policy, route/totals providers and migration-state gating. |
| `backend/seriesinteraction/{service,production,series_projection_source,competios_personal_state,battle_navigation,card_facade}.go`, every adjacent test, and `backend/seriesinteractiontest` recovery conformance | Reissue all sealed bindings against Event/Tournament identity and canonical route targets; reject old binding replay after cutover without exposing the mapped resource. |
| `backend/api4competiosapp/{application,production_adapters,organiser_operations,organiser_operation_facts}.go` plus mapping, projection, minting, offline and production tests | Replace `SeriesSlug`/`EditionSlug` DTO joins and configured one-Competition projections; every mutation on a multi-Tournament Event must select an exact Tournament and retain authority/version fences. |
| `backend/api4competios/{api,api_test}.go`, `backend/competios/organiser_operation_plan.go` and its repositories/tests | Replace protected `/series/.../editions/...` bindings and persisted `SeriesSpaceID`/`EditionID` operation plans with Event/Tournament references; aliases never authorise mutation. |
| `backend/integration4spaces` tournament-series bootstrap/authority, Competition authority, association, organiser-operation, qualification and reference-bootstrap adapters/tests | Retain Series Space/role/link authority while reserving and validating the exact Event, Tournament, mapping, route and attachment transaction. |
| `web/src/{worker,client,contracts,public-api}.ts`, competition views, route/cache tests and `web/README.md` | Make Event and nested Tournament paths canonical, embed the primary Tournament, preserve visibility/cache redaction and register old Series/Edition/Competition paths as `308` aliases. |
| `docs/runbooks/offline-tournament-pilot.md` | Replace all six protected Series/Edition offline/organiser-operation endpoints with explicit Event/Tournament endpoints; document read-only public aliases separately from mutation routes. |
| Published `ext-competios/contract4competios` tournament-series card/interaction DTOs | Provider-first replace `TournamentNavigationTarget.SeriesSlug/EditionSlug`, `PublicTournamentEditionProjection`, completion fields and operation/binding semantics with additive Event/Tournament route targets before consumers switch. |
| `sneat-bots/extensions/competios/tournamentseriesbot`, its Telegram Feature/tests, and deep-link adapters | Consume the published Event/Tournament projections and opaque bindings; never derive an Event/Tournament from Telegram identity or preserve old slugs as authority. |
| `sneat-go/pkg/modules/competios` environment/composition/tests | Wire new providers/configuration only; remove `CurrentEditionSlug`/`HistoryEditionSlugs` after dependent package releases without placing domain logic in the host. |
| `spec/features/tournament-series-and-creator-programme`, `spec/plans/crcc-tournament-series-mvp`, automated-competition material and Decisions 0001/0008 | Order the Event/Tournament cutover before further Series-edition route work; retain Series-as-Space authority and Calendarius Happening boundaries while removing Edition==Competition claims. |

For every legacy one-off Competition, migration allocates a new Event ID and a
new Tournament ID, creates only those wrappers plus the immutable bidirectional
Tournament↔Competition mapping, and makes that Tournament primary. It does not
copy, rewrite, retarget or re-key the unchanged Competition, registrations,
Entries, fixtures, results, adjudications or audit history. Its legacy public
Competition path becomes a visibility-preserving permanent `308` alias.
It targets the new nested primary-Tournament canonical path; the one-off Event
wrapper is independently canonical at `/events/:eventSlug`.

For every current Series/Edition/Competition chain, migration retains the
Series Space identity, allocates one Event and Tournament, records a stable
EditionID→EventID migration mapping, attaches the Event with immutable season
or non-seasonal route vocabulary, and maps the unchanged Competition. Creator
applications, commitments, qualifier provenance, operation plans and sealed
interaction bindings migrate through that mapping without changing their
subject, terms, capacity or audit history. Existing Series totals remain
byte-for-byte unchanged and migrated historical Events receive an explicit
non-retroactive contribution disposition; migration never recomputes totals.

Migration receipts are idempotent, version-checked and auditable. They bind all
old/new identities, source record versions, canonical/alias reservations,
visibility and projection checksums. Reruns cannot create duplicate wrappers,
remap a Competition, alter totals or relax redaction. Public parity tests compare
only permitted projections; private/unlisted resources and their aliases remain
non-enumerable and return the same not-found behaviour to unauthorised callers.

Cutover is staged behind a server-owned migration state, never a browser flag:

1. amend the Tournament-series Feature and CRCC Plan, then publish the additive
   provider contract; add dark Event/Tournament storage, commands, route registry,
   migration receipts and real/fake conformance while old canonical behaviour
   remains unchanged;
2. stop old Series/Edition writers at a version fence, migrate every current
   Series/Edition/Competition and standalone Competition, and verify identity,
   totals, route, visibility/redaction, projection and audit parity before any
   new writer is enabled;
3. switch Competios domain/application writers, protected operations and sealed
   bindings together; then switch host/Telegram and public route consumers to
   the new contract and make Event/Tournament paths canonical in one release;
4. retain permanent public aliases and migration evidence, but remove every old
   writer and non-alias reader. A fresh zero-caller inventory and end-to-end
   journey are required before Edition storage/index retirement.

Before the writer switch, rollback disables new Event/Tournament writes and
uses the verified mapping to serve the old projections without altering any
Competition history. After the writer switch, rollback is forward-only: freeze
new mutations, repair from durable mapping/receipt records, and restore a
compatible Event/Tournament projection. It must not attempt to reconstruct or
rewrite old Edition records from changed Event history. Once permanent aliases
are published they remain resolvable; rollback changes the serving projection,
not historical URLs, totals, visibility or opaque IDs.

### Coordinated supersession of the current Series Feature

`tournament-series-and-creator-programme` is an Implementing dependent Feature,
not a prerequisite for this model. It is amended in the same change to depend on
this Feature and to distinguish current pre-cutover Edition/Competition storage
from its target Event/Tournament behavior. Its executing CRCC Plan retains
already-valid creator programme, consent, qualification, roster and battle work,
but its remaining route/projection and cutover tasks are ordered after the
Event/Tournament migration. No task may ship a second Edition-shaped public
contract while this Feature is Amending or under review.

### Non-goals

This Feature does not add a Season aggregate, cross-Series moves, season
reassignment, retroactive totals import, new pairing algorithms, game-specific
rules, anonymous auth, or a second Event implementation in a client.

## Dependencies

- competitions
- competition-drafts-and-presentation
- external-competition-coordination

## Acceptance Criteria

### AC: one-off-event-creation-and-auth-boundary

**Given** an organiser opens a blank Event form while nobody else acts<br>
**When** they fill Event details and a primary Tournament/Competition draft,
sign in only on submit and submit the creation command<br>
**Then** one Event, one separately allocated Tournament and one Competition are
created atomically; the bidirectional Tournament↔Competition mapping is unique
and immutable; the Event embeds `primaryTournamentId`; and the completed draft
survives sign-in without anonymous authentication.

### AC: create-series-seeds-exact-totals-once

**Given** a one-off Event with existing immutable results and no Series, and a
completed unauthenticated `Create a series from this event` draft showing `Use
this event as the first edition and organise future editions together.`<br>
**When** the organiser chooses either a complete season descriptor or explicit
no-season plus edition path segments, signs in and submits with the expected
Event version and expected Series absence<br>
**Then** one new Series and edition-one attachment are committed with immutable
route vocabulary; Series totals equal exactly the eligible existing result
contribution under the bound scoring policy; the Event/Tournament/Competition
identities and history are unchanged; its old URL is a permanent visibility-safe
`308`; and the organiser lands on the Series page able to create the next Event.

**Given** the response is lost and that identical command is delivered again<br>
**When** the service resolves the durable command and unique Event contribution
receipt<br>
**Then** it returns the original Series, attachment and exact totals outcome,
and Series totals remain unchanged rather than counting the Event twice.

### AC: add-existing-series-is-non-retroactive

**Given** an Event with historical results, an existing Series with established
totals, and a filled unauthenticated `Add to existing series` draft<br>
**When** the organiser selects season or explicit no-season route vocabulary,
signs in and submits with matching Event and Series expected versions<br>
**Then** the Event becomes an attached historical edition with
`excluded-historical` totals disposition, the Series's prior totals are
byte-for-byte unchanged, and no past or later replay imports or recomputes that
Event's existing results in the first release.

### AC: assignment-and-reattachment-are-final

**Given** an Event was attached with either immutable
`season{key,label,pathSegments}` or absent `season` plus
`editionPathSegments`<br>
**When** a new command attempts same-Series reattachment, cross-Series movement,
season reassignment, season/no-season conversion or route reassignment<br>
**Then** it returns an audited rejection without changing Event, Series, totals
or routes. Only an identical retry of the original successful command returns
the original no-op outcome.

**Given** concurrent eligible attachment commands or stale Event/Series
versions<br>
**When** they race the route and season uniqueness indexes<br>
**Then** at most one complete attachment wins and every loser fails closed with
no partial Series, route or totals write.

### AC: mixed-tournament-event-and-competition-authority

**Given** one Event containing an individual Tournament and a team Tournament<br>
**When** entries enrol, fixtures progress and results complete<br>
**Then** each Tournament has its own non-Event Tournament ID and one unique
write-once Competition ID mapping, while the unchanged Competitions remain the
only authority for terms, Entry kind, format, Entries, fixtures, progression,
standings, results and audit.

**Given** repository attempts to reuse Event ID as Tournament ID, map either ID
twice, adopt one Competition into two Tournaments, remap a Tournament, or point
`primaryTournamentId` outside its Event<br>
**When** the real and fake repository conformance suites run<br>
**Then** every attempt fails without mutation, and a negative fake proves the
suite fails an implementation that permits any one of those states.

### AC: sport-and-non-sport-descriptors-are-exclusive

**Given** Sport and non-sport Event drafts remain fillable before sign-in<br>
**When** a Sport Event selects `Other sport` without then with a required
free-text name, a non-sport Event supplies free-form tags, and mixed or missing
classification payloads are submitted<br>
**Then** the stable server descriptor boundary rejects missing `Other sport`
text, mixed and missing classifications; accepts the complete Sport descriptor
or non-sport tags exclusively; preserves each completed draft through sign-in;
and no browser normalisation can bypass the same validation.

### AC: finite-canonical-routing-and-collision-registry

**Given** public, unlisted and private one-off/recurring Events, nested
Tournaments, legacy aliases and seasonal/non-seasonal paths<br>
**When** canonical, uppercase, unreserved-percent-encoded, trailing-slash,
encoded-slash, double-encoded, dot/repeated-slash, over-length and colliding
paths are requested or reserved<br>
**Then** only permitted case/unreserved/trailing-slash variants `308` to the
lowercase canonical path; invalid encodings/grammar return not-found; all
canonical-versus-canonical, canonical-versus-alias and alias-versus-alias
collisions fail atomically; `tournaments` is only the terminal marker; and a
Tournament slug may repeat only under a different Event parent.

**Given** an unauthorised visitor or catalogue client<br>
**When** it probes unlisted/private canonical and alias paths or registry data<br>
**Then** no alias or opaque identity is enumerable or leaked, redirects obey
the target's visibility/redaction rules, and private/unauthorised paths are
indistinguishable from missing resources.

### AC: legacy-wrapper-migration-preserves-history-and-redaction

**Given** a standalone Competition and a Series/Edition/Competition chain with
registrations, applications, commitments, qualifiers, Entries, operations,
fixtures, results, adjudications, totals, audit and public/unlisted/private
links<br>
**When** idempotent migration creates Event/Tournament wrappers and stable
Edition→Event and Tournament↔Competition mappings<br>
**Then** every Competition and historical fact remains at its unchanged ID and
authority store, Series totals and redacted projections are unchanged, no data
is copied or retargeted, aliases preserve visibility, and retry creates neither
duplicate wrappers nor a second totals contribution.

### AC: full-consumer-cutover-and-rollback-epilogues

**Given** the regenerated consumer inventory, migrated records and provider-
first published contract<br>
**When** the writer fence, application/operation cutover, sealed-binding
replacement, host/Telegram switch and public canonical-route switch complete<br>
**Then** every current reader, writer, fixture, protected route, cache key,
deep link and runbook uses Event/Tournament identity; old routes remain only as
visibility-safe public aliases; and a zero-caller scan finds no Edition writer
or non-alias reader before retired storage/index removal.

**Given** a verified pre-writer-switch migration and, separately, a post-switch
projection incident<br>
**When** rollback is invoked<br>
**Then** the pre-switch branch serves verified old projections without changing
Competition history, while the post-switch branch freezes mutations and repairs
forward from durable mappings/receipts; IDs, totals, aliases, visibility and
redaction remain stable in both epilogues.

### AC: dependent-crcc-journey-survives-supersession

**Given** creator applications, commitments, qualifiers, event-local rosters,
battles and completed CRCC history currently keyed by Edition<br>
**When** the amended Series Feature and CRCC Plan execute after this model's
cutover gate<br>
**Then** each fact resolves through its stable Event/Tournament mapping without
changing subject, terms, capacity, consent, result or audit; CRCC uses canonical
Event/Tournament routes; and no incompatible Edition==Competition contract is
published in parallel.

## Open Questions

None at this time.

---
*This document follows the https://specscore.md/feature-specification*
