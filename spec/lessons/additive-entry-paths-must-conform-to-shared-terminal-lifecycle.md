---
format: https://specscore.org/lesson-specification
status: Enforced
---

# Lesson: Additive Entry Paths Must Conform To Shared Terminal Lifecycle

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** alex
**Recurred:** 0

## Incident

M4b added managed invitations and accepted entries with a dedicated withdrawal
receipt, but permitted that withdrawal only while a competition was enrolling.
After the bracket locked, the same entrant remained in contests yet could not
enter the platform's existing retained-entry forfeit/adjudication workflow.

## Process gap

The additive path's tests ended at its own pre-lock state graph. No conformance
matrix ran every accepted entry origin through the shared lock, active,
withdrawal, replay and adjudication lifecycle. Implementing the new command
vocabulary was mistaken for integrating the complete competition lifecycle.

## Check

Every additive entry-creation or acceptance path must run the shared terminal
lifecycle conformance matrix: pre-lock removal/promotion, locked and active
retained-entry withdrawal, idempotent replay, pending-external-operation
rejection, forfeit adjudication and aggregate validation. A dedicated receipt
may record the action, but it must call the shared domain mutation mechanics.

## Enforcement

Managed individual and Team entries now call the same post-lock withdrawal
helper as legacy entries while persisting exactly one managed receipt. Backend
tests cover locked and active withdrawals, immutable Team acceptance, retained
entry and contest state, pending external-operation rejection, replay, forfeit
adjudication, and whole-aggregate rollback when receipt capacity rejects the
command. A focused status-matrix test also proves that this post-lock exception
is limited to withdrawal: acceptance and organiser approval remain
enrolling-only.

---
*This document follows the https://specscore.org/lesson-specification*
