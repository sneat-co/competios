---
format: https://specscore.org/decision-specification
status: Draft
---

# Decision: Publish only consented primary-channel creator metrics

**Status:** Draft
**Date:** 2026-08-05
**Owner:** codex
**Tags:** privacy,metrics,moderation
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

CRCC needs credible public momentum without exposing applicant contact/review
information, claiming unverified social data is verified, or inflating reach by
summing overlapping accounts. Public application listing and public metrics are
separate privacy decisions and require moderation.

## Decision

Publish only currently consented and moderated creator cards and aggregate one
designated primary channel per creator. Persist observation provenance,
freshness and verification state plus an aggregate counting-rule version;
maintain separate non-public operational totals where needed.

## Rationale

One primary channel supplies an explainable headline total and avoids a false
claim of cross-platform audience de-duplication. Separate consents make a
creator's application/participation state independent from public promotion.
Redacted projections and reproducible receipts allow public figures to be
honest while organisers retain the information necessary to operate safely.

## Declined Alternatives

### Aggregate every reported social account

Rejected because overlapping audiences cause deceptive totals and the result
cannot be honestly labelled as combined reach.

### Approval means public listing and metrics

Rejected because approval is an editorial decision, not consent, and creates a
privacy leak for declined, withdrawn or hidden applicants.

## Consequences at Decision Time

Public cards/Telegram projections require a redaction test, moderation changes
must recompute published aggregates, and labels must preserve self-reported
versus verified provenance. Automatic social verification and audience
de-duplication remain explicit non-goals rather than implied capabilities.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme

---
*This document follows the https://specscore.org/decision-specification*
