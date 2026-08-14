---
format: https://specscore.md/feature-specification
status: In Review
---

# Feature: Tournament format explorer

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-format-explorer?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-format-explorer?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-format-explorer?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-format-explorer?op=request-change) |
**Status:** In Review
**Source Ideas:** —

## Summary

A public, shareable, interactive guide to tournament formats and their progression.

## Problem

Organisers and players use format names such as Swiss, knockout and round robin
without a shared, plain-language model of what happens after each result. Static
bracket images explain only one shape, usually hide elimination rules, and make
non-tree formats look incorrectly like a knockout. A public explanation must be
useful without JavaScript, then let a visitor step through a deterministic,
shareable example without confusing it for a live tournament.

## Behavior

 A visitor follows public navigation to `/tournament-formats`, sees server-rendered
 cards for every listed format and can inspect a compact, labelled middle-state
 demo before doing anything. Selecting “Learn this format” opens the canonical
 `/tournament-formats/:formatSlug` detail page. A cold deep link reconstructs its
 scenario from the slug, describes its rules, fairness and operating trade-offs,
 and supplies Previous, Next and Play/Pause controls. Every step narrates who
 advanced, who was eliminated (where applicable) and what happens next.

One typed registry owns format metadata, an explicit Competios availability
 status, deterministic competitors and snapshots. Supported means creatable and
 runnable now; roadmap content is educational and does not promise delivery.
 Renderers consume semantic matches and standings, rather than coercing every format
 into a bracket tree. Visual transitions enhance the semantic HTML and respect
 reduced-motion preferences. The initial public registry covers single elimination,
double elimination, round robin, Swiss and group stage plus playoffs.

This guide does not create or edit an Event, Tournament or Series. The approved
public topology separates those future records: `/series/:seriesSlug` is the
enduring Series; an event edition uses
`/events/:seriesSlug/<immutable-edition-path>` and its child Tournament appends
`/tournaments/:tournamentSlug`; a one-off Event uses `/events/:eventSlug`.
Path segments are stored immutable public routing data, not assumed year/cycle
fields, IDs stay distinct, `tournaments` is reserved, and canonical paths have
no trailing slash. Existing `/series/.../editions/...` and `/competitions/...`
remain until their owning Event API cutover.

## Dependencies

- angular-web-application

## Acceptance Criteria

### AC: public-gallery-is-useful-before-hydration

**Given** a visitor opens `/tournament-formats` with JavaScript unavailable
**When** the server response is read
**Then** it contains a labelled card, availability meaning, concise description
and canonical detail link for every listed format, including the middle-state
semantic mini demo.

### AC: every-format-has-a-shareable-scenario

**Given** a listed `:formatSlug` is opened directly or refreshed
 **When** the detail page renders
 **Then** it reconstructs the correct deterministic scenario from the URL, begins
 at an informative middle step, and Previous reaches setup while Next reaches the
 terminal outcome.

### AC: progression-is-explained-accessibly

 **Given** a scenario step is displayed
 **When** a visitor uses keyboard controls or reads the page semantically
 **Then** the active phase, result, advance/elimination consequence and next
 decision are available without interpreting an animation or a tree diagram.

### AC: format-shapes-remain-truthful

 **Given** the five initial format types render
 **When** their scenario data is projected
 **Then** elimination formats may show rounds, while Swiss, round robin and group
stages retain round/standings representations rather than a fabricated tree.

### AC: availability-is-explicit-and-honest

**Given** the gallery or any format detail page renders
**When** a visitor reads its availability badge or the gallery legend
**Then** each status comes from the one typed registry and is stated in words as
Supported, Coming soon, On roadmap or Unsupported, rather than colour alone.
Unsupported may use “Educational only” in its explanation, never as the badge.
The gallery explains all four meanings. Single elimination and Competios's
two-sided round robin are Supported; double elimination, Swiss and group stage
plus playoffs are On roadmap. No listed format is labelled Coming soon without
an executing committed delivery plan.

## Open Questions

- Before a live Tournament embeds this explorer, which real projection fields
  should become an optional adapter input, and which educational snapshot data
  must remain deliberately separate from authoritative results?

---
*This document follows the https://specscore.md/feature-specification*
