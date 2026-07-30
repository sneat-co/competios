---
format: https://specscore.md/lesson-specification
status: Enforced
---

# Lesson: Protected command errors need authorization-order tests

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 0

## Incident

M4b resolved a managed attempt and returned command-conflict or entry-not-found
detail before reserving current organiser or participant authority. An
unauthorised caller could therefore distinguish a persisted command/action or
protected entry path even though protected receipt replay itself was
authorised.

## Process gap

Tests covered revoked authority on valid commands and conflict semantics for
authorised callers, but never compared the errors and provider calls for an
unauthorised existing command, a reused command ID and a missing entry. Each
property passed independently while their ordering still leaked metadata.

## Check

Every protected mutation must have an ordering test that makes the current
authority provider reject the caller, then exercises both an existing
conflicting command and a missing resource. Neither path may expose conflict,
version or existence detail before authority; organiser-scoped operations must
call authority first, and participant-scoped routing must return the same
redacted not-found result when no safe authority target exists.

## Enforcement

The M4b external application suite now reuses an invite command ID across
reject, accept and withdraw mutations after authority revocation, compares that
with a missing entry, and asserts current organiser, Team acceptance and Team
manager reservation calls occur before any conflict detail. This binds in the
full backend test gate.

---
*This document follows the https://specscore.md/lesson-specification*
