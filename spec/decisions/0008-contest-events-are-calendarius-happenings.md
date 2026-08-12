---
format: https://specscore.md/decision-specification
status: Draft
---

# Decision: Contest and tournament events are Calendarius Happenings

**Status:** Draft
**Date:** 2026-08-12
**Owner:** alex
**Tags:** architecture,events,calendarius,togethered,scheduling,reuse
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

The platform's composition law is "compose, never fork": no extension may
absorb or fork a capability another extension owns, and the crisp test is
"does an owning extension already model it?". Competios currently carries its
own contest time-negotiation state machine (`Contest.Scheduling`:
not-requested → negotiating → confirmed, window/deadline/confirmed start) —
a third parallel model of "propose a time, negotiate, confirm" beside
ToGethered's Outing flow (draft → voting → selected) and Calendarius'
Happening. Meanwhile the approved Eventius MVP names the **unscheduled**
Happening state, and the ToGethered spec's formal-event bridge creates "one
unscheduled Calendarius Happening" — but that bridge is unbuilt, Competios
references neither module, and Calendarius' validator today rejects a
Happening without a date/slot, contradicting the approved spec.

Decision 0014 (chessraiders) already settled the container: a long-lived
competition brand is an ordinary `space` Space with the `competios` module
enabled, and Spaces/Linkage own membership and roles. The founder's framing
completes it: a tournament is a Space with associated participants/contacts
**and events** — the matches, and the tournament itself.

## Decision

Every Competios contest, and the competition itself, is represented by a
Calendarius Happening (`kind=event`) in the owning Series Space.

- **Happening-level extension record.** The Competios-specific event data
  lives under the Happening at
  `…/happenings/{happeningID}/ext/competios` — an item-level extension
  subcollection mirroring the Space-level
  `/spaces/{spaceID}/ext/{moduleID}/…` convention. It carries the binding
  (competition ID, contest ID, projection facts), never competition
  authority.
- **Competios keeps its own aggregates.** The module keyspace
  (`/spaces/{spaceID}/ext/competios/…` — competitions, entries, standings)
  remains the competition authority store. The Happening record and the
  Competios aggregate coexist; neither replaces the other.
- **Unscheduled is an explicit state.** A Happening may exist with no date
  or time; that state is marked by an explicit schedule-state flag/type,
  never by sentinel values, per the approved Eventius MVP requirement.
  Calendarius' validator changes to accept it.
- **One authority per fact.** Competition semantics — windows, deadlines,
  forfeit, adjudication, ordered results, standings — are judged by
  Competios and recorded in its aggregates. Whether both sides genuinely
  agreed a time is ToGethered's truth (`scheduling4togd.Authority`,
  implemented on the Outing agreement flow). Calendar identity and
  visibility are the Happening. A confirmed start stored by Competios is a
  receipt of ToGethered's agreement, not an independent source.

## Rationale

Matches and tournaments appear on Space calendars for free, through the same
event model every other extension uses; game developers and future verticals
get tournament events without a Competios-specific calendar. The split keeps
each module owning only what it can truthfully judge, which is the same
argument Decision 0014 made for the Space boundary. Sequencing stays safe:
provider-executed contests (the Bots Cup) structurally never enter the
scheduling path — `validateExecutionRequest` requires
`SchedulingStatusNotRequested` — so this integration lands with CRCC's
human-scheduled matches and blocks nothing in Season 1.

**Mechanic:** the tournament's diary lives in the shared calendar, the
referee's ledger stays with the referee, and a match time counts only when
the meeting-arranger says both sides agreed. **Real-world analogy:** a club
noticeboard shows the fixtures; the league keeps the results book; the
captains' agreed kick-off time comes from their exchange, not from either
book.

## Declined Alternatives

### Contest.Scheduling becomes only a Happening pointer

Purest single-model reading, but competition adjudication would depend on
another module's aggregate for its own deadline/forfeit judgments, and it is
blocked until Calendarius accepts unscheduled Happenings. Rejected in favor
of receipt-plus-projection.

### Status quo with a pass-through scheduling authority

Fastest, but keeps three parallel event models, never surfaces matches on
calendars, and violates the documented composition law. Rejected.

### A Competios-owned calendar surface

Would fork Calendarius for one vertical — exactly the anti-pattern the
hospitality architecture forbids. Rejected.

## Consequences at Decision Time

- Calendarius must support explicitly-unscheduled Happenings (validator +
  schedule-state flag); required independently by the approved Eventius MVP.
- `sneat-core-modules` needs an item-level extension-subcollection key
  helper (`…/{itemID}/ext/{extID}/…`); today's helpers stop at the item.
- ToGethered needs the `scheduling4togd.Authority` implementation backed by
  its Outing agreement flow; Competios' `SchedulingPort` wiring is already
  in place and fails closed until then.
- Competios gains a projection port that creates/updates the Happenings and
  writes the `ext/competios` record; the CRCC plan absorbs these tasks.
- The Bots Cup master plan is unaffected in Season 1.

## Observed Consequences

None observed yet.

## Affected Features

- [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md)
- [Competitions](../features/competitions/README.md)

---
*This document follows the https://specscore.md/decision-specification*
