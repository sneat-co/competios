---
format: https://specscore.org/decision-specification
status: Approved
---

# Decision: Represent tournament series by a trusted Space reference

**Status:** Approved
**Date:** 2026-08-05
**Owner:** codex
**Tags:** architecture,spaces,trust
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

Competios owns generic competitions but must not become a competing identity,
membership or ACL system. A tournament series needs a long-lived public
identity, organisers, rules, history and official association, while CRCC must
be discoverable as a configured first-class Competios listing rather than a
slug check in a client.

## Decision

A tournament series is represented by an ordinary `space` Space with the
`competios` module enabled. `SeriesSpaceID` is the validated trusted Space
reference and stable key of the Competios Series record; its wire field is
`seriesSpaceID`. Competios does not allocate a separate `SeriesID`. That record
is the concrete `tournament-series` capability marker; introducing another
global Space-type enum is unnecessary. An edition is an Event attached
immutably to that Series; each Event owns one or more distinct-ID Tournaments,
and each Tournament maps immutably 1:1 to the Competition that remains
authoritative for terms, Entries, fixtures and results. Official association
and editorial catalogue rank are configured through trusted Space links, never
a name, slug, or client flag.

## Rationale

This retains the established boundary: the Space/link/role provider decides
identity, authority, trust and membership; Competios decides competition
structure, progression and public redacted projections. It lets any organiser
use the same series capability and makes CRCC an ordinary configured reference
implementation with explicit official evidence.

## Declined Alternatives

### Competios-owned series organisation

Create a separate series owner/team/role model in Competios. Rejected because it
duplicates Spaces and makes authority reconciliation unsafe.

### Official-by-slug CRCC

Mark the series official when its slug or display name equals CRCC. Rejected
because names are mutable and impersonable, and it makes configuration a hidden
client branch.

## Consequences at Decision Time

The host must verify the ordinary Space, enabled `competios` module, typed links
and trust evidence before accepting a `SeriesSpaceID`, and the Competios schema
must support absent Series attachment for one-off Events. Commands, receipts,
routes and migrations use that same stable key rather than allocating a second
Series identity. The shipped Series/Edition/Competition shape follows the
migration, writer fence and permanent-alias contract in
`event-and-tournament-model`; it is not handled by an absent-field decoder.
Catalogue/bootstrap conformance must prove idempotency and reject spoofed
association. A future dedicated Space type may be introduced only by a separate
platform decision and is not required for this capability.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme
- event-and-tournament-model
- competitions
- external-competition-coordination

---
*This document follows the https://specscore.org/decision-specification*
