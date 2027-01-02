---
format: https://specscore.org/idea-specification
status: Specified
---
# Idea: Competios-powered GameBoard.live scorekeeping

**Status:** Specified
**Date:** 2026-08-15
**Owner:** alex
**Promotes To:** external-competition-coordination/gameboard-live-contest-scoring
**Supersedes:** —
**Related Ideas:** —

## Problem Statement

How might we take a game already scheduled as a Competios contest, prepare it for
scoring on GameBoard.live, and submit its authenticated final result without
retyping scores, so qualifiers advance and non-qualifiers are eliminated from
the bracket automatically?

## Context

Competios already owns entrants, formats, contests, ordered results,
adjudication and qualification destinations. Its execution-event ingress
already accepts authenticated start and completion events, and a valid ordered
result already fills the next bracket slot. GameBoard.live owns a live game:
its scorer authority, clock, score, event timeline, game-day display and final
score.

What is missing is a bounded handoff between those two authorities. Today an
organiser must recreate the sides in a live-scoring tool and later retype the
outcome into a tournament tool. That wastes time, creates two chances to select
the wrong participant and makes the bracket appear stale while the game is
already final.

The handoff must not turn GameBoard.live into a tournament engine or make
Competios interpret basketball events. Competios supplies the exact contest,
frozen participant slots and scheduled time. GameBoard.live supplies an
authenticated, idempotent terminal placement derived from its sealed final
score. Competios alone decides whether that result is admissible and how it
changes progression.

## Recommended Direction

Implement GameBoard.live as a participant-scheduled execution provider behind
the published Competios execution contract. An organiser explicitly launches
one supported two-slot semifinal inside a knockout of at least four entries.
The launch creates or replays exactly one
linked GameBoard.live game with immutable side labels and the contest schedule.
The authorised scorer opens the existing game, records play and marks it final.

Finalising does not advance the bracket by itself. A separate **Submit result
to Competios** action seals the exact terminal snapshot and places one durable
completion event in an outbox. Competios authenticates the provider, request,
contest and immutable slot binding, accepts one ordered result, appends it to
the result history and fills the mapped qualification destination. Delivery
retries replay the same bytes and converge on the same acknowledgement.

The Competition `GameID` continues to identify the actual sport or game;
GameBoard.live is the execution-provider/adapter identity. Public projections
cross-link the linked game and tournament result without exposing tokens,
callback commands, scorer authority or outbox data.

**Mechanic:** Competios says *who plays what and what advancement means*;
GameBoard.live says *what happened in this one live game*.

## Alternatives Considered

- **Keep manual result re-entry:** rejected because it preserves the exact
  duplication and stale-bracket failure this integration should remove.
- **Send a generic unsigned webhook:** rejected because a result must be bound
  to one provider, launch request, contest, immutable slot order and command.
- **Let GameBoard.live own the bracket:** rejected because it would duplicate
  Competios progression and adjudication authority.
- **Let Competios interpret the GameBoard.live event log:** rejected because
  basketball scoring rules and terminal-score validity belong to GameBoard.live.
- **Use `gameboard-live` as the competition game identity:** rejected because
  an adapter is not the underlying game or sport.
- **Automatically submit as soon as the scoreboard says final:** rejected for
  the first slice because the scorer needs an explicit review-and-submit point.

## MVP Scope

One two-slot, participant-scheduled basketball semifinal inside a knockout of
at least four entries, with a real next-round qualification destination:

- confirmed Competios schedule and frozen slots create exactly one linked
  GameBoard.live game through an explicit idempotent launch;
- GameBoard.live receives immutable side display names, scheduled time,
  ruleset identity and stable contest/execution references;
- the current Competios organiser or series manager is the only scorer for the
  first slice;
- the scorer uses the existing GameBoard.live console, marks the game final
  and explicitly submits the result;
- GameBoard.live durably retries the exact started/completed events;
- Competios maps the ordered result through immutable slot IDs, fills the next
  knockout slot and exposes the other entry as eliminated by progression;
- both products cross-link to permanent public result history.

## Not Doing (and Why)

- **No arbitrary board-game scoring model:** GameBoard.live's current live
  event vocabulary is basketball-specific; a generic descriptor needs separate
  evidence and design.
- **No N-sided GameBoard.live board:** the first adapter requires exactly two
  Competios slots even though the generic Competios contract remains N-slot.
- **No automatic game creation on schedule confirmation:** explicit launch is
  easier to authorise, retry and explain in the first slice.
- **No participant scoring authority:** the MVP uses current organiser/series-
  manager authority; participant delegation is a later policy decision.
- **No mutable official result:** after submission, GameBoard.live locks the
  submitted snapshot. A later correction must use explicit Competios
  adjudication rather than silently rewriting history.
- **No payment, booking, RSVP or attendance inference:** those remain with the
  owning Sneat Co. products and establish no result or qualification.

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|---|---|---|
| Must-be-true | A GameBoard.live final score can deterministically produce ordered Competios slot placements without matching display names. | Contract fixture binds GameBoard side IDs to frozen Competios slot IDs and rejects reversal, omission and unknown sides. |
| Must-be-true | Retrying after an unknown callback outcome advances the bracket exactly once. | Host-level test drops the first acknowledgement, replays the exact command/body with fresh transport authority and asserts one result/history entry. |
| Must-be-true | GameBoard.live can authorise a current Competios organiser as scorer without trusting browser roles or synthetic creator identities. | Run the linked-game journey with current authority, revoked authority and cross-contest negatives. |
| Should-be-true | An explicit final-review/submit step is understandable to a live scorekeeper. | Playwright journey and one observed event rehearsal measure accidental or missed submission. |
| Might-be-true | Spectators value moving between live scoreboard and bracket history. | Measure organiser-approved link use after a real supported event; do not block the data seam on it. |

## SpecScore Integration

- **New Feature:**
  [GameBoard.live contest scoring](../features/external-competition-coordination/gameboard-live-contest-scoring/README.md),
  a child of External competition coordination.
- **Implementation Plan:**
  [GameBoard.live contest scoring MVP](../plans/gameboard-live-contest-scoring-mvp.md).
- **Existing Feature affected:**
  [External competition coordination](../features/external-competition-coordination/README.md)
  keeps Competios as contest/progression authority and the game backend as
  gameplay/result authority.
- **Contracts affected:** `ext-competios` execution request/conformance and a
  narrow `ext-gameboard` linked-game/control/sync contract.
- **Consumers affected:** `competios`, `gameboard`, and composition-only
  bindings in `sneat-go`.

## Open Questions

None for the specified MVP. The promoted Feature records the approved choices:
Sportius-owned `basketball`, GameBoard.live ruleset
`gameboard-live-basketball-2026-08`, explicit launch, current organiser or
series-manager scorer authority, and a correction lock after submission.
Generic board-game scoring remains deferred to a separate Feature.

---
*This document follows the https://specscore.org/idea-specification*
