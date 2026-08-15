---
format: https://specscore.md/feature-specification
status: Implementing
---

# Feature: Landing pages and copy

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-pages-and-copy?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-pages-and-copy?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-pages-and-copy?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-pages-and-copy?op=request-change) |
**Status:** Implementing
**Source Ideas:** —
**Grade:** B

## Summary

The landing site's pages, honest copy, photography and OG cards, built on the landing site foundation.

## 2026-08-15 commercial amendment

The founder replaced the earlier “community organisers stay free; studios pay
by monthly active participant” thesis with organiser-first pricing and selected
board-game nights, events and tournament organisers as the first market. A
later founder correction rejected the initial per-event assisted-service ladder
as a poor fit for weekly venues.

The current policy is a €9 monthly or €99 annual Venue subscription for one
commercial business or venue, covering an unlimited number of supported events
with up to 100 participants in each event. A one-time event above 100
participants does not require a Venue subscription and uses a confirmed capacity
band: €99 for 101–1,000 participants, €199 for 1,001–10,000, €399 for
10,001–100,000, €599 for 100,001–1,000,000, and €999 above 1,000,000. Free
participation carries no transaction fee. Paid participation is not built
today; when it ships, the adopted policy is a 5% platform fee when Competios
handles payment or €1 per paid participant when the organiser connects its own
Stripe account, with processor fees separate. Live operational support and
reusable vision-aligned custom work are separately scoped. Qualifying
non-commercial schools, nonprofits, students and genuine hobby organisers
retain a bounded free path.

Enquiries and fit checks are open, but no paid subscription or invoice
commitment is accepted until the production dress rehearsal and written-order,
legal and support readiness checks pass. After that gate, founding access is
agreed in writing and manually invoiced; there is no automated checkout,
renewal or usage meter.

The undeployed waitlist form previously returned `405`. Until its owning
Feature has a satisfiable abuse-control policy and working email prerequisites,
the pages use a direct `mailto:` contact instead and collect nothing. This makes
the English inventory truthful and actionable, so English is indexed.

The homepage also introduces GameBoard.live as a bounded live-game companion:
Competios owns the competition; GameBoard.live owns the live clock, score and
game-day display. It states beside the claim that no automatic result handoff
exists yet.

## Problem

The approved design
([`landing-design-2026-08-13.md`](../../research/landing-design-2026-08-13.md))
describes a marketing site whose copy was written from the domain model, before
the offline organiser flow shipped. The reconciliation that followed
([`landing-copy-reconciliation-2026-08-14.md`](../../research/landing-copy-reconciliation-2026-08-14.md))
classified 37 substantive claims drawn from the three approved mockups and the design's door flows:

| Verdict | Count |
|---|---|
| shipped | 5 |
| partial | 12 |
| not built | 15 |
| unverified | 5 |

**The most serious gap is the promise itself.** Both CTAs — *"Start a
competition"* and *"Your next competition starts in about four minutes"* —
describe self-service creation that does not exist in any surface. There is no
`CreateCompetition` route in `backend/api4competios/api.go` or
`backend/api4competiosapp/`; PR #39's own description records the limitation,
and `docs/runbooks/offline-tournament-pilot.md` §1 states a competition must
already exist, pre-configured by an admin bootstrap. Every door inherits that
gap, because every door's first verb is "create".

Second, `/seasons` — the design's flagship positioning page — describes a
season domain that is not in the code: no `Season` entity, no promotion, no
home-and-away variant, and no playoff transition, since each shipped
`FormatKind` is a single self-contained format that cannot hand off into
another.

Third, the homepage Proof block presents the Chess Raiders Creators Cup as
*"Running now"*, while its plan has zero completed tasks and its configuration
is still an unapproved draft.

Shipping the mockups as written would put fifteen untrue claims across the
site, starting with the one every visitor reads first. This Feature builds the pages the design specifies while
making every claim on them true today — and captures the demand the honest
version generates, since a visitor who wants a competition run can no longer
self-serve and must reach a human instead.

It also has something to gain. The reconciliation found capabilities the design
never claimed: immutable organiser results with a real void/replay/forfeit
adjudication path, idempotency-key-safe retries, and optimistic-concurrency
version fencing. Those answer `/seasons`'s own worry about state drifting
"the moment two people edit it", and no competitor page says them.

## Behavior

### Claim honesty

#### REQ: claims-traceable-to-shipped

Every product claim on a published page traces to a row in the
reconciliation, and its treatment is fixed by that row's verdict:

| Verdict | Treatment |
|---|---|
| `shipped` | May be stated as present capability. |
| `partial` | May be stated, with its caveat in the same sentence or the next. |
| `not built` | Omitted, or written in explicitly forward-looking form — "we're building", "pilot", "join the waitlist" — never present tense. |
| `unverified` | May be stated **only as policy or intent, never as a working mechanism.** |

The original reconciliation's four `unverified` monthly-active-participant
pricing rows and the first per-event amendment were superseded by the current
2026-08-15 subscription decision above. The €9/€99 prices and per-event limit
may be published as policy, but the page must state that no paid subscription
or invoice commitment is accepted until the production dress rehearsal and
written-order, legal and support readiness checks pass. After that gate, a
person can agree access and invoice it. The page must still say that no
automated billing, checkout, renewal or usage meter exists. The remaining
`unverified` rescheduling line keeps its original treatment.

A `partial` claim carries its caveat in the same sentence or the one after it.
It is not enough for the caveat to exist elsewhere on the page.

When code later makes a claim true, the page change and the reconciliation-row
update land together, so the document never drifts from what is published.
That is a commit-hygiene rule for authors, not a property of the built site,
which is why no acceptance criterion asserts it.

#### REQ: no-self-service-cta

No call to action implies that a visitor can create a competition themselves.
The primary CTA offers founder-assisted onboarding — the flow that genuinely
exists for pilot #1 — and leads to a direct founder email, not to a signup,
broken form or application shell.

The words "Start a competition" and any equivalent imperative do not appear as
a CTA anywhere on the site until a self-service creation route exists.

#### REQ: proof-block-honesty

The homepage Proof block claims a competition is live only when a specific
public competition URL is verified to render with populated fixtures or
standings. Until then it does not display a live-status chip, and it links to a
named verified competition rather than a catalogue that may be empty.

The Chess Raiders Creators Cup is not described as running, accepting
applications, or handling qualification until its own plan reports that state.

#### REQ: organiser-pricing-is-honest

The pricing page presents the commercial amendment: bounded Community access at
€0; one Venue subscription at €9/month or €99/year for one business or venue,
an unlimited number of supported events and up to 100 participants in each
event; and a one-time-event ladder of €99 for 101–1,000 participants, €199 for
1,001–10,000, €399 for 10,001–100,000, €599 for 100,001–1,000,000, and €999
above 1,000,000. A one-time event does not require a Venue subscription. It
identifies board-game stores, cafés and venues as the first commercial buyer
and limits the free path to qualifying non-commercial schools, nonprofits,
students and hobby groups.

The page says enquiries and fit checks are open, but no paid subscription or
invoice commitment is accepted until the production dress rehearsal and
written-order, legal and support readiness checks pass. After that gate, a
person confirms fit and term, then manually invoices founding access. It does
not imply online checkout, card-on-file, automatic renewal, a usage dashboard
or instant activation. The 100-participant boundary applies independently to
each event; event count is not metered. A free commercial evaluation is a fit
check and fictional rehearsal, not unpaid commercial access. Billing never
interrupts an event already under way or removes its public history.

The page welcomes real-event feedback and reusable custom work aligned with the
product direction while stating that the subscription does not buy unlimited
bespoke engineering. It labels the future 5%/€1 paid-participation policy as
unavailable today and does not imply that registration, Stripe connection,
payment collection or fee charging works now.

### The pages

#### REQ: page-inventory

The site publishes: the home; the doors `/one-night`, `/seasons` and
`/online`; `/pricing`; `/how-it-works`; `/about`, `/faq`, `/privacy`,
`/terms`; and the locale 404 documents the foundation wires.

`/for-games` is **conditional**: every claim in its flow is `not built` and,
unlike the other three doors, it has no shipped half to describe honestly. It
publishes only if the founder resolves Open Question 4 in its favour, in which
case it ships as a forward-looking page with a direct-contact CTA and no present-tense
capability claim. Until then the fourth door is absent from the home's door
grid rather than linking to a page that cannot be written truthfully.

Each door page carries its own flow, written from what the shipped organiser
loop actually does, and each links to direct contact rather than to a
self-service action.

#### REQ: seasons-keeps-flagship-slot

`/seasons` keeps its position as the lead door, per founder decision. Its page
is built from two truthful halves:

- **What is real today** — the organiser result loop, immutable results with a
  void/replay/forfeit adjudication path, idempotency-safe retries, and
  optimistic-concurrency version fencing. This is the answer to "the week a
  spreadsheet breaks" and it is shipped.
- **What is coming** — seasons, fixtures across weeks, promotion and playoff
  qualification, written as in-development with a direct-contact call to action.

The page never implies a `Season` entity, promotion, home-and-away scheduling
or a playoff transition exists.

#### REQ: shipped-strengths-surfaced

The pages name the capabilities the design missed and the reconciliation
found: results are immutable and corrections are recorded acts rather than
edits; retries are idempotency-key safe; concurrent organiser writes are
version-fenced; a public competition page needs no account. These are true,
verifiable and currently unclaimed.

#### REQ: gameboard-companion-boundary

The homepage features GameBoard.live as the specialist companion for a contest
that needs a live score, clock or game-day spectator display. The same section
states that Competios remains authority for entrants, fixtures, progression,
adjudication and standings, while GameBoard.live owns only its live game.

The section identifies GameBoard.live's current strongest surface as basketball
and its separate chess clock/PGN tools. It states adjacently that no automatic
result exchange exists. It must not imply that Competios creates GameBoard.live
games, that GameBoard.live submits official results, or that either product is
already an integrated workflow until the owning integration Feature's
end-to-end acceptance test passes.

### Media

#### REQ: photography-from-shortlist

Photographs are the vetted picks in
[`landing-photo-shortlist-2026-08-14.md`](../../research/landing-photo-shortlist-2026-08-14.md),
downloaded into the `landings/` package, resized, and recorded in a
`PHOTO_CREDITS.md` carrying source, photo-page URL, photographer and licence
for every image — ToGethered's pipeline, which also requires each Unsplash
candidate to be confirmed not Unsplash+.

Two celebration scenes fell short of three candidates (board games has two,
chess has one), and the club-night scene has no verified "several tables, wide
room" shot — all three of its candidates are single-table. The strip ships with
what is verified rather than padded; the wide-room gap is Open Question 5.

#### REQ: og-cards-per-page

Every published page has an OG card generated at build and checked in CI, so a
shared link renders with the page's own title rather than a fallback.

### Going live

#### REQ: english-indexed-only-when-true

English ships `indexed: true` because the complete reviewed inventory is public
and its contact action opens a working direct email. Every untranslated locale
remains `indexed: false`; it may flip only with reviewed translation coverage.

## Architecture

| Unit | Does | Depends on |
|---|---|---|
| `landings/src/pages/**` | The page routes, one composition per page shared across locales | landing-site-foundation |
| `landings/src/data/**` | The English content source the foundation's overlays localise | foundation i18n |
| `landings/src/components/**` | Broadsheet artifacts, photo bands, door cards, pricing tiers, direct-contact band | design tokens |
| `landings/PHOTO_CREDITS.md` | Licence record for every image | the shortlist |

The pages render a direct email link because the planned waitlist route is not
deployed. `landing-waitlist-capture` continues to own any future form handler,
bindings and abuse controls; its form may return only when that entire journey
is implemented and verified.

## Data flow

A visitor loads any page — static, no API call, no application JavaScript. A
contact click opens the visitor's email client through `mailto:`; no address or
message is submitted to the site.

## Error handling and failure modes

| Failure | Behaviour |
|---|---|
| The visitor has no configured email client | The visible `alex@sneat.co` address can be copied into another client. |
| A photograph is missing at build | The build fails rather than shipping a broken image or a silent placeholder. |
| A claim's reconciliation row says `not built` | Review-level concern: the claim must not ship. Enforced by review, not by code. |

## Testing strategy

- A build-time check that every image referenced by a page exists in
  `PHOTO_CREDITS.md`.
- OG card presence check per page, reusing the foundation's pipeline.
- Copy claims are verified by review against the reconciliation, not by a test
  — an automated check cannot judge whether a sentence overclaims.

## Rehearse Integration

No Rehearse stubs. The repository has no Rehearse harness, and every
mechanically-checkable AC below is discharged by the build-time checks named
above. The claim-honesty ACs are discharged by review against the
reconciliation, which no test can do. Recorded deliberately.

## Not doing / out of scope

- Any change to the foundation's routing, i18n or deployment behaviour.
- The future waitlist route, its bindings, its abuse controls and its responses
  — specified in `landing-waitlist-capture`. The current page does not render
  or submit that form.
- Any third-party script, and any CSP change.
- Self-service competition creation, or any UI driving the shipped protected
  organiser routes — those are product work, not marketing pages.
- Metering or billing.

## Dependencies

- `landing-site-foundation` — the `landings/` package, routing, i18n, the
  per-locale `indexed` flag and the OG pipeline this Feature fills in.
- `landing-waitlist-capture` — a future replacement for direct email after its
  abuse-control policy, sender and destination prerequisites are implemented.
  It is not a launch dependency for the current direct-contact journey.

## Acceptance Criteria

### AC: no-self-service-claim

**Given** the published site
**When** every page's rendered text and every CTA target is inspected
**Then** no CTA reads "Start a competition" or an equivalent imperative
implying self-service creation, and every primary CTA resolves to the direct
contact section.

**When** a reader follows the primary CTA
**Then** they can open a pre-addressed email to the founder, and the visible
address remains copyable if no email client is configured; they do not reach a
signup, broken form or application shell.

*Verifies REQ: no-self-service-cta.*

### AC: claims-match-the-reconciliation

**Given** the reconciliation's per-claim verdicts
**When** each published product claim is checked against it
**Then** every claim maps to a reconciliation row and is treated per that
row's verdict: `shipped` may be present tense; `partial` carries its caveat in
the adjacent sentence; `not built` appears only in forward-looking form;
`unverified` appears only as policy or intent, never as a working mechanism.

*Verifies REQ: claims-traceable-to-shipped.*

### AC: seasons-page-is-honest-and-flagship

**Given** `/seasons` is published
**When** the page is read
**Then** it holds the lead door position, its "real today" half describes only
the shipped organiser loop — immutable results, recorded adjudication,
idempotency-safe retries, version-fenced concurrent writes — and its season,
promotion, home-and-away and playoff material is written as in-development with
a direct-contact CTA.

**When** the page is searched for present-tense season language
**Then** it contains no claim that a `Season` entity, promotion, home-and-away
scheduling or a playoff transition exists.

*Verifies REQ: seasons-keeps-flagship-slot.*

### AC: proof-block-only-claims-verified-liveness

**Given** no public competition is verified populated
**When** the homepage Proof block renders
**Then** it shows no live-status chip and makes no claim that the Creators Cup
is running, accepting applications or qualifying anyone.

**Given** a specific competition URL is verified to render populated fixtures
or standings
**When** the Proof block renders
**Then** it links to that named competition rather than to the catalogue.

*Verifies REQ: proof-block-honesty.*

### AC: organiser-pricing-is-published-and-readiness-gated

**Given** `/pricing` is published
**When** it is read
**Then** it lists bounded Community access at €0, the Venue subscription at
€9/month or €99/year, and one-time event bands of €99 for 101–1,000
participants, €199 for 1,001–10,000, €399 for 10,001–100,000, €599 for
100,001–1,000,000, and €999 above 1,000,000.

**Then** the Venue card states that one business or venue may run an unlimited
number of supported events with up to 100 participants in each event, and it
does not introduce an event-count or monthly-participant meter.

**Then** enquiries and fit checks are described as open, while paid subscriptions
and invoice commitments are blocked until the production dress rehearsal and
written-order, legal and support readiness checks pass.

**Then** founding access after that gate is described as agreed in writing and
manually invoiced, the free business evaluation is limited to a fit check and
fictional rehearsal, and no element implies online checkout, automatic renewal,
a usage counter or a billing dashboard.

**Then** it says a one-time event does not require a Venue subscription, while
capacity above 100 participants and aligned custom work are separately
confirmed or scoped and published pricing is not represented as proof of
technical readiness at every scale.

**Then** paid registration is described as unavailable today, free
participation carries no transaction fee, and the future 5% Competios-handled or
€1 connected-Stripe policy is clearly labelled as policy rather than a working
payment mechanism.

*Verifies REQ: organiser-pricing-is-honest.*

### AC: photography-is-licensed-and-recorded

**Given** the site is built
**When** `PHOTO_CREDITS.md` is compared with the images referenced by pages
**Then** every referenced image has a row naming source, photo-page URL,
photographer and licence, every Unsplash entry is recorded as confirmed not
Unsplash+, and no referenced image is missing from the file.

**Given** a page references an image absent from the build
**When** the build runs
**Then** it fails rather than shipping a broken or silently substituted image.

*Verifies REQ: photography-from-shortlist.*

### AC: every-page-has-an-og-card

**Given** the site is built
**When** the OG check runs in CI
**Then** every published page has its own card, and a page without one fails
the build.

*Verifies REQ: og-cards-per-page.*

### AC: english-indexes-only-with-real-copy

**Given** the complete reviewed English inventory and its direct email journey
**When** an English page is served
**Then** it carries no `noindex` and appears in the sitemap.

**Given** a locale still falls back to English rather than carrying a reviewed
translation
**When** one of its pages is served
**Then** it carries `noindex` and is absent from the sitemap.

*Verifies REQ: english-indexed-only-when-true.*

### AC: every-page-in-the-inventory-is-published

**Given** the site is built
**When** the published routes are enumerated
**Then** the home, `/one-night`, `/seasons`, `/online`, `/pricing`,
`/how-it-works`, `/about`, `/faq`, `/privacy`, `/terms` and the locale 404
documents are all present, and each door page carries its own flow section
rather than repeating a shared one.

**Given** Open Question 4 is unresolved
**When** the home's door grid renders
**Then** `/for-games` is absent from it and no link targets that page.

*Verifies REQ: page-inventory.*

### AC: shipped-strengths-appear-somewhere

**Given** the published site
**When** it is searched for the capabilities the reconciliation found unclaimed
**Then** immutable results with recorded adjudication, idempotency-safe
retries, version-fenced concurrent organiser writes and the no-account public
competition page each appear on at least one page, described as current
capability.

*Verifies REQ: shipped-strengths-surfaced.*

### AC: gameboard-is-a-bounded-companion

**Given** the homepage's GameBoard.live section
**When** its heading, copy, link and adjacent caveat are read together
**Then** it presents GameBoard.live as an optional live score, clock and
game-day display for a contest, while Competios remains authority for the
competition, progression, adjudication and standings.

**Then** it identifies basketball as GameBoard.live's strongest current live
surface, mentions the separate chess clock/PGN utility without calling it a
tournament integration, and states that automatic game creation and result
exchange are not connected yet.

*Verifies REQ: gameboard-companion-boundary.*

## Open Questions

**All four were answered by the founder on 2026-08-14, and the site was built
to those answers. They are kept here with their resolutions rather than deleted,
because each one is a decision somebody will want the reasoning for later.**

1. **Which specific competition URL the Proof block links to.** *Resolved: no
   link until one is verified populated.* It must be verified populated before
   the block can claim liveness at all, and `/competitions` — which now exists
   and says honestly that nothing has been published yet — was rejected as a
   substitute: an empty catalogue undercuts the sentence beside it. The Proof
   block and the `/seasons` handoff ship with no live link and say why.
2. **Whether `/for-games` ships at launch at all.** *Resolved: yes, published
   forward-looking.* Its entire flow is `not built` and, unlike the other doors,
   it has no shipped half to describe honestly, so it ships under exactly the
   condition `REQ: page-inventory` sets: a direct-contact CTA and no present-tense
   capability claim. Its door card in the home grid carries an "in development"
   tag, and `landings/test/pages.test.mjs` fails the build on present-tense
   capability phrasing. The design's paper code card and full tier table are
   deliberately not on it — a code sample of an endpoint that does not exist is
   a present-tense claim however it is framed.
3. **The club-night scene has no verified wide-room photograph.** *Resolved:
   ship the single-table image.* Every candidate is a single table, which
   undersells "several tables, tight room"; the founder accepted the honest
   substitute rather than funding another sourcing pass or buying paid stock.
   The shortfall stays recorded in `landings/PHOTO_CREDITS.md`.
4. **The moments strip's board-games and chess photographs are not literal
   wins.** *Resolved: ship both substitutes.* The strip's job is the emotional
   payload rather than evidence, and both shortfalls stay recorded in
   `landings/PHOTO_CREDITS.md` rather than being papered over.

---
*This document follows the https://specscore.md/feature-specification*
