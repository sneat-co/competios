---
format: https://specscore.org/idea-specification
status: Draft
---
# Idea: Declarative game config descriptors

**Status:** Draft
**Date:** 2026-08-12
**Owner:** alex
**Promotes To:** —
**Supersedes:** —
**Related Ideas:** extends:automated-competition-platform

## Problem Statement

How might we have a game engine declaratively describe its configuration parameters so
that competios.com can render tournament-creation and editing forms for any
game — including third-party games — and validate submitted configuration
fail-closed, without the game's developers ever building UI?

## Context

Competios keeps game configuration deliberately opaque today: a game publishes
named rulesets and closed, Competios-owned format templates
(`contract4competios.CapabilitiesProjection`; `FormatParameters` is a single
bounded `rounds` field), and no mechanism lets a game declare its own
parameters. That is sufficient while every supported game gets bespoke
treatment, but it makes each new game a frontend project: someone must build
and maintain creation-form UI for that game's settings.

The founder's direction (2026-08-12) inverts this: the game developer writes a
declarative descriptor of the engine's parameters, and the platform owns the
one generic renderer and validator. competios.com's own tournament-creation
surface is the first consumer. The
[embeddable tournaments widget](embeddable-tournaments-widget.md) and any
future organiser console are later consumers of the same descriptor — the
descriptor is a platform capability, not a widget feature.

Format templates (knockout topology, rounds, capacity) remain Competios-owned
and are not part of the descriptor: the descriptor covers what the *game*
owns — engine and ruleset parameters.

## Recommended Direction

A game publishes a versioned **configuration descriptor** alongside its
capabilities. Founder-set requirements:

- **Typed parameters with linked conditions** — `hidden_if` (not rendered)
  and `disabled_if` (rendered greyed-out, kept visible for discoverability),
  each a condition over sibling parameters;
- **Groups** — parameters reference named groups rendered as group boxes,
  and groups accept the same `hidden_if`/`disabled_if` conditions, which
  cascade to every member parameter;
- **Localized display strings** — group titles and parameter labels are
  locale maps, never bare strings.

```yaml
groups:
  beacon:
    title: { en: Beacon }
  agility:
    title: { en: Agility }
    hidden_if: game_mode == 'classic'
parameters:
  game_mode:
    type: enum
    values: [classic, raiders]
  beacon_enabled:
    type: boolean
    group: beacon
  beacon_activity:
    type: float
    group: beacon
    disabled_if: beacon_enabled == false
  king_speed:
    type: float
    group: agility
```

Design constraints:

- The compact descriptor is the authoring and rendering format and **compiles
  to JSON Schema** (`if`/`then` plus `dependentSchemas`) for validation, so
  the form layer and the validation layer cannot drift.
- The condition language is **deliberately bounded** — comparisons and boolean
  combinators over sibling parameters only, never arbitrary expressions —
  because descriptors arrive from third-party games and are evaluated in both
  the browser form and Competios's fail-closed server validation.
- `hidden_if` and `disabled_if` differ in **presentation only** (removed
  versus greyed-out). They share one validation consequence: an inactive
  parameter — hidden or disabled, directly or via its group — must be absent
  from the submitted configuration. The compiled JSON Schema treats both
  identically; the flavor only tells the renderer what to draw.
- Descriptors **version alongside rulesets**; a locked competition pins the
  exact descriptor version its configuration was validated against, so
  historical records stay interpretable.
- The descriptor lives in the `ext-competios` contract (a
  `GameConfigDescriptor` beside `GameCapability`), so every consumer —
  competios.com, widget, console — shares one definition and one validator.

**Mechanic:** a game developer ships one declarative file with the game's
capabilities registration, and competios.com immediately renders a correct,
localized, conditional creation form for that game. **Real-world analogy:**
a device driver's INF file — the vendor describes the hardware once and the
operating system renders every settings dialog.

## Alternatives Considered

- **Bespoke per-game creation UI in the Competios web app:** loses — every
  new game becomes a frontend project inside Competios, the exact coupling
  the platform exists to end.
- **Game developers author raw JSON Schema:** loses on authoring ergonomics
  (conditionals via `dependentSchemas` are hostile to write and review) and
  on rendering: JSON Schema alone cannot express groups, ordering or
  localized labels without ad-hoc extensions.
- **Games render their own config sub-form (iframe/component slot):** loses
  as the default — it reintroduces per-game UI work, breaks the uniform
  creation UX, and multiplies the security surface; may return later as an
  escape hatch for truly exotic games.
- **Widget-scoped descriptor:** loses — competios.com itself is the first
  surface that needs it; scoping it to the widget would leave the platform's
  own creation form bespoke.

## MVP Scope

Chess Raiders publishes a descriptor for its tournament-relevant ruleset
parameters; competios.com's creation flow renders the form from the
descriptor alone (groups, conditional parameters, localized labels),
validates the submitted configuration fail-closed against the compiled
schema on the backend, and stores the pinned descriptor version with the
competition record. A second descriptor for the fake conformance game proves
none of it is chess-shaped.

## Not Doing (and Why)

- **No arbitrary expression language:** the bounded condition DSL is the
  product promise; anything Turing-shaped in third-party input is a security
  and review liability.
- **No per-game custom UI slots in the first slice:** the generic renderer
  must prove itself before any escape hatch exists.
- **No migration of Competios-owned format templates into descriptors:**
  formats, capacity and topology stay platform-owned and approved.
- **No descriptor marketplace/registry beyond capabilities registration:**
  distribution follows the existing provider onboarding path.

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | The bounded condition DSL covers real games' parameter dependencies. | Author descriptors for Chess Raiders and the fake conformance game; inventory any dependency the DSL cannot express. |
| Must-be-true | Compilation to JSON Schema yields identical accept/reject behavior in browser and backend. | Shared conformance vectors run against both the form renderer and the server validator, including a deliberately failing implementation. |
| Should-be-true | Game developers can author a correct descriptor without platform help. | Hand the format and one example to a developer outside the effort; measure time-to-valid-descriptor. |
| Should-be-true | One generic renderer produces acceptable UX compared to a hand-built form. | Render the Chess Raiders descriptor and compare against the founder's visual bar for creation surfaces. |
| Might-be-true | Descriptors also serve non-web surfaces (Telegram bots) with degraded rendering. | Prototype a bot-side summary/edit flow from the same descriptor after the web slice lands. |

## SpecScore Integration

- **New Features this would create:** the descriptor contract and compiler;
  the generic configuration form renderer; exact split decided at promotion.
- **Existing Features affected:**
  [automated competitions](../features/automated-competitions/README.md)
  (game onboarding gains a descriptor step),
  [competitions](../features/competitions/README.md) (competition records pin
  descriptor versions),
  [competition drafts and presentation](../features/competition-drafts-and-presentation/README.md)
  (creation/draft UX consumes the renderer), and the
  [embeddable tournaments widget](embeddable-tournaments-widget.md) Idea
  (later consumer of the same descriptor).
- **Dependencies:** `ext-competios` capabilities projection; the Bots Cup
  provider onboarding path for how games register capabilities.

## Open Questions

- May a conditional branch carry its own defaults and bounds (a parameter
  whose default or range depends on a sibling's value), or is the first
  slice limited to visibility/validity conditions only?
- Which parameter types beyond boolean/float/int/string/enum does the first
  slice need (durations, per-side values, colors)?
- Who reviews/approves a third-party game's descriptor before it renders on
  competios.com, and what are the size/complexity bounds?
- What are the locale fallback rules when a descriptor lacks the viewer's
  language (default `en`, or the game's declared primary locale)?
- What does a disabled parameter display — its declared default, nothing, or
  the value it held before its condition became false?

---
*This document follows the https://specscore.org/idea-specification*
