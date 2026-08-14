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

The `unverified` rule exists because four of the reconciliation's five
`unverified` rows are the pricing claims: no billing or metering code exists,
so the tiers are a real founder decision but not a running meter. The fifth is
`/seasons`'s rescheduling line, which is treated the same way.

A `partial` claim carries its caveat in the same sentence or the one after it.
It is not enough for the caveat to exist elsewhere on the page.

When code later makes a claim true, the page change and the reconciliation-row
update land together, so the document never drifts from what is published.
That is a commit-hygiene rule for authors, not a property of the built site,
which is why no acceptance criterion asserts it.

#### REQ: no-self-service-cta

No call to action implies that a visitor can create a competition themselves.
The primary CTA offers founder-assisted onboarding — the flow that genuinely
exists for pilot #1 — and leads to the waitlist form, not to a signup or an
application shell.

The words "Start a competition" and any equivalent imperative do not appear as
a CTA anywhere on the site until a self-service creation route exists.

#### REQ: proof-block-honesty

The homepage Proof block claims a competition is live only when a specific
public competition URL is verified to render with populated fixtures or
standings. Until then it does not display a live-status chip, and it links to a
named verified competition rather than a catalogue that may be empty.

The Chess Raiders Creators Cup is not described as running, accepting
applications, or handling qualification until its own plan reports that state.

#### REQ: pricing-stated-as-policy

The pricing page presents the four tiers as published policy, which they are —
a founder decision. It does not imply that metering exists: no "your usage",
no counter, no dashboard reference. No billing or metering code exists yet, and
the page must not be the first thing that claims otherwise.

The participant definition, the overage behaviour and the free-tier permanence
are stated as the policy that will be enforced when metering ships.

### The pages

#### REQ: page-inventory

The site publishes: the home; the doors `/one-night`, `/seasons` and
`/online`; `/pricing`; `/how-it-works`; `/about`, `/faq`, `/privacy`,
`/terms`; and the locale 404 documents the foundation wires.

`/for-games` is **conditional**: every claim in its flow is `not built` and,
unlike the other three doors, it has no shipped half to describe honestly. It
publishes only if the founder resolves Open Question 4 in its favour, in which
case it ships as a forward-looking page with a waitlist CTA and no present-tense
capability claim. Until then the fourth door is absent from the home's door
grid rather than linking to a page that cannot be written truthfully.

Each door page carries its own flow, written from what the shipped organiser
loop actually does, and each links to the waitlist rather than to a
self-service action.

#### REQ: seasons-keeps-flagship-slot

`/seasons` keeps its position as the lead door, per founder decision. Its page
is built from two truthful halves:

- **What is real today** — the organiser result loop, immutable results with a
  void/replay/forfeit adjudication path, idempotency-safe retries, and
  optimistic-concurrency version fencing. This is the answer to "the week a
  spreadsheet breaks" and it is shipped.
- **What is coming** — seasons, fixtures across weeks, promotion and playoff
  qualification, written as in-development with a waitlist call to action.

The page never implies a `Season` entity, promotion, home-and-away scheduling
or a playoff transition exists.

#### REQ: shipped-strengths-surfaced

The pages name the capabilities the design missed and the reconciliation
found: results are immutable and corrections are recorded acts rather than
edits; retries are idempotency-key safe; concurrent organiser writes are
version-fenced; a public competition page needs no account. These are true,
verifiable and currently unclaimed.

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

English ships `indexed: false` while pages carry placeholder content, using
the foundation's existing per-locale flag, so a placeholder page can never be
indexed. The flip to `indexed: true` belongs in the change that publishes real
copy across the inventory — a single reviewable edit rather than a silent
drift. (That sequencing is an authoring rule; the AC below asserts the two
observable states.)

## Architecture

| Unit | Does | Depends on |
|---|---|---|
| `landings/src/pages/**` | The page routes, one composition per page shared across locales | landing-site-foundation |
| `landings/src/data/**` | The English content source the foundation's overlays localise | foundation i18n |
| `landings/src/components/**` | Broadsheet artifacts, photo bands, door cards, pricing tiers, waitlist form | design tokens |
| `landings/PHOTO_CREDITS.md` | Licence record for every image | the shortlist |

The waitlist form's markup is rendered by these pages; the route that receives
it, its bindings and its place in the Worker's route inventory belong to
`landing-waitlist-capture`. This Feature renders the form and links to it; it
adds no Worker route and changes no routing.

## Data flow

A visitor loads any page — static, no API call, no application JavaScript. The
only dynamic act on the site is submitting the waitlist form, whose handling is
specified in `landing-waitlist-capture`.

## Error handling and failure modes

| Failure | Behaviour |
|---|---|
| The waitlist route is unavailable | Pages stay up — they are static. Submission behaviour is `landing-waitlist-capture`'s concern. |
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
- The waitlist route, its bindings, its abuse controls and its responses —
  specified in `landing-waitlist-capture`.
- Any third-party script, and any CSP change.
- Self-service competition creation, or any UI driving the shipped protected
  organiser routes — those are product work, not marketing pages.
- Metering or billing.

## Dependencies

- `landing-site-foundation` — the `landings/` package, routing, i18n, the
  per-locale `indexed` flag and the OG pipeline this Feature fills in.
- `landing-waitlist-capture` — the route the rendered form posts to. These
  pages may be built and deployed before that route exists, but **English must
  not flip to `indexed: true` until it is live**: every primary CTA posts to
  that path, and without it each one returns `405`. That ordering is what makes
  `AC: no-self-service-claim` true at every point it is asserted, not merely at
  the end.

## Acceptance Criteria

### AC: no-self-service-claim

**Given** the published site
**When** every page's rendered text and every CTA target is inspected
**Then** no CTA reads "Start a competition" or an equivalent imperative
implying self-service creation, and every primary CTA resolves to the waitlist
form.

**When** a reader follows the primary CTA
**Then** they reach a form that asks to be contacted, not a signup or an
application shell.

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
a waitlist CTA.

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

### AC: pricing-reads-as-policy

**Given** `/pricing` is published
**When** it is read
**Then** the four tiers, the participant definition, the overage behaviour and
the free-tier permanence appear as stated policy, and no element implies a
live meter, usage counter or billing dashboard.

*Verifies REQ: pricing-stated-as-policy.*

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

**Given** pages still carry placeholder content
**When** any English page is served
**Then** it carries `noindex` and is absent from the sitemap.

**Given** English has been flipped to `indexed: true`
**When** its pages are served
**Then** they carry no `noindex` and appear in the sitemap.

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
   condition `REQ: page-inventory` sets: a waitlist CTA and no present-tense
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
