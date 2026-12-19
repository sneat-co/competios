---
format: https://specscore.org/decision-specification
status: Draft
---

# Decision: Use qualifier provenance and event-local role rosters

**Status:** Draft
**Date:** 2026-08-05
**Owner:** codex
**Tags:** domain,qualification,roster
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

CRCC requires a creator and that creator's community qualifier winner to enter
one knockout slot. A permanent Team Space would wrongly assert durable
membership, while a free-form winner field loses the chain from qualifier
result through correction to main-bracket entry.

## Decision

Model a qualifier-to-target relation with immutable source/result evidence and
use an event-local role-bearing entry roster requiring exactly one `creator`
and one `community-champion`. Manual/external qualifier evidence and later
corrections append adjudicated provenance; they do not overwrite it.

## Rationale

This extends Competios' existing entry, roster snapshot, qualification and
adjudication invariants. It permits a created, linked, or safely manual
qualifier without inventing a CRCC-only tournament or permanent team identity.
The main bracket can therefore validate cardinality, distinct people, one slot
per party and source provenance at lock time.

## Declined Alternatives

### Create a Team Space for every creator/champion pair

Rejected because an event partnership is not reliable evidence of long-lived
Team Space membership, governance or roster authority.

### Mutable champion field on the creator application

Rejected because it cannot prove the qualifying source, distinguish manual
evidence, or preserve correction history after a bracket advances.

## Consequences at Decision Time

The generic roster/entry contract needs role cardinality support. Competios owns
the typed `qualifies-to` / `qualified-from` competition relation and immutable
provenance because qualification is competition-domain truth; a narrow host
link port mirrors those typed references into standard Linkage without making
Linkage authoritative for results. Existing Team Space entries remain
compatible. Corrections after play starts must route through existing
adjudication and cannot rewrite a battle result.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme
- competitions
- competition-drafts-and-presentation

---
*This document follows the https://specscore.org/decision-specification*
