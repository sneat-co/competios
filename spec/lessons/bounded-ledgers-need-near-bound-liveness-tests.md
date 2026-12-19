---
format: https://specscore.org/lesson-specification
status: Enforced
---

# Lesson: Bounded ledgers need near-bound liveness tests

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 1

## Incident

M4b declared thousands of valid compact receipts but aggregate validation
reconstructed and rescanned the complete ledger from nested per-command
validators. Small suites passed while a permitted near-bound aggregate required
cubic work and could not complete within a repository transaction deadline.

The gap recurred after the managed-only reducer became linear: M4a validation
still requested a full managed reconstruction for every cross-ledger lifecycle
event. The near-bound fixture contained only M4b receipts, so it never entered
that mixed path.

## Process gap

Cardinality tests checked that the next attempt or transition was rejected at
the bound, but never built a large valid ledger and timed its ordinary
`Validate` path. Complexity was reviewed from functional examples rather than
from the maximum state the same specification permitted.
The first enforcement fixture also represented only the new ledger instead of
combining every older command family that can reference it.

## Check

Every bounded aggregate-local ledger must include a valid near-bound fixture
that runs the production validator and persistence encoding within an explicit,
generous CI time budget. Validation must parse and reduce each ledger receipt a
constant number of times; per-receipt calls that rescan or reconstruct the
complete ledger are forbidden. The fixture must include at least one command
from every older ledger family that validation cross-references.

## Enforcement

Managed validation now sorts and reduces the ledger once, builds one compact
lifecycle-event index and reuses that projection for M4a receipt checks and
managed current bindings. The backend suite validates a mixed M4a/M4b aggregate
with more than 4,000 managed receipts near the 4 MiB aggregate ceiling under a
ten-second validation limit, verifies both projections, and checks its
compressed persistence envelope.

---

## Recurrences

- 2026-07-30

*This document follows the https://specscore.org/lesson-specification*
