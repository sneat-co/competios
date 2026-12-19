---
format: https://specscore.org/feature-specification
status: Approved
---

# Feature: GameBoard.live contest scoring

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination/gameboard-live-contest-scoring?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination/gameboard-live-contest-scoring?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination/gameboard-live-contest-scoring?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination/gameboard-live-contest-scoring?op=request-change) |
**Status:** Approved
**Source Ideas:** gameboard-live-contest-scoring
**Date:** 2026-08-15
**Owner:** alex
**Supersedes:** —

## Summary

Create one correctly populated GameBoard.live game from a supported Competios
contest and accept its authenticated, explicitly submitted final result so the
bracket progresses exactly once.

## Problem

A Competios organiser currently has to copy the scheduled participants into a
live scoreboard, then copy the final outcome back into Competios. The two
systems can drift by participant, score or timing, and a lost or repeated
submission can produce uncertainty precisely when the bracket should advance.

The products already have complementary authorities. Competios owns the
competition, frozen entry slots, schedule, result ledger, adjudication,
qualification destinations and public bracket. GameBoard.live owns the scorer,
clock, live scoring events, game-day display and terminal score for one game.
The missing capability is a fail-closed, replay-safe exchange between them.

This Feature is a child of External competition coordination. It reuses the
generic Competios execution contract and result/progression pipeline; it does
not belong to Automated Competitions, because a human runs and scores this
participant-scheduled game.

## End-to-end journey

| Stage | Actor action or null action | Observable good result |
|---|---|---|
| Unlinked | A two-slot semifinal exists inside a knockout of at least four entries, but scheduling is not confirmed and nobody launches it. | No GameBoard.live game, launch token, execution receipt or callback exists. The bracket truthfully remains scheduled-but-unlinked. |
| Launch | The organiser confirms the schedule and frozen lineup, selects GameBoard.live and launches it. | Exactly one scheduled GameBoard.live game appears with the two frozen entry names and time; retrying the same launch returns the same game and link. |
| Open | The authorised scorer follows the GameBoard.live link without recreating either side. | The board exists immediately and identifies the exact Competios contest and immutable participant-slot binding. |
| Live | The scorer starts and records play. | GameBoard.live becomes live; an authenticated start event reaches Competios; organiser and spectator projections show a truthful linked/live state. |
| Final, no submit | The scorer marks the game final and takes no further action. | GameBoard.live shows the final score as ready to submit; Competios remains started/awaiting result and advances nobody. |
| Submit | The scorer chooses **Submit result to Competios**. | GameBoard.live atomically seals that terminal snapshot and one durable completion callback. Repeated clicks or delivery retries cannot create a second official result. |
| Progress | Competios accepts the authenticated ordered placements. | The rank-one entry fills the mapped next-round slot. The other entry remains in immutable result history and is derived as eliminated because it fills no downstream slot. |
| Share epilogue | One participant shares the GameBoard.live recap or Competios result. | Every viewer reaches the same linked final game and bracket state; sharing changes no competition state. |
| Leave epilogue | Another participant or the organiser closes the page. | The same final score, result history and bracket progression remain durable without another action. |
| Recovery | Callback delivery or its acknowledgement fails, or transport authority expires. | GameBoard.live retains the exact sealed event, retries it with fresh transport authority, and Competios converges on the original acknowledgement exactly once. |
| Tie/cancel | The final score is tied across the qualification cutoff, or the game is cancelled. | No arbitrary qualifier advances; Competios exposes tiebreak or adjudication state and preserves the game evidence. |

## Behavior

### Authority and identity

#### REQ: authority-stays-separated

Competios is the only authority for competition identity, entrants, immutable
slot order, schedules, result acceptance, adjudication, standings and bracket
progression. GameBoard.live is the only authority for live-score events, clock,
scorer permissions, terminal score and the submitted game snapshot.

The Competition `GameID` identifies the actual sport/game. GameBoard.live is a
provider/adapter identity and must not be stored as the game itself. Result
mapping uses frozen slot IDs and provider-side IDs; it never matches mutable
display names.

For the MVP, only a current Competios organiser or series manager may score the
linked game. GameBoard.live checks current server-side authority on every
control mutation. Browser-supplied roles, a synthetic `CreatedBy` identity and
possession of a public link are insufficient.

#### REQ: provider-and-callback-trust-route-exactly

Competios resolves the launch provider and callback trust policy from the
frozen game/provider/adapter policy. GameBoard.live and Chess Raiders use
separate exact provider identities, callback subjects and signing keys. An
unknown or mismatched combination fails before a launch reservation or result
mutation; no single global provider or callback subject remains.

### Linked-game launch

#### REQ: launch-one-frozen-game

An explicit organiser launch is allowed only after the participant-scheduled
contest has a confirmed time and exactly two frozen entry slots supported by
the basketball adapter. The execution request includes stable slot IDs,
bounded immutable display names, scheduled time, actual game/ruleset identity,
contest identity, adapter identity and exact request/command identity.

GameBoard.live authenticates and authorises the request before consulting its
command ledger. A first valid command creates one linked scheduled game; the
same command and canonical body return the same receipt/link; changed content
under the command conflicts. Invalid tokens cannot probe whether a command or
game exists.

The generic Competios execution contract remains N-slot. The GameBoard.live
basketball adapter rejects any count other than two without weakening existing
Chess-provider fixtures.

### Live state and explicit submission

#### REQ: start-is-replay-safe-and-visible

When the scorekeeper starts the linked game, GameBoard.live records the live
transition and enqueues one authenticated `started` event. Delivery is durable
and ordered before completion. The same command/body may replay, but a conflict
cannot replace the stored state. Both products expose a viewer-safe linked/live
projection without exposing authority or callback data.

#### REQ: final-does-not-imply-submit

Marking a GameBoard.live game final validates and displays its terminal score,
but creates no Competios result event. The game remains visibly “ready to
submit,” while the Competios contest remains started and awaiting result.

The explicit submit action atomically captures the ordered event fold, final
score, immutable slot mapping and terminal evidence digest, locks that snapshot
against ordinary scoring mutation, and enqueues exactly one completion event.
If the atomic operation cannot complete, neither the lock nor callback exists.

#### REQ: accepted-result-progresses-once

Competios authenticates the callback, reauthorises the stored contest/provider/
slot binding and accepts the ordered placements through its existing immutable
result pipeline. Rank one fills the configured qualification destination; the
other entry remains historical and appears in no winner destination. The
domain does not add a generic mutable `loser` flag.

A tie crossing the qualification cutoff moves to existing tiebreak state. A
cancellation, wrong slot, wrong order, result-before-start, conflicting command
reuse or callback after incompatible adjudication fails closed and advances no
entry.

### Delivery, correction and public safety

#### REQ: completion-delivery-is-durable

GameBoard.live owns a durable ordered start/completion outbox with leases,
bounded retry/backoff and exact command/body replay. An expired transport token
may be replaced, but the sealed business event cannot change. A lost
acknowledgement therefore converges to the same Competios receipt without a
second result.

After successful submission, ordinary GameBoard.live score edits are rejected.
A real correction uses an explicit Competios void/replay/forfeit adjudication
path and creates new recorded facts; it never silently replaces the accepted
result. GameBoard.live may retain the original terminal evidence for that audit.

#### REQ: cross-links-are-viewer-safe

Competios fixtures expose the linked GameBoard.live URL and viewer-safe status.
GameBoard.live exposes its Competios association and result-sync status. Public
reads contain no bearer token, grant, callback command/body, outbox lease,
private subject, signing material or scorer-control authority. Sharing or
leaving either page cannot mutate game or competition state.

## Architecture

| Repository | Owns in this Feature | Must not own |
|---|---|---|
| `ext-competios` | Execution wire vocabulary, immutable slot presentation, optional terminal evidence and conformance fixtures | Provider selection, persistence or result policy |
| `competios` | Provider/trust resolution, launch orchestration, callback validation, projections and existing bracket progression | Live scoring rules or GameBoard.live event folding |
| `ext-gameboard` | Public linked-game/sync DTOs and any stable narrow external-control authorization contract | Bearer tokens, callback commands or outbox internals in public DTOs |
| `gameboard` | Provider adapter, linked-game binding, scorer authority, terminal snapshot, durable callback outbox and UI | Competition bracket, qualification or standings logic |
| `sneat-go` | Composition, configuration, routes, provider/key binding and outbox scheduling | Business logic, persistence, result mapping or replay policy |

## Data flow

1. Competios freezes a supported two-slot contest and issues one exact launch
   request through the selected GameBoard.live adapter.
2. GameBoard.live authorises and idempotently creates the linked game, returning
   a viewer-safe receipt/link.
3. The scorekeeper controls the game under current GameBoard.live authority;
   the first live transition enters the ordered event outbox.
4. Finalisation alone changes only GameBoard.live state.
5. Explicit submission seals the terminal evidence and enqueues an ordered
   placement event bound to the original slot mapping.
6. Competios validates the callback and uses the existing result/progression
   pipeline; GameBoard.live records the stable acknowledgement.

## Error handling and failure modes

| Failure | Behaviour |
|---|---|
| Schedule or lineup is not frozen | No launch request or GameBoard.live game is created. |
| Same command, same canonical body | Return the original stable receipt. |
| Same command, changed body | Conflict; preserve the original game/result. |
| Invalid launch authority | Reject before command-ledger lookup. |
| Callback delivery/acknowledgement loss | Retry the exact sealed business event with fresh transport authority. |
| Final but not submitted | Display ready-to-submit; Competios advances nobody. |
| Tie at qualification cutoff | Await tiebreak/adjudication; invent no qualifier. |
| Cancellation or incompatible adjudication | Fail closed and retain evidence; do not advance. |
| Score edit after submission | Reject ordinary mutation; require explicit adjudication workflow. |

## Dependencies

- competitions
- external-competition-coordination
- the published `ext-competios` execution/grant contract and conformance suite
- the GameBoard.live scorer authority and live-game event model
- composition-only host wiring in `sneat-go`

## Acceptance Criteria

### AC: linked-contest-creates-one-gameboard-game

**Given** a confirmed participant-scheduled basketball semifinal inside a
knockout of at least four entries, with two frozen slots, a real next-round
qualification destination and a current organiser
**When** that organiser explicitly launches GameBoard.live scoring
**Then** exactly one linked scheduled game contains the two immutable slot
labels, scheduled time and stable contest association, and the scorer opens it
without recreating teams.

*Verifies REQ: authority-stays-separated, REQ: launch-one-frozen-game.*

### AC: linked-game-replays-idempotently

**Given** a valid linked-game launch was accepted
**When** the same command and canonical body arrive again
**Then** GameBoard.live returns the original game receipt and creates nothing.

**When** the command is reused with a changed contest, slot, time or body
**Then** it conflicts and leaves the original game unchanged.

*Verifies REQ: launch-one-frozen-game.*

### AC: linked-game-authority-is-current

**Given** a public linked-game URL or a revoked organiser
**When** a control mutation is attempted
**Then** GameBoard.live denies it unless the current server-side scorer policy
authorises that subject for the exact contest.

*Verifies REQ: authority-stays-separated.*

### AC: live-status-is-visible-in-both-products

**Given** the authorised scorer starts the linked game
**When** the authenticated start event is delivered, including after safe retry
**Then** both products show a viewer-safe linked/live state and neither public
projection leaks grant, callback, command or scorer-authority data.

*Verifies REQ: start-is-replay-safe-and-visible, REQ: cross-links-are-viewer-safe.*

### AC: final-without-submit-does-not-advance

**Given** the scorer marks the game final
**When** the scorer takes no further action
**Then** GameBoard.live shows the terminal score as ready to submit, Competios
remains awaiting result, and every downstream qualification slot is unchanged.

*Verifies REQ: final-does-not-imply-submit.*

### AC: submitted-result-advances-the-bracket

**Given** the scorer reviews the final score and selects **Submit result to
Competios**
**When** Competios accepts its authenticated ordered placement event
**Then** the submitted snapshot is sealed, rank one fills the mapped next-round
slot once, and the other entry remains in immutable history but fills no
downstream slot.

*Verifies REQ: final-does-not-imply-submit, REQ: accepted-result-progresses-once.*

### AC: tie-or-cancellation-never-invents-a-qualifier

**Given** a tied score crosses the cutoff, or the linked game is cancelled
**When** a completion/adjudication is evaluated
**Then** no entry advances arbitrarily and Competios exposes its tiebreak or
adjudication state with the GameBoard.live evidence retained.

*Verifies REQ: accepted-result-progresses-once.*

### AC: callback-loss-replays-the-exact-result

**Given** the result was atomically sealed and the first acknowledgement is
lost or its transport authority expires
**When** the outbox retries with fresh authority
**Then** it sends the exact original command/body, Competios returns the stable
acknowledgement, and only one result/progression mutation exists.

*Verifies REQ: completion-delivery-is-durable.*

### AC: chess-and-gameboard-providers-route-independently

**Given** a configured Chess Raiders contest and a configured GameBoard.live
basketball contest
**When** each is launched and later reports an event
**Then** each uses only its exact provider, callback subject and keys; crossing
any game/provider/adapter/subject combination fails before mutation.

*Verifies REQ: provider-and-callback-trust-route-exactly.*

### AC: public-projections-leak-no-authority-data

**Given** an anonymous viewer reads either linked public projection
**When** every serialized field and link is inspected
**Then** the response contains the viewer-safe association/status only and no
token, grant, callback body, command, outbox lease, signer or control authority.

*Verifies REQ: cross-links-are-viewer-safe.*

### AC: share-and-leave-epilogues-preserve-identical-history

**Given** an accepted linked result
**When** one participant shares a recap and another closes the page
**Then** both later observe the same GameBoard.live final score, Competios
result history and bracket progression, with no state change caused by either
epilogue.

*Verifies REQ: cross-links-are-viewer-safe, REQ: accepted-result-progresses-once.*

## Decisions and deferred scope

- The canonical Competios `GameID` is the Sportius-owned `basketball` identity.
  The first GameBoard.live-owned ruleset version is
  `gameboard-live-basketball-2026-08`; `gameboard-live` remains the adapter, not
  the game.
- Launch is an explicit idempotent organiser action after schedule and lineup
  confirmation; schedule confirmation alone creates nothing.
- A current Competios organiser or series manager is the only scorer in the
  MVP. Participant scoring authority is deferred.
- Submission correction-locks the GameBoard.live terminal snapshot. Later
  changes require explicit Competios adjudication.
- A generic board-game scoring descriptor and N-sided GameBoard.live surface
  require their own Feature. The current basketball event vocabulary is not
  generalized by this MVP.

## Open Questions

None for the approved MVP.

---
*This document follows the https://specscore.org/feature-specification*
