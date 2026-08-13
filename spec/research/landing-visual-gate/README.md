# Landing visual-gate candidates

Self-contained HTML mockups for the founder screenshot-selection gate, in the
same shape as `../cup-visual-gate/`. Open in a browser; narrow to ~375px for the
mobile screenshots.

- `home.html` — the homepage: broadsheet hero with a live 8-team bracket, the
  four doors, four narrative bands, the CRCC proof block, the moments strip, the
  pricing teaser.
- `seasons.html` — `/en/seasons/`, the sample door page. Chosen because it
  carries the domain's real depth (stages, fixtures, standings that carry,
  qualification), and because its artifact is a **standings table** rather than a
  bracket.
- `pricing.html` — `/en/pricing/`: the four tiers, the participant meter stated
  as an artifact, three worked examples, and the questions a pricing page always
  gets asked.

The design and the decisions behind it are in
[`../landing-design-2026-08-13.md`](../landing-design-2026-08-13.md).

## What to look at

- **Does the hero read as people, not tables?** The bracket carries faces and
  names, one match is playing, one just advanced with a gold mark, one bye is
  recorded honestly. The margin reactions are the warmth graft.
- **Gold discipline.** Gold is celebration-only and capped at two marks per
  viewport — the advance tick and the champion plate on home, the qualifying
  rows and the cutline on seasons, the free tier on pricing. If it reads as
  decoration anywhere, that is a defect.
- **Geometry split.** Broadsheet artifacts (bracket, standings, fixtures) stay
  square with hairline rules; marketing chrome (buttons, cards, bands) takes
  ToGethered's soft radii and shadows.
- **No dark register.** The landing is paper throughout. Dark stays in the
  application's drill-down console, behind the approved "enter the arena"
  handoff.

## Known placeholders

- **Photography is placeheld.** Each plate names its intended scene. Real
  photos come from Unsplash/Pexels per the pipeline in
  `togethered/landings/PHOTO_CREDITS.md`.
- **Nav shows a single `EN` chip**, not the eight-locale switcher; the locale
  set is settled in the design document.

## Open Questions

**The gate passed on 2026-08-13** — the founder approved these mockups as the
reference states, along with the hero copy and the door slugs. What remains:

1. Mobile (375px) rendering is unverified in a browser; the breakpoints are
   written but unconfirmed.
2. Photography is still placeheld — the four scenes need sourcing before the
   pages are built.
3. The door pages' copy must be reconciled against the shipped offline organiser
   flow (`spec/plans/offline-tournaments-outreach-mvp.md`) rather than the flow
   this design imagined.
