---
format: https://specscore.org/plan-specification
status: Approved
---
# Plan: Chess Raiders Bots Cup platform

**Status:** Approved
**Source:** none
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —

## Summary

Deliver the first Chess Raiders Bots Cup as the proving journey for a reusable
Competios automated-competition platform. Competios owns participant versions,
entries, deadlines, execution orchestration, standings, ratings, prizes and
public Cup pages. Chess Raiders owns bot authoring/testing, game-specific
eligibility, controlled two-bot execution and replay/provenance. A new public
`sneat-games/chessraiders-bot-template` repository provides the acquisition and
starter journey.

This is the source-less cross-repository master. Detailed work lives in child
SpecScore plans:

- [Competios automated competitions MVP](automated-competitions-mvp.md);
- [Chess Raiders Bots Cup delivery](https://github.com/sneat-co/chessraiders/blob/main/spec/plans/chess-raiders-bots-cup.md);
- [external automated execution contract](https://github.com/sneat-co/ext-competios/blob/main/spec/plans/automated-execution-contract.md);
- [Sneat Go host composition](https://github.com/sneat-co/sneat-go/blob/main/spec/plans/chess-raiders-bots-cup-host-composition.md); and
- after repository creation, a child plan in
  `sneat-games/chessraiders-bot-template` parented back to this plan.

No implementation or new repository is created until the founder approves this
Draft plan. All host configuration/wiring is owned by the Sneat Go child; the
master and product children do not place behavior in that repository.

## End-to-end journey

| Stage | Actor action or null action | Observable good result across repositories | Isolation proof |
|---|---|---|---|
| Discover | A visitor opens `/cups`, `/events/creators-cup/season-1` or `/events/bots-cup/season-1` before configuration. | Competios renders both real Cups and honest empty states; registered `/cups/.../season-1` aliases redirect to the same canonical Edition Happenings; Chess links only after Happening/Linkage targets exist; nobody is asked to sign in. `/cups/competitors-cup/season-1` and its Edition counterpart do not exist or redirect. | Empty Happening projection, canonical/alias route tests, Linkage-authority and price-reference tests in Competios, and a Chess link-state test. |
| Build | A developer creates from the public template or edits in Bot Lab without an account. | The bot runs both sides locally with bounded evidence; no official server call, participant, rating or result exists. | Template CI plus Chess browser/WASM test with zero protected calls. |
| Save and submit | The developer signs in at save/submit, connects GitHub and chooses immutable versions. | Chess and Competios show one linked bot/participant; the draft survives; organisers see safe eligibility; earlier versions remain history. | Cross-repo identity/version contract test and browser sign-in-resume journey. |
| Freeze and disclose | The deadline passes and the developer does nothing further. | Chess Raiders alone retains one content-addressed artifact; the terms authorise its publication of the exact source closure, and an unauthenticated fixed-commit candidate receives a Chess disclosure-match receipt before official results are finalised or published; an entry that misses that gate is safely ineligible for official Cup result/standing and prize. | Bounded-manifest-fetch/plan/exact-entry-fetch/validate-retain/disclosure-match/publication-receipt conformance, including repository deletion/App removal and no-Competios-source-copy proof. |
| Execute | No participant schedules anything; Competios requests every pairing using game-issued authority. | Chess's trusted coordinator runs two isolated bots; entrants/spectators see truthful scheduled/queued/running/failed lifecycle status only—never a live board or move feed—and one start/result path converges without a human schedule. | Exact-operation token, public-status-only, sandbox-fault and durable callback-recovery tests. |
| Terminal replay | An official game finishes and the viewer takes no further action. | Chess seals the authoritative event log; Competios immediately links its immutable digest and game-approved terminal public replay from the result/match page, without rerunning bots. A rare publication fault is visibly processing/unavailable and retries durably without changing the accepted result. | Cross-repository result-to-replay E2E proves the normal immediate path, terminal-only public projection and fault/retry invariants. |
| Close | Results, standings and prize derivation settle. | Cup order never reads ladder rating, and Season 1 Cup results do not enter the persistent ladder; tied entitlements derive once; permanent result/replay evidence is truthful. | Pure vectors plus cross-repo E2E with other-actor projections. |
| Diverge | One entrant shares/replays, one leaves, and an organiser creates the next Edition/Tournament Happening. | Both retain immutable Season 1 history; only the share branch publishes a share event; reusable identities may select new versions next season. | Share, leave, non-disclosure, adjudication and next-Edition epilogues in the launch rehearsal. |

## Approach

The Competios child uses a Series/Cup Happening → Edition Happening → exact
Tournament Happening → Contest Happening tree, with standard Sneat Linkage as
the only parent/child authority. A Tournament Happening maps immutably to its
Competition and a Contest Happening maps to the authoritative Contest/Battle;
execution remains Competios-owned. Each node has canonical Calendarius pricing,
which Competios only resolves and references—never copies as an amount/currency.
`SeriesHappeningID` keys Cup profile/scoring/totals; `SeriesSpaceID` is only the
owning Space. Any edition with routing, pricing, registration or child
Tournaments is a durable Edition Happening with reciprocal Linkage, never only
a recurrence occurrence. Eventius RSVP targets exact `{spaceID, happeningID}`;
Bookius resolves exact `{spaceID, happeningID, priceID, happeningVersion}` with
no parent-price fallback; neither RSVP nor payment grants Competios eligibility
or progression.
Current Edition bootstrap/projections/routes are pre-cutover storage only and
follow `event-and-tournament-model`'s provider-first Happening/Linkage
migration, redaction and alias gate. No child may publish an Edition-shaped
authority, a Competios hierarchy/price store, or assume automated-record
greenfield evidence applies to existing Series/Edition/Competition records.
Calendarius creates or attaches Happenings and reciprocal Linkage/`RelatedIDs`
in its structural transaction only; the receipt-keyed Competios workflow then
commits mappings, profiles, routes, scoring and totals. The plans share no
cross-module transaction: a newly created node or newly attached Edition stays
draft, non-public and non-commandable until its phase-complete receipt, and an
identical retry repairs forward without a partial public or registration state.

### Architecture

```mermaid
flowchart LR
  Dev["Developer / creator"] --> Template["sneat-games/chessraiders-bot-template"]
  Dev --> ChessWeb["Chess Raiders My Bots + Bot Lab"]
  Template --> Repo["Developer GitHub repository"]
  Repo --> GitHubApp["Competios GitHub App (transient fixed-commit fetch)"]
  GitHubApp -->|"bounded raw manifest + manifest-plan grant"| ChessArtifact["Chess source service + retained artifact"]
  ChessArtifact -->|"canonical paths, kinds, limits, plan digest"| GitHubApp
  Repo -->|"exact planned entries + kinds"| GitHubApp
  GitHubApp -->|"validate-and-retain grant + planned candidate"| ChessArtifact
  GitHubApp -->|"disclosure-match candidate / exact-publish request"| ChessArtifact
  ChessArtifact -->|"artifact, disclosure and public-URL receipts"| GitHubApp
  GameIssuer["Chess grant issuer"] -->|"exact launch grant"| Orchestrator["Competios provider-executed contests"]
  ChessWeb --> Participant["Competios participant + immutable versions"]
  ChessArtifact --> Participant
  Participant --> Freeze["Entry freeze + disclosure"]
  Freeze --> Orchestrator
  Orchestrator --> Contract["ext-competios provider contract"]
  Contract --> Runner["Chess Raiders trusted coordinator"]
  ChessArtifact --> Runner
  Runner --> BotA["Disposable bot sandbox A"]
  Runner --> BotB["Disposable bot sandbox B"]
  Runner --> Events["Sealed authoritative event log + digest"]
  Runner --> Result["Authenticated start/result"]
  CompetiosIssuer["Competios OAuth issuer"] -->|"exact event token"| Result
  Result --> Orchestrator
  Orchestrator --> Public["competios.com /cups + canonical Happening pages"]
  Events --> Public["Competios result/match page + immediate terminal replay link"]
  Identity["Shared Sneat identity / OIDC federation"] --> ChessWeb
  Identity --> Public
```

### Repository ownership

| Repository | Delivery responsibility |
|---|---|
| `sneat-co/competios` | Participant/version/entry model, automated policy and worker, GitHub App metadata/unauthenticated fixed-commit fetches, provider receipts/tokens, rating ledger, prize facts, generic Happening projections, `/cups` discovery and canonical Happening pages; never executable-source retention, public mirroring, parent hierarchy or price amounts. |
| `sneat-co/chessraiders` | My Bots/Bot Lab client, manifest-plan/validation, sole executable-artifact retention, official headless runner, deterministic limits, event/provenance, exact post-deadline artifact publication, public replay and provider adapter. |
| `sneat-co/ext-competios` | Minimal versioned provider execution/event and integration-auth contracts plus conformance fixtures. |
| `sneat-games/chessraiders` | Reusable public Starlark runtime/contract/corpus changes only when the private host needs a portable primitive; no host/account/competition logic. |
| future `sneat-games/chessraiders-bot-template` | Attributed standard-bot snapshot, matching manifest/parameters/tests, public validation, docs and its child delivery plan. |
| `sneat-co/sneat-go` | Configuration, schedules, service endpoints, bindings and key references only—no domain, bot or orchestration logic. |

Bidding Tic-Tac-Toe is a fake provider/conformance design probe in this effort,
not a game implementation. Its real provider belongs to its future game repo.

### Delivery sequence and parallelism

1. **Decide and spike:** resolve owner questions; validate hostile/normal bots,
   virtual-time execution and replay under game-owned resource limits; prove
   two-provider and token flows.
2. **Contract first:** publish the external provider/token contract and negative
   conformance suite. No consumer invents a local copy.
3. **Parallel provider/consumer cores:** Competios participant/freeze/worker and
   Chess bot identity/runner evolve behind that contract in isolated WB
   worktrees.
4. **Product loop:** GitHub App, Bot Lab/My Bots, template repo and functional
   public projections/pages join the settled domain contracts.
5. **Authority and evidence:** bilateral scoped tokens, official executor,
   replay/provenance, standings, rating and prize derivation integrate.
6. **Polish and launch:** select visual direction, complete responsive/a11y QA,
   publish rules/dates/prizes only when approved, rehearse the full journey,
   deploy and monitor one bounded pilot.

Contract/provider work may run in parallel with visual exploration and template
copy, but no page may hard-code fake event state and no official executor may
ship before hostile-code/resource measurements. Compatible branches queue into
one merger lane per repository/target and validate once per integration batch.

### Greenfield cutover and quality gates

There are no users or deployed data. Every provisional participant/public/bot
contract is replaced fully; update every consumer and delete old shapes. No
migration, dual read, compatibility shim or legacy feature flag is planned.

Each implementation task gets one isolated WB worktree, fleet hooks and the
smallest targeted loop. Chess Go changes iterate in Go first, then run full Go,
one full WASM test and build before merge. Competios runs domain/conformance,
race/Firestore-emulator where applicable, web tests/types/build/dry-run and
startup checks. Cross-repo tests use published/checked-out exact contract
revisions and include deliberate negative providers/token implementations.
Browser journeys use isolated ports and exercise the real provider path.

An effort is terminal only when every child is merged and pushed to its target,
post-merge CI/deployment evidence is green, and every related branch/worktree is
cleaned through WB.

## Tasks

### Task 1: Ratify launch decisions and prove the risky assumptions

**Id:** task-1
**Verifies:** automated-competitions#ac:two-provider-conformance, automated-competitions#ac:unattended-provider-execution
**Depends-On:** —
**Status:** planning

Record the approved route/name, Season 1 envelope, two-battle pairings/ties,
separate Cup/ladder results, security/host model, prize/legal direction,
Petamatic Limited, Ireland as legal and operations owner, template name, the
post-deadline source-disclosure rule and immediate terminal public replay as a
launch gate. Replay is derived from Chess's sealed authoritative event log, not
by rerunning bots, and is limited to the game-approved terminal public
projection. During a Bots Cup game, public projection is lifecycle status only;
live board and move-feed spectating are out of scope, while human-match live
spectating is a later Creators Cup question. Petamatic Limited, Ireland manually
monitors actual provider billing; this creates no Competios domain model,
automated budget enforcement, stop mechanism or entrant fee. Before UI implementation, prepare desktop and
mobile mockups for empty, registration, live, failed and final states and pass
the founder screenshot-selection gate.
Record zero-data/old-client evidence and freeze exact-operation manifest-plan,
validate-and-retain, disclosure-match, exact-publish, launch and event grants,
Chess-retained artifact digest/receipt and post-freeze
seed-commitment policy. Run timeboxed spikes for hostile
per-bot isolation, virtual-time headless parity, replay redaction, bilateral
token/key rotation and independent two-/three-slot fake providers.
Stop if any must-be-true assumption fails; do not reduce the approved journey to
fit a mechanical limit.

### Task 2: Accept the published provider, event and token contract milestone

**Id:** task-2
**Verifies:** automated-competitions#ac:two-provider-conformance, automated-competitions#ac:unattended-provider-execution
**Depends-On:** 1
**Status:** complete
**Note:** Contract milestone: ext-competios automated-execution-contract child reconciled to Implemented (ext-competios#7); all consumers cut to the generic execution contract and Season 1 grants (grants/v0.1.0) published. Completed out-of-band via per-task change-status because plan reconcile is all-or-nothing and would over-complete tasks 1,3-10.
**Evidence:** eac7dab266414114e1726b6bdcdedfffbfd1fb76, aae6ac5deb36af62b20377c7e2b994d17f6b114b, 418f0460ec18e35f38aea8a35f830b9023a12049, ccc1bafa78751d273f75facfae7b64c6b18fc706

Accept the delivery receipt from the
[external automated execution contract child plan](https://github.com/sneat-co/ext-competios/blob/main/spec/plans/automated-execution-contract.md):
published Competios automated execution contract v1, lifecycle/result receipts,
mutually exclusive game-issued manifest-plan/validate-and-retain/
disclosure-match/exact-publish/launch grants and Competios-issued event-token
verification ports, stable errors and positive/negative
conformance. Verify that requests remain N-slot and provider configuration
opaque while the Chess profile constrains two bot slots outside generic types.
The master authors no contract implementation.

### Task 3: Accept the developer and submission foundation milestone

**Id:** task-3
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure, automated-competitions#ac:truthful-public-projections, automated-competitions#ac:greenfield-full-cutover
**Depends-On:** 2
**Status:** planning

This integration gate accepts receipts from the Competios child plan's
greenfield participant/version, transient GitHub fixed-commit acquisition,
validation/disclosure receipts, identity/API and generic-projection tasks, plus
the Chess child plan's manifest-plan, sole artifact retention and My Bots/Bot
Lab tasks. Prove one anonymous draft becomes one linked immutable submission
whose executable closure exists only in Chess Raiders, while Competios holds
metadata and receipts only. Repository implementation remains solely in those
child tasks.

### Task 4: Accept the official execution foundation milestone

**Id:** task-4
**Verifies:** automated-competitions#ac:unattended-provider-execution, automated-competitions#ac:two-provider-conformance, automated-competitions#ac:bots-cup-status-only-until-terminal-replay
**Depends-On:** 2
**Status:** planning

This integration gate accepts receipts from the Competios child plan's policy,
worker, standing/rating/prize and recovery tasks and the Chess child plan's
isolated official runner, exact-operation token, provider outbox, provenance and
terminal replay tasks. Prove a frozen two-bot request reaches one trusted
coordinator and one authenticated result returns, with its sealed event-log
digest and terminal public replay linked immediately from the public result/match
projection, while an active game has status only and never a public board or
move feed. Prove the rare publication/materialisation fault is a typed durable
retry path that cannot mutate or erase the accepted game result. It may proceed
beside Task 3; the master adds no duplicate implementation.

### Task 5: Bootstrap and dispatch the public bot template repository

**Id:** task-5
**Verifies:** automated-competitions#ac:participant-version-freeze-and-disclosure
**Depends-On:** 3
**Status:** planning

After explicit repository-creation approval, create
`sneat-games/chessraiders-bot-template`, initialize SpecScore and author its
child plan parented to this master. That child—not the source-less master—owns
copying the published Chess Raiders standard bot as its working baseline rather
than independently authoring bot strategy, plus its matching manifest,
parameters and test material, public validation/CI, local/browser instructions,
attribution, badges and generated-repository proof. Initial scope adds no new
strategy script or aggressive/defensive example. This task accepts the
child's terminal delivery receipt showing a template-derived repository can
submit without private modules or secrets. Repository creation is gated on the
published Chess manifest/validator and Competios submission/version contracts
accepted by Task 3; copy exploration may happen earlier, but CI cannot invent
those contracts.

### Task 6: Accept the functional and beautiful public Cup milestone

**Id:** task-6
**Verifies:** automated-competitions#ac:anonymous-discovery-with-no-activity, automated-competitions#ac:truthful-public-projections, automated-competitions#ac:beautiful-accessible-cup-pages
**Depends-On:** 1, 3
**Status:** planning

Accept the Competios public-view/page receipts and Chess landing/profile-link
receipts only after the founder has selected actual desktop and mobile reference
screenshots for empty, registration, live, failed and final states. `/cups`,
`/events/creators-cup/season-1` and `/events/bots-cup/season-1` must render real
empty/registration/live/final projections, standings/ladder/prizes/sponsors/history
and cross-promotion with responsive/a11y/performance evidence. The published
tree must resolve only through standard Linkage and verified per-Happening
pricing, with no copied amount/currency. The two approved
`/cups/.../season-1` aliases must `308` without weakening redaction. This is a
cross-repository visual/data gate, not a second page implementation task.

### Task 7: Pass the official circuit integration gate

**Id:** task-7
**Verifies:** automated-competitions#ac:fixed-round-robin-standing, automated-competitions#ac:rating-is-separate-and-recoverable, automated-competitions#ac:callback-loss-is-recoverable, automated-competitions#ac:bots-cup-status-only-until-terminal-replay
**Depends-On:** 4, 5, 6
**Status:** planning

Run the full `n(n-1)` two-sided schedule through real Competios → token → Chess
→ start/result → standing and prize-entitlement boundaries. Prove fresh official
runs, post-freeze committed seeds, sandbox failure, callback recovery,
event-log digest and immediate terminal replay/result link, including a typed
publication/materialisation fault and durable retry that preserves the accepted
result, separate Cup/ladder views and capacity/performance at the agreed launch
cohort. All implementation receipts come from the
children; this task owns only their integrated circuit and other-actor evidence.

### Task 8: Freeze rules, prizes, sponsorship and eligibility

**Id:** task-8
**Verifies:** automated-competitions#ac:non-disclosure-epilogue, automated-competitions#ac:complete-and-divergent-epilogues
**Depends-On:** 1, 6, 7
**Status:** planning

Petamatic Limited, Ireland obtains legal/operations review and configures exact UTC milestones, free-entry
eligibility, one-bot rule, source disclosure, match/tie/adjudication, funded
prizes, tie-split, sponsor roles and manual fulfilment. Publish only confirmed
facts; the approximate founder ceiling and sponsor prospects remain private.

### Task 9: Accept host deployment and rehearse the whole journey

**Id:** task-9
**Verifies:** automated-competitions#ac:anonymous-discovery-with-no-activity, automated-competitions#ac:complete-and-divergent-epilogues, automated-competitions#ac:greenfield-full-cutover
**Depends-On:** 5, 6, 7, 8
**Status:** planning

Accept the
[Sneat Go host-composition child](https://github.com/sneat-co/sneat-go/blob/main/spec/plans/chess-raiders-bots-cup-host-composition.md)
receipt for released-module pins, complete fail-closed composition, product-
owned route mounts, separated key/secret families, bounded callbacks on the
existing scheduler/task transport and one active Cloud Run Cup circuit. Then
execute one secretless end-to-end rehearsal: anonymous discovery → template →
browser test → identity handoff → version selection → freeze/disclose → no-
action official run → selected replay/evidence state/standing/prize, plus non-disclosure, failed match,
share and leave epilogues. Assert mechanism and cross-actor visibility, not
only final text; the master authors no host implementation.

### Task 10: Launch the bounded pilot and close the effort

**Id:** task-10
**Verifies:** automated-competitions#ac:complete-and-divergent-epilogues
**Depends-On:** 9
**Status:** planning

Open registration only after launch gates are green, monitor published SLIs and
manually monitor actual provider billing, freeze and execute Season 1, record adjudications/fulfilment, publish
history and compare primary KPIs. Land every compatible child in dependency
order, prove remote target receipt/post-merge CI, and terminally clean all WB
branches/worktrees. Record follow-up Ideas for integrity, HTTP bots, additional
languages, the
[continuous provider rating ladder](../ideas/continuous-provider-rating-ladders.md)
and the real Bidding Tic-Tac-Toe provider rather than bloating MVP.

## Open Questions

Cross-repository questions are intentionally not duplicated here. Product and
domain decisions live in the owning Features:

- [Competios automated competitions](../features/automated-competitions/README.md#open-questions);
- [provider security and federated identity](../features/automated-competitions/provider-security-and-federated-identity/README.md#open-questions);
- [rating pools and history](../features/automated-competitions/rating-pools-and-history/README.md#open-questions);
- [prizes and sponsorship](../features/automated-competitions/prizes-and-sponsorship/README.md#open-questions); and
- Chess Raiders Bots Cup `## Open Questions` in its owning repository.

---
*This document follows the https://specscore.org/plan-specification*
