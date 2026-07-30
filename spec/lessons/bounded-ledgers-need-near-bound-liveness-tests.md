---
format: https://specscore.md/lesson-specification
status: Enforced
---

# Lesson: Bounded ledgers need near-bound liveness tests

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 0

## Incident

M4b declared thousands of valid compact receipts but aggregate validation
reconstructed and rescanned the complete ledger from nested per-command
validators. Small suites passed while a permitted near-bound aggregate required
cubic work and could not complete within a repository transaction deadline.

## Process gap

Cardinality tests checked that the next attempt or transition was rejected at
the bound, but never built a large valid ledger and timed its ordinary
`Validate` path. Complexity was reviewed from functional examples rather than
from the maximum state the same specification permitted.

## Check

Every bounded aggregate-local ledger must include a valid near-bound fixture
that runs the production validator and persistence encoding within an explicit,
generous CI time budget. Validation must parse and reduce each ledger receipt a
constant number of times; per-receipt calls that rescan or reconstruct the
complete ledger are forbidden.

## Enforcement

Managed validation now sorts and reduces the ledger once, validates compact
receipts during that pass and checks current bindings from the resulting
attempts. The backend suite validates a 4,188-receipt, 4.13 MiB valid aggregate
under a ten-second ceiling (currently well below one second) and verifies its
compressed persistence envelope.

---
*This document follows the https://specscore.md/lesson-specification*
