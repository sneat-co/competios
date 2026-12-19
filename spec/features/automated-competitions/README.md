---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Automated competitions

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=request-change) |
**Status:** Draft
**Source Ideas:** automated-competition-platform

## Summary

Run recurring game-agnostic competitions over immutable participant artifacts through authenticated execution providers, with unattended scheduling, public projections, standings, ratings and auditable results.

## Contents

| Child | Description |
|---|---|
| [provider-security-and-federated-identity](provider-security-and-federated-identity/README.md) | Authenticate game providers and players with distinct short-lived token protocols, least privilege, replay protection and explicit account linking. |
| [rating-pools-and-history](rating-pools-and-history/README.md) | Maintain game-agnostic versioned rating pools and recalculable rating history separately from competition standings. |
| [prizes-and-sponsorship](prizes-and-sponsorship/README.md) | Publish truthful configured prize and sponsor facts, calculate tied entitlements and track manual fulfilment without building payment rails. |

## Problem

Competios can already freeze entrants, launch games and accept immutable
ordered results, but every normal contest is gated by human scheduling and a
confirmed start time. It has no reusable participant artifact, immutable
version, source freeze, unattended executor, rating ledger or generic bot-like
entrant projection. The current pre-cutover Edition projection also assumes the
Creators Cup's creator-plus-community-champion pair; it is deployed storage to
migrate, not the target automated-Cup vocabulary.

Reusing human scheduling for automated participants would manufacture false
ToGethered facts and weaken an intentional safety gate. Implementing the Bots
Cup inside Chess Raiders would create a second competition authority and make
the next game repeat it. The platform needs one explicit automated lifecycle
that still leaves gameplay, legality, resource semantics and game-specific
manifest validation to the provider.

**Mechanic:** Competios freezes versioned participants into the Competition
mapped by an exact Tournament inside an Event, authorises a provider to execute
immutable N-slot requests, and derives public standings from authenticated
results. **Real-world analogy:** Competios is the tournament director who checks
sealed entries, publishes the draw and records scores; the game provider is the
arbiter and venue that actually runs each contest.

## Behavior

### End-to-end journeys

The complete Season 1 participant journey is:

1. an anonymous visitor opens `/cups` and the Bots Cup page, sees truthful
   dates/prize/registration state and can prepare a bot without an account;
2. Chess Raiders creates or links a reusable game-owned bot identity and its
   GitHub source, while Competios creates or links the corresponding reusable
   participant;
3. the developer iterates immutable versions and browser tests in Chess
   Raiders; those tests consume no official compute and change neither rating
   nor Cup standing;
4. the developer prepares competition metadata and chooses a version, then
   signs in only when submitting to Competios; the browser draft survives;
5. later eligible versions may replace the selected version until the deadline,
   with every selection preserved in history;
6. the deadline freezes one version after Chess Raiders has validated and
   immutably retained its exact executable closure; the participation terms
   allow Chess Raiders to publish that exact retained closure after the
   deadline; before official results are finalised or published, the owner
   makes the submitted GitHub repository public and Competios asks Chess
   Raiders to match an unauthenticated fixed-commit candidate against its
   retained artifact;
7. without any participant action, Competios creates the complete official
   schedule, obtains a game-issued scoped token and requests each two-bot Chess
   Raiders execution;
8. authenticated start/result attestations advance the execution ledger and
   standing; while a Bots Cup game runs, spectators see only truthful lifecycle
   status, never a live board or move feed; as soon as it finishes, they can
   open its permanent public terminal replay from the result or match page;
9. the Tournament's Competition and containing Event close with immutable
   standings, source/version links, prize
   entitlements and season history; the participant remains reusable for a
   later Cup or continuous ladder.

Null-action branches are first-class. A page with no dates, entrants, sponsors,
matches or prizes says that plainly. A developer who never submits consumes no
capacity. An entry that misses disclosure becomes publicly ineligible with a
safe reason and receives no official result or prize. A failed execution stays
failed/pending adjudication rather than inventing a score. A completed entrant
may share its profile/replay while another simply leaves; both retain the same
immutable official history.

The organiser journey configures a Series, seasonal Event and exact Tournament,
freezes the mapped Competition's published terms, monitors eligibility and
bounded execution, adjudicates only through append-only actions, closes the
Tournament/Event and records manual fulfilment. No production step requires a
database edit. The spectator journey needs no account.

### Series, Events, Tournaments and cross-game reuse

The target model is Series → Event → one or more Tournaments, with each
Tournament immutably mapped 1:1 to the Competition that owns terms, Entries,
contests and results. `Edition` names only the current pre-cutover storage and
migration mapping; after cutover, product prose may call an attached Event an
edition, but there is no Edition aggregate, Edition ID or Edition canonical
route. Cadence and display label are data: Competios does not hard-code
quarters, northern seasons or game names. The approved inaugural Event season
descriptor label is `Season 1`; an optional campaign label may be added only
with approved UTC dates. Historical Events retain their exact Tournaments,
entrants, frozen versions, executions, standings, champions, prizes and public
artifacts.

Chess Raiders is the first execution provider. A Bidding Tic-Tac-Toe fake must
pass the provider conformance suite using bids, its own runtime configuration
and its own result semantics without adding those terms—or pieces, sides,
morale, fog or commands—to Competios. Implementing the actual second game is not
Season 1 scope.

### Reusable participants, versions and entries

Replace the provisional individual/team-only entry reference with one
greenfield discriminated participant model:

- a **Participant** is a reusable Competios identity with an owner principal,
  kind (`person`, `team` or `provider-entity`), provider reference when
  applicable, viewer-safe profile and moderation state;
- a **ParticipantVersion** is immutable and belongs to one participant. It
  carries a provider/version reference, canonical artifact digest, manifest
  schema identifier, generic capability/source attributes and provenance
  receipt, but no game mechanics;
- a **CompetitionEntry** belongs to the Competition mapped by one exact
  Tournament and points to one participant plus its currently selected version;
- every pre-deadline version selection is append-only; the freeze command
  atomically fixes one `FrozenEntrySnapshot`; and
- the snapshot stores the public presentation facts and eligibility evidence
  actually judged, so later profile, team, repository or ownership changes do
  not rewrite history.

People and teams still work through their appropriate identity/roster
snapshots. An automated execution uses versioned provider entities directly in
its slots. The model never adds fields such as `botScript`, `whiteBot` or
`starlarkRating`.

### Source repository, freeze and disclosure

For this feature, **source** means only the entrant bot's frozen executable
source closure: its Starlark/script, manifest, parameters/configuration and
other declared source files. It never means Chess Raiders or Competios code,
secrets, credentials or unrelated repository history.

The Competios GitHub App has read-only repository Contents permission and only
the necessary installation/webhook events. A participant explicitly installs
it on selected repositories. The binding stores GitHub repository node ID,
default/tracked branch, canonical path and installation reference; tokens and
private repository data are never public.

Webhook receipt is a fast, signed, idempotent inbox keyed by GitHub delivery ID.
A worker coalesces changes by installation/repository/ref/path, fetches current
state after a debounce and records a full commit SHA. Webhooks are hints, not
authority: periodic reconciliation covers missed delivery, deletion,
installation removal and rewritten refs.

An immutable source version is identified by repository node ID, full commit
SHA, manifest path, provider protocol/runtime compatibility and Chess Raiders'
authenticated artifact receipt/digest. Branch names never identify official
source. Competios records repository and participant metadata plus authenticated
provider receipts; it never persists executable source bytes, a closure copy or
a public source mirror.

Source acquisition is deliberately staged. Competios first transiently fetches
only the raw manifest under the provider-registered bootstrap byte limit at the
full commit, preserving repository node, commit, canonical manifest path, Git
entry kind and raw-manifest digest as its source identity while holding the
bytes in request memory only. Competios then requests a game-issued
`participant.version.manifest.plan` grant bound to that source identity, raw-
manifest digest/limit, request-body digest, method and resource, and sends the
transient raw manifest to Chess Raiders without any GitHub credential. Chess
returns canonical declared paths, expected Git entry kinds, file/count/byte
limits and a canonical plan digest. Competios next transiently fetches exactly
those planned Git tree entries at the same full commit, preserving each entry
kind and raw bytes. It sends that bounded candidate under a separate game-issued
`participant.version.validate-and-retain` grant bound to the plan digest and
request-body digest. Chess Raiders alone validates,
content-addresses and immutably retains the executable closure, whose `sha256:`
identity frames sorted canonical POSIX paths and exact raw bytes with a
domain-tagged length-prefixed encoding. Traversal, duplicate paths, symlinks,
submodules, Git LFS pointers, wrong entry kinds, undeclared dependencies and
limit violations fail. Competios discards the transient candidate after the
request and stores only its Git metadata, plan/validation receipt and Chess
artifact digest. Official execution names that Chess-retained artifact/receipt,
never a live ref or a Competios source copy.

Development may remain private until the submission deadline. At that deadline,
the chosen version cannot change and the participation terms authorise Chess
Raiders to publish the exact frozen executable source files, regardless of any
later GitHub visibility change. Disclosure is a separate bounded state
(`pending`, `verified`, `failed`, `waived-by-adjudication` only when rules
permit). Between the deadline and finalisation or publication of official
results, the entrant owner must make the submitted GitHub repository public.
Competios obtains a clean unauthenticated fixed-commit candidate, never the
App's privileged installation token, and sends it to Chess Raiders under a
dedicated disclosure-match grant. Chess returns a digest-bound disclosure-match
receipt; Competios derives the disclosure/eligibility state from that receipt.
The platform does not change repository visibility. If that public-repository
check has not passed by the gate, the entry is ineligible for the official Cup
result/standing and prize entitlement;
for Season 1, that result/standing is the event's official rating and does not
feed a persistent ladder. A private repository readable only by the App remains
ineligible. Later repository changes, deletion or lost App access cannot alter
the retained artifact or prevent its execution.

### Execution policies and provider contract

Every competition chooses one immutable execution policy:

- `participant-scheduled` retains the existing ToGethered confirmation,
  lineup-readiness and human start rules; or
- `provider-executed` declares an execution provider/version, N-slot bounds,
  run window, retry/adjudication policy and opaque provider configuration
  digest. It never fabricates a scheduling request or confirmed human time.

The Competios automated execution contract v1 contains only generic concepts:
provider and request identities, Tournament/Competition/contest IDs,
idempotency command,
ordered participant-version slots, opaque provider configuration, not-before
and deadline, callback target/grant, and requested public artifact kinds. The
provider returns one execution receipt with its immutable game instance ID and
links. It later submits authenticated lifecycle events and an ordered result
whose tied ranks, failures and provider metrics remain generic.

The Chess Raiders provider profile for the Competios automated execution
contract v1 accepts exactly two frozen bot slots. It decides colour/side,
runtime limits, deterministic seeds, battle semantics and replay production.
On each accepted terminal game, Chess seals its authoritative event log and
supplies its immutable event-log digest plus replay reference. Chess derives
the replay only from that sealed log and exposes only the game-approved terminal
public projection; it never reruns bots to show a match. Competios retains the
accepted game result and links that replay from its public result/match
projection immediately. This capability is a Season 1 launch gate before the
first official game. Those facts are opaque provider configuration/evidence
from Competios' point of view. A future N-participant provider uses the same
envelope with a different slot bound.

For the Bots Cup MVP, a running-game public projection is lifecycle status only
(`scheduled`, `queued`, `running` or `failed` as applicable). It contains no
live board, move feed or other live spectator surface. Human-match live
spectating belongs to a later Creators Cup decision, not this Feature.

### Durable unattended orchestration

Freeze and schedule generation are explicit idempotent commands. Eligible
entries produce a fixed contest graph and execution-request outbox. A
deployment/job/purpose-authorised worker claims bounded pages with leases,
obtains a provider-issued access token, submits each exact request and binds the
returned receipt. Retries use the same business command and payload digest;
identical retries replay, while conflicting reuse fails closed.

Lifecycle is `planned → queued → launch-pending → launched → running →
completed`, with terminal `failed`, `cancelled`, `void` and
`awaiting-adjudication` branches. Transport attempts and token IDs are separate
from durable business identity. Expired leases are reclaimable. A missing or
unauthorised start cannot be bypassed by a result. Result acceptance writes the
immutable source fact and derived standing update in a recoverable transaction/
outbox boundary; it never calls a rating service inside an open aggregate
transaction.

The provider retains each immutable start/result delivery in its own outbox and
retries until Competios acknowledges it or the Tournament's evidence-retention
window expires. A watchdog exposes prolonged callback/auth/key failure as
`awaiting-adjudication`; an authorised operator may replay the same command/body
from that outbox. A late event after cancel/void is retained as rejected evidence
and never reopens the contest. Token refresh changes transport identity only.

### Season 1 match format and standings

The recommended Season 1 format is a complete two-sided round robin: each
unordered pair receives two official battles with sides reversed and a
precommitted independent seed for each battle. Base battle count is
`n × (n - 1)`. The pairing is won, tied or lost from its two battle scores;
league points are 3/1/0. A pairing may remain tied—do not repeat identical bots
and inputs merely to manufacture a winner.

Final order is:

1. league points;
2. direct encounter among the still-tied set;
3. Sonneborn–Berger calculated from the published pairing score convention;
4. official battle wins; and
5. shared position.

Buchholz is excluded from a complete round robin because tied entrants face the
same opponents and it supplies no useful separation. If a unique title or
qualification slot is mandatory, the published rules may add exactly one
two-battle, side-reversed playoff on an independently precommitted seed set,
then share the position if still tied. All scoring and tie handling are
versioned competition configuration and are frozen before registration opens.

Cup standing never reads persistent rating. Season 1 Cup results do not enter a
persistent ladder rating pool. A later product decision may configure a future
Event/Tournament or ladder result to feed a named pool through
[rating-pools-and-history](rating-pools-and-history/README.md), but never to
affect Cup placement.

### Public projections and cup routes

Authoritative pages consume generic Series/Event/Tournament/participant/
execution/standing projections. They do not hard-code static entrants or reuse
the Creators Cup's role-pair fields. Public projections are revisioned,
redacted and edge-cacheable; protected submission/organiser responses are
private/no-store. Each entry/execution/standing resolves through the exact
Tournament→Competition mapping rather than an Edition ID.

The public information architecture contains:

- `/games` — a cacheable catalogue of game providers that Competios can host
  competitions through. Each published game has a bounded, visible readiness
  status; `available` is permitted only after provider registration and an
  authoritative public projection. Planned or in-preparation games never imply
  that entries, matches, replays or a Cup are available. `/games/{slug}` may
  explain the same bounded readiness without exposing provider internals;
- `/cups` — both Cups, current Events, honest status and cross-promotion;
- `/events/creators-cup/season-1` — the canonical Creators Cup Season 1 Event;
  `/cups/creators-cup/season-1` is a registered public `308` alias, while no
  `/cups/competitors-cup/season-1` or corresponding Event route/redirect exists;
- `/events/bots-cup/season-1` — the canonical Bots Cup Season 1 Event;
  `/cups/bots-cup/season-1` is a registered public `308` alias. The Event page
  embeds its primary Tournament and may link the same Event path plus
  `/tournaments/:tournamentSlug` for exact Tournament navigation. It shows how
  it works, dates/deadline, create/submit CTA,
  entrant count/cards, runtime/source/state attributes, disclosure status,
  schedule/live/result/replay links, Cup standing, separate ladder rating,
  prizes, sponsors and history; and
- reusable participant, version, match and badge endpoints behind opaque or
  safe slugs, never public internal IDs.

Existing trailing-slash requests may canonicalise consistently, but every URL
the founder named must resolve. Pages remain useful when no event data exists.
Forms fill without authentication; sign-in is required only at submission and
the browser draft survives.

No visual direction has been selected. Before UI implementation, prepare actual
desktop and mobile mockups for empty, registration, live, failed and final
states. The founder selects the reference screenshots at a dedicated gate;
only then may implementation extract reusable server-rendered view functions
and verify them with screenshot QA. The selected work must make state and
primary actions clear, keep standings legible on mobile, support accessibility
and reduced motion, present evidence beside claims, and never invent dates,
prizes, sponsors, entrants or replay capability.

### Capacity and operational monitoring

For `n` entrants, base official battles are `n(n-1)`. This is a scheduling
fact used to validate queue throughput, retries, durable result delivery and
terminal replay under the game-owned resource limits. It is not a cost model or
an entrant charge.

The founder's no-entrant-cap requirement is an eligibility rule, not a promise
of unbounded parallel execution. The worker is queue-bounded, rate-limited and observable;
official execution for every eligible frozen entrant is guaranteed after
freeze, while provisional runs are optional, coalesced and best-effort.

The approved Season 1 envelope is eight eligible disclosed bots as the minimum
Cup cohort and twelve as the target; a four-to-six-week development window, a
72-hour disclosure-verification window and a 48-hour official-run target.
Below eight, the run is an explicitly labelled exhibition with no prizes. Open
eligibility remains separate from bounded execution: validate capacity before
freeze and adjust concurrency or the run window when needed. Recurrence is
decided only after the 30/90-day review, never promised quarterly in advance.

Before registration, freeze metric definitions, denominators and event
ownership. Participation and entry are free; no purchase or payment is required
to enter, compete or claim a prize. Petamatic Limited, Ireland manually monitors
actual provider billing. This creates no Competios domain model, automated
budget enforcement, stop mechanism, entrant fee or prize deduction.

### Failure and abuse policy

Invalid manifests, source unavailable before retained snapshot, undisclosed
source, incompatible runtime, illegal actions, timeouts, step/memory/log
overruns, provider failures,
duplicate webhooks, repeated submissions, multiple bot identities, partial
rounds and rating failures each have typed outcomes. Game-specific illegal-action
and runtime-forfeit policy belongs to the provider configuration; Competios
records the generic result/failure and never reverse-engineers it.

One competing participant per user for Chess Raiders Bots Cup Season 1 is a
Tournament/Competition eligibility policy enforced at entry/freeze, not a
global Competios constraint. Withdrawals and corrections are append-only. An execution failure
never silently becomes a loss unless the published provider policy explicitly
attests that outcome.

### Automated-record cutover and Event-model boundary

The provisional automated Participant/ParticipantVersion/execution shapes have
no deployed records. Those automated-specific shapes may be replaced directly
only after a read-only zero-data/zero-client gate, updating every caller and
deleting their superseded forms in one change; they need no dual read or data
migration.

That greenfield evidence does not apply to Series/Edition/Competition storage,
bootstrap, projections or public routes. Those are current pre-cutover consumers
and must follow `event-and-tournament-model`: publish Event/Tournament contracts
provider-first, migrate wrappers and immutable mappings with receipts, switch
all readers/writers/navigation, preserve visibility-safe aliases, and prove zero
Edition writers/non-alias readers before retirement. No automated-competition
task may publish an Edition-shaped target contract or delete Edition storage
ahead of that cutover.

Before destructive cutover, a read-only launch gate records zero deployed
automated Participant/version/execution documents, zero production clients for
those provisional shapes and every old symbol consumer. If that evidence
contradicts the narrow automated-record premise, work stops for an explicit
cutover decision. Independently, existing Edition records always use the
Event/Tournament migration contract rather than this zero-data shortcut.

MVP includes the end-to-end Chess Raiders Season 1 journey, generic provider
conformance, GitHub source binding, public pages, official standings, a
Glicko-2 rating adapter for the separate ladder, configured prize/sponsor facts
and manual fulfilment. The adapter and ledger can ingest explicitly configured
Cup results, but continuous opponent selection, version activation and
always-on matchmaking remain the
[continuous provider rating ladders Idea](../../ideas/continuous-provider-rating-ladders.md).
MVP also excludes payment rails, self-hosted HTTP bots from the official Cup,
an actual Bidding Tic-Tac-Toe implementation, automatic GitHub repository
visibility changes,
comprehensive anti-cheat/SLSA claims, arbitrary schedule-graph editing and
sponsor marketplaces.

## Dependencies

- competitions
- competition-drafts-and-presentation
- event-and-tournament-model
- automated-competitions/provider-security-and-federated-identity
- automated-competitions/rating-pools-and-history
- automated-competitions/prizes-and-sponsorship
- the external Competios provider contract and host composition
- the Chess Raiders Bots Cup provider/runtime and public replay contract

## Acceptance Criteria

### AC: anonymous-discovery-with-no-activity

**Given** configured Cup series with no published dates, entrants, sponsors or
matches and nobody takes another action<br>
**When** an anonymous visitor opens `/cups`, both canonical Season 1 Event pages
and either registered `/cups/.../season-1` alias<br>
**Then** the aliases `308` to the correct canonical Event, every canonical route
renders truthful not-yet-announced states, cross-links and a safe preparation
CTA without an API error, fabricated fact or authentication prompt.

### AC: participant-version-freeze-and-disclosure

**Given** one reusable provider participant with several immutable versions and
one Season 1 entry<br>
**When** the owner changes the selected version repeatedly, the deadline freezes
the last eligible selection and the public disclosure is verified<br>
**Then** one frozen entry snapshot references the exact version and
Chess-retained artifact digest/receipt, all prior selections remain auditable,
the terms allow Chess Raiders to publish exactly that closure after the
deadline, and Competios retains no executable bytes or public copy. A clean
unauthenticated fixed-commit candidate obtains a Chess disclosure-match receipt
before official results are finalised or published; later repository/profile/
access changes cannot alter or prevent execution of the Cup entry.

### AC: non-disclosure-epilogue

**Given** an otherwise valid entry whose frozen source is not publicly
verifiable by the disclosure deadline<br>
**When** eligibility closes<br>
**Then** no official Cup result/standing or prize entitlement is created; the
entry does not feed a persistent ladder, and the public page shows only the
safe configured ineligibility status while preserving private audit evidence.

### AC: unattended-provider-execution

**Given** eligible frozen entries under `provider-executed` policy and no human
schedule confirmation<br>
**When** the authorised worker generates, claims and retries the round robin<br>
**Then** every exact request obtains a valid game-issued scoped token, creates
one provider execution receipt, accepts an authenticated start before result
and completes or exposes a typed failure without a ToGethered record.

### AC: two-provider-conformance

**Given** the Chess Raiders adapter, an independently implemented Bidding
Tic-Tac-Toe fake, a minimal three-slot synthetic provider and no Chess concepts<br>
**When** they run the provider contract conformance suite and a deliberately bad
provider is tested<br>
**Then** valid providers pass the same identity/idempotency/lifecycle/result
rules, N-slot tied ranks round-trip, and the bad provider proves wrong audience,
slot, payload, replay and result-order cases fail.

### AC: fixed-round-robin-standing

**Given** `n` eligible entries and the frozen Season 1 format<br>
**When** the official run finishes<br>
**Then** exactly `n(n-1)` base battles exist, every pair has reversed sides,
pairing points and published tie-breaks reproduce byte-identically from the
immutable results, and no ladder rating contributes to Cup order.

### AC: rating-is-separate-and-recoverable

**Given** an accepted official result configured to emit a rating event and an
unavailable rating worker<br>
**When** result processing completes and the worker later recovers<br>
**Then** Cup state remains final, one idempotent rating event is eventually
applied to the correct pool/version and a recalculation from canonical results
reproduces its snapshot checksum.

### AC: bots-cup-status-only-until-terminal-replay

**Given** Chess accepts the terminal result of an official game and seals its
authoritative event log<br>
**When** Competios accepts that game's result and renders its public result or
match projection<br>
**Then** during the running phase the public projection contains only truthful
lifecycle status—never a live board or move feed—and at terminal acceptance the
result/match page immediately links the immutable event-log digest and
game-approved terminal public replay. The replay is derived from the sealed log
without rerunning either bot or disclosing non-public game information. A rare
replay-publication or materialisation fault shows a truthful typed
`replay-processing` or `replay-unavailable` state and durable retry while
preserving the accepted result unchanged; it is an observable fault branch, not
a planned result-to-replay delay.

### AC: truthful-public-projections

**Given** public, private, hidden, provisional, frozen, failed and completed
participants/executions<br>
**When** catalogue, Cup, participant, standing and match projections are read
or edge-cached<br>
**Then** each viewer receives only the permitted revisioned facts, provisional
and ladder data are visibly distinct from official standing, and protected or
private source data never enters a public response.

### AC: beautiful-accessible-cup-pages

**Given** selected desktop/mobile reference screenshots and
empty, registration, frozen, live, failed and final fixture states<br>
**When** `/cups` and both canonical Season 1 Event routes render with JavaScript
enabled or disabled, keyboard/screen-reader input and reduced motion<br>
**Then** state and primary actions match the references; contrast/focus/order/
labels are accessible; standings scroll or reflow without hiding identity or
score; no horizontal page overflow or layout shift obscures content; and every
fact remains truthful at the target viewports.

### AC: callback-loss-is-recoverable

**Given** a provider produced an immutable start/result while callback tokens,
keys or the Competios endpoint remain unavailable beyond normal retries<br>
**When** the watchdog and an authorised operator inspect and replay delivery<br>
**Then** the contest exposes `awaiting-adjudication`, replay uses the same
command/body with fresh transport authority, one acknowledgement eventually
converges, and a late event after cancel/void remains rejected evidence.

### AC: complete-and-divergent-epilogues

**Given** one completed entrant who shares a result, another who simply revisits
history, and an organiser who records tied prize fulfilment<br>
**When** Season 1 closes and Season 2 is later configured<br>
**Then** the completed Event and exact Tournament/Competition, frozen artifacts,
standings, champion/shared places and entitlements remain immutable; share/
replay links remain stable; and the same participants may enter the new Event's
Tournament with new versions.

### AC: automated-contract-cutover-on-event-model

**Given** zero deployed provisional automated Participant/version/execution
records but current Series/Edition/Competition records and route consumers<br>
**When** automated competitions land after the provider-first Event/Tournament
cutover<br>
**Then** every caller and test uses the new automated shapes plus generic
Series/Event/Tournament projections; automated-only superseded shapes have no
dual-read or migration; existing records retain identity, result history,
redaction and registered aliases through Event/Tournament migration receipts;
and a zero-caller proof finds no Edition writer or non-alias reader before
Edition storage is retired.

## Open Questions
- Which desktop and mobile reference screenshots for empty, registration, live,
  failed and final states does the founder select before UI implementation?

---
*This document follows the https://specscore.org/feature-specification*
