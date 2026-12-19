---
format: https://specscore.org/lesson-specification
status: Enforced
---

# Lesson: External authority calls need a transaction-boundary test

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 0

## Incident

The first M4b implementation resolved People/Space and Team authority again
inside `Repository.Update` callbacks. The Firestore adapter may retry those
callbacks, so one logical command could perform network I/O repeatedly and
observe different provider revisions during one transaction.

## Process gap

Unit and conformance tests verified current authority before mutation and after
authority loss, but no test represented a provider-backed authority port inside
a retrying repository callback. The tests therefore rewarded repeated current
checks without exercising the transaction rule that callbacks must be
deterministic and free of external I/O.

## Check

Every mutation that combines an external authority decision with a retryable
repository transaction must have a boundary test that invokes the callback at
least twice, records every authority-port call, and fails if any call occurs
inside either callback attempt. The test must also change provider state after
reservation but before the first callback and prove that the committed
transition retains the reserved provider revision.

## Enforcement

The M4b application suite now runs its Team request, acceptance, organiser
approval and withdrawal callbacks twice and asserts zero in-callback authority
calls. A focused regression revokes proposal authority after reservation,
retries the callback, and verifies the original command-scoped revision and
evidence are persisted. Another retry regression advances the clock beyond the
reservation expiry before the final callback and proves that no aggregate
mutation commits. This binds in `go test ./...` for every repository and
application change.

---
*This document follows the https://specscore.org/lesson-specification*
