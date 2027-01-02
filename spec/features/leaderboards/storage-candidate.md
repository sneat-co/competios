# Leaderboard storage layout

On 2027-01-02, the owner replied to the proposed Firestore and object-storage
layout with the words “Approved, proceed with implementation”. The approval covers
implementation of this layout. Rollout requires the [design’s proof gates](design.md#capacity-and-acceptance-budgets).
Path examples use fictional data. Boards here are explicitly
global product-owned ranking surfaces that can span multiple providers.
Reuse the existing global Competios extension key factory in
[the DALgo adapter](../../../backend/dal4competios/repository.go).
Space-owned board placement requires a separate proposal. Firestore child
collection IDs use the extension prefix because index and TTL settings follow
collection IDs across the database.

## Firestore paths and keys

In the table, `B` means `ext/competios/competiosBoards/{boardId}` and
`H` means `B/competiosOutcomeHeads/{outcomeId}`. Use reversible,
collision-free encoding for compound IDs. IDs shown are examples. Private
references below are service-local opaque identifiers and excluded from logs.

| Path | Example fields | Embed or split |
| --- | --- | --- |
| `B` | `boardId=table, audience=public, maxSeats=16, maxPoints=100, firstFinish=2027-01-01T00:00:00Z, state=enabled, admissionDays=30` | Board policy is one bounded config. Set enqueue/read limits here. Each provider grant has its own lifecycle. |
| `B/competiosProviderGrants/{providerId}` | `providerId=table-service, rulesets=[table-standard], enabled=true, grantRevision=3` | Separately revocable grant. Current credential-to-provider binding comes from host auth. |
| `H` | `outcomeId=(table-service,g-42), latestRevision=2, rulesetId=table-standard, finishedAt=2027-01-03T23:59:59Z` | One mutable compare-and-swap head per game. Immutable revisions can grow independently. |
| `H/competiosOutcomeRevisions/{revision}` | `revision=2, previousRevision=1, kind=result, entries=[{seat:s1, subjectRef:binding-7, place:1, status:placed, points:10},…], acceptedAt=2027-01-04T01:00:00Z, enqueueShard=19, state=pending, receipt=r42-2` | One bounded seat list per revision. Immutable authoritative fields and mutable worker progress fields are separately owned within the document. Failed publication can find the revision through its own pending state. |
| `B/competiosSubjectBindings/{providerSubjectKey}` | `providerSubjectKey=(table-service,binding-7), participantHandle=table-p7, state=active, bindingVersion=4` | Provider-owned opaque binding maps to Competios participant. Provider mapping requires validated authorization. Revoked binding IDs are never reassigned. Store an erasable binding reference in the result, never raw provider identity. |
| `B/competiosParticipants/{participantHandle}` | `participantHandle=table-p7, userRef=auth-ref-7, label=Player A, publicationConsent=false, identityVersion=8, lastEffectiveWithdrawalAt=2027-01-04T02:00:00Z` | Server-private identity state, independently erasable. Unique keyed identity link supported by the host authority. |
| `B/competiosWindows/{periodStartKey}/competiosAudienceFences/{audienceId}` | `audienceId=public, requiredEpoch=9, state=overlay, activePublication=pub-20, overlayRef=overlay-9` | Authoritative per-window and audience serving pointer and privacy fence. For overlay mode activePublication identifies the immutable base; the overlay and current epoch define the logical served view. Only this record authorizes reads. Embed evolving fields on this bounded fence. Avoid invalidating unrelated periods. |
| `B/competiosParticipants/{participantHandle}/competiosParticipantWindows/{periodStartKey}` | `periodStartKey=(week,2026-12-28), pendingOrPublished=true` | Reverse footprint supports finding affected historical and queued windows without scanning games or viewer history. Keep pending footprints before a result can be published. |
| `B/competiosRevokedBindings/{providerSubjectKey}` | `providerSubjectKey=(table-service,revocation-ref-7), bindingVersion=5, retiredAt=2027-01-04T02:00:00Z` | Terminal proof key in provider scope, without account ref or label. Retention and irreversible unlinking must allow matching documented lost-ack retries. Authoritative proof for original binding comparison uses a permitted seat reference. |
| `B/competiosPrivacyOperations/{scopedOperationId}` | `scopedOperationId=(participant-7,visibility-8), requestFingerprint=fingerprint-8, identityVersion=8, visible=false, phase=fenced` | Durable, scoped operation receipt and resumable identity or privacy work. Include binding version where applicable. Keep minimum needed to return the recorded result. Use erasable participant reference and keep an identity-free receipt where approved. |
| `B/competiosWindows/{periodStartKey}` | `periodStartKey=(week,2026-12-28), latestBuiltPublication=pub-20, builtEpoch=8, watermark=opaque-cut, builtAt=2027-01-04T01:00:30Z` | Worker checkpoint and discovery metadata. It may name a newer staged candidate ahead of the audience fence. Never use it to authorize serving or claim a window is published.  |
| `B/competiosWindows/{periodStartKey}/competiosWindowParticipants/{participantHandle}` | `participantHandle=table-p7, points=18, places={1:1,2:2}, wins=1, drops=0, walkovers=1, played=4` | Background counters by participant. Occupied places are bounded by seat limit. Keep a split per participant to avoid one shared counter document. |

For erasure, resolve the binding or record terminal proof even if first
delivery has never arrived. Close affected window response gates, persist
the revocation and increment fences, then drain older response permits before
ack. Mutations and publication must consult current binding/participant
version and fence. Write footprints before any corresponding snapshot can
be published. A board-wide temporary gate may cover uncertainty until the
authoritative window footprint is known. Use resumable work when the number
of windows or board bindings exceeds a transaction. Completion must cover all
required fences before ack. A candidate server response gate must coordinate
across replicas and proxies. Compare a bounded shared authority with
epoch-scoped per-node permits, then measure drain time, outage scope and
Firestore document ops before approval. Avoid per-view Firestore permit
writes. There is no approved deployment choice for this coordination service.

Perform erasure under the separately approved purge and evidence-retention
procedure. The retained revision references an erasable binding token, never
a raw provider identity. Replay compares all original game facts and uses
terminal erasure proof only for the corresponding subject binding and seat.
An original receipt is identity-free. Progress markers and per-window
publication pointers give reconciliation state without returning subjects.

## Published artifacts

A bounded manifest per generation identifies the source cut, epoch, checksum,
window and page/index chunking. Store it as object
`competios/{boardId}/{windowKey}/{publicationId}/manifest` with example
`{epoch:9,totalRows:1000,chunkSize:50,watermark:"cut-21"}`.
Store ordered row chunks at the same prefix under `pages/{chunkNumber}`
(example chunk 0 contains ranks 1 to 50). Store bounded viewer lookup chunks with base ordinals, ranks and points
under `viewer/{hashPrefix}` (example prefix 07 maps table-p7 to row 114);
split overloaded prefixes and record the per-generation split metadata.
Lookup entries may include the viewer row to save a second ordered chunk
get, subject to byte budget. Use content-addressed internal chunks and reuse
identical content across generations where feasible. Treat manifest and chunks
as server-private. Serve them only through the epoch-checked API.

Advance the authoritative audience fence's serving pointer after all immutable
objects and checksums exist and the candidate covers current policy. The
window checkpoint may record completed builds independently. Reconciliation
uses the fence and the served publication's watermark, not the worker's
latest build. Preserve older generations for the cursor lifetime. Expire invalidated
generations as soon as the approved erasure procedure permits, with a retained
generation deny fence and no public origin. Recovery resumes partial staged
work. The worker must atomically advance a game revision progress marker with
its counter deltas, or commit bounded recoverable segments with durable
deduplication and a publication barrier. Prove a consistent source cut at
generation creation under concurrent ingest and rebuild.

### Overlay artifacts

Candidate object `competios/{boardId}/{windowKey}/{publicationId}/overlays/{epoch}`
could contain `{base:"pub-20", epoch:9, excluded:[{ordinal:41, points:12}],
replaced:[{ordinal:52, identityVersion:9, displayLabel:"Player B"}],
visibleCount:999}`. Persist the overlay privately before activating its pointer
through the same fence that blocks previous serving epochs. On a crash before
the object is ready, keep the window blocked and resume the operation.
Use bounded sorted ordinal and score arrays for exclusions and an ordinal
lookup for verified, size-capped display replacements. Exclusion dominates
replacement; displays never affect rank. Enforce the combined 256-ordinal
limit. Expire old overlay objects with the same cursor and erasure rules as
obsolete generations. Compaction may install a new verified base with
remaining changes atomically, resolving later changes to the new base's
ordinals. Neither a no-op nor a pending-only update needs to publish an
overlay. Benchmark replacement updates using the same operation counts and
availability gates as suppression updates.

## Indexes, limits and retention

- Use point keys for grants, heads, receipts, subject bindings, participants,
  fences, windows, scoped privacy operations, revocation proofs and window-participant counters. Use participant footprint subcollection listing for affected periods, bounded by configured retention.
- For revisions: collection-group composite
  `(boardRef, enqueueShard, state, acceptedAt, document ID)` supports
  worker drain, and `(boardRef, finishedAt, document ID)` supports bounded
  rebuild windows. Include these indexed board/finish values on revisions.
  Avoid sequential global hotspots by querying bounded worker shards.
- Index binding `participantHandle` for revocation, with one index entry per active binding. Confirm index operations for acceptance, lease updates and repair replay of the revision indexes. Keep privacy operation receipts keyed; only resumable pending operations need a bounded board-scoped phase/time index. Avoid indexing raw label data and operation payloads. Keep provider subject key
  uniqueness through document keys. Exempt counters, embedded seat facts,
  labels, and opaque work metadata from indexing unless specifically queried.
  Object chunks need no Firestore indexes. Ordered chunk assembly can sort
  affected windows in a worker using the working aggregate and changed rows.
- Bound one revision to 64 seats and 32 KiB serialized, one published row to
  2 KiB, one chunk to 100 KiB for 50 rows, and viewer chunks to the same byte
  cap. Spill/split on actual bytes and meter amplification. Do not pack
  unbounded participant lists on board, outcome head, fence or window.
- Candidate retention for review: 400 days of aggregated window access after
  window end, source results through the last window they influence plus its
  allowed repair interval, 14 days of private operational diagnostics and
  5-minute cursors with 10 minutes of obsolete-generation retention. Disallow
  corrections to retired outcomes via a finish-age fence. Retain minimal
  identity-free replay markers for the period agreed with the owner, and an
  enqueue audit trail with no subjects. Privacy erasure overrides cache TTL.
  TTL alone cannot remove nested data. Inventory all descendants and object
  generations explicitly before any deletion. No retention or deletion runs
  are authorized by this proposal.

## Operation counts and peak costs

Use Firestore document operations and object gets/puts as separate meters.
Counts exclude transport retries, transaction retries, index reads and cache
refreshes unless noted. Measure and report those at the chosen deployment
region before committing to a cost. No audience traffic writes Firestore or
object state.

| Action | Typical and largest case |
| --- | --- |
| Accept initial result | Board, grant and outcome-head lookups, a revision absence check and three window checkpoint/fence checks. Two writes save the head and immutable revision, three mark the affected fences dirty, and up to three create window checkpoints on first use. Existing revision retry reads grant/config and matching revision, then returns its receipt without writes. |
| Resolve and project result | Up to two lookups per submitted named identity, one progress read/write, and 3 × named seats in counter reads/writes plus up to the same number of conditional footprint reads/writes for first participation. At four seats, up to 8 identity lookups and 12 counter reads/writes, plus up to 12 first-footprint writes. At 64 seats up to 128 lookups and 192 counter reads/writes. |
| Replace, void or reinstate | Compare old and new revisions and replace their counter contributions. At worst 3 × the union of named identities, up to 384 counter reads/writes for a 64-seat replacement. Voids subtract only previous contributors. Detect oversized transactions, retries and identity-resolution fan-out before enabling the maximum. |
| Open or continue with overlay | The same strong fence read selects the service-cacheable overlay by ID and its immutable base manifest. These lookups confer no serving authority. A 50-row page plus lookahead needs up to eight base chunks in the bounded worst case, followed by a keyed viewer read as needed. Count overlay, manifest and chunk misses against the measured average backing-read budget. Exclusion prefix counts run in memory and make no history calls. |
| Open or continue | One strong fence read after authenticated audience resolution, one service-cacheable, non-authoritative immutable manifest lookup by the publication ID selected by the fence, and up to two ordered chunk gets for a page of at most 50 rows. A signed-in viewer adds viewer index and row lookups, preferably one lookup chunk containing the row. Cache manifest and policy with explicit epoch checks. Cold counts can exceed the design's average four-backing-read budget. Adjust chunk boundaries or coalesce lookups and remeasure before acceptance. |
| Withdraw/erase | One identity policy or tombstone mutation per applicable binding, one scoped operation receipt, and up to one fence write and one footprint read per affected window before ack, plus response drain. An exposed window adds up to one base viewer lookup and one new overlay object write before restoring ranked service. Typically a first-game participant touches three windows. With one clustered privacy operation spanning all retained windows, count the full retained footprint and split resumable work if needed. Republish only affected windows and remove prior artifacts under approval. |
| Reconcile outcome | Grant/config and outcome-head lookups, an optional exact revision lookup, plus three authoritative audience fences (up to seven Firestore lookups) and up to three cacheable immutable publication manifest lookups by fence-selected ID. Exact payload comparison can add up to one terminal-binding proof read per erased seat (4 typical, 64 maximum), plus local bounded canonicalization. Empty authorized history requires the authority checks and head lookup only. No writes or reads of other game receipts. Meter independently of display traffic. |
| Confirm binding or label | Authority grant validation plus existing binding, participant and operation receipt lookups. A new binding or label update writes up to one binding, one participant and one receipt, then adds a tightening cost per affected window for label replacement. This operation also updates binding reverse index entries, as applicable. |
| Rebuild | Read eligible effective outcomes once for a baseline and window participant counters for publication. Recompute in a private namespace, compare, catch up and publish through current fence. For 20,000 matches/day, at least 20,000 source reads and as many as 240,000 seat-period contributions to process. No per-view replay. |

Typical 2,000 four-seat games/day mean roughly 4,000 outcome/head writes, 6,000 fence updates and 24,000
counter writes plus 2,000 progress writes before corrections, retries and
publishing, with up to 24,000 further writes if every footprint is new. At 20,000 games/day the corresponding figures are 40,000, 60,000,
240,000 and 20,000, plus up to 240,000 first-footprint writes. Keep hot updates for one participant serialized or use
bounded aggregation shards with a merge step. Test provider/game traffic
skew and queue age. Publication at 1,000 active participants requires up to
20 page chunks per full window plus viewer chunks and a pointer. At 100,000
it requires up to 2,000 ordered chunks and roughly another 2,000 viewer chunks
before sharing. With three windows, full snapshots twice per minute would
reach about 24,000 object puts/minute. Batch publication, reuse unchanged
chunks and profile tie-heavy worst-case batches. If this candidate cannot
meet freshness and write cost, evaluate the ordered count-summary option in
the design before choosing physical storage.

At 100,000 viewers opening in 60 seconds, the mandatory fence costs 100,000
strong reads (~1,667/s) before optional page, manifest and viewer misses.
Use service-side caching and request coalescing for shared chunks.
Prove hot-window fence throughput and response-gate failure isolation without relaxing privacy freshness. Test opt-in throttles and guaranteed withdrawal admission during the toggle burst. Keep rollout blocked if the design's operation,
latency, cumulative affected-window availability or privacy limits fail. Capture operation counts, write amplification,
storage growth, index fan-out, egress and current vendor prices with a quote
using the deployment region and traffic profile at approval time.
