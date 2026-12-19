---
format: https://specscore.org/decision-specification
status: Draft
---

# Decision: Use `competios` as the Firestore Extension Namespace

**Status:** Draft
**Date:** 2026-08-06
**Owner:** alex
**Tags:** architecture,persistence,firestore,compatibility
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

Competios is a global extension, so every DAL-backed document and collection
query must have one stable root below `/ext/<extensionID>`. The former
pre-release implementation derived that value from the repository identity
rather than the extension contract. The approved extension ID is now
`competios`, which places its data at `/ext/competios`.

`backend/v0.7.0` did contain the former key shape. Repository and organisation
code search found no production consumer constructing `dal4competios.New`, no
physical-path dependency, and no evidence of deployed Competios Firestore
records. The current CRCC persistence branch is therefore unshipped.

## Decision

`competioscontract.ExtensionID` is the canonical Competios extension ID and is
`competios`. All Competios-owned Firestore keys and collection queries live
under `/ext/competios/...`; public routes and product copy are independent of
that storage identifier.

## Rationale

Putting the ID in the existing contract package lets hosts such as Sneat Go
and Sneat Bots compose the extension without importing a persistence
implementation. The DAL adapter has one root-key helper and path-shape tests
cover competition, draft, qualification, series, interaction, organiser,
bootstrap and rate-limit stores, including their query roots.

No legacy dual-read or migration is included. It would add an unauthorised
second durable source and ambiguity to an unshipped branch without evidence
that data exists to recover. If production Competios data is later evidenced,
the owner must approve a separately tested, bounded migration before a reader
or writer targets `/ext/competios`.

## Declined Alternatives

### Retain the repository-derived namespace

Rejected because it no longer matches the approved extension ID and would
make Competios data appear to belong to a different extension.

### Add automatic legacy dual-read

Rejected because no production data or consumer dependency was found. Dual
reads would preserve an unverified pre-release location and make authoritative
absence difficult to distinguish from a stale copy.

## Consequences at Decision Time

New CRCC and future Competios writes use only `/ext/competios`. A deployment
with evidence of records under a retired extension namespace needs an explicit
migration decision; this change neither reads nor deletes that location.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme

---
*This document follows the https://specscore.org/decision-specification*
