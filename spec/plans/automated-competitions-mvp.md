---
format: https://specscore.org/plan-specification
status: Approved
---
# Plan: Competios automated competitions MVP

**Status:** Approved
**Source Feature:** automated-competitions
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —
**Parent:** chess-raiders-bots-cup-platform

## Summary

Implement the Competios-owned half of the cross-repository Bots Cup: reusable
participants and immutable versions, GitHub source binding/freeze/disclosure,
provider-executed contests with scoped tokens and a durable worker, complete
round-robin standings, separate rating history, configured prize/sponsor facts,
and authoritative generic public projections/pages.

The plan is a child of the source-less
[Chess Raiders Bots Cup platform](chess-raiders-bots-cup-platform.md) master.
It does not implement Chess rules, bot code, execution limits or replay; those
arrive through the Chess provider contract.

Detailed child-Feature delivery lives in:

- [provider security and federated identity](provider-security-and-federated-identity.md);
- [rating pools and history](rating-pools-and-history.md); and
- [prizes and sponsorship](prizes-and-sponsorship.md).

## End-to-end journey

| Stage | Actor action or null action | Observable good result for all affected actors | Isolation proof |
|---|---|---|---|
| Empty discovery | A spectator opens `/cups` and both canonical Season 1 Event pages before anyone configures dates, entrants or prizes. | The visitor sees both real Cups, honest unannounced/empty states and a safe preparation CTA; each registered `/cups/.../season-1` alias redirects to the same redacted Event and no organiser/private fact or auth prompt appears. | Public Event/Tournament projection + Worker canonical/alias route test with an empty API fixture and no upstream mutation. |
| Prepare | A developer follows the template/Bot Lab path without signing in. | Competios creates no participant, entry, rating or server execution; the browser draft remains available for later submit. | Browser test asserts zero protected calls and preserved local draft. |
| Save and submit | The developer signs in only at save/submit, links one repository and selects versions A, B, then C. | The developer resumes the draft; Competios sees one participant/entry with append-only version history; organisers see only permitted eligibility state. | Command/idempotency/API test plus cross-session browser test. |
| Freeze and disclose | The deadline passes and the developer takes no further action. | Chess retains C as the sole immutable artifact authority; the terms permit Chess publication of its exact source closure, and the owner makes the submitted repository public before official-result finalisation; a private entry becomes safely ineligible for official Cup result/standing and prize. | Bounded-manifest-fetch/plan/exact-entry-fetch/validate-retain/disclosure-match/publication-receipt conformance, including repository deletion after snapshot and proof that Competios retains no source bytes. |
| Automatic run | Nobody schedules a match; the worker claims each pairing. | Entrants and spectators see truthful scheduled/queued/running/failed lifecycle status only, never a live board or move feed; the game receives one exact token-bound request; the organiser sees lease/retry health without a ToGethered fact. | Worker/provider/token tests plus another-actor public-status-only assertion. |
| Completion | Starts/results arrive. | Cup standings become final from Cup results; each accepted official game immediately has an immutable event-log digest and game-approved terminal public replay linked from its result/match page; any persistent ladder rating remains separately labelled and is unchanged by Season 1 Cup results; tied prizes derive once; failures remain adjudicable. | Result/replay public-projection test plus pure standing/prize vectors. |
| Divergent epilogues | One entrant shares/replays, one simply leaves, and an organiser opens the next Event/Tournament. | Both entrants retain identical immutable history; only the share branch emits a share event; the new Event reuses participant identities but not frozen versions/results. | Cross-repository E2E covers share, leave, non-disclosure, callback loss and next-Event branches. |

## Approach

Prove the narrow greenfield premise for provisional automated Participant,
ParticipantVersion and execution records, then cut over those domain/contracts,
orchestration and derived ledgers. Their zero-data/zero-client evidence permits
one coordinated replacement without dual reads or migration.

Series/Edition/Competition is not greenfield. `event-and-tournament-model` owns
its provider-first Series/Event/Tournament contract, wrapper/mapping migration,
route registry, visibility-safe aliases and zero-caller retirement gate. The
current Edition vocabulary in this Plan is pre-cutover storage only. Tasks 10,
12, 14 and 15 must target Series → Event → Tournament → mapped Competition and
cannot execute their public-contract/canonical-route work until that cutover
gate is satisfied.

The implementation keeps one list beside each authority:

- participant/version/entry validation in the Competios domain;
- provider/token semantics in the external contract and conformance suite;
- game-specific eligibility in the provider receipt;
- result-derived standing/rating/prize calculation in pure Competios services;
  and
- viewer-safe fields in one generic public projection mapped by API and web.

Domain and web work can run in parallel after the new contracts compile. The
GitHub inbox/source resolver can run beside the execution worker because both
produce immutable receipts. Rating and prize derivation wait for the accepted
result/standing schema. One merger lane batches compatible branches onto a
single integration candidate and runs the complete pre-push path once.

## Tasks

### Task 1: Prove automated-record greenfield and replace participant/version/entry aggregates

**Id:** task-1
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure, automated-competitions#ac:automated-contract-cutover-on-event-model
**Depends-On:** —
**Status:** planning

First record deployed automated Participant/version/execution document counts,
their production readers/writers and every old automated wire symbol across
Competios, games and host composition. Do not treat Series/Edition/Competition
or route consumers as zero-data. Proceed with direct automated-shape replacement
only on zero-data/zero-old-client evidence; otherwise stop for a founder
decision. Then refactor `backend/competios` from individual/team-only references to the
discriminated reusable `Participant` (`person`, `team`, `provider-entity`),
immutable `ParticipantVersion`, entry selection history and frozen snapshots.
Preserve person/team authority and roster invariants through the new shape.
Update repository interfaces, versioned envelopes, snapshots, fixtures and
every caller together; remove old fields rather than translating deployed
records, while retaining fail-closed unsupported-envelope-version behavior.

### Task 2: Accept execution-policy foundation and add round-robin graph

**Id:** task-2
**Verifies:** automated-competitions#ac:unattended-provider-execution, automated-competitions#ac:fixed-round-robin-standing
**Depends-On:** 1
**Status:** planning

Accept the
[execution-policy foundation child](automated-execution-policy-foundation.md)
receipt proving human scheduling remains isolated, then implement this
Feature's fixed complete two-sided round-robin generation and immutable
provider/run-window/configuration references. Pure domain tests prove
`n(n-1)` battles, slot uniqueness, side-pair metadata, cancellation and post-
freeze configuration immutability. This task authors no second execution-policy
implementation.

### Task 3: Consume the external provider and bilateral token contracts

**Id:** task-3
**Verifies:** automated-competitions#ac:two-provider-conformance, automated-competitions#ac:unattended-provider-execution
**Depends-On:** 2
**Status:** planning

Integrate the published external Competios automated execution contract v1 and
token types. Register provider/adapter/issuer/audience/JWKS metadata; implement
game-issued exact-operation execution/validation-token acquisition and
Competios-issued exact-operation start/result-token issuance/validation with
isolated key sets, replay receipts and rotation. Run the shared suite against
Chess, an independently implemented Bidding Tic-Tac-Toe fake, a three-slot
synthetic provider and a deliberately bad provider/token verifier.
The child [provider-security plan](provider-security-and-federated-identity.md)
owns detailed auth/identity task and acceptance-criterion coverage.

### Task 4: Build the GitHub App inbox and transient fixed-commit resolver

**Id:** task-4
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure
**Depends-On:** 1, 3
**Status:** planning

Create least-privilege GitHub App installation/repository bindings, HMAC-verified
raw webhook inbox keyed by delivery GUID, coalescing worker and periodic
reconciliation. Resolve full commits and persist only repository node/commit/
manifest-path/installation metadata. First transiently fetch only the bounded
raw manifest, preserving repository/commit/path/kind and raw digest as source
identity without persisting bytes. Obtain a game-issued manifest-plan grant
bound to that identity/digest/limit, send the transient raw manifest to Chess
without any GitHub credential, and receive canonical paths, expected entry
kinds, limits and plan digest. Then transiently fetch only those exact planned
Git tree entries with their raw bytes and kinds. Never materialise, cache, log,
persist or publish a source closure in Competios. Do not call validation/
retention yet, write participant repositories or log tokens/private source.

### Task 5: Implement deadline freeze and disclosure eligibility

**Id:** task-5
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure, automated-competitions#ac:non-disclosure-epilogue
**Depends-On:** 1, 3, 4
**Status:** planning

Add idempotent exact Tournament/Competition deadline/freeze commands, bounded
worker scheduling, latest-eligible selection semantics and separate disclosure verification.
Allow private development until the deadline. At freeze, use the
validate-and-retain grant to send the transient planned candidate to Chess
Raiders and store only its artifact digest/receipt. Use the participation terms
to authorise Chess publication after the deadline. Require the owner to make
that submitted repository public before official results are finalised or
published; this is a
task entry gate for official Cup result/standing and prize entitlement.
Obtain a clean unauthenticated fixed-commit candidate, send it under the
disclosure-match grant, and derive eligibility only from Chess's
digest-bound disclosure receipt. After the deadline request exact publication
from Chess under the exact-publish grant and store only the immutable public URL
receipt. Tests cover repeated
submissions, one-bot-per-user policy, private-repo App access, source deletion
after Chess retention, rewritten branches, attribution/licence failure,
failure to make the submitted repository public before the gate, withdrawal and
adjudicated correction, plus attempts to retain a source copy or launch from a
live GitHub ref in Competios.

### Task 6: Implement the durable automated execution worker

**Id:** task-6
**Verifies:** automated-competitions#ac:unattended-provider-execution, automated-competitions#ac:two-provider-conformance, automated-competitions#ac:callback-loss-is-recoverable, automated-competitions#ac:bots-cup-status-only-until-terminal-replay
**Depends-On:** 2, 3, 5
**Status:** planning

Follow the existing qualification-outbox repair pattern: deployment/job/purpose
authority, deterministic bounded pages, claim leases, exact payload digest,
reserve/call/bind receipts, retry/backoff and observable terminal conflict.
Accept authenticated start before result and keep business command receipts
separate from transport-token replay. Implement memory and Firestore adapters
through the same positive/negative conformance suite. Add retained provider-
outbox replay, callback watchdog, `awaiting-adjudication` and late-after-cancel/
void rejection; no migration worker is created. On accepted Chess result,
persist and project the provider's immutable event-log digest and replay
reference immediately; Chess, not Competios, materialises the terminal replay
from its sealed authoritative log. Before that terminal transition, expose only
truthful lifecycle status, never a live board or move feed. A typed `replay-processing` or
`replay-unavailable` publication fault retries durably and cannot mutate or
erase the accepted result.

### Task 7: Derive pairing points, tie-breaks and immutable standings

**Id:** task-7
**Verifies:** automated-competitions#ac:fixed-round-robin-standing, automated-competitions#ac:complete-and-divergent-epilogues
**Depends-On:** 2, 6
**Status:** planning

Implement frozen 3/1/0 pairing points, direct-encounter mini-table,
Sonneborn–Berger under the published convention, official battle wins, shared
places and optional one two-battle title playoff. Keep raw battle score,
pairing result and league points distinct. Golden schedules/results cover odd/
even fields, ties, failed/void/adjudicated battles and deterministic
recalculation.

### Task 8: Deliver rating pools, ledger and Glicko-2 adapter

**Id:** task-8
**Verifies:** automated-competitions#ac:rating-is-separate-and-recoverable
**Depends-On:** 6
**Status:** planning

Implement versioned pool configuration, immutable result-to-rating outbox,
pool-wide canonical periods/events, late-result/correction policy, disposable
current/history snapshots and checksum recalculation. Add the pure Glicko-2
adapter with published reference vectors,
draw/inactivity/provisional cases and a bad adapter. Expose rating separately
from Cup standing; do not add runtime/source-specific columns.
The child [rating plan](rating-pools-and-history.md) owns algorithm/ledger/
projection detail and every rating-Feature acceptance criterion.

### Task 9: Deliver prize, sponsor and manual fulfilment facts

**Id:** task-9
**Verifies:** automated-competitions#ac:complete-and-divergent-epilogues
**Depends-On:** 7
**Status:** planning

Implement confirmed/pending contributions, frozen allocation versions,
divisible tie pooling/splitting, explicit indivisible policy, immutable
entitlements and private manual fulfilment audit. Redact delivery/tax/voucher
facts. Sponsor association grants no organiser authority. Do not call a wallet
or payment service.
The child [prize/sponsor plan](prizes-and-sponsorship.md) owns entitlement,
privacy, sponsor-authority and fulfilment acceptance coverage.

### Task 10: Replace CRCC-shaped generic public projections

**Id:** task-10
**Verifies:** automated-competitions#ac:truthful-public-projections, automated-competitions#ac:automated-contract-cutover-on-event-model
**Depends-On:** 1, 2, 5, 7, 8, 9
**Status:** planning

After the Event-model provider and migration contracts are published, refactor
`backend/api4competiosapp`, `backend/series` presentation contracts and
TypeScript mirrors into generic Series/Event/Tournament/participant/version/
execution/standing/rating/prize projections. Resolve every entry and execution
through the exact immutable Tournament→Competition mapping. Keep creator-program
role-pair fields only in the Creators Cup extension. Define canonical Event,
Tournament, participant, match and badge targets, revision-safe ETags and strict
public/private redaction in one source of truth; delete old generic creator-
shaped fields only after the Event migration's zero-Edition-caller gate.

### Task 11: Add participant/submission/organiser application APIs

**Id:** task-11
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure, automated-competitions#ac:truthful-public-projections
**Depends-On:** 1, 3, 4, 5, 10
**Status:** planning

Expose protected commands and projections for participant creation/linking,
repository connection, version selection, entry submit/update/withdraw,
disclosure, organiser freeze/execution/adjudication and entitlement fulfilment.
Use Firebase/shared identity by default and OIDC-linked canonical subjects for
approved independent games. Draft forms remain client-local until submit;
current authority is checked before idempotent receipt detail.

### Task 12: Build `/cups` and both canonical Season 1 Event pages from real data

**Id:** task-12
**Verifies:** automated-competitions#ac:anonymous-discovery-with-no-activity, automated-competitions#ac:truthful-public-projections, automated-competitions#ac:beautiful-accessible-cup-pages, automated-competitions#ac:bots-cup-status-only-until-terminal-replay
**Depends-On:** 10, 11
**Status:** planning

Refactor `web/src/worker.ts` into reusable server-rendered view modules and
implement `/cups`, `/events/creators-cup/season-1` and
`/events/bots-cup/season-1` from Event/Tournament projections. Register
`/cups/creators-cup/season-1` and `/cups/bots-cup/season-1` as public `308`
aliases under the global route registry. Do not implement or redirect
`/cups/competitors-cup/season-1` or a corresponding Event route; apply the Event
model's complete normalisation, collision and visibility policy. Render truthful
empty/configured/live/final states, registration,
entrants, source/disclosure, schedule and result/match replay links, standings,
separate rating, prizes/sponsors/history and cross-promotion. A running Bots
Cup match renders lifecycle status only—never a live board or move feed. The accepted-game
view links terminal replay immediately; it renders only a truthful typed
processing/unavailable state while the durable provider-publication retry is
active, never a planned replay embargo. Implement the selected reference
direction in design tokens/components with keyboard, screen-reader, mobile,
reduced-motion, screenshot and no-JavaScript coverage.

### Task 13: Add observability, abuse controls and operational consoles

**Id:** task-13
**Verifies:** automated-competitions#ac:non-disclosure-epilogue, automated-competitions#ac:unattended-provider-execution, automated-competitions#ac:callback-loss-is-recoverable
**Depends-On:** 4, 5, 6, 8, 9, 11
**Status:** planning

Add bounded/rate-limited GitHub, token, execution, rating and fulfilment
operations with dashboards/alerts for inbox lag, eligibility failures, queue
age, lease recovery, auth verdicts, provider latency/failure, result conflicts,
rating backlog, public projection staleness and private-data leakage canaries.
Organiser consoles operate on sealed choices and never require internal IDs.

### Task 14: Prove the full journey and divergent epilogues

**Id:** task-14
**Verifies:** automated-competitions#ac:anonymous-discovery-with-no-activity, automated-competitions#ac:non-disclosure-epilogue, automated-competitions#ac:fixed-round-robin-standing, automated-competitions#ac:complete-and-divergent-epilogues, automated-competitions#ac:beautiful-accessible-cup-pages, automated-competitions#ac:callback-loss-is-recoverable, automated-competitions#ac:bots-cup-status-only-until-terminal-replay
**Depends-On:** 6, 7, 8, 9, 12, 13
**Status:** planning

Add one real cross-repository E2E: empty public Cups → template bot source →
shared/game sign-in at submit → immutable updates → freeze/disclose → automatic
two-bot games → status-only running projection → accepted result → immediate terminal replay/result link → standing/rating/prizes → history/share. Run
parallel non-disclosure, token expiry/replay, provider failure, rating outage,
wrong issuer/audience/type/scope, cross-contest token swap, key-rotation overlap,
source disappearance after retained snapshot, callback outage/operator replay,
late result after cancel, result-to-replay publication/materialisation fault and
durable retry without result mutation, tie/shared-prize, creator cross-link and
leave-without-action branches, then create the next Event/Tournament without
reusing frozen versions or results. Assert canonical Event/Tournament routes,
durable commands/receipts and what the other actor sees.

### Task 15: Publish Competios releases and accept host deployment

**Id:** task-15
**Verifies:** automated-competitions#ac:automated-contract-cutover-on-event-model, automated-competitions#ac:complete-and-divergent-epilogues
**Depends-On:** 14
**Status:** planning

Publish the Competios contract/module revisions and its product-owned
Cloudflare/API surfaces in dependency order, plus the exact provider metadata,
issuer/verifier/JWKS, secret-reference and job requirements consumed by the
Sneat Go child. Accept that child's remote receipt for host files and deployed
configuration; this task authors none of them. Prove no superseded automated
schema caller remains, no Edition writer/non-alias reader remains, and old
public paths survive only as visibility-safe registered aliases. Run the
complete WB/pre-push/CI and live safe probes, merge/push, observe post-merge CI
and clean every task worktree/branch.

## Open Questions

No plan-local product questions. Decisions remain beside their owning Feature:
[Automated competitions](../features/automated-competitions/README.md#open-questions),
[provider security](../features/automated-competitions/provider-security-and-federated-identity/README.md#open-questions),
[ratings](../features/automated-competitions/rating-pools-and-history/README.md#open-questions)
and [prizes](../features/automated-competitions/prizes-and-sponsorship/README.md#open-questions).

---
*This document follows the https://specscore.org/plan-specification*
