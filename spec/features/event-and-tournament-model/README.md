---
format: https://specscore.org/feature-specification
status: Implementing
---

# Feature: Event and Tournament model

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=request-change) |
**Status:** Implementing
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

Event, Tournament and Competition are three explicit aggregate identities:

- `EventID` is an opaque Event identity.
- `TournamentID` is a separately allocated opaque Tournament identity.
- In the first slice, every Tournament has one immutable `CompetitionID`, and
  every Competition ID maps to at most one Tournament ID. The mapping is
  globally unique in both directions and write-once.

These are distinct typed namespaces, not string-disjoint value sets. Equal raw
bytes such as `EventID("x")`, `TournamentID("x")` and `CompetitionID("x")`
are harmless and are never compared across kinds. Code and persistence keys
must retain the kind; unsafe coercion, use of one typed ID in another kind's
field/key, or deriving one ID from another is rejected. Conformance checks typed
key/binding misuse, not cross-kind raw-string inequality.

The published `contract4competios.EventID` currently identifies an execution-
lifecycle event carried by `ExecutionEventPayload` and `ExecutionEvent`; it is
not this participant-facing Event aggregate. Before the aggregate `EventID` is
introduced, the contract provider must rename that existing type to
`ExecutionEventID`, publish the replacement, and cut over every producer,
transport, consumer and fixture. The two kinds cannot coexist behind the same
type name, be assigned to each other's fields or be converted implicitly.

Competition remains the sole authority for immutable terms, participant/Entry
kind, format, Entries, fixtures, progression, standings, results and audit
history. Tournament owns Event membership, its parent-scoped public slug, its
participation-offer history and the immutable Competition mapping; it does not
copy Competition state. A
single-Tournament Event stores `primaryTournamentId` and embeds the mapped
Competition projection on the Event page, but the Event, Tournament and
Competition remain independently addressable. Creation may atomically create
all three records and their mapping. Repository conformance must reject an Event
record written through a Tournament key, a Tournament mapped twice, a
Competition adopted twice, a primary Tournament outside its Event, or any
attempted remap.

Every Tournament has one current **ParticipationPrice** offer, including an
explicit free offer. An offer contains a separately allocated opaque `offerID`,
a positive version, non-negative integer `amountMinor`, uppercase ISO 4217
`currency`, `chargeBasis=per_entry`, and a checksum over the canonical server
representation. `amountMinor=0` means free; one amount applies once to the
individual, pair or team Entry and is never multiplied by roster size. Event
has no common price, so one Event may contain free and paid Tournaments.

The server is the only price authority. A browser never submits trusted amount,
currency, version or checksum. Before publication, the organiser may replace
the draft offer. After registration opens, changing amount or currency creates
a new offer ID/version for future attempts; every existing application,
Bookius request, hold, booking, refund and Entry receipt retains the accepted
offer snapshot. An already accepted offer is never edited in place.

A Tournament chooses one immutable registration fulfilment mode when
registration opens: `direct` or `book-online`. A positive-price Tournament
MUST use `book-online`; an explicit free offer MAY use either. In direct mode,
Competition remains the capacity authority. In Book Online mode, Bookius is
the sole waitlist/hold/confirmed-reservation capacity authority and Competios
MUST NOT repeat the last-place decision when consuming its trusted confirmation.

A **Series** is the long-lived recurring identity. Its `SeriesSpaceID` is the
validated trusted Space reference and stable key of the Competios Series
record; Competios never allocates a separate `SeriesID`. The wire field is
`seriesSpaceID`. An Event belongs to zero or one Series, and that assignment is
write-once. Series cadence (annual, quarterly or another organiser label) is
optional metadata and is not required to create a Series.

An unattached one-off Event has `seriesSpaceID`, `season` and
`editionPathSegments` all absent. Event creation cannot reserve or preselect a
future Series season/path. The first successful Series attachment—whether it
creates the Series or selects an existing one—commits the one immutable
season/no-season and route assignment.

An attached Event has exactly one of these immutable route vocabularies:

- `season` is present as `{key, label, pathSegments}`. Its stable key, display
  label and route segments are committed once with Series attachment. The key
  and path are each unique within the Series. `key` is 1–64 lowercase ASCII
  slug bytes; `label` is 1–120 trimmed UTF-8 bytes; and route segments follow
  the finite route grammar below.
- `season` is absent. Absence is the sole non-seasonal representation: there is
  no `hasSeason` boolean, empty Season object or Season aggregate. The Event
  instead stores separate non-empty immutable `editionPathSegments`.

The attach command requires an explicit choice between a complete season
descriptor and no season. `season` and `editionPathSegments` are mutually
exclusive. Series assignment, season choice and route vocabulary are committed
atomically and cannot later be reassigned. A future aggregate that owns
multiple Events or cumulative standings is outside this Feature; the optional
Event descriptor does not create such an aggregate.

Calendarius projection is an explicit optional capability, not a dependency of
the core Event/Tournament/Competition lifecycle. Creation and registration must
succeed when no calendar capability is configured and must not synthesize a
Happening reference. If a calendar-enabled host later binds a projection, its
opaque Event-Happening and Contest-Happening references are typed, distinct and
write-once; an Event and a Contest may not share a Happening reference.
Tournament maps to Competition and is not a substitute Happening. A one-off
Event does not presume a Series Space, and a later Series attachment preserves
any existing Event-Happening binding without rewriting calendar identity.
Decision 0008 remains Draft and owns the unresolved coordination, failure,
retry and orphan-repair semantics for creating those optional projections.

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

The first-release descriptor bounds are finite: a sport descriptor key is
1–64 lowercase ASCII slug bytes; an `Other sport` name is 1–80 trimmed UTF-8
bytes; a non-sport Event has 1–16 distinct tags, each 1–32 trimmed UTF-8 bytes,
with comparison performed on the descriptor boundary's documented Unicode
normalisation. Over-limit, empty-after-normalisation and duplicate values fail
without truncation.

Sport classification describes the Event. Each Tournament still pins its own
game, ruleset and participant/Entry configuration through the Competition
ruleset boundary. This preserves the PlayHex research distinction between
generic Tournament structure and game-owned pacing, rules and result shape:
Competios continues to accept ordered, N-participant results and adapters rather
than adopting a two-player/no-draw game model.

### Event registration and Entry dispatch

Event is the participant-facing registration umbrella, not a second Entry
authority. In the first release, one restored Event registration draft selects
one or two distinct exact Tournament IDs from that Event and carries one
Tournament-specific application/attempt payload for each selection. Two is the
bounded product cap needed for the demonstrated individual-plus-team Event, not
an atomic transaction bound. The current repository and chunk model updates one
Competition at a time, and even two maximum-sized aggregates can exceed
Firestore's 10 MiB transaction request limit. This Feature promises no cross-
Competition transaction or all-or-nothing outcome.

After authentication, the server first prevalidates the complete selection and
payload fingerprints. Zero, three or more, duplicate or foreign Tournament IDs,
a missing or changed Tournament→Competition mapping, a stale Event/Competition
version, or another structurally invalid selection is rejected before any
umbrella receipt, external authority reservation or child write. A browser
never supplies or substitutes the mapped Competition ID.

For a valid selection, the service writes one small bounded umbrella
coordination receipt. It binds the Event/version, the one or two Tournament IDs
in ascending opaque-ID byte order, resolved Competition IDs/versions,
child command IDs derived from the umbrella command ID plus exact Tournament ID,
accepted ParticipationPrice offer IDs/versions/checksums, registration
fulfilment modes, payload fingerprints, and a bounded per-child state/outcome.
It copies neither child payload nor Competition aggregate, does not contain an
Entry and does not make Event an Entry authority. The service then invokes each
selected Tournament's registered fulfilment adapter in that stable order. A
direct child invokes the mapped existing Competition entry-application/attempt
command; its Competition performs current authority, eligibility and capacity
checks in its own transaction. A Book Online child creates or resumes one
Bookius request using server-resolved eligibility, invite, payer and accepted-
offer evidence. It creates no Entry until Bookius reports an idempotent
confirmed booking. The confirmed-booking consumer verifies the bound IDs and
offer receipt, then creates or returns the mapped Competition Entry without a
second capacity decision. After each child transition, only the small
coordination receipt is updated with that outcome.

A successful first child remains committed if the second child fails or is
left pending. The receipt exposes per-Tournament `pending`, `in_progress`,
`succeeded` or `failed` disposition plus a typed public phase. Book Online
phases include `approval_pending`, `waitlisted`, `held`, `checkout_open`,
`confirmed`, `expired`, `cancelled`, `refund_pending` and `refunded`; those
facts remain Bookius-owned projections and do not become Entry state. The UI
shows each outcome plus the valid next/retry action while retaining Event-level
registration language. If a child commits but its receipt update is lost,
replay of its deterministic command ID recovers the existing idempotent outcome
before advancing the receipt.

The umbrella command is durable-ID idempotent. An identical retry verifies the
same selection and fingerprints, skips or idempotently replays succeeded child
commands, and resumes only failed or pending children in the same stable order.
Reuse with another selection or payload fails closed without dispatching a new
child or changing prior successes. Each mapped Competition retains its own
participant kind: one draft may apply the authenticated person to an individual
Tournament and an actor-authorised Team to a team Tournament, but no common
Event-level participant kind or Entry is invented. Team membership/rosters
remain Space/Sportius authority, and contest attendance RSVP remains outside
Competios. After an Entry is enrolled, Competios may project an independent
attendance invitation through the approved Eventius/RSVP integration; that
projection never creates, pays, withdraws or advances the Entry.

The registration form and every Tournament-specific field are fillable before
authentication. An unauthenticated submit writes no domain record, preserves
the complete typed draft and starts sign-in. Successful sign-in restores the
same selection/payloads and begins the bounded workflow only after current
selection, mapping and version prevalidation; cancelled/failed sign-in leaves
the draft resumable. There is no anonymous authentication.

Supporting more than two Tournaments in one registration command is deferred.
This Feature does not choose a higher coordination bound or design that future
contract.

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
choice and the corresponding route vocabulary; opaque identity is not a user
field. On authorised submit the trusted Space boundary supplies the proposed
`SeriesSpaceID`. Submission fences the expected Event version, expected absence
of that exact validated Series Space/key and slug
(`expectedSeriesVersion = 0`) and every route-registry reservation. One
transaction creates the Series record keyed by that `SeriesSpaceID`, attaches
this unchanged Event as edition one, assigns its immutable season/route
vocabulary and writes the command, attachment, season-key, route and totals
receipts. Every receipt identifies the exact `SeriesSpaceID`. The organiser
lands on the Series page and can create or clone the next Event.

Series totals are governed by a Competios-owned immutable, versioned
`SeriesScoringPolicy` definition. A Series stores one write-once
`SeriesScoringPolicyRef{policyID,version,checksum}`; even a Series that does not
score stores Competios `SeriesScoringPolicy` `none` version 1 rather than
relying on absence. The
`Create a series from this event` input selects a published policy ID and
version. The server resolves that exact immutable policy before the transaction,
and the creation receipt binds the reference, checksum, canonical calculation
rules and every source Competition/result revision. `Add to existing series`
uses the target Series's already-bound policy and cannot select or change it.

In the first release both attachment flows accept only a terminal `completed`
source Event: every mapped Competition is completed and has no pending result,
adjudication or external operation. An active, cancelled, partially completed
or otherwise non-terminal Event is rejected without attachment, route or totals
mutation. This intentionally removes ambiguity about results arriving after
conversion.

For `Create a series from this event`, the new Series begins with exact totals
seeded once from all of the completed Event's results eligible under the bound
policy.
The totals contribution receipt is unique by `(SeriesSpaceID, EventID)`, binds the
Event and Competition/result revisions, scoring-policy version, exact delta and
checksum, and is committed atomically with attachment. An identical command
retry returns the same Series, attachment and totals receipt. It cannot apply
the Event contribution again, even after a timeout or concurrent delivery.

The secondary action is exactly **`Add to existing series`**. Its form selects
the target Series and also requires an explicit season-or-no-season choice and
route vocabulary; the command carries that target's exact `SeriesSpaceID`.
Submission fences both `expectedEventVersion` and `expectedSeriesVersion`, that
exact validated Series Space/key, season key and route uniqueness. Its receipt
binds the same `SeriesSpaceID`. It attaches the Event as a historical edition
but leaves the Series's pre-existing totals byte-for-byte unchanged. The
attachment records an immutable
`excluded-historical` totals disposition; the first release does not
retroactively import, recompute or later apply any result from that Event to
Series totals. The exclusion covers the Event's whole contribution forever,
not only the results visible at attachment.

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

The Create-Event form is fully fillable without authentication, including its
sport/tag classification and Tournament drafts, but it has no Series,
season/no-season or recurring-route control. A successful Create-Event command
persists an unattached one-off Event with `seriesSpaceID`, `season` and
`editionPathSegments` absent.

The `Create a series from this event` and `Add to existing series` forms are
also fully fillable without authentication; only these attachment forms collect
the first immutable season-or-explicit-no-season choice and corresponding route
vocabulary. Sign-in is required only on submit. Each surface persists its
completed typed draft before handoff and restores that same draft after sign-in;
a cancelled or failed sign-in leaves it resumable. The authenticated submit
revalidates current descriptors, both aggregate versions, authority,
compatibility, completion, bound totals policy and route uniqueness. There is no
anonymous authentication and an unauthenticated browser cannot assert organiser
authority, Series eligibility, visibility or descriptor validity.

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
| `backend/competios/{competition_creation_service,draft,draft_commands,draft_application,draft_repository,entry_application,managed_entry_application,repository}.go` and their external/unit tests | `EnsureCompetitionWithDelegationUsingRepository` can atomically bind one Competition to an Edition-like record; draft submission returns a Competition and enrollment services update one Competition. Introduce Event/Tournament creation plus the bounded umbrella coordinator, while reusing one independently idempotent transaction per mapped Competition and retaining partial outcomes. |
| `backend/series/{bootstrap,bootstrap_adapters,model,edition,ports,projection,repository,service,bound_application,command_receipt}.go` and tests | Replace Edition identity/one-target binding with Event attachment, season/route choice and 1..N Tournament mappings; migrate application, commitment, capacity, terms and receipt keys from Edition ID through a stable Edition→Event mapping. |
| `backend/dal4competios/{series_repository,reference_bootstrap_repository,repository,series_interaction_repository,draft_repository,draft_claim_repository}.go`, `backend/memoryrepo/repository.go`, `backend/competiostest/{repository,draft_repository,entry_application,managed_entry_application}.go` and Firestore/fake conformance | Add Event, Tournament, bidirectional Competition mapping, route registry, small coordination receipts, attachment/totals receipts and migration ledgers. Production and fakes must agree on pre-receipt selection rejection, stable per-Competition dispatch, retained first-child success, per-child receipt updates and resumable retry; no fake may imply cross-Competition atomicity. |
| `backend/seriesmemory/{repository,edition_repository,bootstrap_ledger}.go` and tests | Implement the same constraints and failure semantics as production; no permissive fake may accept remaps, duplicate totals or route collisions. |
| `backend/seriestest/{fixtures,series_catalogue_repository,edition_repository_conformance,bootstrap_ledger_conformance}.go` and tests | Replace Edition fixtures/conformance with Event/Tournament identity, mapping, attachment, totals, visibility and migration-negative implementations. |
| `backend/production/{factory,edition_policy}.go` and boundary/tests | Replace configured current/history Edition policy and one Competition lookup with Event/Tournament policy, route/totals providers and migration-state gating. |
| `backend/seriesinteraction/{service,production,series_projection_source,competios_personal_state,battle_navigation,card_facade}.go`, every adjacent test, and `backend/seriesinteractiontest` recovery conformance | Reissue all sealed bindings against Event/Tournament identity and canonical route targets; reject old binding replay after cutover without exposing the mapped resource. |
| `backend/api4competiosapp/{application,production_adapters,organiser_operations,organiser_operation_facts}.go` plus draft/application mapping, projection, minting, offline and production tests | Replace Competition-only draft/application results, `SeriesSlug`/`EditionSlug` DTO joins and configured one-Competition projections. Event registration accepts one or two exact Tournament IDs and exposes each child outcome/retry without claiming all-or-nothing; every other multi-Tournament mutation selects an exact Tournament and retains authority/version fences. |
| `backend/api4competios/{api,api_test}.go`, `backend/competios/organiser_operation_plan.go` and its repositories/tests | Replace direct Competition creation/enrollment and protected `/series/.../editions/...` bindings with Event/Tournament entry points; migrate persisted `SeriesSpaceID`/`EditionID` operation plans through the stable mapping, and never let aliases authorise mutation. |
| `backend/integration4spaces/{competition_authority,competition_creation_authority}.go` plus tournament-series bootstrap/authority, association, organiser-operation, qualification and reference-bootstrap adapters/tests | Retain Series Space/role/link and Competition authority while validating Event/Tournament mappings and reserving person/team authority independently for each mapped Competition child. |
| `web/src/{worker,client,contracts,public-api}.ts`, competition views, route/cache tests and `web/README.md` | Make Event and nested Tournament paths canonical, embed the primary Tournament, preserve visibility/cache redaction and register old Series/Edition/Competition paths as `308` aliases. |
| `docs/runbooks/offline-tournament-pilot.md` | Replace all six protected Series/Edition offline/organiser-operation endpoints with explicit Event/Tournament endpoints; document read-only public aliases separately from mutation routes. |
| Published `ext-competios/backend/contract4competios/{drafts,application}.go` and contract tests | `DraftProjection.SubmittedCompetitionID`, `SubmitDraftOutcome` and application clients are Competition-only. Provider-first add Event/Tournament submission results and the capped Event-registration coordination entry point, per-child states and retry target while retaining mapped Competition command outcomes and version evidence. |
| Published `ext-competios/backend/contract4competios/{contract,execution_event_transport}.go` and `{execution_contract,automated_execution_validation,execution_event_transport}_test.go` | Existing `EventID` means an execution-lifecycle event. Rename it to `ExecutionEventID` and publish that provider contract before any downstream consumer or aggregate Event contract changes; require compile-time/serialization negative tests proving it cannot be interchanged with aggregate `EventID`. |
| `ext-competios/backend/contract4competiostest/{fixtures.go,event_conformance.go,canonical_fixtures_test.go}` plus all contract-package execution tests | Reissue canonical fixtures, mutation probes, sink conformance and JSON round trips with `ExecutionEventID` in the provider release; no helper may preserve the old execution type behind inference or a string conversion. |
| `backend/competios/{types,validation,results,execution_events}.go`, `{execution_event_ingress,test_helpers}_test.go` and `backend/seriesinteraction/battle_navigation_test.go` | Consume the published `ExecutionEventID` contract after the provider release and preserve execution-ingress validation, replay and navigation isolation before aggregate `EventID` exists. |
| `chessraiders/server-go/facade4chess/{competition.go,types.go,competios_execution_e2e_test.go}` and `chessraiders/server-go/dal4chess/store.go` | Replace the execution-event producer, outbox DTO/index, claim/retry logic and E2E fixtures with `ExecutionEventID` after the provider release; preserve serialized `eventID` compatibility while changing the typed Go identifier. |
| `sneat-go/pkg/modules/competios/{execution_grants_test.go,production_composition_test.go}` | After Competios and Chess Raiders consume the provider release, update host/composition grant, ingress, outbox and production-wiring fixtures to `ExecutionEventID`; host tests may not be the first consumer of an unpublished contract. |
| Published `ext-competios/contract4competios` tournament-series card/interaction DTOs | Provider-first replace `TournamentNavigationTarget.SeriesSlug/EditionSlug`, `PublicTournamentEditionProjection`, completion fields and operation/binding semantics with additive Event/Tournament route targets before consumers switch. |
| `sneat-bots/extensions/competios/tournamentseriesbot`, its Telegram Feature/tests, and deep-link adapters | Consume the published Event/Tournament projections and opaque bindings; never derive an Event/Tournament from Telegram identity or preserve old slugs as authority. |
| `sneat-go/pkg/modules/competios` environment/composition/tests | Wire new providers/configuration only; remove `CurrentEditionSlug`/`HistoryEditionSlugs` after dependent package releases without placing domain logic in the host. |
| `chessraiders/server-go/series4chess/{config.go,series_test.go}` | Today emits `ReferenceBootstrapConfig.EditionSpec` and card `EditionSlug`. After a provider-first contract release, bootstrap Series plus Event, Tournament, Competition, immutable Tournament↔Competition mapping and season descriptor, then emit Event/Tournament navigation; tests must reject a fallback to Edition-only bootstrap or `EditionSlug` cards. |
| `spec/features/tournament-series-and-creator-programme`, `spec/plans/crcc-tournament-series-mvp`, automated-competition material and Decisions 0001/0008 | Order the Event/Tournament cutover before further Series-edition route work; use `SeriesSpaceID` as the sole Series key, remove claims that an Edition is a Competition, and keep optional calendar projection outside the core cutover until Draft Decision 0008 is resolved. |

For every legacy one-off Competition, migration allocates a new Event ID and a
new Tournament ID, creates only those wrappers plus the immutable bidirectional
Tournament↔Competition mapping, and makes that Tournament primary. It does not
copy, rewrite, retarget or re-key the unchanged Competition, registrations,
Entries, fixtures, results, adjudications or audit history. Its legacy public
Competition path becomes a visibility-preserving permanent `308` alias.
It targets the new nested primary-Tournament canonical path; the one-off Event
wrapper is independently canonical at `/events/:eventSlug`.

For every current Series/Edition/Competition chain, migration retains the exact
`SeriesSpaceID` as the validated trusted Space reference and stable Series key,
allocates one Event and Tournament, records a stable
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

1. amend the Tournament-series Feature and CRCC Plan, then rename the execution-
   lifecycle `EventID` to `ExecutionEventID` in `ext-competios`, its transports,
   contract tests and `contract4competiostest`; publish that provider release
   without introducing aggregate `EventID`;
2. consume that release in Competios and Chess Raiders, then in `sneat-go` host
   composition/tests. A fleet-wide search for the exact typed reference
   `contract4competios.EventID` must return zero before `ext-competios` publishes
   aggregate `EventID` and the additive Event/Tournament contract. Add dark
   Event/Tournament storage, commands, route registry, migration receipts and
   real/fake conformance while old canonical behaviour remains unchanged;
3. stop old Series/Edition writers at a version fence, migrate every current
   Series/Edition/Competition and standalone Competition, and verify identity,
   totals, route, visibility/redaction, projection and audit parity before any
   new writer is enabled;
4. switch Competios domain/application writers, protected operations and sealed
   bindings together; then switch host/Telegram and public route consumers to
   the new contract and make Event/Tournament paths canonical in one release;
5. retain permanent public aliases and migration evidence, but remove every old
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
rules, anonymous auth, a registration command spanning more than two
Tournaments, a cross-Competition registration transaction or rollback,
mandatory Calendarius projection, or a second Event implementation in a client.

## Dependencies

- competitions
- competition-drafts-and-presentation
- external-competition-coordination
- Decision 0001, `tournament-series-is-a-space-reference` (Approved)

Related Draft Decision 0008, `contest-events-are-calendarius-happenings`, owns
possible optional calendar projection. It is not a dependency of core creation,
registration, Series attachment or this Feature's approval.

Approval requires independent rereview of the bounded resumable registration
coordination, ParticipationPrice/Book Online boundary, provider-first
identity/consumer cutover and `SeriesSpaceID` boundary. Draft Decision 0008
cannot make Calendarius
mandatory for this Feature; optional projection may be implemented only through
a later approved capability contract.

## Acceptance Criteria

### AC: one-off-event-creation-and-auth-boundary

**Given** an organiser opens a blank Event form while nobody else acts<br>
**When** they fill Event details and a primary Tournament/Competition draft
with an explicit ParticipationPrice and fulfilment mode,
sign in only on submit and submit the creation command<br>
**Then** one Event, one separately allocated Tournament and one Competition are
created atomically; the bidirectional Tournament↔Competition mapping is unique
and immutable; the Event embeds `primaryTournamentId`; `seriesSpaceID`, `season`
and `editionPathSegments` are absent; no recurring-route vocabulary was
collected; no Calendarius capability is required and no Happening reference is
synthesized; the server persists the exact price offer and compatible mode; and
the completed draft survives sign-in without anonymous authentication.

### AC: event-mixes-free-and-paid-tournament-offers

**Given** one Event whose primary individual Tournament is explicitly free and
whose team Tournament costs EUR 25.00 per Entry<br>
**When** the organiser publishes registration and participants load the Event,
Tournament and Book Online projections<br>
**Then** both Tournaments expose separate typed offer IDs, versions and exact
server-owned prices; the team price is charged once regardless of roster size;
the Event has no aggregate price; and a browser-supplied amount, currency,
version or checksum cannot change either accepted offer.

**Given** registration has opened and one participant accepted the EUR 25.00
offer<br>
**When** the organiser changes the future price and the original participant
reloads or cancels<br>
**Then** a new offer version is used only for new attempts while the original
application, booking, Entry receipt and any refund retain exactly EUR 25.00.

### AC: optional-calendar-bindings-remain-distinct

**Given** the same core Event/Tournament/Competition creation runs in a host
without a calendar capability<br>
**When** creation completes<br>
**Then** all three core records and their mapping commit successfully without a
Happening record, reference or repair obligation.

**Given** a calendar-enabled capability has bound an Event Happening and one or
more Contest Happenings<br>
**When** conformance attempts shared, mixed-kind or replacement bindings and
then attaches the Event to a Series<br>
**Then** shared, mixed-kind and replacement writes fail without mutation; the
typed Event-Happening and Contest-Happening references remain distinct and
write-once; and Series attachment preserves every existing binding exactly.

### AC: event-registration-resumes-per-tournament-outcomes

**Given** an unauthenticated participant fills one restored Event registration
draft for an exact individual Tournament and an exact team Tournament in the
same Event, including an actor-authorised Team payload<br>
**When** they submit before sign-in<br>
**Then** no Event receipt or Competition Entry application/attempt is written,
sign-in starts, and the complete Tournament selection and typed payloads remain
restorable without anonymous authentication.

**Given** successful sign-in restores that unchanged draft, the individual
Tournament is free/direct, the team Tournament is paid/Book Online, and both
Tournament mappings, offers, Competition versions and participant authorities
remain current<br>
**When** the participant submits one durable Event registration command<br>
**Then** one small umbrella coordination receipt records the Event version, both
exact Tournament IDs in ascending opaque-ID byte order, their immutable
Competition mappings/versions, accepted offers/modes and deterministic child
IDs/fingerprints; the individual application runs in its own Competition
transaction; the team child becomes a Bookius request without an Entry or
charge before approval; and the UI shows the individual `succeeded` outcome and
team `approval_pending` in-progress outcome under Event registration while
participant kinds and authorities remain distinct.

**Given** that paid team request is approved and receives an active hold<br>
**When** one matching verified settlement and Bookius confirmation are each
delivered twice<br>
**Then** the same one booking and team Entry are returned; Competios performs no
second last-place check; the team child becomes `succeeded/confirmed`; the
receipt retains its accepted price; and neither retry charges or enrolls twice.

**Given** the same stable order dispatches the individual child successfully
but creating or resuming the Bookius team child returns a retryable failure<br>
**When** the first attempt finishes<br>
**Then** the individual Competition application/attempt remains committed, the
umbrella receipt is a partial outcome with individual `succeeded` and team
`failed`, and the UI shows both outcomes plus retry for the team Tournament; no
cross-Competition rollback or all-or-nothing result is claimed.

**Given** that partial receipt and the unchanged preserved draft<br>
**When** the participant retries the identical umbrella command and the team
child can now reach its next Bookius phase<br>
**Then** the coordinator skips or idempotently replays the individual child,
dispatches the team child with its original deterministic command ID, records
its recovered phase without duplicating the first application, and eventually
records both as `succeeded` only after paid confirmation. Reuse
of the umbrella command ID with a changed selection or payload fails without
dispatching another child or altering either prior outcome.

**Given** a restored registration draft selects a third exact Tournament, zero
Tournaments, a duplicate or foreign Tournament, or a stale/missing immutable
mapping<br>
**When** the client or caller tries to submit it<br>
**Then** selection prevalidation rejects the command before any umbrella
receipt, external authority reservation, child dispatch or repository/domain
write; no Competition application/attempt or coordination receipt exists.

### AC: enrolled-entry-projects-attendance-without-authority-drift

**Given** a scheduled Event with one enrolled Entry, one paid-but-unconfirmed
request, one waitlisted request and one display-name-only offline Entry<br>
**When** attendance projection runs and retries concurrently<br>
**Then** only the inviteable enrolled Entry produces one Eventius attendance
invitation; no raw token or payment/contact detail is retained in Competios;
and changing RSVP yes/no/maybe alters no Entry, booking, payment, eligibility,
roster, fixture, result or rank fact.

**Given** the enrolled Entry later withdraws or the organiser cancels the Event<br>
**When** revocation and any Bookius refund workflow replay<br>
**Then** attendance is revoked idempotently, refund remains Bookius/Paymentus
policy, Entry history remains Competios-owned, and neither workflow commands the
other.

### AC: create-series-seeds-exact-totals-once

**Given** a completed one-off Event with no pending adjudication or operation,
no Series, and two eligible terminal results—Alpha first/Beta second, then Beta
first/Alpha second—and a completed unauthenticated `Create a series from this
event` draft showing `Use this event as the first edition and organise future
editions together.`<br>
**When** the organiser chooses either a complete season descriptor or explicit
no-season plus edition path segments, selects immutable Competios
`SeriesScoringPolicy` `placement-3-1` version 1 (three points for first and one
for second), signs in and submits with the expected Event version and expected
Series absence<br>
**Then** one new Series keyed only by its exact validated `SeriesSpaceID` and
its edition-one attachment are committed with immutable route vocabulary and
policy reference/checksum; every receipt binds that `SeriesSpaceID`; its totals
are exactly `{Alpha: 4, Beta: 4}` and its contribution receipt records that
delta and the two result revisions exactly once; the Event/Tournament/
Competition identities and history are unchanged; its old URL is a permanent
visibility-safe `308`; and the organiser lands on the Series page able to
create the next Event.

**Given** the response is lost and that identical command is delivered again<br>
**When** the service resolves the durable command and unique Event contribution
receipt<br>
**Then** it returns the original Series, attachment and exact totals outcome,
and Series totals remain unchanged rather than counting the Event twice.

### AC: add-existing-series-is-non-retroactive

**Given** the same completed Event fixture has the derivable
`{Alpha: 4, Beta: 4}` delta, an existing Series bound to that policy has totals
`{Alpha: 9, Beta: 6}`, and an unauthenticated `Add to existing series` draft is
filled<br>
**When** the organiser selects season or explicit no-season route vocabulary,
signs in and submits with matching Event and Series expected versions<br>
**Then** the Event becomes an attached historical edition with
`excluded-historical` totals disposition for its whole contribution, the
receipt binds the exact selected `SeriesSpaceID`, the Series totals remain
exactly `{Alpha: 9, Beta: 6}`, and no past or later replay imports or recomputes
the excluded `{Alpha: 4, Beta: 4}` in the first release.

**Given** a source Event is active, cancelled, partly complete or has a pending
result, adjudication or external operation<br>
**When** either attachment action is submitted<br>
**Then** it is rejected without Series, attachment, route, policy or totals
mutation.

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

**Given** separately allocated typed Event, Tournament and Competition IDs have
the same harmless raw bytes<br>
**When** the real and fake repositories store and read each value through its
own typed key<br>
**Then** all three are accepted without a cross-kind equality check or identity
derivation.

**Given** the published contract still names an execution-lifecycle identifier
`EventID` before the aggregate Event contract is introduced<br>
**When** `ext-competios` first publishes `ExecutionEventID` with its contract and
conformance tests, Competios and Chess Raiders consume it next, and `sneat-go`
host/composition tests consume those releases last<br>
**Then** every execution payload, transport, producer, consumer and fixture uses
`ExecutionEventID`; a fleet-wide search for the exact reference
`contract4competios.EventID` returns zero before aggregate `EventID` is
published; and compile-time plus serialization-negative tests reject assignment
or decoding across those two typed namespaces.

**Given** repository code coerces an Event ID into a Tournament field/key, maps
either side twice, adopts one Competition into two Tournaments, remaps a
Tournament, or points `primaryTournamentId` outside its Event<br>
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
enforces the documented key/name/tag count and byte bounds without truncation;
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
deep link and runbook uses aggregate Event/Tournament identity, every execution-
lifecycle caller uses `ExecutionEventID`, and no contract can interchange the
two; old routes remain only as visibility-safe public aliases; and a zero-caller
scan finds no Edition writer or non-alias reader before retired storage/index
removal.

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
Event/Tournament routes; and no incompatible one-Competition Edition contract
is published in parallel.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/feature-specification*
