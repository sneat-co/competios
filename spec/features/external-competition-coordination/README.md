---
format: https://specscore.org/feature-specification
status: Approved
---

# Feature: External Competition Coordination

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/external-competition-coordination?op=request-change) |
**Status:** Approved
**Source Ideas:** —

## Summary

Define game-agnostic, replay-safe handoffs between Competios registration,
Bookius **Book Online** capacity/payment, Eventius/RSVP attendance, Team/League
Spaces, Calendarius occurrences and downstream curation facts.

## Contents

| Child | Description |
|---|---|
| [gameboard-live-contest-scoring](gameboard-live-contest-scoring/README.md) | Create one pre-populated GameBoard.live game from a supported contest and submit its authenticated final result so the Competios bracket progresses exactly once. |

## Problem

Competition registration crosses several authorities. Competios knows whether
an individual, pair or team may enter and owns the resulting Entry. Bookius
knows whether the scarce place is held or booked. Paymentus knows whether money
settled or was refunded. Eventius knows whether an enrolled person plans to
attend. Calendarius owns time, while game systems own play and results. Treating
one system's fact as another's command creates paid-but-not-entered contestants,
oversold capacity, RSVP-based eligibility, duplicate identities and retries
that charge or invite twice.

## End-to-End Journey

1. An organiser creates an Event with a free individual Tournament and a paid
   team Tournament. Both show exact, server-owned prices.
2. A participant fills Event registration before sign-in. After sign-in, the
   free child is dispatched directly; the paid child becomes one Bookius
   request. Each result is visible independently.
3. Bookius approves/admit-checks, atomically holds the paid place, opens hosted
   checkout, accepts one verified settlement and confirms one booking.
4. Competios consumes the trusted confirmation exactly once and creates the
   Entry without a second last-place decision. If delivery fails, the paid
   booking remains retryable and is not charged again.
5. Once an Entry is enrolled and the Event is scheduled, Competios projects an
   Eventius attendance invitation. The participant answers yes/maybe/no; that
   changes only RSVP state.
6. The organiser sees separate registration, Book Online/payment and attendance
   statuses. Cancellation follows the booking refund policy and independently
   revokes attendance; neither rewrites competition history.

## Behavior

### Team, Guild and League identity

`Guild` is Chess Raiders vocabulary for the canonical Team Space, not a second
entity. A League is a separate member-organisation Space. Team-to-League
affiliation remains owned by the platform linkage authority. Competios may
reference Team Spaces as contestants and League Spaces as organisers, sponsors
or Series owners, but MUST NOT duplicate membership or model a League as a
competition.

### Typed authority boundaries

#### REQ: distinct-external-identities

Every handoff MUST preserve separately typed opaque references for Competios
Event, Tournament, Competition, Entry and offer; Bookius target, booking and
charge attempt; Eventius/Calendarius Event Happening; Invitus invitation and
response; and optional fixture/Contest Happening. IDs MUST NOT be equated,
derived or copied into another kind's key. Browser display slugs are never
trusted identities.

Calendarius owns Happening schedule/location. Bookius owns target capacity,
waitlist, holds and bookings. Paymentus/payrail owns provider calls and verified
settlement/refund facts. Eventius/Invitus owns attendance invitations and
responses. Competios owns eligibility, Tournament mapping, Entries, fixtures,
progression, standings and audit. The game backend owns sessions and ordered
results.

#### REQ: facts-do-not-escalate-authority

A booking, payment, RSVP or attendance fact MUST NOT by itself establish Entry
eligibility, team membership, roster, result, rank or progression. Conversely,
an Entry MUST NOT imply payment or attendance. Each fact may advance only the
explicit idempotent consumer transition specified below.

### Book Online handoff

#### REQ: immutable-offer-validation

For `book-online` fulfilment, Competios MUST provide a trusted validation
response binding proposed Entry, participant kind, invite/admission evidence,
authorised payer, Event/Tournament/Competition versions, and the exact immutable
ParticipationPrice snapshot `{offerID, version, amountMinor, currency,
chargeBasis, checksum}`. The browser sends no money fields. Conflicting target,
Entry, payer or offer reuse fails before a hold or provider call.

The first-release payer is the applicant/guardian for an individual Entry and
the designated captain for a pair/team Entry. One price is per Entry, not per
roster member.

#### REQ: bookius-confirmation-inbox

Bookius MUST be the sole capacity authority for a Tournament configured for
Book Online. A trusted `BookiusEntryConfirmed` fact binds durable booking ID,
target ID/version, Event/Tournament/Competition/proposed Entry refs, accepted
offer checksum, payer ref, booking revision and verified settlement ref (or
explicit free state). Competios MUST authenticate the service source, validate
the complete binding, and persist an inbox receipt before creating or returning
one mapped Competition Entry. Retry returns the same Entry; conflicting reuse
fails closed. Competios MUST NOT repeat Bookius's last-place decision.

Bookius and Competios MUST use durable outbox/inbox choreography, not a cross-
service transaction. A delivery failure remains retryable. A paid confirmation
that cannot produce an Entry becomes visible Bookius operator action/refund
state; it MUST NOT create an RSVP invitation.

#### REQ: cancellation-and-refund-separation

Expiry, cancellation, late settlement, chargeback and refund remain Bookius /
Paymentus lifecycle facts. Competios MAY consume a confirmed cancellation to
withdraw/suppress an Entry only through its own audited lifecycle command. An
RSVP response never triggers either withdrawal or refund. Organizer
cancellation and participant cancellation before registration lock require a
full refund; after lock, participant refund requires a reasoned organizer
override. Historical fixtures/results are append-only regardless of payment
state.

### Eventius attendance handoff

#### REQ: enrolled-entry-attendance-outbox

Competios MUST enqueue attendance only when a scheduled Event has an `enrolled`
Entry, including promotion from waitlist. Requested, waitlisted, rejected,
withdrawn, expired-payment, paid-but-unconfirmed and display-name-only offline
Entries do not enqueue. Each invitee must have an account/contact/guardian ref.

The outbox key binds Event, Tournament, Competition, Entry, invitee and Entry
lifecycle revision. It stores delivery/retry state and at most an invitation
token fingerprint. It MUST NOT store raw bearer tokens, contact details,
comments, dietary data or payment refs.

#### REQ: externally-keyed-eventius-ensure

Eventius MUST provide authenticated server operations that idempotently and
concurrency-safely correlate one external Event to an already-bound canonical
Event Happening, ensure a targeted invitation for an external Entry/invitee
key, read a safe attendance status, and revoke/suppress it. The first release
requires Competios to supply a typed `{spaceID,happeningID}` optional calendar
binding; Eventius verifies an active scheduled `kind=event` Happening and never
creates a parallel Eventius aggregate or guesses a Space/actor. Missing or
invalid binding/schedule fails without mutation and never blocks Entry.
Fixture attendance is future work and MUST use a different Contest mapping,
invitation and token.

The response link is an RSVP discovery capability. Competios participants may
fill yes/maybe/no before authentication, but submit requires the account or
guardian bound to the invitation and preserves the draft. Eventius remains the
response source of truth. Competios may project only delivery state,
pending/yes/maybe/no/revoked and aggregate counts.

#### REQ: attendance-failure-isolated

Eventius projection failure MUST never roll back or duplicate an Entry. It is
retried from the outbox and reconciled by opaque invitation ID. Withdrawal or
Event cancellation enqueues idempotent revocation without erasing RSVP audit,
issuing a refund or changing results. UI copy MUST use **RSVP for attendance**,
never register, enroll, book or pay.

### Game-agnostic curation facts

Competios MAY emit an append-only `CompetitionCurationAttestation` for a game
community, binding Competition/game identity, immutable versioned subject,
organiser-authority snapshot, predeclared selection method/version, qualified
human counts, confirming subjects, event dates, source revision and revocation.
Competios supplies facts only; the game decides qualification or placement.
Purchases, Gold, paid eligibility, service payments and RSVP have zero effect
on curation or default market rank.

## Dependencies

- competitions

Cross-repository capabilities are specified by Backstage Features
`bookius/competition-entry-booking` and
`eventius/mini-products/rsvp-express/competition-events` and consumed through
published `ext-bookius` and `ext-eventius` contracts.

## Acceptance Criteria

### AC: organisations-stay-external

**Given** Guild/Team and League Spaces participate in an Event,
**When** Competios stores organiser, sponsor, Series-owner or contestant refs,
**Then** Guild resolves to Team, League remains separate, and Competios stores
no duplicate membership or affiliation.

### AC: free-and-paid-registration-diverge-safely

**Given** one registration selects a free direct Tournament and a paid Book
Online Tournament,
**When** the free child succeeds and Bookius is temporarily unavailable,
**Then** the free Entry remains committed, the paid child is independently
retryable, no payment/Entry is invented, and replay creates no duplicate.

### AC: exact-booking-confirmation-creates-one-entry

**Given** a valid Bookius confirmation for an active paid hold,
**When** it is delivered twice and a conflicting booking reuses its settlement,
**Then** the valid replay returns the same one Entry without a capacity recheck,
the conflict fails closed, and every stored receipt retains the accepted offer.

### AC: paid-enrolled-entry-gets-attendance-invite

**Given** a scheduled Event with one confirmed paid Entry and one waitlisted
request,
**When** the attendance projector retries concurrently,
**Then** one canonical Event Happening and one targeted invitation exist for the
enrolled Entry, none for the waitlist, and Competios retains no raw token or
payment/contact detail.

### AC: rsvp-never-mutates-registration

**Given** the enrolled participant changes RSVP yes→no→maybe,
**When** Eventius and Competios projections reconcile,
**Then** only canonical RSVP/current status changes; Entry, booking, payment,
eligibility, roster, fixtures, results, rank and curation remain unchanged.

### AC: cancellation-has-separated-epilogues

**Given** a paid enrolled participant with a yes RSVP,
**When** the organiser cancels and all delivery/refund/revoke messages replay,
**Then** Bookius/Paymentus produces one full refund, Competios records its own
audited cancellation outcome, Eventius revokes attendance once, and no history
is rewritten.

### AC: curation-remains-factual

**Given** an immutable game-community subject is selected under a published
method,
**When** Competios emits or revokes its curation attestation,
**Then** it preserves organiser, human-confirmation, date and revision facts
without allowing payment, RSVP or Bookius state to affect qualification.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/feature-specification*
