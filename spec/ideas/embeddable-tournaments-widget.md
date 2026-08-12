---
format: https://specscore.md/idea-specification
status: Draft
---
# Idea: Embeddable tournaments widget

**Status:** Draft
**Date:** 2026-08-12
**Owner:** alex
**Promotes To:** —
**Supersedes:** —
**Related Ideas:** extends:automated-competition-platform

## Problem Statement

How might any game or competition — including third-party games that will never
adopt the Sneat stack — offer a first-class tournament experience on its own
site, powered by Competios, without building enrolment, pairing, standings and
adjudication itself?

## Context

Competios already owns the game-agnostic competition domain (competitions,
stages, N-participant contests, enrolment, seeding, deadlines, ordered results,
qualification, standings, adjudication) and integrates games through the
published `ext-competios` provider contract. Its public product surface,
however, is competios.com only: a third-party game has no way to *embed* a
tournament lobby, bracket or check-in flow into its own pages.

The [PlayHex tournaments analysis](../research/playhex-tournaments-analysis-2026-08-12.md)
(2026-08-12) shows a single-game reference implementation whose domain model
maps cleanly onto Competios's vocabulary, and whose gaps are exactly the
edges an embeddable product must add: multi-tenancy, identity handoff,
an outward result-submission contract, an embeddable UI target and theming.
PlayHex also demonstrates the UX bar to meet: fully pre-filled creation forms
with progressive disclosure, a subscribe-then-check-in enrolment window, a
tri-state auto-start policy, live three-bucket discovery
(playing/upcoming/past) and a per-tournament audit trail.

Tournaments are not online-only. Clubs and venues run in-person events; the
same capability must serve offline and hybrid events where an arbiter checks
players in on site, enters results manually and prints pairings.

## Recommended Direction

Offer the Competios tournament journey as an embeddable surface plus API that
any host site can adopt: a themable web component (with an iframe fallback)
for lobby, registration/check-in, bracket, standings and results, backed by a
versioned public API. The host game keeps its own identity and hands the
participant to Competios through a signed identity-handoff contract; game
servers report results through the existing provider-contract direction, while
offline events use an arbiter surface for on-site check-in, manual result
entry with bounded corrections, and printable pairings/standings.

Match lifecycle decouples "the match exists" from "a playable game object
exists": online adapters create and link real games, offline rounds run on the
same state machines with no game object at all — the seam PlayHex's
`reportWinner()` boundary proves viable.

**Mechanic:** a host site drops one widget and one signed handoff into its
pages, and a full tournament (online, offline or hybrid) runs on Competios
rails under the host's brand. **Real-world analogy:** Stripe Checkout for
tournaments — the venue owns the shopfront, the platform owns the machinery.

### Format roadmap (founder priority, 2026-08-12)

PlayHex ships four formats (single-elimination with optional consolation,
double-elimination, Swiss, round-robin) behind a swappable engine interface,
with stepladder, double-round-robin and a two-stage mode modeled but never
shipped. Competios aims for that baseline **plus more**, in this order:

1. Single elimination — knockout/bracket adapter paths already exist in the
   CRCC work;
2. Double elimination;
3. Swiss — especially valuable for Chess Raiders: many players, no early
   elimination, meaningful rankings after few rounds;
4. Round-robin — the Bots Cup already commits to full two-sided `n(n-1)`
   with 3/1/0 and Sonneborn–Berger;
5. Groups → playoffs (two-stage);
6. League/season — maps onto the Tournament Series capability (a Series
   edition is the season container);
7. Ladder — owned by the separate
   [continuous provider rating ladders](continuous-provider-rating-ladders.md)
   Idea;
8. Arena (continuous pairing inside a time window);
9. Custom hybrid formats.

Format engines stay behind one pairing-engine seam (the PlayHex
`TournamentEngineInterface` pattern) so each format is an addition, not a
rewrite, and every format serves online, offline and hybrid events alike.

### Game configuration descriptors (founder direction, 2026-08-12)

Today the contract keeps game configuration deliberately opaque: a game
publishes named rulesets and closed format templates
(`contract4competios.CapabilitiesProjection`; `FormatParameters` is a single
bounded `rounds` field), and no mechanism lets a game declare its own
configurable parameters. That is sufficient while Competios never needs to
understand a game's config, but an embeddable any-game creation form must
render game config it has never seen. Each game therefore publishes a
versioned **configuration descriptor** the widget renders generically and
Competios validates fail-closed. Founder-set requirements:

- **Typed parameters with linked/conditional parameters** — a parameter is
  meaningful only while a condition over sibling parameters holds;
- **Groups** — parameters reference named groups rendered as group boxes,
  and every display string (group titles, parameter labels) is a locale map,
  never a bare string:

```yaml
groups:
  beacon:
    title: { en: Beacon }
  agility:
    title: { en: Agility }
parameters:
  beacon_enabled:
    type: boolean
    group: beacon
  beacon_activity:
    type: float
    group: beacon
    if: beacon_enabled == true
  king_speed:
    type: float
    group: agility
```

Design constraints: the compact descriptor is the authoring and rendering
format and compiles to JSON Schema (`if`/`then` plus `dependentSchemas`) for
validation, so the two layers cannot drift; the condition language is
deliberately bounded — comparisons and boolean combinators over sibling
parameters only, never arbitrary expressions — because descriptors arrive
from third-party games and are evaluated in both the widget and Competios's
fail-closed validation; a false condition means both *hidden in the form* and
*must be absent in the submitted config*, one semantic, never two; and
descriptors version alongside rulesets, so a locked competition pins the
exact descriptor version its config was validated against.

## Alternatives Considered

- **API-only, no widget:** loses because most game sites will not rebuild the
  tournament UX; the widget *is* the product's adoption wedge.
- **Whitelabel hosted pages only (competios.com/t/&lt;tenant&gt;):** cheaper, but
  loses because the founder's goal is presence inside the host's own site;
  hosted pages remain a sensible fallback tier, not the product.
- **Fork a per-game frontend each time:** loses immediately — it is the
  anti-pattern Competios exists to end.
- **Adopt a third-party tournament SaaS:** loses because the competition
  domain, provider contract and rating/prize machinery already live in
  Competios; outsourcing the surface would split authority over the same data.

## MVP Scope

One pilot host site (a Sneat game first, one third-party candidate identified)
embeds the widget for one tournament: discovery card, registration with
identity handoff, check-in window, live bracket/standings, terminal results —
plus one offline event run by an arbiter using on-site check-in, manual
results and printed pairings on the same tournament record.

## Not Doing (and Why)

- **Not part of Chess Raiders Bots Cup Season 1:** the Cup proves the
  provider-execution circuit on competios.com; this Idea productises the
  presentation/embedding layer afterwards and must not gate the Cup.
- **No anonymous-auth shortcut:** forms fill without auth and sign-in is
  required at submit, per the standing signup-at-submit principle.
- **No payments/entry fees in the first slice:** fee handling belongs to the
  shared wallet/Paymentus boundary and its own Feature.
- **No live board/move spectating inside the widget:** the widget links to the
  host game's own surfaces; gameplay presentation stays with the game.

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | A signed identity handoff can map a host-site user to a Competios participant without a second registration. | Prototype against one Sneat game and one mock third-party site; reuse the platform identity/OIDC work from the Bots Cup security Feature. |
| Must-be-true | The widget can render inside a foreign origin under CSP/cookie constraints acceptable to real game sites. | Spike a web component + iframe fallback on two unrelated host stacks. |
| Should-be-true | One tournament record can serve online, offline and hybrid rounds without forking the state machines. | Model an offline round on the existing contest lifecycle in a design spike; PlayHex evidence says the seam exists. |
| Should-be-true | Hosts want tenant-scoped theming more than pixel-perfect whitelabel. | Interview 3–5 candidate host games/venues with mockups. |
| Might-be-true | Offline-first venues (clubs) adopt before online games do. | Offer the arbiter surface to one local club event as a concierge pilot. |

## SpecScore Integration

- **New Features this would create:** embeddable tournament surface (widget +
  public API + theming/tenancy); offline/arbiter event operations; exact split
  decided at promotion.
- **Existing Features affected:**
  [external competition coordination](../features/external-competition-coordination/README.md)
  gains its concrete product surface;
  [automated competitions](../features/automated-competitions/README.md)
  public projections become reusable by tenant surfaces;
  [tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md)
  series pages become embeddable.
- **Dependencies:** the `ext-competios` contract direction for results; the
  Bots Cup identity/OIDC and scoped-token work; truthful public projections.

## Open Questions

- Which pilot host (Sneat game, third-party game, or offline club) proves the
  widget first, and what is its concrete tournament?
- Is the embeddable unit a web component, an iframe, or both from day one?
- What is the tenancy model — per-host-site tenant records with scoped API
  keys, or Space-backed tenancy reusing the Tournament Series Space pattern?
- Which pricing shape does the SaaS angle take (free pilot, per-event,
  per-participant), and when does that decision gate anything?
- How much of the PlayHex-style creation UX (pre-filled defaults, progressive
  disclosure, tri-state auto-start) belongs in the organiser widget versus a
  Competios-hosted organiser console?
- Which layer owns the game configuration descriptor — a
  `GameConfigDescriptor` published beside `GameCapability` in the
  `ext-competios` contract (so every consumer shares one validation), or a
  widget-only artifact? The contract placement is the working assumption.
- May a conditional branch carry its own defaults and bounds (a parameter
  whose default or range depends on a sibling's value), or is the first
  slice limited to visibility/validity conditions only?

---
*This document follows the https://specscore.md/idea-specification*
