# Competios commercial strategy

**Decision status:** Organiser-first direction adopted; later self-service and
platform packages remain proposals
**Prepared:** 2026-08-15
**Scope:** The commercial path from the current founder-assisted pilot to a
repeatable organiser business. Assisted qualification prices and enquiries are
published with this suite, but paid bookings remain blocked until the production
dress rehearsal and written-order, legal and support readiness checks pass.
Target software packages remain gated proposals rather than sellable
entitlements.

## Executive decision

Competios should retire the thesis that community organisers use the product
free while game studios eventually pay for everyone.

That model puts the bill furthest from the buyer receiving immediate value,
depends on a studio integration product that does not exist yet, and anchors a
high-consequence platform at implausibly low prices. Large studios are also the
buyers most able to build or integrate alternatives and the slowest to close.
They may become valuable platform customers later, but they should not fund the
company's survival now.

The replacement thesis is:

> Competios helps an organiser finish a real competition with a public record
> that participants can trust. Commercial organisers pay for that outcome.
> Community use earns a deliberately bounded free product. Studios are a later,
> separately priced platform market—not the subsidy engine.

The immediate product is not self-service software. It is a founder-assisted
competition operation delivered through the capabilities that exist today.
Once the readiness gates in
[commercial readiness and trust](./commercial-readiness-and-trust.md) pass, the
first revenue should come from fixed-scope assisted events. Self-service event
passes and subscriptions follow only after the organiser workflow, billing,
metering, and support controls exist.

## The strategic choices

| Choice | We will do | We will not do |
|---|---|---|
| First paying customer | Board-game stores, cafés, venues, conventions, and recurring tournament organisers running a supported format | Wait for a large studio contract |
| Initial offer | Sell a bounded, assisted event outcome | Present the authenticated API workflow as self-service SaaS |
| Free access | Reserve it for qualified schools, nonprofits, and genuine hobby use; charge separately for human assistance | Promise that every club or league is free forever |
| Value metric | Charge for publishing/operating an event and for higher-value capabilities | Charge primarily by a deduplicated monthly-active-participant measure that the current product cannot meter |
| Positioning | Competition operations and results integrity | Commodity bracket generation or an all-in-one tournament suite |
| Growth | Use completed public events, repeats, and organiser referrals | Buy broad traffic before paid-event conversion and retention are proven |
| Trust | Earn it through truthful scope, accountable support, recovery, export, and evidence | Assume a price tag or “enterprise” language creates trust by itself |

The 2026-08-15 commercial amendment replaces the public
US$0/US$10/US$33/US$99 policy for new enquiries with bounded assisted-event
offers. Existing organisers keep the transition protections in
[pricing and packaging](./pricing-and-packaging.md); no old public record is
removed or placed behind payment.

## What business we are building

### Now: assisted competition operations

The board-game organiser brings a real date, entrant list, and supported format. Competios
configures the competition, rehearses the workflow, gives the organiser a
public page, and provides only the support window purchased. The organiser
retains event authority and enters results. Competios supplies a retry-safe,
concurrency-protected record with explicit adjudication rather than silent
history edits.

The first proof is not registrations or waitlist emails. It is paid events that
complete, remain publicly readable, fit within the labour allowance, and lead
to a repeat or referral.

### Next: event-priced organiser software

After organisers can configure and run a competition without founder
intervention, Competios should offer a free community workspace, a paid event
pass, and recurring organiser packages. Public viewing remains free. A free
draft or rehearsal lets a buyer validate fit; payment is required when a
commercial event is activated for live use.

### Later: a platform product

Studios, publishers, federations, and platforms become addressable only after
there is a production API or SDK, service identity and key management,
monitoring, data controls, integration conformance, and a support model. That is
a sales-assisted annual contract with an implementation fee, not a US$33/month
self-serve tier.

## Why the recommendation holds from each executive perspective

| Perspective | Honest assessment | Strategic consequence |
|---|---|---|
| VP Marketing | “Free forever” obscures the serious outcome and attracts users with little willingness to pay | Lead with a trusted completed competition, publish prices for commercial use, and show proof rather than feature volume |
| VP Business Development | Studios require integrations, procurement, security evidence, and long cycles; organisers can buy a bounded event | Use founder-led organiser sales now; keep at most one bounded studio design-partner motion |
| Growth | A public results page can distribute the product, but free signups without completed events do not compound | Optimise completion, repeat events, referrals, and “run one like this” conversion |
| VP Finance | The current ladder produces almost no revenue even at large usage and does not pay for founder support | Invoice assisted work, cap included labour, target at least 70% contribution margin, and test willingness to pay before building billing |
| Product and Operations | The core record is real, but the organiser console, registration, billing, and enterprise controls are not | Sell only the assisted workflow; make capability gates control every new package |
| Customer Trust | Payment can signal accountability, but an unsupported paid claim destroys more trust than free software | Pair price with explicit scope, named support, incident handling, durable history, and a safe exit |

## Strategy suite

Each document owns one decision domain. Other documents link to it instead of
copying its policy.

| Document | Owns |
|---|---|
| [Market and ideal customer](./market-and-icp.md) | Buyer priority, jobs, qualification, and exclusions |
| [Positioning and differentiation](./positioning-and-differentiation.md) | Category, promise, competitor contrast, and claim discipline |
| [Pricing and packaging](./pricing-and-packaging.md) | Who pays, offers, target tiers, free boundary, and migration policy |
| [Go-to-market](./go-to-market.md) | Founder-led acquisition, sales journey, channels, and near-term targets |
| [Growth and retention](./growth-and-retention.md) | Repeat, referral, public-page loops, experiments, and anti-metrics |
| [Ecosystem and cross-sell](./ecosystem-and-cross-sell.md) | Product boundaries and need-triggered expansion into live scoring, attendance, and community coordination |
| [Commercial readiness and trust](./commercial-readiness-and-trust.md) | What may be sold or promised and the evidence needed to advance |
| [Operating plan and scorecard](./operating-plan-and-scorecard.md) | Customer journey, stage gates, 90-day execution, metrics, and cadence |

Product features and lifecycle decisions still belong in `spec/` and
SpecScore. Competitor facts belong in `docs/competitors/`. These strategy
documents translate those inputs into commercial choices; they do not become a
parallel product specification.

## Non-negotiable guardrails

- Do not market self-service creation, participant registration, Swiss,
  seasons, payments, embeds, studio integration, white label, service-level
  agreements, or automated game results as shipped.
- Do not let an invoice, failed renewal, or capacity limit interrupt a live
  event or erase its public history.
- Do not make participant counts the primary bill when the product cannot
  reliably deduplicate display-name-only entrants.
- Do not make community users carry founder support cost. Free software and
  free human labour are different policies.
- Do not use “only Competios” competitor claims without direct, current proof.
- Do not scale paid acquisition until a paid organiser cohort completes and
  repeats within acceptable support economics.
- Do not sell the Sneat Co. ecosystem as an integrated suite until the handoffs
  are demonstrated. Cross-sell one adjacent job only when the organiser names
  that pain.

## Evidence base

This strategy starts from the
[competitor pricing overview](../competitors/README.md), the
[offline tournament pilot runbook](../runbooks/offline-tournament-pilot.md),
the [offline outreach plan](../../spec/plans/offline-tournaments-outreach-mvp.md),
and the current [English landing copy](../../landings/src/i18n/strings/en.ts).
Competitor prices were verified on 2026-08-15; they should be rechecked before
any public pricing launch.

The board-game beachhead and product-boundary evidence also draw on the Sneat
Co. organiser research in the backstage repository. The resulting handoff
policy is captured locally in
[ecosystem and cross-sell](./ecosystem-and-cross-sell.md).
