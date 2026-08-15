# Pricing and packaging strategy

**Decision status:** Recurring Venue subscription adopted on 2026-08-15
**Strategic role:** Make commercial board-game organisers a low-friction paid
acquisition channel while charging separately for exceptional scale, payments,
support, and reusable product work.

## Pricing decision

Retire both earlier models:

- game studios do not subsidise ordinary organiser use through a
  monthly-active-participant ladder;
- a recurring board-game venue does not pay an assisted-service fee for every
  weekly event.

The adopted organiser policy is:

| Offer | Price | Included | Boundary |
|---|---:|---|---|
| Community | €0 | Product access for a qualifying non-commercial school, nonprofit, student society, or genuine hobby organiser | Founder-assisted onboarding is capacity-limited; commercial use and live support are excluded |
| Venue subscription | €9/month or €99/year | One commercial business or venue; unlimited supported events; up to 100 participants in each event; initial setup and rehearsal; public results | Event count is not metered; ongoing event-day support and bespoke engineering are not included |
| One-time large event | €99–€999 per accepted event, according to the capacity band below | One supported event above 100 participants; a Venue subscription is not required | Price does not imply that untested capacity, live operations, or support are included |
| Paid participation | No fee for free participation; when payment capability ships, 5% when Competios handles payment or €1 per paid participant with the organiser's connected Stripe account | Registration/payment service only when the owning payment flow exists | Payment-processor fees are separate; this is adopted future policy, not a working checkout today |

The confirmed participant-capacity bands for a one-time event are:

| Participants in the event | Price |
|---:|---:|
| 101–1,000 | €99/event |
| 1,001–10,000 | €199/event |
| 10,001–100,000 | €399/event |
| 100,001–1,000,000 | €599/event |
| More than 1,000,000 | €999/event |

All prices are in EUR and exclude VAT where it applies. The monthly and annual
prices are two billing periods for the same Venue plan. The annual discount is
€9 relative to twelve monthly payments.

Enquiries and fit checks are open. Paid subscriptions and invoice commitments
begin only after the production dress rehearsal and the written-order, legal,
support, and incident-readiness gates in
[commercial readiness and trust](./commercial-readiness-and-trust.md) pass.
Until automated billing exists, founding access is confirmed in writing and
invoiced manually.

## Why this model

### Frequency should compound acquisition, not cost

A board-game room may run an event every week. Each event creates another
public result, participant touchpoint, referral opportunity, and adjacent need
for Eventius, ToGethered, GameBoard.live, RSVP.express, or book-online.app.
Charging for every event taxes the exact behaviour Competios wants to multiply.

The Venue subscription therefore meters neither events nor monthly active
people. Its simple safety boundary is the size of one event: 100 participants.
That boundary can be understood before an event and does not require identity
deduplication across weeks.

### The price is an acquisition investment

€9/month is intentionally low. It is numerically below the representative
monthly paid prices in the current Toornament and Challonge snapshots, but
Competios must not claim to be cheaper than every competitor in every billing
period: Challonge advertises US$6.99/month when billed annually, currencies and
tax treatment differ, and free products exist.

The honest claim is **low predictable pricing for recurring physical
organisers**, not “the cheapest tournament product.” Price alone cannot defeat
a mature free bracket tool; the product must earn retention through reliable
results, explicit adjudication, repeat-safe writes, and the wider organiser
journey.

This subscription cannot fund substantial founder labour on its own. At €99
annual revenue, 100 venues produce €9,900 ARR and 1,000 produce €99,000 ARR
before VAT, payment cost, support, and churn. Near-term cash therefore also
comes from accepted large events, paid-participation fees once built,
vision-aligned custom work, and later ecosystem expansion. Track those revenue
streams separately so the cheap subscription is not mistaken for healthy unit
economics by itself.

## Human service and founding access

The current organiser workflow is founder-assisted because no organiser console
exists. The low subscription includes only the human work necessary to learn
and activate the repeatable product:

- a fit check using the venue's real formats and typical event size;
- initial configuration and one fictional rehearsal;
- organiser handover for the supported workflow;
- a direct feedback/design-partner channel;
- ordinary product support, bounded by the published response policy when one
  exists.

It does not include a founder operating every weekly event, a guaranteed live
support window, data-entry labour, custom integration, or unlimited engineering.
Cap the founder-assisted cohort by onboarding capacity. Once onboarded, a venue
may run unlimited fitting events; the cap applies to concurrent onboarding and
support load, not to customer event count.

## Custom work policy

Early customer requests are an input, not an annoyance. Accept and actively
seek custom work when all of these are true:

1. it is attached to a real organiser and dated event;
2. it fits Competios's game-agnostic competition authority and the wider Sneat
   Co. product boundaries;
3. it can become a reusable capability rather than a private fork;
4. the customer can validate the result in a real workflow;
5. scope, ownership, support, and price are explicit before commitment.

Small aligned improvements may be funded as product discovery at Competios's
discretion. Material acceleration, operational coverage, migration, or
integration is separately quoted or co-funded. Never promise roadmap priority
merely because someone pays €9, and never reject a valuable request solely
because it was first asked by one customer.

## Paid participation policy and ownership

Free-entry events carry no transaction fee. When paid participation is built:

- a Competios-handled payment carries a 5% platform fee;
- an organiser using its own connected Stripe account pays €1 per paid
  participant;
- Stripe or other processor fees are disclosed separately;
- the exact fee and settlement path are shown before the organiser enables paid
  participation;
- refunds, disputes, taxes, settlement, consent, and data handling must be
  specified before launch.

No registration, Stripe connection, payment collection, settlement, or fee
charging works in Competios today. Do not present this policy as a shipped
mechanism. The event's registration price and payment execution must remain in
their owning Calendarius/Paymentus boundary when that draft architecture is
approved; Competios must not create a shadow price or wallet store merely to
collect this fee.

## Limit and billing behaviour

- “Unlimited events” means no product-imposed event-count charge for one Venue
  subscriber using supported formats under ordinary fair use.
- The limit is 100 participants in each event, not 100 per month and not 100
  unique people across the venue.
- A one-time event above 100 participants does not require a Venue
  subscription. Confirm its band before activation: 101–1,000 is €99;
  1,001–10,000 is €199; 10,001–100,000 is €399; 100,001–1,000,000 is €599;
  and more than 1,000,000 is €999.
- A published price is not a capacity promise. Confirm format, tested load,
  operations, and support before accepting any large event; an untested request
  may still be declined.
- Never surprise-charge an overage after an event starts. Resolve price and
  capacity before activation.
- Once an event starts, preserve result entry, adjudication, public history,
  and promised export even if payment later fails.
- A failed renewal blocks future commercial event activation only after notice;
  it never unpublishes completed events.
- Preserve the accepted price through a paid term and notify before a renewal
  price changes.
- Do not meter spectators, page views, administrators, inactive accounts, or
  historical records.

## Community boundary

Community access is for qualifying non-commercial schools, registered
nonprofits, student societies, and genuine hobby groups. A venue, retailer,
sponsored event, client-funded programme, or materially revenue-generating use
is commercial even when the event is small. Free software does not imply free
live operations or custom engineering.

Do not force a community organiser into a paid plan midway through a live event.
Preserve completed records and give clear advance notice if eligibility changes
for future events.

## Platform pricing remains separate

Studios, publishers, federations, and white-label platforms are a different
business. They require production integration, credentials, security controls,
monitoring, data terms, conformance, onboarding, and contracted support. They
must receive a sales-assisted annual platform price plus implementation, not the
€9 organiser subscription and not a low monthly-active-participant tier.

No public platform price should be published until the relevant product and
commercial-readiness gates pass.

## Transition from former promises

The current subscription decision supersedes both the old
US$0/US$10/US$33/US$99 monthly-active-participant policy and the brief
€250-per-event assisted experiment for new enquiries. Preserve trust:

1. publish the dated Venue policy and mark automated billing/payment as absent;
2. honour any already accepted written event commitment;
3. give existing organisers clear notice before future commercial use changes;
4. keep every completed public record available;
5. never retroactively apply a one-time-event band or paid-participation fee.

## Learning plan

For the first ten venue proposals, record:

- monthly versus annual choice;
- typical and maximum participants per event;
- events run per month and completed public outcomes;
- founder onboarding/support minutes;
- paid-entry demand and expected ticket value;
- requests for aligned custom work and whether they repeat across customers;
- participant-to-organiser referrals and ecosystem cross-sell signals;
- renewal or cancellation reason.

The key validation is not whether €9 feels cheap. It is whether a venue runs
more completed events, renews, refers another organiser, and creates monetisable
adjacent demand without consuming recurring founder labour. Review after ten
proposals, five activated venues, or the first three renewals—whichever comes
first.
