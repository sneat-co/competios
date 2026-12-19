---
format: https://specscore.org/plan-specification
status: Implemented
---
# Plan: Automated execution policy foundation

**Status:** Implemented
**Reconciled:** 2026-08-13
**Source Feature:** competitions
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —
**Parent:** automated-competitions-mvp

## Summary

Amend the existing Competios competition aggregate with one closed execution-
policy union: participant-scheduled contests retain confirmed-time/readiness
gates, while provider-executed contests use a frozen run window and durable
automation outbox. This child owns only the reusable lifecycle invariant; the
automated-competitions parent owns provider orchestration, round-robin product
format, participants, ratings and public Cups.

## End-to-end journey

| Stage | Actor action or null action | Observable good result for organiser and entrants | Isolation proof |
|---|---|---|---|
| Create human contest | An organiser selects `participant-scheduled` and nobody confirms a time. | Terms freeze with the scheduled profile; the contest cannot launch or enter an automation outbox, and entrants still see scheduling required. | Domain vector with no confirmed ToGethered fact and zero launch/outbox mutation. |
| Create provider contest | An organiser selects `provider-executed`, freezes a run window, and entrants take no scheduling action. | The due contest may enter one durable provider outbox without a fabricated human schedule; public/product layers can show it as queued. | Same-vector comparison using one clock and otherwise equivalent contests. |
| Freeze | The organiser attempts to switch either execution policy after terms freeze. | Both mutations fail and the original schedule/run-window evidence remains unchanged for every viewer. | Repository round-trip plus conflicting-command tests. |
| Diverge | A scheduled contest later confirms honestly; a provider contest is cancelled before or after a duplicate tick. | The human contest starts only through its existing gate; the bot contest cannot revive after cancellation and duplicate automation creates no second request. | Lifecycle/cancellation/idempotency vectors across both profiles. |
| Close | Each valid profile reports actual start/result and one organiser leaves. | Both use the existing authoritative contest/result ledger; no policy changes standing semantics or rewrites terminal history. | Replay of persisted commands against a clean repository with identical terminal checksums. |

## Approach

Inventory every current scheduling/launch/start caller first and record the
greenfield zero-data/old-client evidence. Then add the smallest discriminated
policy to immutable competition terms and thread it through lock, launch,
start, persistence and projections. Keep the default impossible to confuse:
every competition explicitly selects one validated profile before terms freeze.

The participant-scheduled branch continues to require its trusted confirmed
time and readiness facts. The provider-executed branch accepts only its frozen
run window and may emit a durable due-work fact; it never manufactures a
ToGethered record. Shared result/standing code remains unchanged. Likely files
are `backend/competios/types.go`, validation/lock/launch/start/repository code,
their memory/Firestore adapters and `backend/competiostest` conformance. No
provider HTTP/token, job runner, rating or game-specific code belongs here.

Cut over every caller and persisted test fixture in one change and delete the
old implicit scheduling assumption. There are no migrations, dual reads or
compatibility flags. Targeted domain/conformance tests precede the full race/
Firestore-emulator backend suite.

## Tasks

### Task 1: Inventory and freeze the closed execution-policy contract

**Id:** task-1
**Verifies:** competitions#ac:automated-execution-preserves-human-scheduling
**Depends-On:** —
**Status:** complete

Record every schedule, lock, launch, start, repository and projection caller
plus zero deployed records/old clients. Specify the mutually exclusive
`participant-scheduled` and `provider-executed` terms, required evidence,
run-window validation and post-freeze immutability. Stop if the greenfield
premise is false; do not add a compatibility decoder.

### Task 2: Enforce both profiles through one contest lifecycle

**Id:** task-2
**Verifies:** competitions#ac:automated-execution-preserves-human-scheduling
**Depends-On:** 1
**Status:** complete

Thread the frozen policy through lock, due-work creation, launch and actual
start. Preserve confirmed schedule/readiness authorization for human contests;
allow an eligible provider contest to emit one idempotent outbox fact in its
run window without a ToGethered confirmation. Keep cancellation, result and
standing invariants shared and fail closed on cross-profile fields.

### Task 3: Cut over persistence/callers and prove dual-profile isolation

**Id:** task-3
**Verifies:** competitions#ac:automated-execution-preserves-human-scheduling
**Depends-On:** 2
**Status:** complete

Update the one current repository envelope, adapters, snapshots, fixtures and
all callers; delete implicit-policy and legacy decoder paths. Run memory and
Firestore conformance plus a paired vector showing an unconfirmed human contest
blocked beside an eligible provider contest queued, policy-switch conflicts,
duplicate ticks, cancel/late start/result and deterministic round trips. Return
that receipt to the automated-competitions parent before its round-robin work.

## Open Questions

No plan-local questions. Additional scheduled/run-window presets remain in the
[Competitions Feature](../features/competitions/README.md#open-questions).

---

## Resolution

Execution-policy foundation fully delivered & merged.

**Reconciled Approved → Implemented outside the tracked `change-status` flow** (3 task(s) marked complete; this did not walk the legal-transition matrix).

All 3 tasks delivered, merged to competios main, consumed in prod.

Evidence: 1472a5bdd, a67b827dd, 025454a57
*This document follows the https://specscore.org/plan-specification*

---
*This document follows the https://specscore.org/plan-specification*
