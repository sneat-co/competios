# MatchUps.center

Game-agnostic competitions, stages, N-participant contests, progression,
standings and brackets.

MatchUps sits between organisation membership and an individual game:

- Spaces/Sportius own leagues, teams, members and current rosters.
- MatchUps owns competitions, stages, contests, enrolment, schedules, ordered
  results, qualification and adjudication.
- Game backends own gameplay and authoritative result production.
- ToGethered owns availability negotiation.
- Paymentus and the shared wallet own value movement and payment rails.
- Telegram bots and Mini Apps are presentation clients.
- `sneat-go` wires adapters and configuration only.

The first delivery slice is a free four-team Chess Raiders Cup. The same domain
contract is validated against a nine-player Preferans tournament so the model
does not assume two participants or one qualifier.

Specifications:

- [Game-agnostic competitions](spec/features/competitions/README.md)
- [Competition Gold economy](spec/features/competition-gold-economy/README.md)
- [Paid participant eligibility](spec/features/paid-participant-eligibility/README.md)
