# Ordinary-game leaderboard design

## Policy and boundaries

A board has an owning scope, read audience, provider and ruleset allowlist,
immutable comparison policy, accepted seat and point bounds, first accepted
finish date, and quotas. A board can be global or audience-restricted. The
first implementation accepts non-negative integer awards, with a default
ceiling of 1,000,000 per seat, up to 64 seats and checked integer arithmetic.
Configure lower limits when appropriate. Combining providers on one board
requires an explicitly shared award meaning and an identity authority that
can verify links. Otherwise use separate boards. Materially changed comparison
policies get a new board identity. No date or scope sent by a reader grants
access. Identity, provider authentication and persistence sit behind narrow
ports. The host owns transport and composition.

## SubmitOutcome

Logical provider-server request:

```text
SubmitOutcome {
  boardId, providerId, gameId, rulesetId,
  revision, previousRevision?,
  finishedAt,
  kind: result | void,
  entries: [{seat, subjectId?, status: placed | dropped | walkover, place?, points}]
}
```

- Authenticate the server principal and verify its current provider grant for
  this board and ruleset before looking up or returning a receipt. Provider
  ID in the payload is a claim checked against that grant. Require opaque,
  bounded identifiers. IDs identify exact case-sensitive values. Game identity
  is scoped to the provider and board. Use one stable game ID across retries
  and corrections. Validate finish as an explicit UTC instant with stated
  precision supported by the transport, within board activation and current
  server time. Use provider game finalization time, including on retries and
  late delivery.
- A result contains all 2..N original seats, uniquely and stably identified.
  Within an outcome a subject may occupy at most one seat. Subjects are
  opaque provider-scoped identifiers. Omit a subject for a guest or any player
  whose identity the provider is unauthorized to pass. Optional subjects
  never change finish validation. Normalize by stable seat before comparison.
  Reject unknown kinds/statuses and out-of-bounds inputs.
- A placed seat requires a one-based place. In sorted order, the first group
  starts at 1 and each next group starts after the preceding group's occupied
  positions, as in 1, 2, 2, 4. A dropped or walkover seat omits place. Mixed
  results use the placed seats for these position checks. Each status has an
  awarded integer supplied by the provider. A board may require zero points
  for drops/walkovers. A result must have at least one placed seat, or exactly
  one walkover with all other seats dropped. Reject all-dropped and mixed
  placement/walkover outcomes. An ineligible game produces no initial outcome.
  Use a void to withdraw a previously accepted outcome. Eligibility, finish,
  tie awards and forfeits belong to the game provider.
- Revision starts at 1 (omit previousRevision). Subsequent revisions must give
  the current previousRevision and advance by one. Every result revision
  replaces the entire previous effective result. All revisions pin board,
  provider, game, ruleset and finish. Keep original seat identifiers in
  corrected results. A void uses an empty entries array and contributes
  nothing. A subsequent full result can reinstate a voided outcome. All
  mutations require the current grant and an authorized provider principal.
  The grant can restrict corrections, voids and late first submissions.
  Reject writes outside the board's configured retention and correction
  window. The proposed pilot accepts new revisions before immutable finish
  plus 30 days (deadline exclusive), including first submissions, adjustable per board. Compare the command's
  server acceptance time against that deadline. Identical accepted retries
  still return their receipts during receipt retention. Retry and correction
  limits never extend the privacy lifetime of a binding. Accepted but pending
  revisions must be projected, explicitly superseded or escalated as blocked
  before retiring the affected period. A late revision within the configured
  window still targets the original finish periods. Board operators can suspend a grant or hide its contributions
  using audited policy controls.
- Validate and durably append in one compare-and-swap boundary with the
  publication work discoverable after restart. An identical committed
  revision returns its original immutable receipt, even if subsequently
  superseded. Same key/revision with different canonical content yields
  conflict. A skipped/future revision returns stale or missing predecessor and
  the authorized current head so the provider can reconcile. Concurrent
  replacements have one effective winner. Invalid, unauthorized, conflicting
  and throttled requests cause no contribution. A new accepted receipt records
  game key, revision and acceptance watermark. It confirms durable acceptance.
  Visibility follows projection. Name stable transport errors for invalid,
  forbidden, unavailable, conflict and rate-limited with retry timing.
  Use an opaque not-found result for invisible board reads.

An ingest rate limit per provider and board bounds damage from runaway jobs.
Check size before decoding and enforce seat, ID and integer bounds. Grant and
revoke provider access through authenticated configuration. Audit administrative
changes and provider actions with redacted logs. A compromised provider can
lie about its own games. Boards can suspend that provider's ingest and hide
its contributions through an audited policy change, followed by rebuild.
Track anomalous throughput, repeated finishes and unusual award distributions.

## Provider reconciliation

```text
GetOutcomeStatus {boardId, providerId, gameId, revision?, submittedOutcome?}
 -> {effectiveRevision?, effectiveKind?, acceptedRevision?, comparison?,
     windows: [{period, windowStart, status, publicationId?}]}
acceptedRevision = {boardId, providerId, gameId, revision, acceptedAt, acceptanceWatermark}
status = pending | published | retired | blocked
comparison = match | conflict | notAccepted | unprovable
```

Authenticate the submitting provider principal and verify its current board
grant before lookup. For inaccessible scope return opaque not-found. An
authorized game with no accepted history returns empty windows and no head.
An unavailable authority or receipt store returns typed retryable unavailable,
so providers cannot confuse an outage with an empty history. If the optional
revision is accepted, return its original immutable receipt. Omit the receipt
for a never accepted revision. Effective revision and kind describe the
current durable head, even if it is void. A greater effective revision means
the requested accepted revision was superseded.

An optional submittedOutcome requires an explicit revision and the same scope,
game and revision as the request. Validate bounds and normalize exactly as on
submission, then compare against the requested revision using the erased-seat
rules. Return match, conflict, notAccepted or unprovable when the comparison
is requested. An expired comparison record is unprovable, not proof of missing
history. Never echo the body or let the comparison submit a new outcome.
Rate-limit comparisons and redact request bodies from logs. A provider can
reconcile a lost acknowledgement with an original receipt and exact comparison,
or via an identical submission retry.

Return three original finish windows for an existing head. A published
window's current valid generation includes the effective head or a later
equivalent cut, including a void with zero contributions. Pending means
accepted but not yet covered. Blocked means no current view can be served
because of a privacy, integrity or availability fence. Retired means the
window is past its approved serving period. Include the publication ID only
for a valid current publication. A blocked or retired window never implies
provider replay is needed. The status exposes no seats, identity data,
audience policy or other provider's outcomes. Status calls are read-only and
rate-limited per provider.

An authenticated provider can recover terminal erasure state after a restart
with `GetRevocations {boardId, providerId, subjectIds}`. Require a current
grant for that board and provider. Accept 1–64 distinct opaque subject IDs.
Return `{revoked}` containing only revoked IDs from the request in input
order. Use terminal proof point lookups. Store no additional lookup data and
return no participant links or outcome information.

## Consent and erasure

```text
SetParticipantVisibility {boardId, visible, expectedVersion, operationId}
 -> {operationId, identityVersion, visible}
EraseSubject {boardId, providerId, subjectId, operationId}
 -> {operationId, identityVersion, status: erased}
```

```text
UpsertParticipantBinding {
  boardId, providerId, subjectId, participantRef, displayLabel?,
  expectedVersion, expectedParticipantIdentityVersion?, operationId
}
 -> {operationId, bindingVersion, participantIdentityVersion}
```

Authenticate the identity-authority principal and require its current
provider, board and identity mapping grants. Verify subject ownership and
the account proof supplied by the approved authority. participantRef is an
opaque internal identity reference checked by that authority, never a public
handle or a client authorization claim. Create one stable board-local handle
per verified participant and enforce provider subject uniqueness. A binding
must never move silently to a different participant. An audited relink through
the identity authority must revoke the old binding, tighten affected windows
and install a separately verified new binding. Terminally erased identifiers
are never reusable. The authority may set a board-local public label only
from a verified consented label source. Omitted displayLabel preserves the
configured label or uses a neutral board-generated label when none exists.
Use the normal safe display limits and rendering rules, and never fall back
to a provider nickname or real account identifier. Replacing or suppressing
a previously visible label invalidates old snapshots through the tightening
barrier. Setting any label does not opt a player into the board.

Binding creation uses expectedVersion 0. Updates use the exact current
bindingVersion and fail if stale. Advance bindingVersion monotonically on
effective changes and advance participantIdentityVersion when participant
visibility, label or verified link state changes. Serialize shared label
updates on participant state. When changing a label for an existing participant,
require the exact expectedParticipantIdentityVersion. Reject stale publication. Scope operation
IDs to the issuing authority and board. Persist receipts atomically with
authorized changes or their durable fence work. Replays with different input
fail closed. Keep operation receipts server-private and identity values out
of logs. This operation is inaccessible to a provider's outcome credential,
a read proxy and a viewer.

Visibility is a board-local self-service operation. Resolve the participant
from authenticated viewer context, including a verified delegated client
session where supported. Neither a read proxy nor a game provider can set a
player's consent via its own service credential. First-time consent requires
an eligible, currently verified participant binding. Default to private.
Positive changes compare the current identityVersion to expectedVersion and
fail on stale or revoked identity. A withdrawal that hides a visible profile
applies even with a stale expectedVersion. For an already-private profile,
a fresh authenticated hide operation with expectedVersion equal to the current
version N atomically advances identityVersion to N+1 and records its receipt.
This invalidates any pending positive operation authorized against N, without
changing public visibility, advancing a window's privacy epoch or starting
a new cooldown. A stale hide on an already-private profile does not advance
the version. Repeating an operationId returns its original outcome, and
mismatched reuse fails closed. A recorded response is a historical receipt.
Every effective visibility change advances identityVersion. That version
and each affected window's privacy epoch are distinct. ReadStandings can return authenticated
`viewerVisibility: {visible, identityVersion, optInRetryAt?}` when the viewer has a live
board entitlement, independently of whether that viewer has played. A
signed-out or erased caller has no such response. Never allow this metadata to
flow through a shared cache.

EraseSubject is the provider's authenticated, board-scoped revocation of its
own subject binding. The trusted identity authority invokes equivalent
verified erasure for an account across all of its board bindings. Neither
actor can erase other providers' independently owned bindings without verified
authority. Use the same idempotent terminal erasure for a subject with a late
or missing first result. Ack only after durable revocation, per-window fences
and exclusion of stale in-flight responses. The ack certifies withdrawal from serving. Identity detachment, removal of
older artifacts and downstream purges have separately tracked completion
under the approved erasure process. A terminal binding cannot be restored by a consent
operation, an outcome retry, correction, rebuild or provider replay. New
enrollment under authorized policy uses a new binding identifier.

Before first delivery, a provider omits the erased subject while keeping the
seat, status, place and provider award. If a valid provider supplies a subject
with a proven terminal revocation, the receiver also treats it as anonymous.
A previously accepted result loses only the erased identity's public
contribution and link. Other players' seats, awards and place counts remain
valid. Corrections can keep the erased seat anonymous and update legitimate
game facts for all seats. A correction cannot rebind the same erased seat.
For a lost acknowledgement, compare the accepted immutable facts using the
same deterministic canonicalization on both sides, stripping identity for
a seat only when an erasure marker proves its binding was erased. Validate
any supplied subject against the exact revoked binding for that seat before
redaction. A provider retry may omit that proven erased binding. Other seat
identity fields must match exactly. Return the original identity-free receipt
on equality; reject different or unprovable claims as conflicts. Retain the
minimum nonidentifying revocation evidence required by approved policy.
If the evidence expires, status lookup can return the prior receipt during
receipt retention, while an unprovable replay cannot replace the revision.

## Standings semantics

For each board, resolve the **latest accepted** revision at the publication
watermark. Map its original UTC finish to three buckets. Weeks start Mondays
at 00:00 UTC, months on the first day and years on January 1. Windows are half
open. A correction updates the original three buckets, regardless of delivery
time. Current and retained historical windows use the latest effective result
at the snapshot watermark. The query's `at` selects a window, not a point-in-time
record of historical publication.

Resolve provider subject to an authorized board participant identity through
verified links. Unlinked or guest seats contribute no named row. Multiple
provider subjects that resolve to the same participant in one game fail
closed for that outcome projection and raise an integrity alert. Require
canonical link integrity before publishing a relinked view. Account merge,
suspension and visibility changes are identity policy events that trigger
reprojection. Never join participants by display name. Opt-in controls
visibility of authorized retained statistics for the board. A withdrawn
participant's retained stats may reappear only on new explicit consent.
Deletion removes or irreversibly detaches identity envelopes and does not
restore old stats on account recreation. Keep minimum authorized pseudonym-free
receipts and outcome facts needed for replay and audit. Coordinate provider
erasure and prevent reuse of revoked identity bindings. The provider handles
fresh enrollment with a fresh identity binding where policy permits.

For each eligible visible subject with a contribution in a period, sum
awarded points across all statuses. A placed seat increments the per-place
histogram and increments wins if place is 1. All tied first-place finishers
receive one win. Dropped and walkover increment their own counters without
adding wins or place counts. Played equals the sum of all placed counts,
drops and walkovers. Win percentage is null when played is zero. Otherwise,
compute wins/played × 100 and round half-up to one decimal. The provider
may award different points to equal finishes. Public rank is 1 plus the number
of visible rows with strictly more points. Equal points share rank. Stable
board-local participant handles order tied rows for pagination only.

## ReadStandings

```text
ReadStandings {boardId, period: week | month | year, at, cursor?, limit?}
 -> {windowStart, windowEnd, publicationId, publishedAt, rows, viewer?, viewerVisibility?, nextCursor?}
row = {publicParticipantHandle, displayLabel, rank, points,
       places: {place: count}, played, wins, winPercentage, drops, walkovers}
```

Require a UTC `at` instant and limit default 25, max 50. Invalid windows or
limits are rejected. Expose a stable board-local handle and consented label,
never a provider subject, user ID, internal identity link or guest identifier.
When signed out, return no viewer entry. When signed in, resolve viewer from
validated request context and return their visible row even outside the first
page. If the viewer has no visible row, omit it.
A product server or proxy may read the public table using its own authority
where permitted. It receives no viewer fields unless it conveys a verifiable
viewer-delegated request to the host. A proxy must preserve the board audience,
cursor scope, privacy errors and cache controls. It must not synthesize row
visibility or derive its own rank from a partial page. Return empty standings
successfully for an authorized retained window with no rows. Use a typed
unavailable-window response outside retained history. Products may label
window dates locally while preserving UTC membership.

Serve immutable publication generations ordered by points and handle, with
precomputed visible ranks and keyed viewer lookup. A cursor is authenticated,
opaque and short-lived and binds scope, principal (or anonymous class),
board, window, page size, publication generation and position. Verify each
field and recheck access on every request. On expiry, generation collection
or privacy invalidation, return restart-required with no page or viewer data.
Sort changes from normal ingest never move rows across pages of an already
started read.

Before acknowledging withdrawal, deletion or a narrower audience, install
an authoritative visibility fence read on every page, including warm caches,
conditional requests and cursor continuations. Advance the privacy epoch of
each board/window/audience where a servable, retained or in-flight generation
can expose the affected subject. A pending builder must always observe the
new identity state and pass the current fence before promotion. Its existence
alone must not block a window whose servable, retained and in-flight responses
provably exclude the subject. Discover exposure through the authoritative
window footprint and publication inventory. Serialize with contribution
application and promotion. If exposure cannot yet be ruled out, gate the
candidate windows until the authoritative set is known.

Use a response-delivery barrier with epoch-scoped response permits. On
withdrawal, stop granting permits for affected generations and drain or
cancel admitted responses before acknowledgement. Checking an epoch once
before serialization is insufficient. Verify permits up to the response
commit and account for proxy buffering in the end-to-end race test. Previously
delivered data and bytes already sent downstream cannot be revoked. Reject
stale cursors. For a fresh read of a blocked window, return a retryable
`publication_blocked` response (HTTP 503) without rows, viewer data or a continuation. Ordinary backend outages return `unavailable`. Keep
canonical payloads in service-side cache behind the fence and disable
browser/shared caching for these responses. Clear rendered state on
restart-required, unavailable or sign-out as applicable.

### Serving during a privacy rebuild

Support a bounded privacy overlay or a measured equivalent that restores
ranked reads without rebuilding an entire window per withdrawal, erasure or
display-attribute tightening. The overlay binds an immutable base publication
to the current privacy epoch. Install it through the authoritative fence and
disable direct reads against its base. Build it from verified base
identity-to-row lookups, and require proof that it covers all affected visible
rows through the current epoch. Reject cursors from an earlier privacy epoch
and use a distinct logical publication for the overlay.

Each entry keyed by base ordinal is either an exclusion with the original
points, or a replacement of public display attributes with the currently
authorized attributes and verified identity version. Replacement supports a
renamed or suppressed label using the current safe label. It cannot change
identity, points, rank, eligibility or ordering. Apply it anywhere the row is
rendered, including the viewer result and the continuation path before any
response is released. Discard out-of-order replacements and coalesce repeated
changes at one ordinal to the latest verified state. Exclusion dominates all
replacements for that row within this base. Positive re-opt-in can only
appear in a new authorized publication. Changes to contribution totals or
audience scope may use an overlay only if it can prove the complete visible
ranking is correct. If it cannot, keep the affected window blocked until a
safe publication is available.

For remaining rows, adjusted rank equals base rank minus the number of
excluded rows with strictly higher points. Equal points still share rank.
Page through the base order, skipping excluded ordinals and continuing after
the last emitted visible row. Fill the page from remaining rows and issue a
continuation only when another visible row exists. A hidden or erased viewer
has no viewer row. A remaining viewer's rank and display attributes use the
same base and overlay, even when outside the page.

Pilot bounds are 256 total edited ordinals per live window/audience and
at most 50 emitted rows per page plus one-row lookahead. Replacement display
fields must meet the existing field and serialized-row size limits. Use sorted
exclusion ordinals to skip fully excluded chunks and sorted excluded points
to compute rank offsets without scanning history. For 50-row base chunks, a
worst-case fetch of at most 307 consecutive base rows spans at most eight
chunks, including arbitrary start alignment. The typical warm path must meet
the existing backing-read budget. Count manifest and viewer lookups and all
cold chunk fetches in the benchmark. If a valid overlay cannot be proved
within the limits or published against the current epoch, block the window
and prioritize recovery. Do not serve an older or partial ranking.

Coalesce privacy work by window. Compact covered exclusions and replacements
into an immutable replacement base while new changes continue. At promotion
validate the worker's input cut, re-resolve affected handles against the
candidate base to carry forward later changes, and condition the transition on
the current epoch and identity versions. Never copy old ordinals onto a new
base. Require proof that a skipped entry is already excluded or replaced on
the new base, as applicable. Reject a pending build with a stale label, even
if the old base had no servable exposure and no overlay was needed. This lets
a build progress without exposing pending or obsolete data. Reserve capacity
for tightening, overlay validation and compaction. Track queue age and
overlay occupancy, and prioritize windows approaching bounds. Do not defer
a proven safe overlay while waiting for an ordinary ingest refresh.

For the pilot, permit positive re-opt-in only 24 hours after the last
effective withdrawal for the same participant and board. On rejection return
a typed opt-in-cooldown response with the authoritative UTC optInRetryAt.
While the cooldown is active, authenticated viewerVisibility also includes
that instant. Never throttle withdrawal or erasure. Suppress no-op toggles and retries without resetting the cooldown or advancing
privacy epochs. The fresh hide of an already-private profile still advances
identityVersion once to fence pending positive grants, as specified above.
A public no-op is safe only when current authority state and all applicable
serving fences already prove it. New
erasures still require terminal proof even if there is no visible row.
Withdrawal acknowledgements fail closed if durable fencing or permit drain
fails. Count blocked time for affected live windows separately from normal
serving failures and from delays in publishing the compacted base.

## Revisions and rebuild

A worker consumes committed outcome revisions and policy events. For each
revision it applies the difference between previous and current effective
contributions to the three periods. Retries and partial failures cannot
advance a published watermark ahead of all work it represents. Publish
ranks, page and viewer view for a window atomically as one generation. Freeze
the source watermark and identity/visibility epoch during rebuild, derive
a fresh generation from effective results, compare row and rank checksums,
catch up to current source, and switch through a conditional publication
boundary. Never use a rebuilt snapshot from an older privacy epoch. If needed,
keep the previous valid generation during repair. A provider adapter can
query its own acceptance state on conflict and retry durable unacknowledged
submissions without rerunning gameplay.

## Worked fixtures

Game examples are independent and use fictional handles and providers.

| Board and time | Seat | Status | Place | Award |
| --- | --- | --- | ---: | ---: |
| `table`, 2027-01-03T23:59:59Z | A | placed | 1 | 10 |
| | B | placed | 2 | 5 |
| | C | placed | 2 | 5 |
| | D | placed | 4 | 1 |
| `duel`, 2027-01-04T00:00:00Z | E | placed | 1 | 7 |
| | F | placed | 2 | 2 |

Provider `table-service` uses nominal awards 10/5/3/1 with full second-place
award for each member of a tie. Table ranks are 1, 2, 2, 4. Each has played 1
with one count at their listed place. A has one win and 100.0% and B/C/D have
zero wins and 0.0%. The game contributes to the week starting December 28,
2026 and to January and calendar year 2027. Provider `duel-service` has
award rule 7/2. Duel ranks are 1 and 2, each has played 1, and only E has one
win. Duel belongs to the week starting January 4. Configure both providers on
a test board using a common scoring vocabulary to prove board/provider
isolation and collision handling with the same game ID.

Correct the table game to A dropped (0), B and C tied first (10 each), D
placed third (3). The table points ranks are 1, 1, 3, 4 in B/C/D/A order.
A has one drop, played 1 and 0.0%. B/C have one win
and 100.0% each. A subsequent void produces an empty table if these were
the only contributions. As a separate duel fixture, the provider grants E
a walkover award of 7 and F zero for a drop, with no places. Both have played 1 and 0.0%. Require omission of a guest's identity
without changing other players' place counts.

## Capacity and acceptance budgets

Use precomputed counters and ranks. Compare two logical approaches against
the same budgets. An ordered ranked projection with bounded immutable pages
and viewer lookup keys offers simple reads and coherent cursors at the cost
of publication write amplification. An ordered aggregate structure with
visible-count summaries can update fewer entries and derive ranks via bounded
prefix counts, but requires consistent traversal and larger read fan-out.
Choose after measuring real query and mutation counts. A full history scan
is appropriate for rebuild, never for a display request.

Benchmark 1,000 active participants, 2,000 four-seat games/day (24,000 seat-period
contributions/day), 100 opens/minute and 1% revisions.
Stress 100,000 active participants, 20,000 four-seat games/day (240,000
seat-period contributions/day), 100,000 simultaneous viewers with initial
opens over 60 seconds (~1,667/s), continuation and authenticated viewer mix,
and at least 10% revisions during a correction burst. An initial result
touches up to 3 × submitted named seats contributions. A replacement touches
up to 3 × the union of old and new named identities. The load test includes
one hot participant and one heavily tied score group.

| Measure | Acceptance budget |
| --- | --- |
| Display | Zero history reads or writes. At most four logical lookups for visibility/authorization, publication, page and viewer row (or equivalent measured bounded work). |
| Typical page and viewer | Server p95 ≤ 200 ms, p99 ≤ 500 ms. |
| Peak page and viewer | Server p95 ≤ 350 ms, p99 ≤ 750 ms, error rate under 1%, excluding intentional policy responses. |
| Sharing and read cost | At most 4 backing reads per open on average in the cold load test and 2 in a warmed burst, counting empty results and forwarded identity work. For 100,000 opens those are 400,000 and 200,000 reads. Meter cache misses, billed reads, retries and identity calls separately. |
| Submit and publication | Durable acceptance p95 ≤ 300 ms typical. From acceptance to visible p95 ≤ 60 seconds typical and ≤ 120 seconds during peak load. Repeated retries coalesce projection work. |
| Privacy and rebuild | Withdrawal fence effective when acknowledgement succeeds. New valid publication p95 ≤ 120 seconds under peak fixture. Rebuild the 20,000-game day fixture within 15 minutes while regular page reads meet their peak budget. |
| Visibility availability | Acknowledgement p95 ≤ 2 seconds and affected-window blocked time p95 ≤ 120 seconds per tightening under peak load. For each affected live window, over every rolling 24-hour test interval, ≥ 99.5% of eligible page reads succeed and blocked wall time is ≤ 0.5% (432 seconds). Keep ≥ 99% successful reads for unaffected windows during a toggle burst. Stale disclosure count must stay zero. |

Benchmark with real authorization and signed-in traffic, cold and warm cache,
index operations, retries, failure injection, sustained peak and independent
worker/read concurrency. For cumulative availability, stagger independent
withdrawals averaging one per minute across a 24-hour load run, stagger independent label replacements averaging one per minute on the same live windows, inject a
10-second burst at 10 independent withdrawals per second, and concurrently
retry failed re-opt-in and no-op requests from a repeated toggler. Include
continuous page probes for each affected live window. Count privacy-induced
unavailable responses and budget failures even when ordinary ingest succeeds.
Count fresh valid page requests in the success denominator. Cursors correctly
invalidated by a privacy epoch change require a restart and are tracked
separately. Integrate time when fresh requests cannot receive safe ranked
results, even if traffic is quiet. Force a held build, compaction catch-up
and overlay overflow to prove no starvation, no stale disclosure and bounded
recovery. Report worst-case backing reads at the overlay bound alongside
the ordinary latency and operation budgets. Track write amplification and bytes by ingestion,
correction, privacy and publication. At 1,000 typical active subjects, a full
generation rewrites up to 1,000 viewer rows per window. At 100,000, that cost
prohibits full-generation rewrite per result; prove a batched or incremental
publication strategy under peak load before enabling that board size.

## Compatibility and operational tests

Give ordinary outcomes a dedicated port and distinct audit events. Existing
contest-bound result commands and rating inputs keep their current contracts.
Reserve an explicit future policy review for any bridge or backfill. Unknown
future flags cannot affect scoring silently. An approved transport binding
should add optional response metadata compatibly and version semantic changes.

Run shared reference, adapter and repository conformance with both worked
fixtures, UTC boundary cases (including exact midnight and year rollover),
identical duplicates, concurrent conflicting revisions, late correction,
empty/invalid void, failed partial projection, restart and deterministic
rebuild. Add injection cases for wrong board claims, provider revocation,
cross-tenant cursors, hidden tie members, spoofed viewer IDs, privacy races,
deleted-identity replay and empty pages. Test authorized empty history, unavailable status, original receipt after supersession, exact-body conflicts and out-of-scope identity upserts. Check erasure before initial delivery,
erasure after a lost acknowledgement, correction after erasure, another
provider's attempted erasure, stale expectedVersion, out-of-order opt-ins,
unproven erased-binding replay and per-window status through a blocked
projection. The toggle-abuse test must cover an unaffected window, the reserved
withdrawal capacity and a stale generation that a worker attempts to promote.
For the private-profile ordering fixture, start hidden at identityVersion 7.
Hold a positive opt-in with expectedVersion 7 in transit. Deliver a fresh
hide operation with expectedVersion 7 first. Assert that the hidden receipt
is version 8 and the public epoch and cooldown are unchanged. Deliver the
held opt-in and assert a stale-version rejection. Retry that positive
operation and assert it still cannot grant visibility. Retry the original
hide and send a different hide with stale expectedVersion 7. Assert the
original receipt is replayed, version stays 8 and no public work is queued.
Test suppressed first-place ties, a hidden viewer, a visible viewer outside
the page, fully excluded chunks, the last partial page, consecutive epoch
changes and overlay overflow with no stale partial response. Verify that a
renamed viewer outside the page and a renamed tied row show the current label
and retain rank. Test out-of-order renames, rename followed by erasure, a
stalled prior-label response, and carryover onto a new base with different
ordinals. During the staggered rename load compare against a clean rebuild,
count backing operations, and apply the same rolling availability budget. The deliberately broken fixture
uses display-order position as public rank and must fail the tied-points
case. Another negative check must reject a stale generation after consent
withdrawal even with a valid old cursor.
