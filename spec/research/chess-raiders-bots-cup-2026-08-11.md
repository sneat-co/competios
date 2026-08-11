# Research: Chess Raiders Bots Cup and automated competitions

**Date:** 2026-08-11

**Scope:** Competios, Chess Raiders, external provider/token contracts, public
template, prior art, tournament/rating design, sandboxing, GitHub, sponsorship,
legal/operations and cost.

**Companion plan:** [Chess Raiders Bots Cup platform](../plans/chess-raiders-bots-cup-platform.md)

## Executive findings

1. **The existing architecture is a useful base, not the requested product.**
   Competios already owns N-participant competitions, immutable ordered results,
   progression and trusted game adapters. Chess Raiders already owns one
   Starlark contract across stock Go/TinyGo, a local Bot Lab, append-only battle
   events and reliable Competios start/result delivery. Missing are reusable
   provider participants/versions, unattended execution, GitHub source freeze,
   ratings, generic public entrants, official creator-bot hosting and anonymous
   replay.
2. **Automated contests need an explicit policy.** Competios currently blocks a
   game until humans confirm a ToGethered schedule. Bots must use a separate
   `provider-executed` policy and bounded durable worker; relaxing or fabricating
   the existing gate would be a design defect.
3. **The provider contract must remain N-slot and game-agnostic.** Chess Raiders
   constrains its profile to two bot slots. A Bidding Tic-Tac-Toe fake should
   pass conformance without adding game fields; its real game is outside MVP.
4. **Official source is retained bytes, not merely a Git reference.** A branch
   is mutable and even a full commit may become inaccessible. Freeze a complete
   content-addressed executable closure—the bot script, manifest,
   parameters/configuration and declared source files only—and execute retained
   bytes. It excludes platform code, secrets and unrelated repository history.
   Development may remain private to the deadline; the terms allow publication
   of the exact frozen closure after it, while the owner must make the submitted
   repository public before official results are finalised or published.
   Competios verifies that with an unauthenticated client but never changes
   repository visibility. GitHub templates remain onboarding, not release
   identity.
5. **Browser Workers improve fault isolation but are not a complete sandbox.**
   They can use network APIs and storage. Official untrusted execution needs an
   external hard CPU/memory boundary in addition to Starlark step cancellation
   and bounded capability inputs/outputs.
6. **Do not replay bot code to show a match.** Public terminal replay is a
   Season 1 launch gate: as soon as an official game finishes, derive it from
   Chess's sealed authoritative event log, bind its immutable digest and link it
   from the public Competios result/match page. Expose only the game-approved
   terminal public projection. While it runs, the Bots Cup shows lifecycle
   status only—no live board or move feed. Current Chess replay is roster-only
   and requires a new explicit anonymous projection. A rare publication/materialisation fault
   is a truthful typed processing/unavailable state with durable retry, never a
   deliberate result-to-replay embargo or a reason to mutate the accepted result.
7. **The approved Season 1 format uses two battles per pairing and allows a tied pairing.** Repeating identical
   deterministic bots/inputs does not break a tie. A complete two-sided round
   robin is `n(n-1)` battles; reserve one independently seeded two-battle playoff
   for a published unique-title requirement.
8. **Use Glicko-2 for the first two-player ladder, not for Cup placement.** Cup
   standings use the approved frozen 3/1/0 pairing points and tie-breaks, and
   Season 1 Cup results remain separate from the persistent ladder. The rating
   ledger stays pluggable so a real N-player/team journey may add OpenSkill later.
9. **Machine and human tokens are different systems.** Each game issues
   Competios separate exact-operation validation/launch tokens; Competios
   separately authorises one bound start/result callback. Players use the shared
   Sneat identity or OIDC authorization-code + PKCE—not a game password or
   machine token.
10. **The approximate €500 founder amount is a private ceiling.** The founder
    approved a €250 Season 1 target split of €125/€75/€50 for first through
    third on 2026-08-11; funding and legal/operations review remain launch
   gates. Participation and entry are free: no fee, purchase or payment is
   required to enter, compete or claim a prize. Prize facts and manual
   fulfilment belong in MVP; payment rails and sponsor marketplace do not.
11. **All projects are greenfield.** Full schema/contract cutover is cheaper and
    safer than migrations, dual reads or compatibility shims.

## Local architecture inventory

### Competios facts

- `backend/competios` already models one game/ruleset, individual/team entry,
  waitlist, immutable seeding, N-participant ordered results, qualification,
  append-only adjudication and serialisable repository transactions.
- `backend/series` already models a Space-owned recurring Series and editions.
  Use it for Cups/seasons; do not create a Bot Cup aggregate.
- Every normal launch requires `SchedulingStatusConfirmed`. There is no
  execution mode, unattended job or bot/artifact participant.
- Existing ranked seeding records a ranking snapshot and seed rank. It is not a
  rating system and has no rating authority/history.
- The current generic public edition/entrant presentation is actually shaped
  around Creators Cup creator/community-champion pairs. Bots need an additive
  generic participant projection, followed by a greenfield cutover of callers.
- One qualification-outbox repair service supplies a good pattern for an
  authorised, bounded, leased, at-least-once worker.
- Protected HTTP uses Firebase ID token, App Check and host trusted-client
  context. None is a remote game-service token.
- No GitHub product integration, prize/sponsor model or payment/settlement code
  exists.

### Chess Raiders facts

- `sneat-games/chessraiders/go` publishes the Starlark runtime/standard bot and
  conformance corpus. The private repository consumes it and should not fork it.
- Server decisions see only the fog-correct public bot contract and host-computed
  legal actions; returned intent is validated before engine submission.
- Bot Lab accepts arbitrary in-memory Starlark locally. It has no identity,
  persistence, version, GitHub, moderation or official online execution.
- Per-bot Worker placement can terminate one failed local bot. Shared/in-engine
  placement is useful for trusted/debug execution but not hostile-code
  isolation.
- Competition integration already freezes battle lineups/rules and delivers
  actual start and ordered result exactly once. Extend this boundary rather
  than build another match path.
- Battle events are authoritative and replayable, but no bot source/manifest/
  runtime digest is bound to a match. Full replay truth is currently available
  only to rostered players after terminal state. The new public terminal replay
  must be derived from a sealed authoritative event log, expose only Chess's
  game-approved public terminal projection and never rerun bots.
- No InGitDb integration or HTTP bot endpoint currently exists.

**Recommendation.** Do not introduce InGitDb in the MVP. Authoritative battle
events/replay already own match evidence, while strategy experiments remain
ordinary files in each developer repository. Reassess only after observing a
concrete need for Git-backed experiment/log queries that neither surface serves;
then extend InGitDb upstream rather than creating a one-off consumer store.

### Token/auth inventory

- The external Competios contract has durable `CommandID` and same-command/
  same-payload replay semantics. Preserve these when adding HTTP tokens.
- The Competios platform crypto root is purpose-separated for local HMAC cursor/
  identity use. It must not become a shared cross-service JWT secret.
- Existing `sneat-core-modules/auth/token4auth` JWT parsing is not reusable for
  this security boundary because it lacks an admissible verification design and
  logs raw token material.
- Shared Firebase platform identity is the cheapest default human flow. Direct
  game-as-identity-provider federation is only for independently operated games.

## Prior art and product implications

### Templates and open bot ecosystems

**Fact.** GitHub template repositories copy the template's directory/files into
an unrelated repository history; they cannot contain Git LFS files. This makes
them useful onboarding, not immutable release identity. [GitHub template
documentation](https://docs.github.com/en/repositories/creating-and-managing-repositories/creating-a-template-repository)

**Fact.** Battlecode publishes current scaffold/example repositories and
documents resource-bounded matches; Halite preserves open season repositories;
Screeps exposes named arenas/seasons and CPU/tick limits. These demonstrate the
durable value of public starter code and explicit execution budgets, not a
guarantee that their cadence fits this event.
[Battlecode organisation](https://github.com/orgs/battlecode/repositories),
[Battlecode specification](https://releases.battlecode.org/specs/battlecode25/3.1.0/specs.pdf),
[Halite organisation](https://github.com/HaliteChallenge),
[Screeps Arena](https://arena.screeps.com/docs/)

**Founder decision.** Create `sneat-games/chessraiders-bot-template`, using a
copy of the published Chess Raiders standard bot as the working baseline rather
than separately developing bot strategy. Add its matching manifest, parameters,
test material, public CI and browser/local instructions; do not add a new
strategy script or aggressive/defensive examples in the initial template.
Measure template-to-valid-submission time and strategy diversity; do not
optimise for backlink count.

### Freeze and authoritative runs

**Fact.** Kaggle separates development submissions from selected final
submissions and determines final placement after competition on an authoritative
leaderboard; some formats inspect source for eligibility. This supports a
selected immutable artifact and fresh official run after freeze.
[Kaggle competition rules](https://www.kaggle.com/competitions/multi-task-optimization/rules),
[Kaggle two-stage FAQ](https://www.kaggle.com/two-stage-frequently-asked-questions)

**Recommendation.** Keep browser/provisional matches, frozen Cup source,
official fresh execution and persistent rating as four visibly distinct facts.

### Terminal public replay decision

**Founder decision (2026-08-11).** Public terminal replay is available as soon
as each official game finishes and is a launch gate before the first official
game. Chess seals the authoritative event log, retains its immutable digest and
materialises the terminal public projection without rerunning either bot;
Competios immediately links the replay from the accepted public result/match
page. A rare publication or materialisation failure must be visible as typed
`replay-processing` or `replay-unavailable` and retry durably without mutating
or erasing the accepted game result. This fault branch is operational
robustness, not an allowed planned delay. Live spectating during a running game
is not Bots Cup MVP scope: its public surface is lifecycle status only, while
human-match live spectating is a later Creators Cup question.

### Approved Season 1 envelope and naming

**Founder decision.** Season 1 has a four-to-six-week development/registration
window, a 72-hour disclosure-verification window and a 48-hour official-run
target for up to 100 eligible entrants. Validate the operating assumptions with
a private cohort before publishing dates.

**Recommendation.** Publicly call the edition `Season 1` plus exact UTC dates.
Use `Autumn` only as optional campaign copy after timing is approved. Do not
promise quarterly recurrence until cost and returning-developer data exist.

Eight disclosed/valid bots is the approved Cup floor and twelve the target.
Below eight, run an explicitly labelled exhibition with no prizes. Above 100,
keep the no-cap eligibility promise but scale from measured throughput and
publish a queue forecast. Decide recurrence at a 30/90-day review, not in
launch copy.

## GitHub source and webhook design

**Fact.** A GitHub App can receive push/repository events for installed
repositories and use short-lived installation tokens limited to selected
repositories/permissions. Request only read Contents and necessary webhook
events. [GitHub App webhooks](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/using-webhooks-with-github-apps),
[installation authentication](https://docs.github.com/en/enterprise-cloud%40latest/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation),
[permission guidance](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app)

**Fact.** Validate `X-Hub-Signature-256` over the unchanged raw body. Delivery
GUID is suitable for inbox idempotency; failed deliveries are not automatically
redelivered indefinitely, so reconciliation is required.
[signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries),
[webhook best practices](https://docs.github.com/en/enterprise-server%403.17/webhooks/using-webhooks/best-practices-for-using-webhooks),
[failed deliveries](https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries)

**Fact.** Making a private repository public exposes repository history and may
expose Actions history/logs. Competios must not perform or call this a safe
automatic operation. [GitHub visibility consequences](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/managing-repository-settings/setting-repository-visibility)

**Recommendation.** Identify source as `(repository node ID, full commit SHA,
canonical path, canonical digest, protocol/runtime)`. Persist the HMAC-verified
webhook inbox, coalesce by repository/ref/path and periodically reconcile. At
selection/freeze, retain the complete declared executable closure in immutable
content-addressed storage and run only those bytes. Define `sha256:` over a
domain-tagged, length-prefixed sorted path/raw-byte framing; include manifest,
entrypoint and declared configuration and reject traversal, ambiguous paths,
symlinks, submodules, Git LFS pointers and undeclared dependencies.

**Founder decision, superseding the earlier alternative.** Disclosure
verification uses a clean unauthenticated client, never the App's privileged
token. The owner makes the submitted repository public between the deadline and
finalisation or publication of official results; there is no separate public
release-repository option. The participation terms allow Competios to publish
the exact retained frozen executable source files after the deadline regardless
of later GitHub visibility. If public access is not verified by that gate, the
entry is ineligible for the official Cup result/standing and prize entitlement;
Season 1 Cup results still do not feed the persistent ladder. Repository
deletion after the retained snapshot must not prevent execution.

## Runtime and sandbox research

**Fact.** Starlark-Go exposes a per-thread maximum execution-step counter and
cancellation. Steps are interpreter units, not portable CPU/memory limits;
cancellation may wait for a host builtin. [Starlark-Go package](https://pkg.go.dev/go.starlark.net/starlark)

**Fact.** Starlark hermeticity depends on the host capability surface. The host
chooses builtins and module loading. Default recursion is rejected by the
Starlark language specification. [Starlark project](https://github.com/bazelbuild/starlark),
[Starlark specification](https://github.com/bazelbuild/starlark/blob/master/spec.md)

**Fact.** Browser Workers lack DOM/window access but may use `fetch`, WebSockets
and storage. WASM runs inside browser origin policies; neither implies no
network. [Web Workers](https://developer.mozilla.org/en-US/docs/Web/API/Web_Workers_API/Using_web_workers),
[Worker fetch](https://developer.mozilla.org/en-US/docs/Web/API/WorkerGlobalScope/fetch),
[WebAssembly concepts](https://developer.mozilla.org/en-US/docs/WebAssembly/Guides/Concepts)

**Recommendation.** Official execution exposes only values, legal actions and a
deterministic RNG builtin; omit load/network/filesystem/time. Bound source,
module/input/state/output/log and steps, add outer cancellation, and enforce hard
CPU/memory/PID/wall limits in a separate disposable, unprivileged failure domain
per bot. A trusted coordinator alone owns engine/event writes and every token,
key, database and GitHub capability. A bot gets no network, writable filesystem,
credential or sibling control; deliberate loop/OOM/panic tests must leave its
opponent, coordinator and a concurrent match healthy. Benchmark before setting
numbers. Browser creator tests default to one Worker per bot and advertise
development isolation, not secure multi-tenancy.

## Provider and identity tokens

### Machine grants

**Founder direction.** Each game must issue Competios a scoped token that lets
Competios trigger an authorised game between two bots for the Chess provider.

**Recommendation.** Use asymmetric confidential-service authentication and
short-lived game-issued OAuth access tokens. A launch token binds exact game,
provider, competition, contest, request, business command, raw-body digest,
method and resource. A separate `participant.version.validate` token binds one
participant/version/repository/commit/path/digest/byte limit; neither purpose is
accepted at the other's resource and no GitHub token reaches the game.
Competios issues a separate exact contest/provider-instance/event/body-bound
token for the game to submit one start/result event. Transport token ID and
durable command ID solve different replay problems; keep both.

Pin token type/algorithm, issuer/audience and validation rules; use pinned HTTPS
JWKS metadata and overlap keys during rotation. Do not share HMAC secrets or log
tokens. JWT best-current-practice requires algorithm verification, issuer/
audience validation, explicit typing and mutually exclusive rules.
[JWT best current practices (RFC 8725)](https://datatracker.ietf.org/doc/html/rfc8725),
[JWT/JWKS (RFC 7517)](https://www.rfc-editor.org/rfc/rfc7517.html),
[JWT client assertion and replay ID (RFC 7523)](https://www.rfc-editor.org/rfc/rfc7523.html)

The provider must retain start/result delivery until acknowledgement. A fresh
transport token retries the same durable command/body after an unknown outcome;
prolonged auth/endpoint failure becomes visible `awaiting-adjudication` and an
operator may safely replay the immutable outbox item. Late events after
cancel/void are evidence, never permission to reopen state.

### Human federation

**Recommendation.** Prefer shared Sneat platform Firebase identity. For an
independent game, use OIDC authorization-code with PKCE S256, exact redirect,
state/nonce and `(issuer, subject)` account linking; never accept a game
password or match by mutable email/nickname. Linking proves both accounts and is
atomic; unlinking retains a recovery method and audit.
[PKCE (RFC 7636)](https://www.rfc-editor.org/rfc/rfc7636.html),
[OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html)

## Match format, standing and cost

### Recommendation

- Complete two-sided round robin: two battles for every unordered pair, sides
  reversed, independent seeds derived from a CSPRNG master secret generated only
  after source freeze. Publish its commitment before execution and reveal the
  secret after the fairness window to prevent pre-freeze commit grinding.
- Pairing outcome → league points: win 3, tie 1, loss 0.
- Tie-break: league points, direct encounter among the tied set,
  Sonneborn–Berger under the exact published pairing-score convention, official
  battle wins, then shared position.
- Do not use Buchholz in a complete round robin; tied participants faced the
  same opponents, so it provides no useful separation.
- If a unique title/slot is required, play exactly one additional two-battle
  side-reversed playoff on independent precommitted seeds, then share.

FIDE's current rules define direct encounter, Sonneborn–Berger and explicitly
say Buchholz must not be used in round robins. The event may adopt an analogous
published algorithm without claiming to be a FIDE chess event.
[FIDE tie-break regulations](https://handbook.fide.com/chapter/TieBreakRegulations032026)

### Battle-count model

For `n` entrants, base official battles are `G = n(n-1)`. With `p` tied pairs
receiving one two-battle playoff, `G = n(n-1) + 2p`. If mean charged runtime is
`t` CPU-seconds and retained evidence is `b` bytes per battle:

- CPU-hours = `Gt / 3600`;
- compute spend = all-in worker-hour price × CPU-hours; and
- storage = `Gb`.

| Entrants | Base battles | Battles per entrant | CPU-hours at illustrative 10 s/battle |
|---:|---:|---:|---:|
| 10 | 90 | 18 | 0.25 |
| 25 | 600 | 48 | 1.67 |
| 50 | 2,450 | 98 | 6.81 |
| 100 | 9,900 | 198 | 27.50 |
| 250 | 62,250 | 498 | 172.92 |

Ten seconds is an illustration, not a measured promise. Replace it with the
official headless-runner benchmark and add queue, retry, log/replay storage and
egress before setting capacity/SLIs. “No entrant cap” means no eligibility cap;
official execution may take longer as the queue grows.

### Pre-benchmark planning envelope

The following is a sensitivity model, not a cloud quote. The likely case assumes
10 CPU-seconds/battle, 5% retry overhead, 0.5 MiB retained evidence, five replay
downloads, eight-way execution, $0.05/CPU-hour, $0.03/GiB-month storage and
$0.10/GiB egress. The high case assumes 60 seconds, 15% retries, 2 MiB, twenty
downloads, four-way execution and $0.20/CPU-hour with the same storage/egress
unit rates. Dollar totals exclude people, legal review, prizes, monitoring base
fees and taxes; replace every unit with the selected deployment's measured bill.

| Entrants | Battles | Likely CPU / queue | Likely storage / egress / spend | High CPU / queue | High storage / egress / spend |
|---:|---:|---:|---:|---:|---:|
| 10 | 90 | 0.26 h / 0.03 h | 0.04 / 0.22 GiB / $0.04 | 1.72 h / 0.43 h | 0.18 / 3.52 GiB / $0.70 |
| 25 | 600 | 1.75 h / 0.22 h | 0.29 / 1.46 GiB / $0.24 | 11.50 h / 2.88 h | 1.17 / 23.44 GiB / $4.68 |
| 50 | 2,450 | 7.15 h / 0.89 h | 1.20 / 5.98 GiB / $0.99 | 46.96 h / 11.74 h | 4.79 / 95.70 GiB / $19.11 |
| 100 | 9,900 | 28.88 h / 3.61 h | 4.83 / 24.17 GiB / $4.01 | 189.75 h / 47.44 h | 19.34 / 386.72 GiB / $77.20 |
| 250 | 62,250 | 181.56 h / 22.70 h | 30.40 / 151.98 GiB / $25.19 | 1,193.13 h / 298.28 h | 121.58 / 2,431.64 GiB / $485.44 |

Initial GitHub work is approximately three content/metadata reads per selected
version plus one reconciliation read per active repository/day: about 750 reads
to ingest 250 entrants and 250/day while active, before retries. It has no
per-read budget here but must be measured against installation rate limits.
Provisional play stays in the browser, so it adds no judge compute. Public HTML
is small; replay downloads dominate modeled egress. The earlier
€2-per-eligible-entrant and €200-total figures are an illustrative planning
proposal, not an approved launch-spend gate. The operating-cost categories and
any Season 1 threshold remain open. Whatever is selected remains an organiser
control, never an entrant charge, public fee or prize deduction; participation
and entry remain free. The 250-entrant high case is a sensitivity warning that
must inform an explicit budget, concurrency, evidence-delivery or run-window
decision—never an undisclosed cap.

## Rating recommendation

### Facts

- Elo accepts win/draw/loss but has no intrinsic uncertainty state and depends
  on chosen update factor/order. [Elo's original text](https://gwern.net/doc/statistics/order/comparison/1978-elo-theratingofchessplayerspastandpresent.pdf)
- Glicko-2 tracks rating, rating deviation and volatility; it batches rating
  periods, handles draws and increases uncertainty with inactivity. Glickman
  publishes the algorithm and example. [Glicko-2 algorithm](https://glicko.net/glicko/glicko2.pdf),
  [Glickman rating resources](https://www.glicko.net/ratings.html)
- TrueSkill natively supports uncertainty, draws, teams and N-way outcomes but
  is more complex to implement/explain. [Microsoft TrueSkill paper](https://www.microsoft.com/en-us/research/publication/trueskilltm-a-bayesian-skill-rating-system-2/)
- Weng–Lin/OpenSkill-style models support multi-team ranked outcomes and are a
  credible future N-player option. [Weng–Lin paper](https://www.jmlr.org/papers/volume12/weng11a/weng11a.pdf),
  [OpenSkill model documentation](https://openskill.me/en/stable/api/openskill.models.weng_lin.plackett_luce.html)

### Recommendation

Use Glicko-2 for the first persistent Chess Raiders two-player ladder with
initial rating 1500, rating deviation 350 and volatility 0.06; publish rating
plus uncertainty and process fixed UTC ladder windows tuned to approximately ten
games per active participant. Season 1 Cup results do not enter the ladder. A
future explicitly rated edition may define its own named period. Late results
enter the next open window unless an audited correction rebuilds a new run.
Store canonical result order, parameters, tolerance and snapshot checksum.
Freeze whether each battle or two-battle
pairing is the rating observation. Cup standing never reads it. Keep a pure
algorithm adapter so a future real multiplayer/team journey may add OpenSkill
without rewriting Season 1 history.

## Prizes, sponsorship and legal/operations

**Fact.** Independent event organisers remain responsible for final rules,
result announcements and prize fulfilment; sponsor requirements should be fixed
before publishing. [Devpost organiser guidance](https://help.devpost.com/article/307-how-hackathons-on-devpost-work),
[Devpost sponsor guidance](https://help.devpost.com/article/189-incorporating-hackathon-sponsors)

**Fact.** Developer-event sponsorship is sold around product adoption,
awareness, feedback and developer engagement, not only logo exposure.
[MLH sponsorship](https://sponsor.mlh.com/)

**Recommendation.** Offer at most prize partner, developer-tool partner and
community/media partner. Do not sell naming rights unless contribution and
distribution justify it. Google, GitHub, ElevenLabs, Snowflake and Twilio are
examples visible in developer-event ecosystems, not evidence of interest.

Use this small prospect/outreach matrix instead of treating famous logos as a
pipeline:

| Prospect/path | Plausible value | Public contact path | Confidence / constraint |
|---|---|---|---|
| JetBrains Community Support | A small number of IDE/tool licences as winner or participant prizes | `community-support@jetbrains.com`; its official community report describes licences for programming contests and online events ([JetBrains](https://www.jetbrains.com/lp/annualreport-2022/)) | Medium: direct precedent and developer fit; no commitment, cash or guaranteed quantity. |
| Cloudflare for Startups | Reduce organiser Workers/R2/queue cost and support a credible “built on” story | Apply through the current [Cloudflare startup programme](https://www.cloudflare.com/startups/) | Medium if Sneat Co. qualifies; credits are organiser infrastructure, not transferable entrant prizes or event sponsorship. |
| DigitalOcean Startups | Alternative organiser compute/storage credits if its platform is selected | Apply through [DigitalOcean Startups](https://www.digitalocean.com/startups) or its published startup contact | Low–medium: amount varies and credits are non-transferable; do not change architecture merely to obtain them. |
| MLH/Devpost ecosystem introduction | Warm introductions or review of a developer-marketing package | Use [MLH sponsorship](https://sponsor.mlh.com/) or [Devpost sponsor guidance](https://help.devpost.com/article/189-incorporating-hackathon-sponsors) only after cohort/date/page evidence exists | Low for a greenfield first event; likely more useful after Season 1 proof. |
| Existing founder/dev-community relationships | Credits, licences, commentary or distribution aligned to actual usage | One-to-one warm outreach with the one-page cohort/audience/value brief | Highest practical path, but names remain private until a contribution is confirmed. |

Do not cold-pitch naming rights. Ask first for in-kind developer value or
infrastructure relief, give no participant data, and publish a sponsor only
after contribution, placement and fulfilment terms are signed. Revisit larger
GitHub/AI/cloud brands after the event has eligible-cohort, repository, replay
and return metrics.

**Founder decision (2026-08-11).** Target a €250 guarantee: €125 first, €75
second and €50 third. This retains roughly half of the private approximate €500
ceiling for operations or a later evidence-based decision. Confirmed sponsor
value may increase the table or add separately labelled developer-tool prizes;
organiser infrastructure credits are not entrant prize value. Until funding
and the legal/operations gate pass, say prizes are being finalised. Freeze
allocation before registration, combine/split divisible occupied-position
prizes for ties and prepublish policy for indivisible goods.

**Legal/operations checklist (not legal advice).** Petamatic Limited, Ireland,
is the legal and operations owner for the first event. Before registration, it
obtains review for organiser/rules contract, free entry/no purchase, age/country,
sanctions/export, exact UTC dates, source/IP/disclosure, judging/ties/appeal,
prize value/count/timing, winner tax wording, privacy/controller/retention,
sponsor role and governing law. EU consumer rules prohibit misleading prize
claims; Irish Revenue notes prizes may be taxable in some circumstances, but
winner treatment varies by jurisdiction.
[EU unfair commercial practices](https://europa.eu/youreurope/citizens/consumers/unfair-treatment/unfair-commercial-practices/index_en.htm),
[Irish Revenue prize guidance](https://www.revenue.ie/en/personal-tax-credits-reliefs-and-exemptions/income-and-employment/artists-exemption/grants-awards-or-prizes.aspx)

## Public UX and visual direction

### Functional information architecture

- `/cups`: both Cups, real current edition/status and deliberate cross-linking.
- Creators Cup Season 1: dedicated canonical
  `/cups/creators-cup/season-1` route only; do not create or redirect
  `/cups/competitors-cup/season-1`.
- Bots Cup Season 1: explanation, registration/submit, entrant cards/count,
  source/runtime/state/disclosure, schedule/lifecycle status/result/immediate
  replay, Cup standing,
  separate ladder rating, deadline, prizes/sponsors/history and badges/sharing.
- Chess: Bot Lab, My Bots, bot/version pages and `Submit to Competios` handoff.

### Visual selection gate

No visual direction is selected. An earlier exploration used the labels
“Tournament Ledger”, “Open Source Workshop” and “Broadcast Arena”; those labels
are superseded and have no approval or normative force. Before UI implementation,
prepare actual desktop and mobile mockups for empty, registration, live, failed
and final states. The founder selects the reference screenshots at a dedicated
gate. The selected work is then tested for keyboard order, screen-reader labels,
contrast/focus, reduced motion, no-JavaScript use, table overflow and layout
shift. Do not invent dates, prizes, sponsors, entrants or replay links to make
a mockup feel complete.

Highest-value Creators Cup integration: curated match commentary, linked
bot/developer stories and one shared final/exhibition only if live/replay and
schedule are real. Other editorial ideas remain content, not schema.

## Proposed Season 1 KPI measurements

Primary operating thresholds:

1. **Cohort:** at least 12 eligible disclosed bots at close; eight is the
   go/no-go floor.
2. **Template conversion:** at least 30% of connected template-marked
   repositories become eligible submissions by close; also report median days.
3. **Browser adoption:** at least 80% of eligible entrants ran one local paired
   test before submission.
4. **Automatic completion:** at least 98% of official battles receive an
   acknowledgement without manual adjudication inside the run window.
5. **Operator cost:** the included categories and any threshold remain open;
   it is not an entry charge, public fee or prize deduction.
6. **Return:** at least 25% of eligible developers start a next-edition entry,
   or opt into the follow-up ladder if it is available, within 90 days.

Freeze metric owners, event definitions and denominators before registration.
Proposed measurements and any internal operating thresholds are not public
promises or entrant terms.

Secondary: public source repositories, replay views, source/result shares,
creator referral/coverage, sponsor conversations and GitHub stars/forks. These
diagnose the acquisition loop but must not replace participant quality/return.

## MVP and follow-up boundary

### MVP

- one complete Chess Raiders developer/spectator/organiser journey;
- generic provider and bilateral token conformance with a second fake provider;
- read-only GitHub integration, version freeze and source disclosure;
- controlled Starlark-only official execution, stateless/battle-stateful;
- complete two-sided round robin, standing and Glicko-2 ladder separation;
- functional/polished Cup and Bot surfaces, immediate terminal replay/provenance;
- configured prize/sponsor facts and manual fulfilment; and
- greenfield full cutover with no migrations or compatibility paths.

### Follow-up Ideas

- real Bidding Tic-Tac-Toe provider;
- [continuous provider rating ladders](../ideas/continuous-provider-rating-ladders.md)
  with activation, bounded matchmaking and measured budgets;
- self-hosted Chess Raiders bot HTTP protocol v1;
- JavaScript/additional runtimes;
- signed hosted-build attestations, full reproducibility and integrity analysis;
- cross-battle state categories;
- sponsor marketplace/payment automation; and
- advanced broadcast/content tooling.

## Open Questions

None here. Every decision is recorded beside product context in the owning
Feature's `## Open Questions` section.
