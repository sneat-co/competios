---
format: https://specscore.md/feature-specification
status: Draft
---

# Feature: Automated competitions

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions?op=request-change) |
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
entrant projection. The current public edition projection also assumes the
Creators Cup's creator-plus-community-champion pair.

Reusing human scheduling for automated participants would manufacture false
ToGethered facts and weaken an intentional safety gate. Implementing the Bots
Cup inside Chess Raiders would create a second competition authority and make
the next game repeat it. The platform needs one explicit automated lifecycle
that still leaves gameplay, legality, resource semantics and game-specific
manifest validation to the provider.

**Mechanic:** Competios freezes versioned participants into an edition,
authorises a provider to execute immutable N-slot requests, and derives public
standings from authenticated results. **Real-world analogy:** Competios is the
tournament director who checks sealed entries, publishes the draw and records
scores; the game provider is the arbiter and venue that actually runs each
contest.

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
6. the deadline freezes one version; a separate disclosure check verifies the
   required public source and exact artifact digest;
7. without any participant action, Competios creates the complete official
   schedule, obtains a game-issued scoped token and requests each two-bot Chess
   Raiders execution;
8. authenticated start/result attestations advance the execution ledger and
   standing; spectators see live status and, where Chess publishes one, a
   permanent replay;
9. the edition closes with immutable standings, source/version links, prize
   entitlements and season history; the participant remains reusable for a
   later Cup or continuous ladder.

Null-action branches are first-class. A page with no dates, entrants, sponsors,
matches or prizes says that plainly. A developer who never submits consumes no
capacity. An entry that misses disclosure becomes publicly ineligible with a
safe reason and receives no official result or prize. A failed execution stays
failed/pending adjudication rather than inventing a score. A completed entrant
may share its profile/replay while another simply leaves; both retain the same
immutable official history.

The organiser journey configures a Series and edition, freezes published terms,
monitors eligibility and bounded execution, adjudicates only through append-only
actions, closes the edition and records manual fulfilment. No production step
requires a database edit. The spectator journey needs no account.

### Series, editions and cross-game reuse

Use the existing Series and edition relationship for recurring Cups. Cadence and
display label are data: Competios does not hard-code quarters, northern seasons
or game names. The recommended inaugural label is `Season 1`; an optional
campaign label may be added only with approved UTC dates. Historical editions
retain entrants, frozen versions, executions, standings, champions, prizes and
public artifacts.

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
- a **CompetitionEntry** belongs to one edition/competition and points to one
  participant plus its currently selected version;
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
SHA, canonical path, canonical tree/file digest, provider protocol and runtime
compatibility. Branch names never identify official source. The game provider
validates the manifest and executable bytes; Competios records its authenticated,
digest-bound eligibility receipt.

Selection/freeze also materialises the complete declared executable closure in
immutable content-addressed storage. Its identity is `sha256:` over a
domain-tagged, length-prefixed sequence of sorted canonical POSIX paths and
their exact raw bytes, including the manifest and entrypoint; newline or Unicode
normalisation never changes source. Path traversal, duplicate canonical paths,
symlinks, submodules, Git LFS pointers and undeclared dependencies fail. The
frozen artifact has explicit file/count/byte limits and remains runnable if the
branch moves, the repository is deleted or the GitHub App later loses access.
Official execution reads retained bytes only, never a live ref.

At freeze, the chosen version cannot change. Disclosure is a separate bounded
state (`pending`, `verified`, `failed`, `waived-by-adjudication` only when rules
permit). Competios never changes repository visibility. If private development
is allowed, the published rules must choose either a user-controlled in-place
publication with an explicit history/secrets warning or a separate public
release repository whose canonical source digest matches the frozen artifact.
Public verification uses a clean unauthenticated GitHub client, never the App's
privileged installation token, and also checks the published attribution and
licence rules. A private repository readable only by the App remains ineligible.

### Execution policies and provider contract

Every competition chooses one immutable execution policy:

- `participant-scheduled` retains the existing ToGethered confirmation,
  lineup-readiness and human start rules; or
- `provider-executed` declares an execution provider/version, N-slot bounds,
  run window, retry/adjudication policy and opaque provider configuration
  digest. It never fabricates a scheduling request or confirmed human time.

The Competios automated execution contract v1 contains only generic concepts:
provider and request identities, competition/contest IDs, idempotency command,
ordered participant-version slots, opaque provider configuration, not-before
and deadline, callback target/grant, and requested public artifact kinds. The
provider returns one execution receipt with its immutable game instance ID and
links. It later submits authenticated lifecycle events and an ordered result
whose tied ranks, failures and provider metrics remain generic.

The Chess Raiders provider profile for the Competios automated execution
contract v1 accepts exactly two frozen bot slots. It decides colour/side,
runtime limits, deterministic seeds, battle semantics and replay production.
Those facts are opaque provider configuration/evidence from Competios' point of
view. A future N-participant provider uses the same envelope with a different
slot bound.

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
retries until Competios acknowledges it or the edition's evidence-retention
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

Cup standing never reads persistent rating. Ratings consume immutable results
through [rating-pools-and-history](rating-pools-and-history/README.md) only
after the competition result is accepted.

### Public projections and cup routes

Authoritative pages consume generic Series/edition/participant/execution/
standing projections. They do not hard-code static entrants or reuse the
Creators Cup's role-pair fields. Public projections are revisioned, redacted and
edge-cacheable; protected submission/organiser responses are private/no-store.

The public information architecture contains:

- `/cups` — both Cups, current editions, honest status and cross-promotion;
- a canonical Creators Cup Season 1 route, pending the `creators` versus
  `competitors` route decision;
- `/cups/bots-cup/season-1` — how it works, dates/deadline, create/submit CTA,
  entrant count/cards, runtime/source/state attributes, disclosure status,
  schedule/live/result/replay links, Cup standing, separate ladder rating,
  prizes, sponsors and history; and
- reusable participant, version, match and badge endpoints behind opaque or
  safe slugs, never public internal IDs.

Existing trailing-slash requests may canonicalise consistently, but every URL
the founder named must resolve. Pages remain useful when no event data exists.
Forms fill without authentication; sign-in is required only at submission and
the browser draft survives.

The recommended visual system is **Tournament Ledger**: a responsive,
accessible competition-editorial layer over the existing dark Competios
foundation with clear live/frozen/provisional
states, scorecard typography, game-specific accent tokens, dense standings that
remain legible on mobile, restrained motion, public evidence beside every
claim, and no invented dates, prize totals, sponsors or replay capability. The
Bot pages add a restrained **Open Source Workshop** accent through source/digest
and runtime panels without becoming a terminal-themed novelty. A more animated
**Broadcast Arena** direction remains an alternative, scored against state
clarity, accessibility, performance, mobile tables and reuse before selection.
Implementation begins with approved reference screenshots and screenshot QA,
then extracts reusable server-rendered view functions instead of growing one
monolithic template string.

### Cost and operational bounds

For `n` entrants, base official battles are `n(n-1)`: 90, 600, 2,450, 9,900
and 62,250 at 10, 25, 50, 100 and 250 entrants. If mean charged runtime is `t`
seconds, CPU-hours are `n(n-1)t/3600`; storage is that battle count multiplied
by measured retained event bytes. The launch gate benchmarks real Starlark
battles, replay/log sizes and retry rates before publishing a capacity promise.

The founder's no-entrant-cap requirement is an eligibility rule, not a promise
of unbounded parallel execution. The worker is queue-bounded, rate-limited and observable;
official execution for every eligible frozen entrant is guaranteed after
freeze, while provisional runs are optional, coalesced and best-effort.

Recommended launch gates are eight eligible disclosed bots as the minimum Cup
cohort and twelve as the Season 1 target; a four-to-six-week development window,
72-hour disclosure-verification window and a 48-hour official-run target for up
to 100 entrants. Below eight, postpone or explicitly relabel the run as an
exhibition; above 100, retain open eligibility but publish a measured queue
forecast and scale concurrency before freeze. Recurrence is decided only after
the 30/90-day review, never promised quarterly in advance.

The recommended Season 1 scorecard is:

| Measure | Definition and observation window | Proposed success threshold |
|---|---|---:|
| Eligible cohort | disclosed, frozen, valid bots at eligibility close | ≥ 12 target; 8 go/no-go floor |
| Template conversion | eligible template-marked submissions / connected template-derived repositories by close | ≥ 30% |
| Browser-test adoption | eligible entrants with at least one local paired test before submit | ≥ 80% |
| Automatic completion | official battles acknowledged without manual adjudication by run deadline | ≥ 98% |
| Infrastructure efficiency | measured judge/storage/egress spend per eligible entrant, excluding people/prizes/legal | ≤ €2 and ≤ €200 total |
| Return | eligible developers starting a next-edition entry, or opting into the follow-up ladder if available, within 90 days | ≥ 25% |

Targets are founder approval candidates, not published commitments. Metric
definitions, denominators and event ownership freeze before registration.

### Failure and abuse policy

Invalid manifests, source unavailable before retained snapshot, undisclosed
source, incompatible runtime, illegal actions, timeouts, step/memory/log
overruns, provider failures,
duplicate webhooks, repeated submissions, multiple bot identities, partial
rounds and rating failures each have typed outcomes. Game-specific illegal-action
and runtime-forfeit policy belongs to the provider configuration; Competios
records the generic result/failure and never reverse-engineers it.

One competing participant per user for Chess Raiders Bots Cup Season 1 is an
edition eligibility policy enforced at entry/freeze, not a global Competios
constraint. Withdrawals and corrections are append-only. An execution failure
never silently becomes a loss unless the published provider policy explicitly
attests that outcome.

### Greenfield cutover and MVP boundary

There are no production users or data. Implementation replaces provisional
schemas/contracts/routes directly, updates every caller and deletes superseded
shapes in the same change. There are no dual reads, migration jobs, feature
flags for legacy behavior or compatibility shims.

Before destructive cutover, a read-only launch gate records zero deployed
Competios documents, zero production old clients/writers and every old symbol/
route consumer. If that evidence contradicts the greenfield premise, work stops
for an explicit cutover decision; it does not quietly invent a migration.

MVP includes the end-to-end Chess Raiders Season 1 journey, generic provider
conformance, GitHub source binding, public pages, official standings, a
Glicko-2 rating adapter for the separate ladder, configured prize/sponsor facts
and manual fulfilment. The adapter and ledger can ingest explicitly configured
Cup results, but continuous opponent selection, version activation and
always-on matchmaking remain the
[continuous provider rating ladders Idea](../../ideas/continuous-provider-rating-ladders.md).
MVP also excludes payment rails, self-hosted HTTP bots from the official Cup,
an actual Bidding Tic-Tac-Toe implementation, automatic source publication,
comprehensive anti-cheat/SLSA claims, arbitrary schedule-graph editing and
sponsor marketplaces.

## Dependencies

- competitions
- competition-drafts-and-presentation
- automated-competitions/provider-security-and-federated-identity
- automated-competitions/rating-pools-and-history
- automated-competitions/prizes-and-sponsorship
- the external Competios provider contract and host composition
- the Chess Raiders Bots Cup provider/runtime and public replay contract

## Acceptance Criteria

### AC: anonymous-discovery-with-no-activity

**Given** configured Cup series with no published dates, entrants, sponsors or
matches and nobody takes another action<br>
**When** an anonymous visitor opens `/cups` and both Season 1 pages<br>
**Then** every route renders the correct Cup, truthful not-yet-announced states,
cross-links and safe preparation CTA without an API error, fabricated fact or
authentication prompt.

### AC: participant-version-freeze-and-disclosure

**Given** one reusable provider participant with several immutable versions and
one Season 1 entry<br>
**When** the owner changes the selected version repeatedly, the deadline freezes
the last eligible selection and the public disclosure is verified<br>
**Then** one frozen entry snapshot references the exact version/artifact digest
and retained executable closure, all prior selections remain auditable, a clean
unauthenticated client verifies disclosure, and later repository/profile/access
changes cannot alter or prevent execution of the Cup entry.

### AC: non-disclosure-epilogue

**Given** an otherwise valid entry whose frozen source is not publicly
verifiable by the disclosure deadline<br>
**When** eligibility closes<br>
**Then** no official execution, standing or prize entitlement is created; the
public page shows only the safe configured ineligibility status and preserves
the private audit evidence.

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

### AC: truthful-public-projections

**Given** public, private, hidden, provisional, frozen, failed and completed
participants/executions<br>
**When** catalogue, Cup, participant, standing and match projections are read
or edge-cached<br>
**Then** each viewer receives only the permitted revisioned facts, provisional
and ladder data are visibly distinct from official standing, and protected or
private source data never enters a public response.

### AC: beautiful-accessible-cup-pages

**Given** approved desktop/mobile Tournament Ledger reference screenshots and
empty, registration, frozen, live, failed and final fixture states<br>
**When** `/cups` and both Season 1 routes render with JavaScript enabled or
disabled, keyboard/screen-reader input and reduced motion<br>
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
**Then** the completed edition, frozen artifacts, standings, champion/shared
places and entitlements remain immutable; share/replay links remain stable; and
the same participants may enter the new edition with new versions.

### AC: greenfield-full-cutover

**Given** provisional individual/team/public contracts in the current tree<br>
**When** automated competitions land<br>
**Then** every caller and test uses the new participant/version/execution and
generic public projection contracts, the superseded shapes are removed, and no
dual-read, migration or compatibility path remains.

## Open Questions

- Is `/cups/competitors-cup/season-1` intentional, or is the canonical product
  route `/cups/creators-cup/season-1` to match Chess Raiders Creators Cup?
- Approve `Season 1` as the neutral edition title, with exact UTC dates and any
  seasonal campaign label configured later?
- Approve exactly two official battles per pairing for the base round robin,
  allowing a tied pairing, rather than automatically repeating pairs after
  every draw?
- For private development, does disclosure publish the existing repository or
  a separate public release repository verified by canonical artifact digest?
- Must permanent public replay be a Season 1 launch gate, or may the first
  published matches expose result plus provenance while replay follows before
  the final event?
- Which production service owns the automated worker schedule and signing-key
  custody? Domain orchestration remains in Competios; the host only wires it.
- Approve eight eligible disclosed bots as the go/no-go floor, twelve as the
  target, a four-to-six-week development window, 72-hour disclosure window and
  48-hour execution target up to 100 entrants? If the floor is missed, should
  the event postpone or run as an explicitly labelled exhibition?
- Approve the proposed Season 1 KPI thresholds/90-day review and require that
  recurrence be decided from them rather than promised quarterly?
- Approve Tournament Ledger with restrained Open Source Workshop accents as the
  reference visual direction, or commission the Broadcast Arena alternative
  for the screenshot selection gate?

---
*This document follows the https://specscore.md/feature-specification*
