---
format: https://specscore.org/lesson-specification
status: Enforced
---

# Lesson: Aggregate Local Receipts Must Bind Aggregate Identity

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** alex
**Recurred:** 0

## Incident

M4b hashed each managed transition receipt with its action and prior aggregate
version, but omitted the owning Competition ID. A valid pending invitation
receipt could therefore be copied into an otherwise aligned competition with a
different ID and still pass aggregate validation.

## Process gap

Tamper tests changed fields inside one aggregate and recomputed hashes, but no
test moved a structurally valid receipt across two aggregate identities.
Review treated an aggregate-local command map as sufficient context even though
the persisted fingerprint itself did not bind that context.

## Check

Every aggregate-local immutable command or event fingerprint must include the
stable owning aggregate ID in its canonical payload. Its validation suite must
copy a valid receipt into a separately constructed, otherwise aligned aggregate
and assert rejection without changing the receipt.

## Enforcement

The managed mutation payload now hashes `competitionID`, prior aggregate
version and the compact transition receipt in commit, replay and reconstruction
paths. `TestManagedLedgerRejectsCrossCompetitionReceiptGraft` copies a valid
receipt into another Competition ID and fails the backend gate unless aggregate
identity remains cryptographically bound.

---
*This document follows the https://specscore.org/lesson-specification*
