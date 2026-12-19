---
format: https://specscore.org/decision-specification
status: Draft
---

# Decision: Every Competios event node is a linked Calendarius Happening

**Status:** Draft
**Date:** 2026-08-14
**Owner:** alex
**Tags:** architecture,happenings,calendarius,linkage,pricing,competitions
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

Game rooms sell a programme, not a flat competition record.  A recurring Cup
has an annual identity; its 2026 Cup is an occurrence; the men's and women's
team tournaments are separately discoverable and purchasable activities; each
scheduled game is itself a thing people may attend, price or calendarise.  The
same shape applies outside sport.

The earlier draft treated Calendarius as an optional projection beside
Competios-owned Event and Tournament aggregates. That creates two competing
hierarchies, makes prices ambiguous, and cannot truthfully answer whether a
competition, tournament, or game is the thing a person is buying. It also
duplicates parentage that the Sneat platform already represents through
standard Linkage.

## Decision

Every node in a Competios event hierarchy is one canonical **Calendarius
Happening**. There is no Competios-owned Event/Tournament hierarchy, parent
field, join table, copied price amount, currency, or calendar identity.

The first-release hierarchy is:

```text
Series/Cup Happening (recurring annual root)
└── Edition Happening (this year's Cup)
    ├── Tournament Happening (for example, men's teams)
    │   └── Contest Happening (one game between the two teams)
    └── Tournament Happening (for example, women's teams)
        └── Contest Happening
```

Parent/child membership is represented **only** by the standard Sneat Linkage
reciprocal parent/child roles. Linkage is the sole authority for ancestry and
membership: Competios may request a parent target and may materialise a derived
read projection, but it must not persist an authoritative parent ID or infer a
parent from a route, slug, Competition ID, Space name, or price. A projection
is invalidated/rebuilt from Linkage and cannot be used to authorise a move,
pricing, visibility or execution decision.

All linked nodes must be in the same Space. A node has at most one parent,
cycles are rejected, and the reciprocal Linkage roles must be complete before
the node is published, registered against, or scheduled for execution. The
first release has immutable attachment: no move, re-parenting or parent removal
after creation. Retrying the original durable command returns the original
Happening and Linkage receipt; a conflicting parent target fails closed.

Recurrence and hierarchy are orthogonal. A recurrence rule can generate or
describe dates, but an edition that is independently routed, priced, registered
against or contains child Happenings is always its own durable Edition Happening
with reciprocal Linkage to the Series/Cup Happening. It is never represented
only by an ephemeral recurrence occurrence. Recurrence cannot supply identity,
parentage, pricing, RSVP, registration or Competition authority.

Each Happening owns its own canonical Calendarius pricing. A Series, Edition,
Tournament and Contest may each have a different price, including no price.
Competios can display a resolved Happening price and include its immutable
Happening-price reference/revision in a registration or execution receipt, but
never copies or independently calculates an amount/currency. A checkout,
entry or booking resolves the current applicable price through the Happening
boundary and fails closed if the required price/version cannot be verified.

Cross-product actions always target the exact node. Eventius RSVP reads/writes
attendance for the exact `{spaceID, happeningID}` selected by the participant.
Bookius checkout resolves the exact
`{spaceID, happeningID, priceID, happeningVersion}` and may not substitute a
parent Series/Cup, Edition or Tournament price when the selected child price is
absent, stale or unavailable. RSVP, booking and payment are external facts;
none grants a Competios Entry, eligibility, qualification, seeding,
progression, result or standing.

Competios attaches extension profiles rather than owning another hierarchy:

- a **Tournament Happening** maps immutably 1:1 to one Competios Competition;
  Competios remains authoritative for terms, Entries, fixtures, progression,
  standings, results and audit;
- a **Contest Happening** maps to the authoritative Competios Contest/Battle;
  its game execution state, result ingestion and adjudication remain
  Competios-owned; and
- Series/Cup and Edition Happenings may carry Competios presentation,
  registration and cumulative-series projections, but their hierarchy, calendar
  identity, visibility and pricing remain Happenings/Linkage authority. The
  Series/Cup profile and cumulative scoring are keyed by `SeriesHappeningID`;
  `SeriesSpaceID` identifies only the owning Space and is never Series identity.

Calendarius and Competios do not share a cross-module transaction. A
provider-owned Calendarius transaction may atomically create or attach
Happenings and their reciprocal Linkage/`RelatedIDs` and return one structural
receipt. A durable, receipt-keyed Competios workflow then creates or recovers
Competition mappings, profiles, routes, scoring and totals as applicable. An
identical durable command resumes that workflow without duplicating either
phase; conflicting reuse fails closed. Between phases, a newly created node or
newly attached Edition remains draft, non-public and non-commandable for
registration or execution until the exact phase-complete receipt is present; an
already-active target parent exposes no partial child. Repair is forward-only
from the receipts: it never rolls back valid Linkage, creates a Competios parent
authority, or exposes a partial public/registration state.

The terms **Series**, **Edition**, **Event** and **Tournament** remain useful
product labels and route vocabulary. They do not imply a separate aggregate or
identity: a displayed Event edition is an Edition Happening, and a displayed
Tournament is a Tournament Happening. Existing Series totals and migration
receipts remain valid but are keyed through the appropriate Happening profile,
not a new parent relation.

## Rationale

One universal Happening lets a venue calendar, sell and describe every level
of an event programme consistently. Standard Linkage gives the platform one
source of truth for containment and prevents event-specific parent trees from
drifting. Competios keeps the machinery it uniquely owns—competition and game
execution—while Calendarius owns the thing in time and its price.

**Mechanic:** the calendar and checkout see the same Series, Cup, tournament
and game that Competios executes; the bracket never becomes the calendar's
source of truth, and the calendar never becomes the result engine.

## Declined Alternatives

### Optional calendar projection

Rejected. A Competition or Contest without its Happening cannot be placed,
linked, priced or sold consistently, and leaves two models of the same event.

### Competios Event/Tournament parent fields or relation tables

Rejected. They duplicate standard Sneat Linkage and create a second authority
for ancestry, move rules and visibility.

### Competition-owned pricing

Rejected. A Competition is execution machinery; it cannot be the canonical
price for an Edition, a Tournament or an individual Contest. Copying amounts
would make checkout and product display disagree.

### Infer hierarchy from routes or naming

Rejected. Public paths and labels are presentation; they cannot safely
represent membership, permissions or historic identity.

## Consequences at Decision Time

- Event/Tournament and tournament-series Features and Plans must migrate their
  target language and contracts to Happening identities and standard Linkage.
- Core creation, registration and execution are no longer calendar-optional:
  they require the relevant Happening and verified Linkage receipt. Exact
  cross-module command/repair mechanics belong to the owning implementation
  Plan, but may not introduce a shadow parent or price store.
- The Event/Tournament Feature is `Amending` and requires independent review
  before a future transition to `Approved` or `Stable`.
- Existing Series/Edition/Competition migration preserves competition state,
  totals, public aliases and redaction while creating/binding the corresponding
  Happening profiles and Linkage receipts exactly once.
- Eventius and Bookius integrations bind the exact selected Happening; their
  RSVP/booking/payment facts never become Competios participation authority.
- Cross-repository coordination depends on the Backstage Calendarius hierarchy
  contract: [hierarchical happenings](https://github.com/sneat-co/backstage/blob/main/spec/features/calendarius/hierarchical-happenings/README.md).

## Observed Consequences

None observed yet.

## Affected Features

- [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md)
- [Event and Tournament model](../features/event-and-tournament-model/README.md)
- [Competitions](../features/competitions/README.md)

---
*This document follows the https://specscore.org/decision-specification*
