---
format: https://specscore.md/decision-specification
status: Draft
---

# Decision: Calendar-enabled Competios projections use distinct Happenings

**Status:** Draft
**Date:** 2026-08-12
**Owner:** alex
**Tags:** architecture,events,calendarius,togethered,scheduling,reuse
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

The platform's composition law is "compose, never fork": calendar identity and
visibility belong to Calendarius, while Competios owns competition structure.
Competios also carries contest time-negotiation facts, and the approved
Eventius MVP anticipates an explicitly unscheduled Happening even though the
current Calendarius validator rejects a Happening without a date/slot.

The Event/Tournament model separates the participant-facing Event umbrella
from its one or more Tournaments, with each Tournament mapped 1:1 to the
Competition that owns entries, fixtures and results. Those core records must
work for one-off and recurring Events without requiring Calendarius. Calendar
projection may be useful in a calendar-enabled host, but creation coordination,
partial failure, retries and orphan repair are not yet designed or owned by an
implementation Plan.

## Decision

Calendarius projection is an explicit optional, host-bound capability. Core
Event/Tournament/Competition and Contest creation succeeds when it is absent;
an unbound aggregate stores no fabricated Happening reference and carries no
calendar repair obligation.

If the capability binds a projection, the following invariants apply:

- an Event-Happening reference and a Contest-Happening reference are different
  typed fields, are write-once, and never reuse or imply each other's identity;
- a Tournament maps immutably 1:1 to a Competition, but neither ID is a
  Happening ID and neither mapping creates another calendar authority;
- the binding is an opaque Calendarius Space/Happening reference validated by
  the calendar boundary. Mixed binding kinds and typed-ID coercion fail closed;
- a one-off Event does not manufacture or presume a Series Space. If it already
  has an Event-Happening binding, later attachment to the exact
  `SeriesSpaceID` preserves that binding byte-for-byte;
- Competios remains the authority for Event registration, Tournament
  composition and Competition entries/fixtures/results. Calendarius remains
  the authority for the bound Happening's calendar identity and visibility.

Whether calendar-enabled mode must project every Event or Contest, whether an
unscheduled Happening is created synchronously or asynchronously, the exact
extension-record location, and how coordination, idempotency, partial failure,
retry and orphan repair work are deliberately unresolved. They require a later
revision of this Decision and an owning journey-first Plan before becoming a
mandatory capability.

## Rationale

The conditional boundary permits shared calendar projection without turning a
Draft integration design into a prerequisite for Event registration or
Tournament execution. Typed, write-once references preserve authority and
history if projection is later enabled, while the unresolved operational
lifecycle stays visible rather than being silently assigned to an unrelated
Series or automated-competition Plan.

**Mechanic:** when a host enables the calendar projection, the diary pointer is
typed and stable while the referee's ledger stays with Competios. Without that
capability, the competition still runs.

## Declined Alternatives

### Require a Happening for every Event and Contest now

Rejected for the current scope because Calendarius does not yet accept the
required unscheduled state and no owned contract covers cross-module atomicity,
partial failure or repair. A future approved capability may choose mandatory
projection with those semantics proved end to end.

### Make Contest scheduling only a Happening pointer

Rejected because Competition adjudication would depend on another module's
aggregate for deadline/forfeit judgments. Projection does not transfer
competition authority.

### A Competios-owned calendar surface

Would fork Calendarius for one vertical — exactly the anti-pattern the
hospitality architecture forbids. Rejected.

## Consequences at Decision Time

- Active Event/Tournament, Series and automated-competition Features and Plans
  must not require Happening creation for their core journeys.
- An optional implementation must reject shared/replaced/mixed-kind bindings
  and preserve an Event binding on Series attachment, but this Draft does not
  authorise shipping it without the missing coordination lifecycle.
- Mandatory projection, unscheduled-state support, storage location,
  coordination, retry and orphan repair remain future scope with no current
  Plan owner.
- This Decision remains Draft until those choices and their observable journeys
  are reviewed; it is not an approval dependency for the core Event model.

## Observed Consequences

None observed yet.

## Affected Features

- [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md)
- [Event and Tournament model](../features/event-and-tournament-model/README.md)
- [Competitions](../features/competitions/README.md)

---
*This document follows the https://specscore.md/decision-specification*
