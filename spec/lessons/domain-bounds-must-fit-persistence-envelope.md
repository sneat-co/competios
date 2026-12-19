---
format: https://specscore.org/lesson-specification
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

The M4b domain now stores one-transition receipts, caps each at 24 KiB, all
managed receipts at 3 MiB and the complete managed aggregate at 4 MiB, and
bounds opaque strings. Domain tests build and validate a near-bound aggregate,
enforce byte/count boundaries before commit, and verify gzip output remains
below the DAL's effective 8 MiB compressed capacity. The DAL suite separately
passes high-entropy JSON at the complete 4 MiB domain envelope through the
production chunker. The 32 MiB decompressed safety limit is never mistaken for
writable capacity.

---
*This document follows the https://specscore.org/lesson-specification*
