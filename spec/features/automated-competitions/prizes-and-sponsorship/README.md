---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Prizes and sponsorship

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/prizes-and-sponsorship?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/prizes-and-sponsorship?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/prizes-and-sponsorship?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/prizes-and-sponsorship?op=request-change) |
**Status:** Draft
**Source Ideas:** automated-competition-platform

## Summary

Publish truthful configured prize and sponsor facts, calculate tied entitlements and track manual fulfilment without building payment rails.

## Problem

The Bots Cup is free: no fee, purchase or payment is required to enter, compete
or claim a prize. It may have cash or non-cash contributions, but Competios
has no model for a truthful published prize fund, sponsor contribution, tied
entitlement or manual fulfilment. The founder is prepared to subsidise up to
approximately €500 overall. This is a private, manually managed ceiling—not a
public prize pool, spending target or automatic gate—and publishing it as one
would create a consumer promise before eligibility, tax, delivery and sponsor
terms are settled.

Building a wallet or payment rail would also cross Competios' boundary and
delay the first event. The MVP needs honest commitments and an auditable manual
workflow, not automated settlement.

**Mechanic:** an exact Tournament freezes funded contribution facts and
position-based allocation rules before registration, derives winner
entitlements from its mapped Competition's final standing and records manual
fulfilment. **Real-world analogy:** the organiser
publishes the prize table, labels who supplied each prize, and keeps signed
receipts after handing prizes to winners; it does not become a bank.

## Behavior

### Legal and operations owner

Petamatic Limited, Ireland, is the legal and operations owner for the first
event. It remains responsible for arranging the required review and publishing
only confirmed rules, prize and eligibility facts.

### Fund and contribution facts

A `PrizeFund` belongs to one exact Tournament inside an Event, references that
Tournament's immutable Competition mapping, and has a publication state. It is
not keyed by a legacy Edition. It contains one or more immutable `Contribution`
records:

- contributor/sponsor identity and viewer-safe attribution;
- contribution kind (`cash`, `voucher`, `credit`, `licence`, `hardware`,
  `service` or another configured non-cash kind);
- currency and exact monetary value when meaningful, plus stated retail value
  only when substantiated;
- funded/confirmed/pending status, evidence reference and fulfilment owner;
- restrictions, geographic/age eligibility, expiry and substitute policy; and
- public placement/benefit terms approved for that Event/Tournament.

Only confirmed funded contributions count in a guaranteed published total.
Pending sponsor discussions and the founder's spending ceiling are private.
Public copy may say prizes are being finalised; it may not imply a minimum,
sponsor or value that has not been committed.

### Season 1 funding decision

The founder approved a **€250** Season 1 target allocation on 2026-08-11: €125
for first, €75 for second and €50 for third. Funding confirmation and the
legal/operations gate must still pass before registration or public promotion.
This makes the inaugural result tangible. It is not a public promise until the
contribution is funded and the rules are approved. The remaining approximate
€250 within the private overall ceiling is unallocated. Petamatic decides
manually whether to use it while monitoring actual provider bills; it is
separate from prize funding and does not change entrant entitlements.

Confirmed sponsor value may add to that table or supply separately labelled
developer-tool prizes; it must not reduce the founder-funded positions or turn
organiser infrastructure credits into advertised entrant value. Shared places
still use the published combine-and-split rule below.

### Allocation, ties and entitlements

The organiser freezes a position-based `PrizeAllocation` before registration
opens. Each place may receive several components. The rules state whether every
component is divisible, how currency rounding/remainder works, which
eligibility restrictions apply and what an indivisible replacement is.

When positions remain shared after every published tie-break, Competios combines
the prize components assigned to all occupied positions and splits divisible
value equally among the tied participants. It never silently divides an
indivisible licence/device: the prepublished policy must choose equal equivalent
substitutes, a draw, joint custody where meaningful, or a cash/value substitute.
The derivation records final standing revision, occupied places, source
allocation version and exact arithmetic/remainders.

An `Entitlement` is append-only and moves through `calculated`,
`eligibility-pending`, `confirmed`, `fulfilment-pending`, `fulfilled`,
`failed` or `forfeited`, with actor, timestamp, safe reason and private evidence.
Adjudicating a standing creates a superseding entitlement calculation; it never
edits a paid receipt in place.

### Manual fulfilment and privacy

MVP fulfilment is an organiser operation. Competios records responsible actor,
method category, sent/claimed timestamp, reference fingerprint and private note;
it does not store full bank/card credentials or move value. The winner supplies
minimum necessary delivery and tax/eligibility information in a private,
retention-bounded flow after winning, not in the public registration form.

Public pages show funded totals/components, allocation, sponsor attribution,
winners and safe fulfilment status only. Personal addresses, tax identifiers,
voucher codes, licence keys and payment references never enter public
projections or analytics.

### Sponsor packages and surfaces

Season 1 supports at most three simple contribution roles:

- **Prize partner** — funds a named prize and receives labelled Cup/prize-page
  placement plus winner-announcement acknowledgement;
- **Developer-tool partner** — supplies useful participant credit/licences and
  optional documentation; no forced product integration or automatic lead
  sharing; and
- **Community/media partner** — contributes promotion/commentary and receives
  relevant cross-promotion.

Season 1 does not offer naming sponsorship. Sponsor association grants no
competition, moderation, eligibility or result authority. Page design groups
sponsors beside the value they provide and keeps gameplay/standing primary.

Potential categories are AI/API, cloud/infrastructure, coding tools, game
development, source-control platforms and developer communities. Named
companies in research are prospects only, never commitments.

### Rules and launch gate

Before registration, publish organiser identity/contact, free-entry statement,
eligibility, exact UTC dates/deadlines, entry/source rules, standing/tie rules,
prize description/value/count, fulfilment timing, sponsor role,
disqualification/appeal, IP/privacy and governing-law approach. No purchase or
payment may be required to enter or claim.

Legal review must settle eligible countries/age, sanctions/export restrictions,
global fulfilment, winner tax wording, privacy/retention and consumer-promotion
law before a public prize promise. Winner copy says recipients may have local
tax obligations without pretending one jurisdiction's treatment is universal.

### MVP boundary

This Feature stores/display commitments, calculates entitlements and audits
manual fulfilment. Wallet balances, payment processing, sponsor marketplace,
invoicing, tax calculation and automated voucher procurement remain with future
owning products/features. Because there are no users or deployed records, this
ships one clean schema with no migration or compatibility path.

## Acceptance Criteria

### AC: unconfirmed-money-is-not-a-promise

**Given** the founder ceiling and several pending sponsor conversations but no
funded contribution<br>
**When** an anonymous visitor opens the Cup page<br>
**Then** no guaranteed amount or sponsor name is rendered and private planning
facts are absent from every public projection/cache.

### AC: frozen-allocation-before-registration

**Given** confirmed contributions and a position allocation<br>
**When** registration opens<br>
**Then** the published allocation version is immutable for existing entrants;
an authorised later addition creates a clearly versioned, non-reducing
amendment accepted under the published rules.

### AC: tied-positions-split-divisible-value

**Given** three participants share positions two through four after every
tie-break and those positions contain divisible cash/value components<br>
**When** final standing is sealed<br>
**Then** the three allocations are combined and split equally with exact
rounding/remainder evidence, producing one idempotent entitlement per eligible
participant.

### AC: indivisible-prize-follows-published-policy

**Given** tied positions include one indivisible licence or device<br>
**When** entitlements calculate<br>
**Then** the prepublished substitute/draw policy determines the outcome; the
system never silently gives it to the first participant or invents a cash value.

### AC: manual-fulfilment-is-private-and-audited

**Given** a confirmed winner supplies private fulfilment details<br>
**When** an organiser records sent, claimed, failed or forfeited status<br>
**Then** the immutable audit carries actor/time/reference while the public page
shows only safe status and no address, tax identifier, code, key or payment
reference.

### AC: sponsor-has-no-event-authority

**Given** a configured prize, developer-tool or media partner<br>
**When** it attempts an entry, standing, moderation or result operation<br>
**Then** sponsor association supplies no authority and the operation fails
unless that principal separately holds the required organiser role.

## Open Questions

- Which countries and minimum age are eligible for the first event?
- What Irish/global promotion, tax, sanctions and privacy review is required
  before registration and public promotion?
- Are non-cash components allowed to vary by winner location, and what equal-
  value substitute policy is acceptable?

---
*This document follows the https://specscore.org/feature-specification*
