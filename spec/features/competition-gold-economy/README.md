---
format: https://specscore.md/feature-specification
status: Draft
---

# Feature: Competition Gold economy

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competition-gold-economy?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competition-gold-economy?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competition-gold-economy?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/matchups/spec/features/competition-gold-economy?op=request-change) |
**Status:** Draft
**Source Ideas:** —

## Summary

Integrate immutable competition terms with the shared wallet ledger for Gold reservations, team and league treasuries, entry fees, refunds, platform treasury and multi-place prizes.

## Problem

Competition entry, organiser commitments, refunds and prizes move value across
people, teams, leagues and the platform. If MatchUps mutates balances itself or
uses game command idempotency, retries and partial failures can duplicate value
or leave a bracket funded differently from its published terms.

## Behavior

The shared wallet owns one ledger with at least two internal game currencies:

- `COIN` is a replenishing arcade bankroll used by GreedGame, Preferans and
  similar games.
- `GOLD` is a separate persistent competition currency for teams, leagues,
  entry commitments and prizes.

Both currencies are non-purchasable, non-cashable and non-convertible in the
initial release. Gold enters circulation only through controlled platform
grants, achievements and promotions. Gold has no automatic daily allowance.
A future conversion is a versioned, audited exchange operation; it is not a
mutable rate field. `COIN → GOLD` is prohibited unless Coin issuance is
redesigned because free daily Coins would otherwise inflate Gold.

Wallets may belong to personal Spaces, Team Spaces, League Spaces and the
platform treasury. Members may make explicit, irreversible Gold contributions
to a team or league treasury. Ordinary administrators cannot withdraw treasury
Gold to themselves; an explicit refund operation is required.

Competition economics use approved templates rather than arbitrary formulas.
Terms include organiser contribution, entry fee, platform fee, prize
allocations, cancellation rules and post-lock withdrawal policy. Terms become
immutable when the first participant enrols.

MatchUps requests durable wallet reservations but never edits wallet balances.
For team competitions the Team Space wallet pays entry and receives prizes.
For individual competitions the personal Space wallet does so. The actor
authorising a team transaction does not personally own its value.

When exact capacity is not reached before lock, all reservations and organiser
contributions are released exactly once and no platform fee is charged. After
the first contest starts, settlement freezes until any cancellation or dispute
is adjudicated.

Service fees move to the platform Gold treasury rather than being burned. The
treasury may later fund controlled grants and rewards. Reporting distinguishes
circulating, reserved and treasury-held supply.

Prize templates support multiple paid final placements. If the authoritative
final result declares a tie across paid positions, MatchUps combines the
affected allocations and divides them equally. Any indivisible remainder is
assigned deterministically by the published template rule.

## Dependencies

- competitions

## Acceptance Criteria

1. Every reserve, release, contribution, fee and payout carries a durable
   business transaction ID; replay with the same payload is a no-op and replay
   with a conflicting payload fails closed.
2. A team entry cannot debit a captain's personal wallet in place of the Team
   Space wallet.
3. Once the first enrolment exists, economic terms cannot be changed.
4. An underfilled competition releases every entry and organiser reservation
   exactly once and creates no platform fee.
5. A completed final pays every configured place exactly once, credits team
   prizes to team wallets, and moves the service fee to the platform treasury.
6. A tied paid rank splits the combined affected prizes deterministically while
   preserving the template's total prize amount.
7. Real-money top-up, withdrawal, provider settlement and currency conversion
   APIs reject both `COIN` and `GOLD`.
8. Wallet fakes and real adapters run the same negative conformance suite.

## Open Questions

None at this time. Conversion is deliberately deferred; any proposal must
address Coin inflation and may initially permit only `GOLD → COIN`.

---
*This document follows the https://specscore.md/feature-specification*
