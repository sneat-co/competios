# Pricing and packaging strategy

**Decision status:** Assisted-event price test adopted for new enquiries on
2026-08-15; target self-service packages remain proposals
**Strategic role:** Put the bill beside realised value while protecting live
events and community access.

## Pricing decision

Retire monthly active participants as the primary pricing metric and stop
assuming studios will subsidise organiser use.

The current US$0/US$10/US$33/US$99 ladder is economically and operationally
weak:

- it prices 62,000 active competitors at US$33/month, which undermines rather
  than reinforces the credibility of a consequential platform;
- it charges a future studio buyer while giving the present organiser outcome
  away;
- it depends on deduplicating a person across competitions, while the current
  assisted path can use display names without a stable participant identity;
- it has no shipped meter, invoice, checkout, subscription, dunning, or usage
  management;
- the studio integration capabilities that would justify the named tier do not
  exist.

Charge for an activated event and for capabilities that increase organiser or
platform value. Use participant capacity as a package boundary, not the core
value story. Spectators, public-page views, administrators, inactive accounts,
and historical records are never billable usage.

## Commercial rules

1. Price the product that can be fulfilled now.
2. Separate software access from scarce human service.
3. Require explicit payment before a commercial event is activated, never
   halfway through it.
4. Never erase, hide, or lock the history of a completed event for billing.
5. Publish simple prices for organisers; use sales-assisted contracts for
   integrations.
6. Treat free access as a segment policy with eligibility, not an unlimited
   promise attached to the word “club.”
7. Test willingness to pay before building automated billing.

## Immediate offer: assisted events

These are the public offers for qualified new enquiries, but an event becomes
sellable only after the launch gates in
[commercial readiness and trust](./commercial-readiness-and-trust.md) pass.
Prices exclude VAT where applicable and are manually invoiced. Cap the
founding cohort at five concurrent or overlapping engagements so founder
capacity remains credible.

| Offer | Price | Included | Explicit boundary |
|---|---:|---|---|
| Community Pilot | €0 | One supported event for a qualifying school, nonprofit, student society, or genuine hobby group; up to 32 entrants; setup, rehearsal, and public result page | Limited places; one pilot per organiser; no commercial use, bespoke work, or live support window |
| Founding Event | €250 per event | One commercial board-game event in a supported format, up to 32 entrants, configuration, one remote rehearsal, organiser handover, and public result page | No live support window, bespoke product work, registration, payments, or SLA; maximum two founder hours after the standard workflow stabilises |
| Founding Series | €1,000 for up to five events within 90 days | Agreed supported events for one organiser, reusable setup notes, first-event rehearsal, and scheduled office hours | No live event staffing; maximum seven founder hours across the series; no custom integration commitment |
| Managed Event | From €750 per event | Founding Event scope plus a scheduled remote event support window and post-event review | Scope, coverage, capacity, and additional hours agreed before invoice |

The existing Limerick proof event may remain free if it was already offered that
way. Do not add further free commercial pilots after the readiness rehearsal.
If a prospect will not pay, it can contribute as a discovery interview or wait
for the self-service community product; it does not receive unbounded founder
operations.

At an assumed fully loaded founder/operator cost of €50 per hour, the stated
labour caps leave roughly 60–75% contribution margin before exceptional costs
once the standard workflow is stable.
The goal is at least 70% once the workflow is stable. Track actual time and
raise price, narrow scope, or automate the dominant step when a package misses
that threshold. The initial cohort buys evidence as well as service, so a
temporary lower margin must be explicit rather than invisible.

Use a short written order form covering scope, event date, organiser
responsibilities, support window, cancellation, refund, data handling, tax, and
the absence of a service-level agreement. Refund the service fee if Competios
cannot complete the agreed workflow because of a Competios failure; do not
guarantee the organiser's event outcome.

## Target self-service packaging

This is a target price architecture, not a current product catalogue. Publish a
tier only when every named entitlement is shipped, metered, supportable, and
covered by terms.

| Package | Target price | Intended buyer | Target boundary and value |
|---|---:|---|---|
| Community | €0 | Qualified school, registered nonprofit, student society, or genuine hobby organiser | One live event at a time, up to 32 entrants, one organiser, Competios branding, no commercial entry or sponsorship |
| Event pass | €49 per event | Commercial or occasional organiser | One activated event, up to 256 entrants after capacity proof, organiser self-service, import/export, audit history, and normal support |
| Organiser | €99/month or €990/year | Recurring organiser or venue | Up to five live events, reusable templates, five staff, higher capacity, branding controls, and priority support |
| Business | €299/month or €2,990/year | Agency, circuit, or multi-event operator | Up to 25 live events, more staff, custom domain, sponsor presentation, API/webhooks, invoice billing, and named onboarding |
| Platform | From €12,000/year plus implementation from €5,000 | Studio, publisher, federation, or platform | One bounded integration, production credentials, data/security controls, monitoring, and contracted support; custom scope and limits |

Annual organiser packages give twelve months for the price of ten. Do not add a
larger discount until retention and service cost justify it.

The Platform starting point is deliberately far above the current Studio price.
An integration transfers engineering, security, operational, and support risk;
it cannot be priced like a lightweight organiser subscription. It should remain
opportunistic until the organiser business is repeatable.

## Free use and trials

Event planning often lasts longer than fourteen days, so a time-limited trial is
the wrong mechanism. Provide a reusable private draft or rehearsal with sample
data. A commercial organiser pays when it activates a real public event or
sends live participant invitations. The product must show the price and obtain
confirmation before that boundary.

Community eligibility is based on buyer and use. A paid-entry, sponsored,
client-funded, white-label, or materially revenue-generating event is
commercial. A school or nonprofit may buy an event pass when it needs commercial
capabilities; it does not lose access to historical free events.

Assisted setup, data cleanup, migration, live coverage, and custom work are
services. They can be purchased by any tier and are not free merely because the
software tier is free.

## Billing and limit behaviour

- Alert at 80% and 100% of a capacity limit; require an explicit upgrade for a
  future activation instead of applying surprise overages.
- Once an event starts, preserve result entry, adjudication, public history,
  and export even if payment later fails.
- Retry failed payments and notify at 7, 14, and 30 days. After 30 days, make
  the workspace read-only for new events; do not unpublish completed events.
- Preserve the accepted price through a paid annual term. Change renewal price
  only with advance notice.
- Do not meter “unique people” until stable authenticated identity and a
  documented merge/deduplication policy exist.

## Transition from the former public promise

The landing page previously said a club never pays and described the
US$0/US$10/US$33/US$99 monthly-active-participant policy. The 2026-08-15
commercial amendment replaces that policy for new enquiries while preserving
trust for anyone who relied on it:

1. publish the dated organiser-first explanation and assisted offers;
2. keep direct contact, terms, contracting entity, and readiness gates honest;
3. grandfather organisers who relied on the old promise for twelve months or
   their next three events, whichever is more generous;
4. give at least 90 days' written notice before charging an existing organiser
   for a future event;
5. retain free access to every historical public record.

The page should not display self-service tiers until checkout and the named
capabilities work. Until then, publish assisted-event prices and label future
self-service pricing as planned only if there is a reason to show it.

## Price-learning plan

For the first five paid proposals, record the buyer, event economics, quoted
offer, reaction, won/lost reason, expected founder hours, actual hours, and
repeat decision. Do not improvise discounts. If price is the objection, trade
scope—not value—for a lower fee. Review after five proposals or three completed
paid events, whichever happens first.

The competitor benchmark in
[the research overview](../competitors/README.md) is a sanity check, not a price
ceiling. Competios must charge more than self-service bracket software while it
includes hands-on operations, and later reduce service cost through product
automation rather than apologising for the price.
