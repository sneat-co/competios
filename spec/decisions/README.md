---
format: https://specscore.org/decisions-index-specification
---

# Decisions

## Decisions

| # | Decision | Status | Date | Tags | Affected |
|---|----------|--------|------|------|----------|
| [0001](0001-tournament-series-is-a-space-reference.md) | Represent tournament series by a trusted Space reference | Approved | 2026-08-05 | architecture,spaces,trust | tournament-series-and-creator-programme, event-and-tournament-model, competitions, external-competition-coordination |
| [0002](0002-qualifier-and-event-roster-provenance.md) | Use qualifier provenance and event-local role rosters | Draft | 2026-08-05 | domain,qualification,roster | tournament-series-and-creator-programme, competitions, competition-drafts-and-presentation |
| [0003](0003-public-creator-metrics-are-consented-and-provenanced.md) | Publish only consented primary-channel creator metrics | Draft | 2026-08-05 | privacy,metrics,moderation | tournament-series-and-creator-programme |
| [0004](0004-public-navigation-is-origin-neutral.md) | Public Navigation Is Origin Neutral | Approved | 2026-08-05 | navigation,public-contract,hosting | tournament-series-and-creator-programme, event-and-tournament-model |
| [0005](0005-competios-firestore-namespace.md) | Use `competios` as the Firestore Extension Namespace | Draft | 2026-08-06 | architecture,persistence,firestore,compatibility | tournament-series-and-creator-programme |
| [0006](0006-automated-contests-use-provider-execution-policy.md) | Automated contests use a separate provider execution policy | Draft | 2026-08-11 | architecture,automation,providers,scheduling | [Automated competitions](../features/automated-competitions/README.md), [Game-agnostic competitions](../features/competitions/README.md) |
| [0007](0007-games-issue-scoped-execution-authority.md) | Games issue scoped execution authority to Competios | Approved | 2026-08-11 | security,tokens,oauth,providers,identity | [Provider security and federated identity](../features/automated-competitions/provider-security-and-federated-identity/README.md), [Automated competitions](../features/automated-competitions/README.md) |
| [0008](0008-contest-events-are-calendarius-happenings.md) | Every Competios event node is a linked Calendarius Happening | Draft | 2026-08-14 | architecture,happenings,calendarius,linkage,pricing,competitions | [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md), [Event and Tournament model](../features/event-and-tournament-model/README.md), [Competitions](../features/competitions/README.md) |
| [0009](0009-venue-content-management-requires-member-role.md) | Venue content management requires member, not owner | Approved | 2026-08-19 | spaces,roles,security,architecture | [Event and Tournament model](../features/event-and-tournament-model/README.md), [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md) |

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/decisions-index-specification*
