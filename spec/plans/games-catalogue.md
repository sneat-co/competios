---
format: https://specscore.org/plan-specification
status: Draft
---
# Plan: Hosted games catalogue

**Status:** Draft
**Source Feature:** automated-competitions
**Date:** 2026-08-12
**Owner:** alex
**Supersedes:** —

## Summary

Deliver a public, no-account `/games` catalogue in the Competios Cloudflare
Worker. It explains which game providers Competios can host competitions
through, while reporting only truthful readiness. It has no dependency on the
competition API until a provider-owned public projection exists.

**Mechanic:** The Worker serves a revisioned, static list of game-provider
readiness cards and canonicalises its public URL. **Real-world analogy:** It is
the venue board that says which sports are preparing to open and which courts
are actually ready, rather than selling a ticket before a court exists.

## Approach

Keep the catalogue separate from Cup and provider execution data. The current
cards are an editorial publication: Chess Raiders is `in-preparation`; Bidding
Tic-Tac-Toe is `upcoming` and explicitly not yet hosted. Neither is available.
The static bounded status is closed in the Worker, cacheable with an ETag, and
uses the existing security/HEAD/canonical-redirect response path. A later
provider registry may replace the static list only when it can supply an
authoritative, redacted public projection.

## Tasks

### Task 1: Ship the static hosted-games catalogue

**Id:** task-1
**Verifies:** automated-competitions#ac:truthful-public-projections
**Depends-On:** —
**Status:** complete
**Implemented-by:** 32bfddf (codex/competios-games-catalogue)
**Note:** Static catalogue is implemented and verified; it remains intentionally separate from the future provider registry.
**Evidence:** web/test/worker.test.ts, pnpm test, pnpm build, pnpm dry-run, pnpm startup, wb check . --profile ci
**Note:** Implementing static page, navigation, truthful provider readiness and route coverage.
**Note:** Static catalogue implementation is assigned to the Competios Worker.

Add a responsive server-rendered `/games` page, primary/footer navigation and
static Chess Raiders/Bidding Tic-Tac-Toe readiness cards with bounded
`/games/{slug}` detail pages. Prove GET/HEAD, security/cache headers, slash
canonicalisation, exact availability copy, navigation/metadata and zero upstream
API calls. Do not create game/Cup data, a submission CTA or a gameplay/replay
promise.

## Deferred AC Coverage

- automated-competitions#ac:anonymous-discovery-with-no-activity — owned by
  `automated-competitions-mvp` tasks 12 and 14, which deliver the real empty
  Cup projections and cross-repository journey.
- automated-competitions#ac:beautiful-accessible-cup-pages — owned by
  `automated-competitions-mvp` task 12 after the founder selects the Cup-page
  reference direction.
- automated-competitions#ac:bots-cup-status-only-until-terminal-replay — owned
  by `automated-competitions-mvp` tasks 6, 12 and 14.
- automated-competitions#ac:callback-loss-is-recoverable — owned by
  `automated-competitions-mvp` tasks 6, 13 and 14.
- automated-competitions#ac:complete-and-divergent-epilogues — owned by
  `automated-competitions-mvp` tasks 7, 9 and 14.
- automated-competitions#ac:fixed-round-robin-standing — owned by
  `automated-competitions-mvp` tasks 2 and 7.
- automated-competitions#ac:automated-contract-cutover-on-event-model — owned by
  `automated-competitions-mvp` tasks 1 and 15.
- automated-competitions#ac:non-disclosure-epilogue — owned by
  `automated-competitions-mvp` tasks 5, 13 and 14.
- automated-competitions#ac:participant-version-freeze-and-disclosure — owned
  by `automated-competitions-mvp` tasks 1, 4 and 5.
- automated-competitions#ac:rating-is-separate-and-recoverable — owned by
  `automated-competitions-mvp` task 8 and its rating-pools child plan.
- automated-competitions#ac:two-provider-conformance — owned by
  `automated-competitions-mvp` task 3.
- automated-competitions#ac:unattended-provider-execution — owned by
  `automated-competitions-mvp` tasks 2, 3 and 6.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/plan-specification*
