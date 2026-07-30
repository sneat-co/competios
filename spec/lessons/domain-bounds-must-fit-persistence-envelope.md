---
format: https://specscore.md/lesson-specification
status: Enforced
---

# Lesson: Domain bounds must fit the persistence envelope

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 0

## Incident

M4b initially bounded managed attempts and transitions but persisted each
command's complete cumulative attempt history. The nominally valid maximum
could therefore exceed the DAL's 32 MiB serialized competition limit even
though every individual domain collection remained within its own limit.

## Process gap

The feature tests treated domain cardinality limits as sufficient. No gate
combined the maximum receipt budget with pessimistic accepted-entry and
withdrawal snapshots and passed that aggregate through the owning DAL's
serialization limit. Persistence feasibility was left as an unstated
assumption instead of a cross-layer invariant.

## Check

Any feature that adds an aggregate-local ledger or bounded collection must
state a serialized-byte budget and include a persistence-layer regression that
combines the complete feature budget with pessimistic values for the
aggregate's other large fields. The fixture must remain below the DAL limit
with explicit headroom, while domain tests reject both per-record and total
budget overflow before mutation.

## Enforcement

The M4b domain now stores one-transition receipts, caps each at 24 KiB and all
managed receipts at 12 MiB, and bounds opaque strings. Domain tests enforce
byte/count boundaries and fail before aggregate growth. The DAL suite combines
the full managed receipt budget with 512 pessimistic withdrawal snapshots and
256 accepted entries, requires at least 4 MiB below the 32 MiB limit, and
passes the encoded JSON through the production chunking envelope.

---
*This document follows the https://specscore.md/lesson-specification*
