---
format: https://specscore.org/features-index-specification
---

# Features

Feature specifications for this project.

## Index

| Feature | Status | Description |
|---------|--------|-------------|
| [Game-agnostic competitions](competitions/README.md) | Amending | Own competitions, stages, N-participant contests, ordered results, qualification, seeding, scheduling, visibility and immutable competition terms across Chess Raiders, GreedGame, Poker and Preferans. |
| [Competition Gold economy](competition-gold-economy/README.md) | Draft | Integrate immutable competition terms with the shared wallet ledger for Gold reservations, team and league treasuries, entry fees, refunds, platform treasury and multi-place prizes. |
| [Paid participant eligibility](paid-participant-eligibility/README.md) | Draft | Allow approved competitions to require expiring paid-participant verification and direct service fees without converting payments into Gold or prize value. |
| [Competition drafts and presentation API](competition-drafts-and-presentation/README.md) | Implementing | Provide durable resumable competition drafts, authorised projections and surface-neutral commands for Telegram wizards and Mini Apps. |
| [External Competition Coordination](external-competition-coordination/README.md) | Approved | Define game-agnostic, replay-safe handoffs between Competios registration, Bookius **Book Online** capacity/payment, Eventius/RSVP attendance, Team/League Spaces, Calendarius occurrences and downstream curation facts. |
| [Tournament series and creator programme](tournament-series-and-creator-programme/README.md) | Implementing | Compose Competios competition profiles into linked Calendarius Happening series with reusable creator-programme, qualifier and public-discovery capabilities; CRCC is the configured first listing. |
| [Automated competitions](automated-competitions/README.md) | Draft | Run recurring game-agnostic competitions over immutable participant artifacts through authenticated execution providers, with unattended scheduling, public projections, standings, ratings and auditable results. |
| [Landing site foundation](landing-site-foundation/README.md) | Amending | The Astro landing package, its merge into the competios-com Worker, locale routing and redirects, and the build-time i18n strictness gate. |
| [Landing pages and copy](landing-pages-and-copy/README.md) | Implementing | The landing site's pages, honest copy, photography and OG cards, built on the landing site foundation. |
| [Landing waitlist capture](landing-waitlist-capture/README.md) | Approved | The Worker route that receives the landing site's waitlist form, its abuse controls, and its honest responses. |
| [Event and Tournament model](event-and-tournament-model/README.md) | Implementing | Define Events as registration umbrellas for one or more Tournaments, with optional immutable season descriptors, recurring Series identity, canonical routing, exact Series-total attachment semantics and safe cutover from the current Series/Edition/Competition model. |
| [Angular web application](angular-web-application/README.md) | Approved | Replace every Competios.com presentation surface with one Angular and PrimeNG application using route-appropriate SSR, prerendering, hydration and client rendering on the existing Cloudflare Worker. |
| [Tournament format explorer](tournament-format-explorer/README.md) | Approved | A public, shareable, interactive guide to tournament formats and their progression. |
| [Leaderboards](leaderboards/README.md) | Implementing | Time-bounded standings from provider-authoritative ordinary game results. |

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/features-index-specification*
