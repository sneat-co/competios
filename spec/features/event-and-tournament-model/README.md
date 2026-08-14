---
format: https://specscore.md/feature-specification
status: Amending
---

# Feature: Event and Tournament model

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/event-and-tournament-model?op=request-change) |
**Status:** Amending
**Source Ideas:** —

## Summary

Define a Happening hierarchy for recurring Series/Cups, editions, Tournaments and Contests while preserving Competition execution, multi-kind registration, canonical routing, Series totals and safe cutover.

## Problem

The shipped model calls a recurring container a `Series`, its occurrence an
`Edition`, and the competitive activity a single `Competition`. It binds every
Edition to exactly one Competition. That makes a one-off activity and a
recurring occurrence look unrelated, prevents one registration umbrella from
containing both an individual and a team Tournament, and leaves no canonical
calendar, hierarchy or price for the activity that people are buying.

Organisers need to create one Happening, publish and price it without a cadence
commitment, then deliberately link future occurrences into a series. Players
need stable public links and history while competition terms, Entries, fixtures
and results remain governed by the existing game-agnostic Competition authority.
This Feature establishes the durable model and migration contract; it does not
implement a parallel browser-only Event model or silently rename deployed
records.

## Behavior

### Happening hierarchy and ownership

Every product-facing node is a Calendarius **Happening** linked only through
standard Sneat Linkage reciprocal parent/child roles. The first-release shape
is Series/Cup Happening → Edition Happening → Tournament Happening → Contest
Happening. A Series/Cup is the recurring annual root; an Edition is a specific
year's Cup; a Tournament is one competition such as men's or women's teams;
and a Contest is one game between its participants.

`HappeningID` is Calendarius's typed identity. The role-specific terms
`SeriesHappeningID`, `EditionHappeningID`, `TournamentHappeningID` and
`ContestHappeningID` are typed references to that boundary, not Competios
aggregate IDs. Each child is in the same Space as its one parent; standard
Linkage rejects cycles and incomplete reciprocal links. First-release linkage
is write-once: a parent target can be requested during creation, but no move,
reparenting or parent removal is available after the original Linkage receipt.
Competios may cache a derived hierarchy projection solely for reads; it must be
rebuildable from Linkage and cannot authorise membership, visibility, pricing
or execution.

The product labels **Event**, **Edition** and **Tournament** remain useful for
routes and user-facing language. An Event page is an Edition Happening page;
a Tournament page is a Tournament Happening page. The terms do not create
separate Event or Tournament aggregates, parent fields or tables.

A Tournament Happening is immutably mapped 1:1 to its `CompetitionID`.
Competition remains the sole authority for format, individual/pair/team
Entries, fixtures, progression, standings, results and audit; the Happening
profile neither copies those facts nor permits a Competition to attach to two
Tournament Happenings. A Contest Happening maps to the authoritative Competios
Contest/Battle, whose execution state, result ingestion and adjudication remain
Competios-owned.

Happening and Competition IDs are distinct typed namespaces, not string-
disjoint value sets. Equal raw bytes are harmless and never compared across
kinds. Code and persistence retain the kind; unsafe coercion, use of one typed
ID in another field/key, or deriving an ID from another is rejected. The
published execution-lifecycle `contract4competios.EventID` must still be
renamed to `ExecutionEventID` before an aggregate-facing Happening contract is
published; it is neither this Happening identity nor interchangeable with it.

An Edition Happening is the registration/public-information umbrella. It may
have one or more child Tournament Happenings, including individual, pair and
team Tournaments together; neither its parent Series/Cup Happening nor its
public label determines a Tournament's Entry kind, format or game rules. A
single-Tournament Edition Happening identifies its child in a derived profile
and embeds the mapped Competition projection, but Linkage remains the only
authority for that membership. Creation obtains Happening and Linkage receipts
plus the immutable Tournament-Happening↔Competition mapping; a repository
rejects a duplicate mapping, a foreign derived child or any remap.

A **Series/Cup Happening** is the long-lived recurring root and its
`SeriesHappeningID` is the sole Series identity. The Competios scoring and
presentation profile, totals, contribution receipts and route projection are
keyed by `SeriesHappeningID`. `SeriesSpaceID` identifies only the validated
owning Space; it is never a Series key or a substitute parent aggregate. Series
cadence (annual, quarterly or another organiser label) is optional
Happening/profile metadata.

An unattached one-off Edition Happening has no parent Linkage and no
`seriesSpaceID`, `season` or `editionPathSegments` profile value. Its creation
cannot reserve or preselect a future Series path. The first successful Linkage
to a Series/Cup Happening commits the one immutable season/no-season and route
projection assignment.

An attached Edition Happening has exactly one of these immutable route vocabularies:

- `season` is present as `{key, label, pathSegments}`. Its stable key, display
  label and route segments are committed once with Series attachment. The key
  and path are each unique within the Series. `key` is 1–64 lowercase ASCII
  slug bytes; `label` is 1–120 trimmed UTF-8 bytes; and route segments follow
  the finite route grammar below.
- `season` is absent. Absence is the sole non-seasonal representation: there is
  no `hasSeason` boolean, empty Season object or Season aggregate. The Edition
  instead stores separate non-empty immutable `editionPathSegments`.

The attach command requires an explicit choice between a complete season
descriptor and no season. `season` and `editionPathSegments` are mutually
exclusive. Calendarius atomically attaches the existing Edition Happening to
its one Series/Cup parent through reciprocal Linkage only. The durable
Competios phase, keyed by that structural receipt, then commits the immutable
season choice and route vocabulary with its profile receipt; it is not part of
a shared cross-module transaction. Until that phase has its exact completion
receipt, the attached Edition and any newly created root are draft, non-public
and non-commandable for registration, pricing or execution; an already-active
target Series remains active but exposes no partial attached Edition. An
identical retry recovers the same structural receipt and resumes the unfinished
phase; a conflicting reuse fails closed. Neither phase creates a Competios
parent authority. Once complete, assignment, season choice and route vocabulary
cannot later be reassigned. A future aggregate that owns cumulative standings is
outside this Feature; the Series/Cup Happening profile does not create one.

Recurrence does not replace hierarchy. A recurrence rule may describe or
generate dates, but every edition that has its own route, pricing, registration
or child Tournament Happenings is a durable Edition Happening and a reciprocal
standard-Linkage child of the Series/Cup Happening. Such an edition is never
only a recurrence occurrence, and no occurrence identifier can stand in for
`EditionHappeningID`, its Linkage receipt or its Happening version.

Every hierarchy node owns its canonical Calendarius price. A Series/Cup,
Edition, Tournament and Contest may each be separately priced. Competios may
display a resolved price and bind its Happening price reference/revision into a
registration or execution receipt, but it must never persist an amount/currency
or independently calculate a price. Registration, checkout and execution fail
closed if the required Happening, Linkage or price verification is unavailable.
Decision 0008 owns these authority boundaries and the required implementation
plan must define durable coordination/retry/repair without a shadow hierarchy.

Eventius RSVP and Bookius integration are exact-node handoffs. An RSVP targets
the exact `{spaceID, happeningID}` chosen by the attendee. A Bookius price
resolution/checkout request binds exactly
`{spaceID, happeningID, priceID, happeningVersion}`. Neither integration may
walk to a parent Happening or substitute its price when the exact node has no
price or its version is stale. RSVP, booking and payment facts are not
Competios Entry or eligibility evidence and cannot qualify, seed or progress a
participant, accept a result or alter standings.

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

The Edition Happening is the participant-facing registration umbrella, not a
second Entry authority. In the first release, one restored Event registration
draft selects one or two distinct exact `TournamentHappeningID`s linked to that
Edition Happening and carries one
Tournament-specific application/attempt payload for each selection. Two is the
bounded product cap needed for the demonstrated individual-plus-team Event, not
an atomic transaction bound. The current repository and chunk model updates one
Competition at a time, and even two maximum-sized aggregates can exceed
Firestore's 10 MiB transaction request limit. This Feature promises no cross-
Competition transaction or all-or-nothing outcome.

After authentication, the server first prevalidates the complete selection and
payload fingerprints. Zero, three or more, duplicate or foreign Tournament
Happening IDs,
a missing or changed Tournament-Happening→Competition mapping, a stale
Edition-Happening/Competition version, or another structurally invalid
selection is rejected before any
umbrella receipt, external authority reservation or child write. A browser
never supplies or substitutes the mapped Competition ID.

For a valid selection, the service writes one small bounded umbrella
coordination receipt. It binds the `EditionHappeningID` and
`EditionHappeningVersion`, the one or two `TournamentHappeningID`s in ascending
opaque-ID byte order, resolved Competition IDs/versions, child command IDs
derived from the umbrella command ID plus exact `TournamentHappeningID`,
payload fingerprints, and a bounded per-child state/outcome. It copies neither
child payload nor Competition aggregate, does not contain an Entry and does not
make Event an Entry authority. The service then invokes each selected
Tournament's mapped existing Competition entry-application/attempt command in
that stable order. Each child performs its own current authority, eligibility
and capacity checks and commits in its own existing single-Competition
transaction. After each child returns, only the small coordination receipt is
updated with that outcome.

A successful first child remains committed if the second child fails or is
left pending. The receipt exposes per-Tournament `pending`, `succeeded` or
`failed` state and the UI shows each outcome plus a retry action while retaining
Event-level registration language. If a child commits but its receipt update is
lost, replay of its deterministic command ID recovers the existing idempotent
outcome before advancing the receipt.

The umbrella command is durable-ID idempotent. An identical retry verifies the
same selection and fingerprints, skips or idempotently replays succeeded child
commands, and resumes only failed or pending children in the same stable order.
Reuse with another selection or payload fails closed without dispatching a new
child or changing prior successes. Each mapped Competition retains its own
participant kind: one draft may apply the authenticated person to an individual
Tournament and an actor-authorised Team to a team Tournament, but no common
Event-level participant kind or Entry is invented. Team membership/rosters
remain Space/Sportius authority, and contest attendance RSVP remains outside
Competios.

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

An organiser can create a one-off Edition Happening without a Series/Cup parent.
On its Event page the
primary action is exactly **`Create a series from this event`** with the helper
text **`Use this event as the first edition and organise future editions together.`**
The form asks for the new Series name and slug, an explicit season-or-no-season
choice and the corresponding route vocabulary; opaque identity is not a user
field. On authorised submit the trusted Space boundary supplies the owning
`SeriesSpaceID`. Submission fences the unchanged source
`EditionHappeningID`/`EditionHappeningVersion`, the owning Space, absence of the
requested Series slug in that Space and every route-registry reservation. One
atomic Calendarius transaction creates the canonical root Series/Cup Happening,
records its `SeriesHappeningID`, writes both reciprocal standard-Linkage sides
between that root and the unchanged Edition Happening, updates both standard
`RelatedIDs` projections and commits one structural receipt. Any failure in
that transaction leaves no root Happening, neither Linkage side and no
structural receipt.

Only after the structural receipt exists does the durable Competios workflow
assign the edition's immutable season/route vocabulary and commit its profile,
scoring-policy, season-key, route and totals receipts. This is deliberately a
second phase, not a shared Calendarius/Competios transaction. A cross-module
failure in that later phase is recovered idempotently from the structural and
phase receipts; until it completes, the structurally valid new root and
attached Edition remain draft, non-public and cannot be registered against or
used as command targets. Recovery never introduces a Competios parent field.
Every series/scoring receipt identifies the exact `SeriesHappeningID` and
records `SeriesSpaceID` only as the owning Space. The organiser lands on the
root Happening's Series page and can create or clone the next durable Edition
Happening only after the full workflow completes.

Series totals are governed by a Competios-owned immutable, versioned
`SeriesScoringPolicy` definition. The profile keyed by `SeriesHappeningID`
stores one write-once
`SeriesScoringPolicyRef{policyID,version,checksum}`; even a Series that does not
score stores Competios `SeriesScoringPolicy` `none` version 1 rather than
relying on absence. The
`Create a series from this event` input selects a published policy ID and
version. The server resolves that exact immutable policy before the transaction,
and the creation receipt binds the reference, checksum, canonical calculation
rules and every source Competition/result revision. `Add to existing series`
uses the target Series Happening's already-bound policy and cannot select or
change it.

In the first release both attachment flows accept only a terminal `completed`
source Edition Happening: every mapped Competition is completed and has no
pending result, adjudication or external operation. An active, cancelled,
partially completed or otherwise non-terminal Edition is rejected without
Linkage, route or totals
mutation. This intentionally removes ambiguity about results arriving after
conversion.

For `Create a series from this event`, the new Series/Cup Happening's
Competios profile begins with exact totals seeded once from all of the completed
Edition Happening's results eligible under the bound policy. The totals
contribution receipt is unique by `(SeriesHappeningID, EditionHappeningID)`,
binds both Happening versions and the Competition/result revisions,
scoring-policy version, exact delta and checksum, and is committed only in the
resumable Competios phase after the Calendarius attachment receipt exists. An
identical command retry returns or recovers the same Series Happening, Linkage,
phase and totals receipts. It cannot apply the Edition contribution again, even
after a timeout or concurrent delivery; before the phase-complete receipt, it
cannot make the structurally attached nodes public or registration-commandable.

The secondary action is exactly **`Add to existing series`**. Its form selects
the target Series/Cup Happening and also requires an explicit season-or-no-season
choice and route vocabulary; the command carries that target's exact
`SeriesHappeningID`, `SeriesHappeningVersion` and owning `SeriesSpaceID`.
Submission fences both `EditionHappeningVersion` and
`SeriesHappeningVersion`, their exact same-Space identities, season key and
route uniqueness. Calendarius first commits only the reciprocal Linkage and
structural receipt that make the unchanged Edition Happening a historical
child. The durable Competios phase then records the immutable season/route,
profile and `excluded-historical` disposition receipts. It leaves the Series's
pre-existing totals byte-for-byte unchanged. A failure after the structural
receipt leaves the newly attached Edition draft, non-public and
non-registration-commandable until the identical durable command recovers the
same receipt and completes that phase; the already-active target Series exposes
no partial attached Edition. Recovery never rolls back valid Linkage or creates
a Competios parent field. The first release does not retroactively import,
recompute or later apply any result from that Edition Happening to Series
totals. The exclusion covers the Edition Happening's whole contribution forever,
not only the results visible at Linkage creation.

Both commands are authorised, durable-ID idempotent and fail closed on stale
versions, changed payload, incompatibility or uniqueness conflict. Before
Linkage creation the service validates the Edition against target Series
eligibility,
entry and scoring rules without rewriting past results. An identical retry of
the original successful command returns its receipt without mutation. Any new
command for an already linked Edition—including a same-Series reattachment,
cross-Series move, season change or route reassignment—is rejected in the first
release. The rejection produces a durable audited rejection outcome but changes
neither Happening, Linkage, routes nor totals. There is no cross-Series move command
or season-reassignment command in this release.

Both conversions preserve `EditionHappeningID`, every
`TournamentHappeningID`, Competition IDs, registration, Entries, fixtures,
results and audit facts exactly. The former one-off Event URL remains a
permanent `308` alias to the new recurring Event path; no historical result,
Entry or audit record is copied, rewritten or made to point at a replacement
Happening or aggregate.

### Authentication and form continuity

The Create-Event form is fully fillable without authentication, including its
sport/tag classification and Tournament drafts, but it has no Series,
season/no-season or recurring-route control. On authenticated submit,
Calendarius first atomically creates the draft Edition and Tournament Happenings
and their reciprocal Linkage, `RelatedIDs` and structural receipt. The durable
Competios phase then creates or recovers the Competition, immutable
Tournament-Happening↔Competition mapping, derived Edition profile and one-off
route receipt. It is not a cross-module transaction: if the latter phase fails,
the structurally valid nodes remain draft, non-public and non-commandable and
the identical durable command resumes from its receipts. Only the phase-complete
receipt activates the Event. The Event has no parent Linkage, and its Competios
profile has `seriesSpaceID`, `season` and `editionPathSegments` absent.

The `Create a series from this event` and `Add to existing series` forms are
also fully fillable without authentication; only these attachment forms collect
the first immutable season-or-explicit-no-season choice and corresponding route
vocabulary. Sign-in is required only on submit. Each surface persists its
completed typed draft before handoff and restores that same draft after sign-in;
a cancelled or failed sign-in leaves it resumable. The authenticated submit
revalidates current descriptors, both Happening versions, Linkage absence,
authority,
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
| `backend/competios/{competition_creation_service,draft,draft_commands,draft_application,draft_repository,entry_application,managed_entry_application,repository}.go` and their external/unit tests | `EnsureCompetitionWithDelegationUsingRepository` can atomically bind one Competition to an Edition-like record; draft submission returns a Competition and enrollment services update one Competition. Introduce Edition/Tournament Happening creation, reciprocal Linkage and the bounded umbrella coordinator, while reusing one independently idempotent transaction per mapped Competition and retaining partial outcomes. |
| `backend/series/{bootstrap,bootstrap_adapters,model,edition,ports,projection,repository,service,bound_application,command_receipt}.go` and tests | Replace Edition identity/one-target binding with Edition-Happening Linkage, season/route choice and 1..N Tournament-Happening mappings; migrate application, commitment, capacity, terms and receipt keys from legacy Edition ID through a stable legacy-EditionID→EditionHappeningID receipt. Key Series profiles/totals by `SeriesHappeningID`; retain `SeriesSpaceID` only as owning Space. |
| `backend/dal4competios/{series_repository,reference_bootstrap_repository,repository,series_interaction_repository,draft_repository,draft_claim_repository}.go`, `backend/memoryrepo/repository.go`, `backend/competiostest/{repository,draft_repository,entry_application,managed_entry_application}.go` and Firestore/fake conformance | Add Competios profiles keyed by Happening IDs, immutable Tournament-Happening↔Competition mapping, route registry, small coordination receipts, Linkage/totals receipts and migration ledgers. Production and fakes must agree on pre-receipt selection rejection, stable per-Competition dispatch, retained first-child success, per-child receipt updates and resumable retry; no fake may imply cross-Competition atomicity. |
| `backend/seriesmemory/{repository,edition_repository,bootstrap_ledger}.go` and tests | Implement the same constraints and failure semantics as production; no permissive fake may accept remaps, duplicate totals or route collisions. |
| `backend/seriestest/{fixtures,series_catalogue_repository,edition_repository_conformance,bootstrap_ledger_conformance}.go` and tests | Replace Edition fixtures/conformance with Series/Edition/Tournament Happening identity, Linkage, mappings, totals, visibility and migration-negative implementations. |
| `backend/production/{factory,edition_policy}.go` and boundary/tests | Replace configured current/history Edition policy and one Competition lookup with Happening-profile, Linkage, route/totals providers and migration-state gating. |
| `backend/seriesinteraction/{service,production,series_projection_source,competios_personal_state,battle_navigation,card_facade}.go`, every adjacent test, and `backend/seriesinteractiontest` recovery conformance | Reissue all sealed bindings against exact Edition/Tournament Happening identities and canonical route targets; reject old binding replay after cutover without exposing the mapped resource. |
| `backend/api4competiosapp/{application,production_adapters,organiser_operations,organiser_operation_facts}.go` plus draft/application mapping, projection, minting, offline and production tests | Replace Competition-only draft/application results, `SeriesSlug`/`EditionSlug` DTO joins and configured one-Competition projections. Event registration accepts one or two exact `TournamentHappeningID`s and exposes each child outcome/retry without claiming all-or-nothing; every other multi-Tournament mutation selects an exact Tournament Happening and retains authority/version fences. |
| `backend/api4competios/{api,api_test}.go`, `backend/competios/organiser_operation_plan.go` and its repositories/tests | Replace direct Competition creation/enrollment and protected `/series/.../editions/...` bindings with Happening entry points; migrate persisted `SeriesSpaceID`/`EditionID` operation plans through `SeriesHappeningID` and the legacy-EditionID→EditionHappeningID receipt, and never let aliases authorise mutation. |
| `backend/integration4spaces/{competition_authority,competition_creation_authority}.go` plus tournament-series bootstrap/authority, association, organiser-operation, qualification and reference-bootstrap adapters/tests | Retain owning Space/role/link and Competition authority while validating Series/Edition/Tournament Happening identities and Linkage and reserving person/team authority independently for each mapped Competition child. |
| `web/src/{worker,client,contracts,public-api}.ts`, competition views, route/cache tests and `web/README.md` | Make Event and nested Tournament paths canonical, embed the primary Tournament, preserve visibility/cache redaction and register old Series/Edition/Competition paths as `308` aliases. |
| `docs/runbooks/offline-tournament-pilot.md` | Replace all six protected Series/Edition offline/organiser-operation endpoints with explicit Event/Tournament endpoints; document read-only public aliases separately from mutation routes. |
| Published `ext-competios/backend/contract4competios/{drafts,application}.go` and contract tests | `DraftProjection.SubmittedCompetitionID`, `SubmitDraftOutcome` and application clients are Competition-only. Provider-first add Edition/Tournament Happening submission results and the capped Event-registration coordination entry point, per-child states and retry target while retaining mapped Competition command outcomes and Happening/Competition version evidence. |
| Published `ext-competios/backend/contract4competios/{contract,execution_event_transport}.go` and `{execution_contract,automated_execution_validation,execution_event_transport}_test.go` | Existing `EventID` means an execution-lifecycle event. Rename it to `ExecutionEventID` and publish that provider contract before any downstream consumer or Happening contract changes; require compile-time/serialization negative tests proving it cannot be interchanged with `HappeningID`. |
| `ext-competios/backend/contract4competiostest/{fixtures.go,event_conformance.go,canonical_fixtures_test.go}` plus all contract-package execution tests | Reissue canonical fixtures, mutation probes, sink conformance and JSON round trips with `ExecutionEventID` in the provider release; no helper may preserve the old execution type behind inference or a string conversion. |
| `backend/competios/{types,validation,results,execution_events}.go`, `{execution_event_ingress,test_helpers}_test.go` and `backend/seriesinteraction/battle_navigation_test.go` | Consume the published `ExecutionEventID` contract after the provider release and preserve execution-ingress validation, replay and navigation isolation before the aggregate-facing Happening contract exists. |
| `chessraiders/server-go/facade4chess/{competition.go,types.go,competios_execution_e2e_test.go}` and `chessraiders/server-go/dal4chess/store.go` | Replace the execution-event producer, outbox DTO/index, claim/retry logic and E2E fixtures with `ExecutionEventID` after the provider release; preserve serialized `eventID` compatibility while changing the typed Go identifier. |
| `sneat-go/pkg/modules/competios/{execution_grants_test.go,production_composition_test.go}` | After Competios and Chess Raiders consume the provider release, update host/composition grant, ingress, outbox and production-wiring fixtures to `ExecutionEventID`; host tests may not be the first consumer of an unpublished contract. |
| Published `ext-competios/contract4competios` tournament-series card/interaction DTOs | Provider-first replace `TournamentNavigationTarget.SeriesSlug/EditionSlug`, `PublicTournamentEditionProjection`, completion fields and operation/binding semantics with additive Event/Tournament route targets before consumers switch. |
| `sneat-bots/extensions/competios/tournamentseriesbot`, its Telegram Feature/tests, and deep-link adapters | Consume the published Event/Tournament projections and opaque bindings; never derive an Event/Tournament from Telegram identity or preserve old slugs as authority. |
| `sneat-go/pkg/modules/competios` environment/composition/tests | Wire new providers/configuration only; remove `CurrentEditionSlug`/`HistoryEditionSlugs` after dependent package releases without placing domain logic in the host. |
| `chessraiders/server-go/series4chess/{config.go,series_test.go}` | Today emits `ReferenceBootstrapConfig.EditionSpec` and card `EditionSlug`. After a provider-first contract release, bootstrap a Series/Cup Happening, linked Edition/Tournament Happenings, Competition, immutable Tournament-Happening↔Competition mapping and season descriptor, then emit Event/Tournament routes backed by Happening IDs; tests must reject a fallback to Edition-only bootstrap or `EditionSlug` cards. |
| `spec/features/tournament-series-and-creator-programme`, its CRCC Plan, automated-competition material and Decisions 0001/0008 | Cut over to the required Happening/Linkage hierarchy before further Series-edition route work; retain `SeriesSpaceID` only as a validated Space reference, remove claims that an Edition is a Competition, and migrate every hierarchy node and price reference without a Competios parent or price store. |

For every legacy one-off Competition, migration creates/binds a new Edition
Happening and child Tournament Happening, records their reciprocal Linkage and
the immutable Tournament-Happening↔Competition mapping, and makes that child
primary in a derived profile. It does not
copy, rewrite, retarget or re-key the unchanged Competition, registrations,
Entries, fixtures, results, adjudications or audit history. Its legacy public
Competition path becomes a visibility-preserving permanent `308` alias.
It targets the new nested primary-Tournament canonical path; the one-off Edition
Happening is independently canonical at `/events/:eventSlug`.

For every current Series/Edition/Competition chain, migration retains the exact
`SeriesSpaceID` only as the validated owning Space reference, creates/binds a
canonical root Series/Cup Happening keyed by `SeriesHappeningID`,
creates/binds one Edition Happening and one Tournament Happening, records a
stable legacy-EditionID→EditionHappeningID migration receipt, links the Edition
to its Series/Cup Happening with immutable season or non-seasonal route
vocabulary, and maps the unchanged Competition. Creator
applications, commitments, qualifier provenance, operation plans and sealed
interaction bindings migrate through that mapping without changing their
subject, terms, capacity or audit history. Existing Series totals remain
byte-for-byte unchanged but are re-keyed by `SeriesHappeningID` with an
idempotent source-key receipt; migrated historical Edition Happenings receive an explicit
non-retroactive contribution disposition; migration never recomputes totals.

Migration receipts are idempotent, version-checked and auditable. They bind all
old/new identities, source record versions, canonical/alias reservations,
visibility and projection checksums. Reruns cannot create duplicate Happenings,
Linkage receipts or mappings, alter totals or relax redaction. Public parity tests compare
only permitted projections; private/unlisted resources and their aliases remain
non-enumerable and return the same not-found behaviour to unauthorised callers.

Cutover is staged behind a server-owned migration state, never a browser flag:

1. amend the Tournament-series Feature and CRCC Plan, then rename the execution-
   lifecycle `EventID` to `ExecutionEventID` in `ext-competios`, its transports,
   contract tests and `contract4competiostest`; publish that provider release
   without introducing an aggregate-facing `HappeningID` contract;
2. consume that release in Competios and Chess Raiders, then in `sneat-go` host
   composition/tests. A fleet-wide search for the exact typed reference
   `contract4competios.EventID` must return zero before `ext-competios` publishes
   `HappeningID` and the additive Happening/Linkage contract. Add dark
   Happening profiles, commands, route registry, migration receipts and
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

Before the writer switch, rollback disables new Happening-profile/Linkage writes and
uses the verified mapping to serve the old projections without altering any
Competition history. After the writer switch, rollback is forward-only: freeze
new mutations, repair from durable mapping/receipt records, and restore a
compatible Happening projection. It must not attempt to reconstruct or rewrite
old Edition records from changed Edition-Happening history. Once permanent aliases
are published they remain resolvable; rollback changes the serving projection,
not historical URLs, totals, visibility or opaque IDs.

### Coordinated supersession of the current Series Feature

`tournament-series-and-creator-programme` is an Implementing dependent Feature,
not a prerequisite for this model. It is amended in the same change to depend on
this Feature and to distinguish current pre-cutover Edition/Competition storage
from its target Happening/Linkage behavior. Its executing CRCC Plan retains
already-valid creator programme, consent, qualification, roster and battle work,
but its remaining route/projection and cutover tasks are ordered after the
Happening/Linkage migration. No task may ship a second Edition-shaped public
contract while this Feature is Amending or under review.

### Non-goals

This Feature does not add a Season aggregate, cross-Series moves, season
reassignment, retroactive totals import, new pairing algorithms, game-specific
rules, anonymous auth, a registration command spanning more than two
Tournaments, a cross-Competition registration transaction or rollback, a
Competios parent relation/price store, or a second Event implementation in a
client.

## Dependencies

- competitions
- competition-drafts-and-presentation
- external-competition-coordination
- Decision 0001, `tournament-series-is-a-space-reference` (Approved)
- Backstage Calendarius [hierarchical happenings](https://github.com/sneat-co/backstage/blob/main/spec/features/calendarius/hierarchical-happenings/README.md)
- Eventius RSVP.express [competition event attendance](https://github.com/sneat-co/backstage/blob/main/spec/features/eventius/mini-products/rsvp-express/competition-events/README.md)
- Bookius [competition entry booking](https://github.com/sneat-co/backstage/blob/main/spec/features/bookius/competition-entry-booking/README.md)

Draft Decision 0008, `contest-events-are-calendarius-happenings`, makes
Calendarius Happenings and standard Sneat Linkage mandatory dependencies of
creation, registration, attachment, pricing and execution.

This Feature remains Amending until independent rereview confirms the bounded
resumable registration coordination, provider-first identity/consumer cutover,
the Happening/Linkage authority and price boundary, the `SeriesHappeningID`
identity boundary and `SeriesSpaceID` owning-Space boundary. It must not be
re-approved by its amending author.

## Acceptance Criteria

### AC: one-off-edition-happening-creation-and-auth-boundary

**Given** an organiser opens a blank Event form while nobody else acts<br>
**When** they fill Event details and a primary Tournament/Competition draft,
sign in only on submit and submit the creation command<br>
**Then** Calendarius atomically creates one draft Edition Happening, one draft
child Tournament Happening, their reciprocal standard-Linkage/`RelatedIDs` and
one structural receipt; a subsequent durable Competios workflow creates or
recovers the Competition, unique immutable Tournament-Happening↔Competition
mapping, derived Edition profile and one-off route receipts. Before that
phase-complete receipt, neither structurally valid Happening is public,
registration-commandable or execution-commandable. A failure between phases
leaves only that valid draft structure; an identical durable retry returns the
same structural receipt and completes exactly one mapping/profile/route outcome,
without a Competios parent authority or partial public/registration state.
`seriesSpaceID`, `season` and `editionPathSegments` are absent; no recurring
route vocabulary was collected; each Happening has its canonical Calendarius
price boundary; and the completed draft survives sign-in without anonymous
authentication.

### AC: happening-linkage-and-pricing-are-authoritative

**Given** an annual Series/Cup Happening, its Edition Happening, two Tournament
Happenings and a Contest Happening are created in one Space<br>
**When** the organiser requests the hierarchy and supplies different canonical
Happening prices for the Edition, each Tournament and the Contest<br>
**Then** standard Linkage alone records each reciprocal parent/child relation;
Competios stores no parent field/table or price amount/currency; every
Tournament maps once to its Competition and the Contest maps to its authoritative
Contest/Battle; and public/registration projections resolve the correct
Happening price with its verified reference/revision.

**Given** an attempt to cross Spaces, create a cycle, use a second parent,
replace a reciprocal Linkage, move a node, use a derived projection as
authority, or supply a stale/missing Happening-price verification<br>
**When** creation, registration or execution is attempted<br>
**Then** it fails closed without changing a Happening, Linkage, Competition,
Contest/Battle or price; an identical retry of the original durable command
returns the original receipts.

### AC: exact-node-rsvp-and-bookius-integration

**Given** a Series/Cup Happening, Edition Happening, Tournament Happening and
Contest Happening each expose independent RSVP/price possibilities<br>
**When** a participant opens RSVP or Book Online for the Tournament Happening<br>
**Then** Eventius targets exactly that `{spaceID, happeningID}` and Bookius
resolves exactly `{spaceID, happeningID, priceID, happeningVersion}`; neither
integration substitutes the Series, Edition or Contest node or a parent price.

**Given** the exact Tournament Happening has no price, a stale Happening
version, a failed checkout, a paid booking or an RSVP of `yes`<br>
**When** Competios evaluates registration, eligibility, seeding, qualification
or progression<br>
**Then** unavailable/stale exact-node pricing fails closed without parent-price
fallback, and RSVP/booking/payment alone creates no Entry, eligibility,
qualification, seeding, progression, result or standing.

### AC: recurrence-does-not-replace-edition-happening

**Given** a Series/Cup Happening has an annual recurrence rule and its 2027
edition needs a canonical route, registration, pricing or child Tournament<br>
**When** that edition is created or projected<br>
**Then** it is a durable Edition Happening with its own identity/version and
reciprocal standard Linkage to the Series/Cup Happening; a recurrence occurrence
alone is rejected as its identity, parent, route, price, RSVP or registration
target.

### AC: event-registration-resumes-per-tournament-outcomes

**Given** an unauthenticated participant fills one restored Event registration
draft for an exact individual Tournament and an exact team Tournament in the
same Event, including an actor-authorised Team payload<br>
**When** they submit before sign-in<br>
**Then** no Event receipt or Competition Entry application/attempt is written,
sign-in starts, and the complete Tournament selection and typed payloads remain
restorable without anonymous authentication.

**Given** successful sign-in restores that unchanged draft and both Tournament
mappings, Competition versions and participant authorities remain current<br>
**When** the participant submits one durable Event registration command<br>
**Then** one small umbrella coordination receipt records the
`EditionHappeningID`/`EditionHappeningVersion`, both exact
`TournamentHappeningID`s in ascending opaque-ID byte order, their immutable
Competition mappings/versions and deterministic child IDs/fingerprints; the
individual and team application/attempt commands each run in their own existing
Competition transaction; the receipt reaches two per-Tournament `succeeded`
outcomes; the UI shows both successes under Event registration; the participant
kinds remain distinct; and neither Event nor Tournament becomes an Entry
authority.

**Given** the same stable order dispatches the individual child successfully
but the team child returns a retryable failure<br>
**When** the first attempt finishes<br>
**Then** the individual Competition application/attempt remains committed, the
umbrella receipt is a partial outcome with individual `succeeded` and team
`failed`, and the UI shows both outcomes plus retry for the team Tournament; no
cross-Competition rollback or all-or-nothing result is claimed.

**Given** that partial receipt and the unchanged preserved draft<br>
**When** the participant retries the identical umbrella command and the team
child can now succeed<br>
**Then** the coordinator skips or idempotently replays the individual child,
dispatches the team child with its original deterministic command ID, records
both outcomes as `succeeded`, and never duplicates the first application. Reuse
of the umbrella command ID with a changed selection or payload fails without
dispatching another child or altering either prior outcome.

**Given** a restored registration draft selects a third exact Tournament
Happening, zero Tournament Happenings, a duplicate or foreign Tournament
Happening, or a stale/missing immutable
mapping<br>
**When** the client or caller tries to submit it<br>
**Then** selection prevalidation rejects the command before any umbrella
receipt, external authority reservation, child dispatch or repository/domain
write; no Competition application/attempt or coordination receipt exists.

### AC: create-series-seeds-exact-totals-once

**Given** a completed one-off Edition Happening with no pending adjudication or
operation, no parent Linkage, and two eligible terminal results—Alpha
first/Beta second, then Beta
first/Alpha second—and a completed unauthenticated `Create a series from this
event` draft showing `Use this event as the first edition and organise future
editions together.`<br>
**When** the organiser chooses either a complete season descriptor or explicit
no-season plus edition path segments, selects immutable Competios
`SeriesScoringPolicy` `placement-3-1` version 1 (three points for first and one
for second), signs in and submits with the exact
`EditionHappeningID`/`EditionHappeningVersion`, validated owning
`SeriesSpaceID` and expected root-Series absence<br>
**Then** one new canonical root Series/Cup Happening identified by
`SeriesHappeningID` and its reciprocal standard-Linkage attachment to the
unchanged Edition Happening are committed in one atomic Calendarius transaction
with both `RelatedIDs` projections and one structural receipt; the later
idempotent workflow commits immutable route vocabulary and policy
reference/checksum before making the root public; every series/scoring receipt binds that
`SeriesHappeningID` and records `SeriesSpaceID` only as the owning Space; its
totals
are exactly `{Alpha: 4, Beta: 4}` and its contribution receipt records that
delta and both Happening versions plus the two result revisions exactly once;
the Edition/Tournament Happening and Competition identities and history are
unchanged; its old URL is a permanent
visibility-safe `308`; and the organiser lands on the Series page able to
create the next Event.

**Given** the response is lost and that identical command is delivered again<br>
**When** the service resolves the durable command and unique Edition contribution
receipt<br>
**Then** it returns the original Series/Cup Happening, Linkage and exact totals
outcome, and Series totals remain unchanged rather than counting the Edition
twice.

**Given** the Calendarius transaction fails after attempting to create the root
but before both reciprocal Linkage sides are durable<br>
**When** the command returns or is retried<br>
**Then** the failed attempt leaves no root Happening, Linkage side,
`RelatedIDs` mutation or structural receipt; a retry starts from the same
unchanged Edition Happening. A later failure after the structural receipt but
before Competios profile/totals/route completion may leave only the valid
draft linked root and is repaired idempotently without publishing or accepting
registration against it.

### AC: add-existing-series-is-non-retroactive

**Given** the same completed Edition Happening fixture has the derivable
`{Alpha: 4, Beta: 4}` delta, an existing Series/Cup Happening bound to that policy has totals
`{Alpha: 9, Beta: 6}`, and an unauthenticated `Add to existing series` draft is
filled<br>
**When** the organiser selects season or explicit no-season route vocabulary,
signs in and submits with matching Edition and Series Happening versions<br>
**Then** Calendarius first returns one reciprocal Linkage structural receipt;
the durable Competios phase then makes the unchanged Edition Happening a
historical child with `excluded-historical` totals disposition for its whole
contribution. Its completion receipt binds the exact selected
`SeriesHappeningID` and records its owning `SeriesSpaceID`; the Series totals
remain exactly `{Alpha: 9, Beta: 6}`, and no past or later replay imports or
recomputes the excluded `{Alpha: 4, Beta: 4}` in the first release.

**Given** Calendarius has returned the exact Add-to-existing structural receipt
but the Competios season/route/profile/disposition phase fails before its
completion receipt<br>
**When** the organiser retries the identical durable command<br>
**Then** it recovers the one reciprocal Linkage and structural receipt, commits
exactly one unchanged-totals disposition/profile/route outcome, and activates
no public or registration-capable state before that receipt exists. The failure
does not roll back the valid Linkage, create a second parent authority, or
expose a partial recurring route.

**Given** a source Edition Happening is active, cancelled, partly complete or has a pending
result, adjudication or external operation<br>
**When** either attachment action is submitted<br>
**Then** it is rejected without Series Happening, Linkage, route, policy or totals
mutation.

### AC: assignment-and-reattachment-are-final

**Given** an Edition Happening was linked with either immutable
`season{key,label,pathSegments}` or absent `season` plus
`editionPathSegments`<br>
**When** a new command attempts same-Series reattachment, cross-Series movement,
season reassignment, season/no-season conversion or route reassignment<br>
**Then** it returns an audited rejection without changing either Happening,
Linkage, totals or routes. Only an identical retry of the original successful command returns
the original no-op outcome.

**Given** concurrent eligible Linkage commands or stale Edition/Series
Happening versions<br>
**When** they race the route and season uniqueness indexes<br>
**Then** at most one complete Linkage wins and every loser fails closed with no
partial Happening, Linkage, route or totals write.

### AC: mixed-tournament-event-and-competition-authority

**Given** one Edition Happening with an individual Tournament Happening and a team Tournament Happening<br>
**When** entries enrol, fixtures progress and results complete<br>
**Then** each Tournament Happening has its own typed Happening reference and one
unique write-once Competition ID mapping, while the unchanged Competitions remain the
only authority for terms, Entry kind, format, Entries, fixtures, progression,
standings, results and audit.

**Given** typed Edition-Happening, Tournament-Happening and Competition IDs have
the same harmless raw bytes<br>
**When** the real and fake repositories store and read each value through its
own typed key<br>
**Then** all three are accepted without a cross-kind equality check or identity
derivation.

**Given** the published contract still names an execution-lifecycle identifier
`EventID` before the aggregate-facing Happening contract is introduced<br>
**When** `ext-competios` first publishes `ExecutionEventID` with its contract and
conformance tests, Competios and Chess Raiders consume it next, and `sneat-go`
host/composition tests consume those releases last<br>
**Then** every execution payload, transport, producer, consumer and fixture uses
`ExecutionEventID`; a fleet-wide search for the exact reference
`contract4competios.EventID` returns zero before `HappeningID` is
published; and compile-time plus serialization-negative tests reject assignment
or decoding across those two typed namespaces.

**Given** repository code coerces an Edition Happening ID into a Tournament
Happening field/key, maps either side twice, adopts one Competition into two
Tournament Happenings, remaps a Tournament Happening, or persists a parent
outside standard Linkage<br>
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
**When** idempotent migration creates/binds Edition and Tournament Happenings,
their standard Linkage receipts, Happening-price references and stable
Tournament-Happening↔Competition mappings<br>
**Then** every Competition and historical fact remains at its unchanged ID and
authority store, Series totals and redacted projections are unchanged, no data
is copied or retargeted, aliases preserve visibility, and retry creates neither
duplicate Happenings/Linkage receipts nor a second totals contribution.

### AC: full-consumer-cutover-and-rollback-epilogues

**Given** the regenerated consumer inventory, migrated records and provider-
first published contract<br>
**When** the writer fence, application/operation cutover, sealed-binding
replacement, host/Telegram switch and public canonical-route switch complete<br>
**Then** every current reader, writer, fixture, protected route, cache key,
deep link and runbook uses Happening identity plus standard Linkage, every
execution-lifecycle caller uses `ExecutionEventID`, and no contract can
interchange them; old routes remain only as visibility-safe public aliases; a
zero-caller scan finds no Edition writer or non-alias reader before retired
storage/index removal; and no Competios parent field/table or canonical price
amount/currency remains; every Series profile/total key is a
`SeriesHappeningID`, and `SeriesSpaceID` remains owning-Space context only.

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
**Then** each fact resolves through its stable Edition/Tournament Happening
mapping and Linkage receipt without
changing subject, terms, capacity, consent, result or audit; CRCC uses canonical
Event/Tournament routes; and no incompatible one-Competition Edition contract
is published in parallel.

## Open Questions

None at this time.

---
*This document follows the https://specscore.md/feature-specification*
