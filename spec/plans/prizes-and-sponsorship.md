---
format: https://specscore.org/plan-specification
status: Draft
---
# Plan: Prizes and sponsorship

**Status:** Draft
**Source Feature:** automated-competitions/prizes-and-sponsorship
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —
**Parent:** automated-competitions-mvp

## Summary

Deliver truthful funded prize/sponsor facts, frozen allocation, deterministic
tie entitlements and privacy-safe manual fulfilment without payment rails.

## End-to-end journey

| Stage | Action or null action | Observable good result | Isolation proof |
|---|---|---|---|
| No commitment | Founder ceiling and sponsor conversations remain private. | Public pages say prizes are unannounced/finalising and show no amount/name. | Empty/pending public-projection test. |
| Freeze terms | An organiser confirms funded contributions and allocation before registration. | Entrants see exact components, restrictions, tie/indivisible policy and fulfilment timing under one immutable version. | Authorisation and post-open mutation tests. |
| Close/tie | Final standing contains shared positions. | Divisible occupied-place value pools/splits exactly; an indivisible item follows the published substitute/draw rule. | Arithmetic/remainder and bad-first-winner vectors. |
| Fulfil | A winner supplies minimum private details and organiser records delivery. | Winner/organiser see necessary status/evidence; public viewers see only safe fulfilment state. | Redaction/retention and audit tests. |
| Diverge | A sponsor attempts authority or a prize fails/forfeits. | Sponsor has no competition power; append-only safe status records the outcome without rewriting paid evidence. | Role-negative and superseding-entitlement tests. |

## Approach

Complete legal/operations decisions before public commitment. Build immutable
contribution/allocation facts, then pure entitlement calculation, private manual
fulfilment and redacted projections. Treat founder ceiling and prospects as
private inputs. No wallet, checkout, invoice, tax engine or sponsor marketplace.

## Tasks

### Task 1: Freeze contribution, allocation and publication contracts

**Id:** task-1
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:unconfirmed-money-is-not-a-promise, automated-competitions/prizes-and-sponsorship#ac:frozen-allocation-before-registration
**Depends-On:** —
**Status:** planning

Model confirmed/pending cash and non-cash contributions, evidence, restrictions,
expiry/substitute/public placement and position allocation versions. Add legal/
operations gate and prove only funded confirmed facts enter guaranteed totals;
registration freezes non-reducing amendment rules. Configure the founder-
approved Season 1 target as €125/€75/€50 for first/second/third only after the
€250 contribution is funded and the gate passes.

### Task 2: Derive tied and indivisible entitlements

**Id:** task-2
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:tied-positions-split-divisible-value, automated-competitions/prizes-and-sponsorship#ac:indivisible-prize-follows-published-policy
**Depends-On:** 1
**Status:** planning

Implement pure occupied-place pooling, equal split, currency rounding/remainder
and prepublished indivisible substitute/draw logic. Bind standing/allocation
revisions and idempotency; adjudication produces superseding calculation rather
than editing prior entitlement or fulfilled evidence.

### Task 3: Add private audited manual fulfilment

**Id:** task-3
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:manual-fulfilment-is-private-and-audited
**Depends-On:** 2
**Status:** planning

Add minimum-data winner flow and append-only eligibility/confirmed/pending/
fulfilled/failed/forfeited operations with actor/time/reference fingerprint and
bounded retention. Never store payment credentials or expose address, tax ID,
voucher/licence code or private note publicly.

### Task 4: Enforce sponsor roles without event authority

**Id:** task-4
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:sponsor-has-no-event-authority
**Depends-On:** 1
**Status:** planning

Represent prize, developer-tool and community/media placement terms as
viewer-safe facts. Prove sponsor association grants no entry, moderation,
standing, result or fulfilment authority unless the principal separately holds
the required organiser role; no lead sharing is implied.

### Task 5: Publish truthful prize/sponsor/fulfilment projections

**Id:** task-5
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:unconfirmed-money-is-not-a-promise, automated-competitions/prizes-and-sponsorship#ac:manual-fulfilment-is-private-and-audited
**Depends-On:** 3, 4
**Status:** planning

Expose only confirmed fund/components/allocation, labelled sponsor value,
entitlements and safe fulfilment status in revisioned public projections. Test
empty/pending/funded/tied/failed states and every private field against server,
cache and analytics leakage.

### Task 6: Rehearse tie, privacy and manual operations

**Id:** task-6
**Verifies:** automated-competitions/prizes-and-sponsorship#ac:frozen-allocation-before-registration, automated-competitions/prizes-and-sponsorship#ac:tied-positions-split-divisible-value, automated-competitions/prizes-and-sponsorship#ac:indivisible-prize-follows-published-policy, automated-competitions/prizes-and-sponsorship#ac:sponsor-has-no-event-authority
**Depends-On:** 5
**Status:** planning

Run one no-prize page, confirmed fund, three-way shared-place calculation,
indivisible substitute/draw, sponsor privilege attempt and private manual
fulfilment journey. Verify exact arithmetic, immutable receipts and public
redaction, then deploy only approved terms and clean the WB lifecycle.

## Open Questions

No plan-local questions. Jurisdictions/age, non-cash substitution and naming
sponsorship remain in the source Feature; the founder approved the Season 1
€125/€75/€50 target split on 2026-08-11.

---
*This document follows the https://specscore.org/plan-specification*
