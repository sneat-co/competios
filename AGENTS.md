# Competios working agreements

## Domain ownership

This repository owns game-agnostic competition logic: competitions, stages,
N-participant contests, enrolment, seeding, waitlists, scheduling deadlines,
ordered results, qualification, standings and audited adjudication.

It does not own:

- League, team, membership or current-roster authority (Spaces/Sportius);
- gameplay, scoring rules or authoritative result production (game backends);
- availability negotiation (ToGethered);
- wallet balances, payment rails or settlement (shared wallet/Paymentus);
- Telegram or Mini App presentation (`sneat-bots` and product web apps);
- host composition (`sneat-go`).

Define narrow ports for those dependencies. Keep concrete host and provider
implementations out of this repository.

## Modelling rules

- A Contest is first-class N-participant; never encode home/away,
  white/black or winner/loser in the generic domain.
- A game adapter submits an immutable ordered result. Competios derives
  qualification and progression.
- Every mutation is idempotent by a durable business ID. Conflicting reuse of an
  ID fails closed.
- Historical participants, eligible rosters and contest lineups are snapshots;
  never infer history from current membership.
- Administrative intervention is an appended adjudication action, never an edit
  of a submitted game result.
- Fake and real adapters must run the same conformance suite, including a
  negative implementation that proves the suite can fail.

## Specifications

Specs live under `spec/` and are managed with SpecScore. Use
`specscore <kind> change-status` for lifecycle transitions; never edit status
metadata or index rows manually.
