---
format: https://specscore.org/idea-specification
status: Implementing
---

# Idea: Reusable tournament series and creator programme

**Status:** Implementing
**Date:** 2026-08-05
**Owner:** codex
**Promotes To:** tournament-series-and-creator-programme
**Supersedes:** —
**Related Ideas:** —

## Problem Statement

How might Competios let any Space run a trustworthy recurring tournament series while making CRCC its first configured creator-community reference?

## Context

Competios already owns the generic Competition, contest, result, qualification and audited enrolment lifecycles. CRCC adds a long-lived Series Space relationship and a creator programme without duplicating those primitives.

## Recommended Direction

Add a Space-backed tournament-series reference and a generic creator-programme capability that composes with the existing competition and managed-enrolment contracts; expose the public competios.com catalogue, series and edition pages; configure CRCC through trusted Space links and a bootstrap record.

## Alternatives Considered

- **A CRCC-owned tournament and creator database** — rejected because it would
  duplicate the established Competios competition lifecycle and bypass standard
  Space authority.
- **Treat every creator community as a permanent Team Space** — rejected because
  the creator-plus-champion partnership is event-local; it is not evidence of a
  durable team membership or governance relationship.
- **Publish all reported social accounts in one reach total** — rejected because
  overlapping audiences make the aggregate misleading and unauditable.

## MVP Scope

A public series catalog, applicant lifecycle and redacted projections, consented primary-channel metrics, qualifier-to-target provenance, event-local role roster, bye-capable knockout and battle adapter handoff, with CRCC first in Competios discovery.

## Not Doing (and Why)

- A CRCC-specific ownership or ACL model — standard Space/link authority remains canonical
- Automatic creator selection, social API verification, audience deduplication, payouts, sponsor marketplace, double elimination, Swiss and Telegram board play — deferred from the MVP

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | Spaces and links can supply authoritative series ownership, official association and role checks. | Contract conformance uses a configured authority/link adapter and rejects caller-supplied roles or slugs. |
| Must-be-true | Existing competition entries, results and battle launch/result ports can accept a generated event-local two-person party. | End-to-end fixture creates the roster, locks the entry, launches a battle and advances its result through the existing adapter boundary. |
| Should-be-true | Creators will accept public directory and metric consent controls that distinguish application visibility from approval. | Usability review and creator-programme pilot verify the separate controls and public projections. |
| Might-be-true | A manually attested external qualifier is sufficient for the first CRCC season. | Organiser dry run records evidence, correction and audit history without exposing private material. |


## SpecScore Integration

- **New Features this would create:** tournament-series-and-creator-programme
- **Existing Features affected:** competitions; competition-drafts-and-presentation;
  external-competition-coordination
- **Dependencies:** standard Space, link, role and trust providers bound by the
  host; game battle adapters bound by each game host

## Open Questions

None for promotion. The MVP uses an ordinary `space` Space with the `competios`
module enabled; its Competios Series record is the semantic
`tournament-series` capability marker.

---
*This document follows the https://specscore.org/idea-specification*
