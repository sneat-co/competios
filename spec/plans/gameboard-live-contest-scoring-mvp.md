---
format: https://specscore.org/plan-specification
status: Approved
---
# Plan: GameBoard.live contest scoring MVP

**Status:** Approved
**Source Feature:** external-competition-coordination/gameboard-live-contest-scoring
**Date:** 2026-08-15
**Owner:** alex
**Supersedes:** —

## Summary

Deliver one participant-scheduled, two-slot basketball semifinal inside a
knockout of at least four entries. It launches exactly one pre-populated
GameBoard.live game, records its live score, explicitly submits a sealed
authenticated result and fills the configured Competios final slot exactly
once. Publish provider contracts first, keep each domain's authority separate
and prove the whole retry/recovery journey at host level.

## End-to-end journey

| Stage | Actor action or null action | Observable good result | Isolation proof |
|---|---|---|---|
| Unlinked | The organiser has a two-slot semifinal inside a knockout of at least four entries but neither confirms the schedule nor launches scoring. | Both semifinalists see the contest and its final destination; no GameBoard.live game, execution receipt, token or callback exists. | Domain/adapter test asserts zero provider and repository observations before both gates. |
| Launch | The organiser confirms schedule/lineup and explicitly launches GameBoard.live. | One scheduled GameBoard.live game appears with the two frozen names and time; a duplicate launch returns the same game. | Contract + repository vector covers identical retry, changed-body conflict and invalid-authority-before-ledger. |
| Open | The current organiser follows the link. | The scoring board appears with the correct two sides and exact Competios contest association without anybody retyping participants. | GameBoard Playwright assertion starts from the Competios-issued link and inspects pre-populated sides. |
| Live | The organiser starts and scores the game. | GameBoard.live is live; an authenticated start reaches Competios; the other actor sees a truthful linked/live state. | Outbox test drops/retries start delivery and reads both viewer-safe projections. |
| Final, no action | The scorer marks final and does nothing else. | GameBoard.live shows “ready to submit”; Competios remains awaiting result and no next-round slot changes. | Whole-journey checkpoint queries the bracket before submit. |
| Submit | The scorer reviews and chooses **Submit result to Competios**. | The exact final snapshot is sealed and one durable completion item exists; another click is a replay. | Atomicity/fault-injection test fails before and after commit boundaries and asserts zero-or-one sealed item. |
| Advance | Competios authenticates and accepts the ordered placement. | Rank one fills the mapped next-round slot; the other entry remains in immutable history and is derived as eliminated. | Existing progression conformance runs through immutable slot IDs, never names, plus loser-absence assertion. |
| Share epilogue | One participant shares the GameBoard.live recap. | A viewer reaches the same final game and bracket; sharing mutates nothing. | Browser/public-read test compares state digests before and after share navigation. |
| Leave epilogue | Another participant closes and later returns. | The same final score, result history and progressed bracket remain without another actor action. | Repository restart/reload test compares terminal projections. |
| Recovery | The first completion acknowledgement is lost or its token expires. | GameBoard.live retries the exact sealed body with fresh transport authority and both products converge once. | Host test deliberately loses acknowledgement, rotates transport authority and asserts one result/history/progression mutation. |
| Tie/cancel | A tie crosses the cutoff or the game is cancelled. | No arbitrary qualifier advances; tiebreak/adjudication remains visible with evidence preserved. | Negative journey covers tied placements, cancellation and late callback. |

## Approach

Inventory the already-published execution/grant contract and both repositories'
game/authority models before changing any wire type. Reuse Competios's existing
execution-event ingress, immutable result ledger and
`fillQualificationDestinations()` path. Add only the data and routing missing
for a human-scored GameBoard.live provider: immutable slot presentation,
optional terminal evidence, exact provider/trust registries, linked-game
binding, current scorer authority, explicit submission and a durable ordered
outbox.

Release provider contracts before consumers. `ext-competios` stays dependency-
free wire vocabulary and conformance. `ext-gameboard` owns only stable public
linked-game/control/sync contracts. Competios and GameBoard.live then adopt the
exact published revisions in isolated WB worktrees. `sneat-go` gets only
composition, secrets, routes and scheduling after both module releases exist.

The implementation scope floor is the entire journey from frozen Competios
slot IDs through one real GameBoard.live terminal snapshot to a populated next-
round slot, including lost-acknowledgement retry and visible final/no-submit
state. A size, lint, coverage or timeout guard must not be satisfied by dropping
the UI, durable outbox, authority checks, independent Chess routing or host-
level proof. If that floor cannot land safely, stop and report the exact
architectural blocker and trade-off.

The first slice uses an explicit launch, current organiser/series-manager scorer
authority and a correction lock after submission. The canonical Sportius game
identity is `basketball`; the GameBoard.live-owned ruleset version is
`gameboard-live-basketball-2026-08`. The adapter name is never used as the game
identity.

## Tasks

### Task 1: Inventory consumers and freeze the two-provider contract

**Id:** task-1
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:chess-and-gameboard-providers-route-independently, external-competition-coordination/gameboard-live-contest-scoring#ac:public-projections-leak-no-authority-data
**Depends-On:** —
**Status:** planning

Inventory every `ext-competios` execution request/event fixture and consumer,
Competios provider/callback-policy caller, GameBoard.live game/scorer/final
mutation, `ext-gameboard` DTO and Sneat Go composition point. Confirm the
approved basketball game/ruleset owner and identifiers, current deployed-data
compatibility, launch/result trust subjects, public/private field boundary and
the exact two-slot mapping. Freeze stable JSON/digest fixtures and adversarial
wrong-provider/game/adapter/slot/order/purpose vectors before implementation.

### Task 2: Publish immutable slot presentation and terminal evidence

**Id:** task-2
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:linked-contest-creates-one-gameboard-game, external-competition-coordination/gameboard-live-contest-scoring#ac:linked-game-replays-idempotently
**Depends-On:** 1
**Status:** planning

In an isolated `ext-competios` worktree, add bounded viewer-safe `DisplayName`
presentation to participant-scheduled slots and optional terminal evidence for
the GameBoard.live final-state/event-log digest. Preserve existing Chess
requests when fields are absent. Extend canonical fixtures, negative
conformance and a deliberately bad provider proving wrong game, adapter, slot
count, placement order and grant purpose are rejected. Verify, merge, publish
the exact contract revision and clean the worktree before either consumer pins
it.

### Task 3: Route Competios providers and callback trust exactly

**Id:** task-3
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:chess-and-gameboard-providers-route-independently, external-competition-coordination/gameboard-live-contest-scoring#ac:submitted-result-advances-the-bracket, external-competition-coordination/gameboard-live-contest-scoring#ac:tie-or-cancellation-never-invents-a-qualifier
**Depends-On:** 2
**Status:** planning

In an isolated `competios` worktree, replace the single hard-wired execution
provider and callback subject with fail-closed resolvers keyed by frozen game,
provider and adapter policy. Give Chess Raiders and GameBoard.live separate
subjects/keys. Populate immutable slot presentation, store the linked receipt,
project viewer-safe link/status and keep the existing execution ingress,
idempotency, result ledger and qualification-destination logic. Prove unknown
provider, cross-subject, result-before-start, conflicting retry, tie,
cancellation and post-adjudication callbacks advance nobody.

### Task 4: Publish the narrow GameBoard.live linkage contract

**Id:** task-4
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:public-projections-leak-no-authority-data
**Depends-On:** 1
**Status:** planning

In an isolated `ext-gameboard` worktree, define public linked-competition and
submission-sync DTOs plus the narrow stable external-control authorization
request/port shared across repositories, if one is needed. Keep bearer tokens,
callback commands/bodies, signing data and durable outbox internals out of
public DTOs. Add compatibility/negative fixtures, publish the exact contract
revision and clean before GameBoard.live adopts it.

### Task 5: Create one authorised, idempotent linked GameBoard.live game

**Id:** task-5
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:linked-contest-creates-one-gameboard-game, external-competition-coordination/gameboard-live-contest-scoring#ac:linked-game-replays-idempotently, external-competition-coordination/gameboard-live-contest-scoring#ac:linked-game-authority-is-current
**Depends-On:** 2, 4
**Status:** planning

In an isolated `gameboard` worktree, implement authenticated Competios execution
ingress for exactly two participant-scheduled basketball slots. Validate launch
authority before the command ledger; create/replay one linked game from stable
slot IDs and immutable labels; conflict on changed content. Authorise control
mutations from current organiser/series-manager authority rather than browser
roles, possession of a public link or synthetic creator identity. Persist only
the association and viewer-safe receipt required by each product.

### Task 6: Seal explicit result submission and durable ordered delivery

**Id:** task-6
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:live-status-is-visible-in-both-products, external-competition-coordination/gameboard-live-contest-scoring#ac:final-without-submit-does-not-advance, external-competition-coordination/gameboard-live-contest-scoring#ac:callback-loss-replays-the-exact-result
**Depends-On:** 3, 5
**Status:** planning

Add one ordered start/completion outbox with leases and bounded backoff. Starting
the linked game enqueues one start event. Finalisation validates and displays
the terminal score but enqueues no result. Explicit submission atomically seals
the ordered event fold, final score, immutable side/slot binding and digest,
locks ordinary scoring mutation and enqueues one completion event. Retry the
exact command/body with fresh transport authority after unknown outcome; add
fault-injection tests proving atomic zero-or-one behavior and stable receipt.

### Task 7: Deliver the connected scorer and public result experience

**Id:** task-7
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:live-status-is-visible-in-both-products, external-competition-coordination/gameboard-live-contest-scoring#ac:final-without-submit-does-not-advance, external-competition-coordination/gameboard-live-contest-scoring#ac:share-and-leave-epilogues-preserve-identical-history
**Depends-On:** 5, 6
**Status:** planning

Map the GameBoard.live UI journey before editing it: Competios link → existing
pre-populated board → live scoring → final/ready-to-submit → explicit submit →
synced result/recap, with retry/error and share/leave epilogues. Show the
Competios association and sync status in GameBoard.live, and the viewer-safe
GameBoard.live link/status in Competios's available API/public projection.
Preserve drafts/state across auth where a form submits, meet accessibility and
responsive behavior, and add a Playwright test for the visible scorer journey.

### Task 8: Bind services in Sneat Go without moving domain logic

**Id:** task-8
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:chess-and-gameboard-providers-route-independently, external-competition-coordination/gameboard-live-contest-scoring#ac:callback-loss-replays-the-exact-result
**Depends-On:** 3, 6
**Status:** planning

After reading `sneat-go/AGENTS.md`, use a dedicated Sneat Go WB worktree to pin
the released Competios and GameBoard.live modules and bind only provider
resolvers, authorities, separate secrets/subjects, routes and outbox sweep
scheduling. Add composition tests proving separate Chess Raiders/GameBoard.live
routing. Put no game model, scorer rule, persistence, result mapping, retry
policy or bot handler in the host.

### Task 9: Prove the full game-to-bracket journey

**Id:** task-9
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:linked-contest-creates-one-gameboard-game, external-competition-coordination/gameboard-live-contest-scoring#ac:linked-game-replays-idempotently, external-competition-coordination/gameboard-live-contest-scoring#ac:linked-game-authority-is-current, external-competition-coordination/gameboard-live-contest-scoring#ac:live-status-is-visible-in-both-products, external-competition-coordination/gameboard-live-contest-scoring#ac:final-without-submit-does-not-advance, external-competition-coordination/gameboard-live-contest-scoring#ac:submitted-result-advances-the-bracket, external-competition-coordination/gameboard-live-contest-scoring#ac:tie-or-cancellation-never-invents-a-qualifier, external-competition-coordination/gameboard-live-contest-scoring#ac:callback-loss-replays-the-exact-result, external-competition-coordination/gameboard-live-contest-scoring#ac:chess-and-gameboard-providers-route-independently, external-competition-coordination/gameboard-live-contest-scoring#ac:public-projections-leak-no-authority-data, external-competition-coordination/gameboard-live-contest-scoring#ac:share-and-leave-epilogues-preserve-identical-history
**Depends-On:** 7, 8
**Status:** planning

Run one host-level integration using real Competios and GameBoard.live services,
the published contract/grant implementations and DALgo memory or Firestore-
emulator stores:

`lock bracket → confirm schedule/lineup → launch → open existing board → live →
score → final → assert no advancement → submit → lose first acknowledgement →
retry with fresh authority → assert next-round slot populated once`.

Add tied/cancelled, revoked scorer, wrong provider/subject, changed-body retry,
post-submit mutation and public-leak negatives. Run the GameBoard.live Playwright
journey and all affected repositories' complete pre-push verification. Preserve
the red-before-green regression evidence for every newly guarded defect.

### Task 10: Reconcile truthful product copy and land provider-first

**Id:** task-10
**Verifies:** external-competition-coordination/gameboard-live-contest-scoring#ac:share-and-leave-epilogues-preserve-identical-history
**Depends-On:** 9
**Status:** planning

Only after the exact whole-journey proof passes, update the Competios homepage
GameBoard.live section from “not connected yet” to the bounded shipped claim
for supported basketball contests; retain the authority/scope caveats and make
no arbitrary board-game claim. Merge and publish in dependency order, observe
exact-head and post-merge CI for every repository, then use WB cleanup dry-run
and apply to remove all feature branches/worktrees. Reconcile task/Plan/Feature
statuses only through SpecScore commands with remote receipts as evidence.

## Open Questions

No plan-local product questions. Task 1 validates the approved identifiers and
current-authority implementation details against their owning contracts. Any
discovery that conflicts with explicit launch, organiser/series-manager scorer
authority, correction lock after submission, or the approved game/ruleset
identities returns to the Feature rather than silently changing or narrowing
the plan.

---
*This document follows the https://specscore.org/plan-specification*
