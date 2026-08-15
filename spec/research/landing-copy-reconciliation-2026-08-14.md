# Landing copy reconciliation — design vs. shipped product (2026-08-14)

> **Historical pricing note (2026-08-15):** the monthly-active-participant
> pricing rows in this evidence snapshot and the later same-day per-event
> assisted-price experiment were superseded by the founder's recurring Venue
> subscription amendment in
> [`landing-pages-and-copy`](../features/landing-pages-and-copy/README.md) and
> [`pricing-and-packaging`](../../docs/strategy/pricing-and-packaging.md).
> Other claim classifications remain the evidence baseline; this historical
> record is not rewritten to imply the later decision existed on 2026-08-14.

This resolves `landing-design-2026-08-13.md` §9 Open Question 2: the door
pages and homepage bands describe flows written from the domain model before
PR #39 (`f6bfffc`, task-6 of `spec/plans/offline-tournaments-outreach-mvp.md`)
landed the actual offline organiser API. This document classifies every
substantive claim in the three approved mockups
(`spec/research/landing-visual-gate/{home,seasons,pricing}.html`) against what
the shipped code and merged plans actually do today, and proposes replacement
copy for anything that isn't true yet.

It does not edit the design document or the mockups — those stay as the
founder-approved reference states. It is an input the eventual SpecScore
Feature/Plan for the landing site must reconcile before door-page copy is
written.

## Summary

**Most of the domain-model flow language is not built.** What shipped
(PR #39 plus its dependents, #34–#38, #40) is a real, tested, production
offline-tournament loop — but it is an **organiser-only, API-only** loop with
**no self-service creation and no participant-facing UI at all**. Every door's
first verb ("create", "Start a competition", "set up your first competition
in about four minutes") describes a flow that does not exist: there is no
`CreateCompetition` route anywhere in `backend/api4competios/api.go` or
`backend/api4competiosapp/`; competitions are admin-bootstrapped
(confirmed explicitly in PR #39's own description and in
`docs/runbooks/offline-tournament-pilot.md` §1, "A competition must already
exist (pre-configured by an admin bootstrap)"). The five protected routes
PR #39 shipped (enroll, request-schedule, confirm-schedule, result,
adjudicate) are raw authenticated HTTP calls with `Idempotency-Key` headers —
there is no web form, button, or admin page to drive them; the runbook is
written for `curl`.

Counts across every table in this document (37 claims classified total):

| Verdict | Count |
|---|---|
| shipped | 5 |
| partial | 12 |
| not built | 15 |
| unverified | 5 |

**The single most serious `not built` claim** is the hero/closing-CTA promise
itself — *"Start a competition"* / *"Your next competition starts in about
four minutes"* — because it is the first thing every reader sees and act on,
and clicking it today has nowhere honest to go: no self-service create flow
exists in any surface (backend API, `web/` Worker, or elsewhere). Everything
downstream of that promise (add players, invite by link, integrate your game)
inherits the same gap.

Second most serious: the `/seasons/` door and "A season" band describe a
**season/league domain that does not exist in the code**. There is no
`Season` entity, no promotion/relegation ("how many go up"), no home-and-away
fixture variant, and — critically — **no playoff transition**: the shipped
`FormatKind` values are `fixed-knockout`, `bye-capable-knockout-v1`,
`preferans-9`, and `round-robin` only (`backend/competios/types.go:53-65`),
each a single self-contained format. A round-robin group cannot hand off into
a knockout playoff stage today. `/seasons/` is Competios's flagship
positioning claim (design doc §5: *"the page where stages, progression and
qualification get named"*) and it is the door furthest from what shipped.

Third: the **proof block is not honestly "running now."** Home's Proof
section shows a green "Running now" chip and claims CRCC's "enrolment,
qualification and adjudication all handled here" as an accomplished fact. The
CRCC series plan (`spec/plans/crcc-tournament-series-mvp.md`) has zero tasks
at `complete` (all `in_progress` or `planning`), and the CRCC config itself
(`spec/research/crcc-content-draft-2026-08-13.md`) is still an unapproved
draft as of this document's date. There is no evidence CRCC Season 1 has
actually opened applications.

## Evidence baseline

- `git log --oneline -40` in this worktree, and `gh pr view/diff` for #34–#40.
- PR #39 (`f6bfffc`, merged 2026-08-13T15:39:57Z): `backend/api4competios/api.go`,
  `backend/api4competiosapp/application.go`,
  `backend/api4competiosapp/organiser_operations.go`,
  `backend/competios/validation.go`, `backend/production/factory.go`,
  `docs/runbooks/offline-tournament-pilot.md`.
- PR #34 (`5545c1d`) round-robin format + knockout reuse (task-2).
- PR #35 (`d20755b`) organiser result entry + standings (task-3).
- PR #36–#38 (`a536491`, `9eda46d`, `5ba483c`) the public tournament page
  (task-4): `web/src/views/competition-{fixtures,standings,entrants,champion}.ts`.
- PR #40 (`d8933fc`) CI auto-deploy of the `competios.com` Worker (task-5,
  `in_progress` per the plan — smoke test not yet landed).
- `spec/plans/offline-tournaments-outreach-mvp.md` — task statuses read
  directly from the file (tasks 1–4, 6 `complete`; task-5 `in_progress`;
  tasks 7–8 `planning`).
- `spec/plans/automated-competitions-mvp.md` — 0 of 16 tasks `complete`.
- `spec/plans/chess-raiders-bots-cup-platform.md` — 1 of 10 tasks `complete`
  (task-2, the external execution *contract* only, not an implementation).
- `spec/plans/crcc-tournament-series-mvp.md` — 0 of 10 tasks `complete`.
- Code searches (`grep -rn`) for `CreateCompetition`, `leaderboard`, `embed`,
  `widget`, `Season`, `playoff`, `promotion`, `weekly`, `invite`,
  `self-enroll` across `backend/` and `web/` — results cited inline below.

---

## Home — Hero

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Run the competition. We'll run the bracket." (hero promise) | partial | Bracket progression and standings math *are* real and organiser-driven (`backend/competios/organiser_result.go:14-69`, `docs/runbooks/offline-tournament-pilot.md` §6-8) — but only after an admin has bootstrapped the competition and only via raw API calls. The organiser does not yet "run" the whole thing unassisted. | Keep the promise — it is directionally true and founder-approved — but the sub-line must not promise self-service (see next row). |
| "Start a competition" (primary CTA, `home.html:397`) / "Set up your first competition in about four minutes" (closing CTA, `home.html:714`) | **not built** | No `CreateCompetition` (or equivalent) method exists in `backend/api4competios/api.go`'s `Application` interface or in `backend/api4competiosapp/`. PR #39's own description: *"Known limitation... no organiser create-competition route — the competition is admin-bootstrapped."* `docs/runbooks/offline-tournament-pilot.md` §1: *"A competition must already exist (pre-configured by an admin bootstrap)."* | "Talk to us and we'll set up your first competition with you." / "Pilot slots open now — we configure it, you run it." (True today: founder-assisted onboarding per the offline-tournaments plan's Task 6 note, "a founder-assisted flow... is acceptable for pilot #1.") |
| "See a live one →" to `/competitions/` | partial | `/competitions/<slug>` renders live in `web/src/worker.ts:512-520`, but whether a real competition is public and populated today is unverified — see Proof block below. | Keep, but point it at a specific slug the team has verified is populated, not a generic catalogue that may be empty. |
| Bracket visual: "one match live, one just decided with a gold advance mark, one recorded bye" | shipped (as a rendering capability) | `web/src/views/competition-fixtures.ts:27-44` renders per-fixture status (including `"bye"` → "Explicit bye" at line 29) and a winner marker; `backend/competios/formats.go` (`buildByeCapableKnockoutStages`) generates honest byes. | No change — this is a real rendering capability, independent of whether self-service creation exists. |
| "Free until 1,000 people a month are competing. No card." | unverified | No billing/metering code exists anywhere in `backend/` or `web/` (`grep -rln "stripe\|billing\|monthly active\|MonthlyActive"` returned no matches). The claim happens to be *safe* (nothing charges anyone because nothing meters anyone), but it is a pricing policy stated as fact with zero enforcement or measurement behind it. Searched: `backend/`, `web/`, both `.go` and `.ts`. | Keep as a stated policy — it's a founder pricing decision (design doc §8), not a product claim — but do not imply a working meter exists yet. |

## Home — four narrative bands

### Band: "One night" (`home.html:537-539`)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Set the format, let people in, and let the sheet keep score." | partial | "Let the sheet keep score" is real: `backend/competios/organiser_result.go` + round-robin/knockout standings math ship and are tested (`d20755b`). "Let people in" (self-enroll) does not: enrollment is organiser-only (`EnrollOrganiserEntry`, `backend/api4competios/api.go:328-332`) — there is no participant self-enrollment route. "Set the format" (choosing knockout vs. round-robin) is admin-bootstrap only, not organiser-facing. | "Tell us who's playing, we set the bracket, and the sheet keeps score from there." |

### Band: "A season" (`home.html:511-512`, `555-557`)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Fixtures generate themselves, the table moves every week, playoffs qualify without a spreadsheet." | **not built** | No `Season` type, no "weekly" cadence concept, and no playoff-transition format exist. `grep -rn "playoff\|Playoff" backend/ web/` returns zero hits. `FormatKind` is limited to `fixed-knockout`, `bye-capable-knockout-v1`, `preferans-9`, `round-robin` (`backend/competios/types.go:53-65`) — no format hands off into another. | "Round-robin standings recalculate themselves as results come in — one league, one table, no spreadsheet." (Drop "playoffs qualify" and "every week" entirely; they describe a domain that isn't there.) |
| "Stages, fixtures, standings that carry, qualification between rounds." | partial | `Stage`/`Contest` are real domain types (`backend/competios/formats.go:5-266`) and standings do compute (round-robin points, `web/src/views/competition-standings.ts:30-95`), but "stage" here means a bracket round-group, not a season-spanning stage with cross-edition carry-over, and there is no qualification hand-off between a round-robin group stage and a follow-on knockout. | "Fixtures, live standings, and a table that's provably right — inside one competition." |

### Band: "Online" (`home.html:518-519`, `593-595`)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Invite by link" | **not built** | No invite-link/self-enroll mechanism for participants exists. `grep -rn "invite\|Invite" backend/competios/*.go` finds only `managedEntryActionInvite` — the *creator programme* application-review flow for CRCC — not a participant scheduling invite. Offline-tournament entrants are added one at a time by the organiser via `EnrollOrganiserEntry` (`backend/api4competios/api.go:889-905`). | "The organiser adds every player by name — no self-serve sign-up yet." |
| "Everyone's in a different time zone. The bracket doesn't care." / "Schedule around people instead of chasing them." | partial | Match times are stored as RFC3339 and organiser-set (`RequestMatchScheduleCommand`/`ConfirmMatchScheduleCommand`, `backend/api4competios/api.go:1244-1260`), so the data model is timezone-correct. But the public page renders times with `new Intl.DateTimeFormat("en", {...})` with **no explicit `timeZone` option** (`web/src/views/competition-fixtures.ts:17-20`) — every visitor sees the same server-default time, not their own local time. There is no per-viewer timezone conversion. | "Match times are set once and shown the same to everyone — bring your own converter for now." (Or fix the rendering gap before shipping this line; see Open Questions.) |
| "Results land as matches are played, and the bracket advances the moment the last one does." | partial | Bracket progression on result entry is real and tested (`backend/competios/organiser_result.go:184`, "For a 1-round knockout this also completes the competition" per the runbook §6) — but "as matches are played" implies live/automatic capture; in fact the organiser must manually POST the result via authenticated API call after the match ends. There is no live score feed. | "Enter the result and the bracket advances itself — no re-typing standings by hand." |

### Band: "Inside your game" (`home.html:525-526`, `611-613`)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Tournaments and leaderboards for your own game or app, through one integration. Your players never leave it." | **not built** | No leaderboard, embed, widget, or game-SDK code exists (`grep -rli "leaderboard\|embed\|widget\|game-sdk\|integrate" backend web` returns only an unrelated `draft_command_results.go` hit and the test file). `spec/plans/automated-competitions-mvp.md` — the plan that would deliver provider-executed, game-driven contests — has 0 of 16 tasks `complete`. | "We're building the one-integration path for game studios now — talk to us if you want in early." |
| "Report a result. That's the integration." | **not built** | Same evidence as above; no provider-facing result-report endpoint ships today (the only result-entry route is `RecordOrganiserResult`, organiser-authenticated, not a game-server callback). `spec/plans/chess-raiders-bots-cup-platform.md` shows only the *contract* (task-2) accepted, not an implementation — 1 of 10 tasks complete. | Drop this line; nothing to point to yet. |

## Door: `/one-night/` — claimed flow "create → add players → pair round 1 → results roll in → winner by closing time" (design doc §7)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| create | **not built** | Same as hero CTA above — no self-service creation route. | "We set up the bracket with you before the night starts." |
| add players | partial | `EnrollOrganiserEntry` exists and works (`backend/api4competios/api.go:889-905`, tested in `backend/api4competiosapp/offline_application_test.go`), but it's an authenticated API call per player, not a UI — the organiser (or the founder, per PR #39's pilot note) types each name in via `curl` per the runbook. | "Give us the names — we (or you, via the API) add every player before round one." |
| pair round 1 | shipped | Knockout bracket generation reuses `FixedKnockout`/`ByeCapableKnockoutV1` (`spec/plans/offline-tournaments-outreach-mvp.md` task-2, evidence `5545c1d`); byes are recorded honestly, not invented. | No change. |
| results roll in | partial | `RecordOrganiserResult` is real and immutable-with-adjudication (`backend/competios/organiser_result.go`), but each result is a manual, authenticated API call — nothing "rolls in" automatically. | "Type the result in, the standings update instantly." |
| winner by closing time | shipped | A 1-round knockout completes and exposes a champion on the public page the moment the final result posts (`docs/runbooks/offline-tournament-pilot.md` §6, "For a 1-round knockout this also completes the competition"; `web/src/views/competition-champion.ts:11-13`). | No change. |

## Door: `/seasons/` — claimed flow "set the season → fixtures generate → weekly results → table moves → playoffs qualify" (design doc §7; full mockup `seasons.html`)

| Claim (from `seasons.html`) | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Teams, rounds, home and away, points for a win, how ties break and how many go up." (`seasons.html:234`) | **not built** | No home-and-away fixture variant and no promotion/relegation concept ("how many go up") exist anywhere in `backend/competios/`. Round-robin is the single complete round, not home-and-away double round-robin. | "Set the entrant list and the points rule — round-robin, single round, tie-break by head-to-head then wins." |
| "Fixtures generate: the whole calendar at once, byes recorded honestly rather than invented, dates you can move." (`seasons.html:238-239`) | partial | Byes are honestly recorded (shipped, see `/one-night/` row above), and the domain generates the whole fixture set at lock time (`backend/competios/formats.go`). But "dates you can move" implies organiser-driven fixture rescheduling after generation — `ConfirmMatchScheduleCommand` lets the organiser set/change one contest's `startsAt` (`backend/api4competios/api.go:1252-1260`), which does support rescheduling a single fixture, but there is no season-wide calendar or bulk reschedule tooling. | "The whole round-robin generates at once with honest byes. Move a single match's time whenever you need to." |
| "Enter a score from the touchline. Standings, goal difference and form recalculate themselves." (`seasons.html:243-244`) | partial | Standings recalculate on result entry (shipped: `web/src/views/competition-standings.ts:30-95`, points/wins/draws/losses/head-to-head tie-break). "Goal difference" and "form" (a streak indicator) are not fields anywhere in `PublicStandingRow` or the standings math — only points, played, wins, draws, losses. | "Enter a score and the points table recalculates itself — wins, draws, losses and points, tie-broken head-to-head." |
| "When the maths decides it, the qualification is recorded — with the evidence that produced it." (`seasons.html:248-249`) | **not built** | No playoff-qualification transition exists (see Home/"A season" band above; `FormatKind` has no round-robin→knockout handoff). There is a generic `QualificationCommand`/`QualificationAuthorizer` in the codebase (`6d184a8`), but it belongs to the CRCC creator-programme qualification path, not a season's round-robin-to-playoff cutline. | Drop this claim from `/seasons/` until a playoff format ships; it is the design's single most domain-accurate promise and the single furthest from shipped code. |
| "Postpone one and the table accounts for it instead of quietly going wrong." (`seasons.html:280`) | unverified | Rescheduling a single contest is possible (see above), but no test or code path was found that recomputes standings correctness specifically around a postponed/rescheduled fixture as opposed to an on-time one — standings are computed from `completed` fixtures regardless of `scheduledAt`, so this likely already holds by construction, but it was not directly exercised in any test I found. Searched: `backend/competios/*_test.go`, `web/test/worker.test.ts`. | State it more narrowly: "Reschedule a match without breaking the table — completed results are what count, not the calendar." |
| "Standings, fixtures and results on a link anyone can open — no account, no app, no login wall." (`seasons.html:308-309`) | shipped | `GET /v1/public/competitions/{slug}` requires no auth (`docs/runbooks/offline-tournament-pilot.md` §8, "No auth required"); `web/src/worker.ts:512-520` serves `/competitions/<slug>` publicly. | No change. |

## Door: `/online/` — claimed flow "schedule across time zones → invite by link → results captured as played → bracket advances itself" (design doc §7)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| schedule across time zones | partial | See Home/"Online" band above — data is timezone-correct (RFC3339), display is not (no viewer-local rendering). | "Set one match time — everyone sees the same clock for now." |
| invite by link | **not built** | See Home/"Online" band above — no invite mechanism; organiser adds every entrant by hand via API. | "The organiser enters every player — public sign-up links are on the roadmap." |
| results captured as played | partial | Organiser enters results after the fact; nothing captures results automatically from gameplay. See `/one-night/` "results roll in" row. | "The organiser records each result right after it's played." |
| bracket advances itself | shipped | Confirmed: knockout progression on result entry is real (`backend/competios/organiser_result.go`, task-3 evidence `d20755b`). | No change — this specific sub-claim is true. |

## Door: `/for-games/` — claimed flow "integrate → players compete in your game → leaderboard and tournaments run themselves" (design doc §7)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| integrate (one integration) | **not built** | No public integration surface, SDK, or docs exist; the design doc itself lists docs/integrations-gallery as "deliberately not built" (§7). The generic execution *contract* is accepted (`chess-raiders-bots-cup-platform.md` task-2, complete) but that is a Competios↔Chess-Raiders-specific milestone, not a self-serve studio integration path. | "We're building this with one studio first (Chess Raiders). If that's you, talk to us." |
| players compete in your game | **not built** | `spec/plans/automated-competitions-mvp.md`: 0 of 16 tasks complete. No provider-executed contest has run in production per any plan evidence found. | Drop until the automated-competitions plan lands its first task. |
| leaderboard and tournaments run themselves | **not built** | No leaderboard code anywhere (`grep -rli leaderboard backend web` — no matches outside an unrelated filename hit and a test file). Tournament auto-run (bracket advance) is real for the *organiser-entered* path only, not for a provider-executed/bot path. | Drop; nothing to point to. |
| pricing tiers shown on this page (design doc §7, "`/for-games/` also carries the pricing tiers, because that is the reader who pays") | unverified (policy, not code) | Pricing tiers are a founder decision (design doc §8), not implemented billing — see Home/Hero pricing row. This is fine to publish as a stated price list; it is not a "the meter works" claim. | Keep, but do not pair it with "integrate" claims that aren't built yet — a pricing page next to a non-existent product is the worst combination. |

## Home — Proof block (CRCC)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Running now" live-status chip (`home.html:643`) | **not built** | `spec/plans/crcc-tournament-series-mvp.md`: 0 of 10 tasks `complete` (all `in_progress`/`planning`). `spec/research/crcc-content-draft-2026-08-13.md` is an unapproved config draft as of this document's date — the series authority, edition policy, and public presentation config it defines have not been confirmed as wired. No evidence CRCC Season 1 has opened applications. | Drop the "Running now" chip and the present-tense claim until the series plan has at least its discovery/route tasks (task-1, task-2) at `complete`. |
| "Creators apply with their channel. Their communities battle to decide who stands beside them. The qualified pairs meet in a knockout bracket — enrolment, qualification and adjudication all handled here." (`home.html:647`) | **not built** | Same plan-status evidence. The application-review flow itself has real code (`web/src/worker.ts:314`, the creator-application form; `6d184a8` qualification authorizer ports), but end-to-end — apply → community battle → qualify → knockout — has not been demonstrated running to completion per any plan evidence. | "We're building the Chess Raiders Creators Cup live, in the open — here's the application form." (link to the real, working application form at `/series/crcc/apply`, which does exist per `web/src/worker.ts:489-497` and the earlier `0cfab6d` CRCC launch commit). |

## Home — Pricing teaser and `/pricing/`

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Free until a thousand people a month are competing." / four-tier price table | unverified (policy) | See Hero row — no metering/billing code exists to enforce or measure this. It is a stated founder policy (design doc §8), truthful as a promise since nothing currently charges anyone, but there is no working meter behind the number. | Keep as a stated pricing policy; do not imply usage is currently tracked or enforced. |
| "What happens if we go over? Nothing breaks... we ask you to move up a tier." (`pricing.html:305-306`) | unverified | Same — no code path exists that could detect "going over" a tier, so this can't yet be exercised, positively or negatively. Searched `backend/`, `web/` for billing/metering — no matches. | Keep, flagged internally as a promise to build the enforcement path before it's tested by a real customer crossing 1,000. |

## Home — Closing CTA (`home.html:713-714`)

| Claim | Verdict | Evidence | Replacement copy |
|---|---|---|---|
| "Your next competition starts in about four minutes." | **not built** | Same as hero CTA — no self-service creation flow exists; per PR #39, competitions are admin-bootstrapped and the organiser flow needs a human (founder or admin) to provision the competition first. | "Tell us about your competition and we'll have it live within the week." (True today: the offline-tournaments plan's actual cadence is founder-assisted pilot onboarding, not instant self-service.) |

## What the shipped flow does that the design never mentioned

- **Immutable results with an explicit adjudication path** (void / replay /
  forfeit) is a real, tested feature (`backend/competios/validation.go:41-49`,
  the `AdjudicateContest` route in `backend/api4competios/api.go:995-1013`,
  `adjudicateContestBody`) — a correction mechanism for a no-show or a
  scoring mistake that never appears anywhere in the mockups or design doc.
  This is a genuinely reassuring, organiser-facing feature ("mistakes are
  fixable, not fatal") that deserves a line on `/one-night/` or `/seasons/`.
- **Idempotency-Key-based safe retry** on every offline mutation route
  (`backend/api4competios/api.go:889-1013`, the `Idempotency-Replayed` response
  header) — invisible to a marketing reader, but it is the reason a flaky
  phone connection at a pub table doesn't double-record a result. Not a copy
  claim per se, but worth a footnote in `/one-night/`'s "why trust this"
  section once the design gets one.
- **Optimistic-concurrency version fencing** (`expectedVersion` on every
  mutation) prevents two organisers/co-organisers from silently clobbering
  each other's edits — again invisible but real, and relevant to `/seasons/`
  where the design explicitly worries about "state drifts the moment two
  people edit it" (`seasons.html:261`) without knowing the shipped code
  already defends against exactly that.

## Open Questions

1. **Should `/seasons/` ship at all in this reconciliation pass, or wait for
   a real season/playoff format?** The claim gap here is the widest of any
   door — home-and-away, promotion, and playoff-qualification are all
   unbuilt. A thinner `/seasons/` describing only round-robin standings may
   undersell the design's strongest positioning bet (design doc §5: "duration
   is where Competios is strongest"). Owner: founder — a scope call, not a
   copy call.
2. **Is the CRCC proof block meant to go live before or alongside the
   landing site?** If CRCC Season 1's own plan reaches `complete` on its
   discovery/route tasks before the landing site ships, the Proof block's
   original copy may become true on its own timeline — worth sequencing
   rather than rewriting twice.
3. **Does "schedule across time zones" get fixed in code (viewer-local time
   rendering) before or instead of being softened in copy?** This is a small,
   well-scoped fix (`Intl.DateTimeFormat` with an explicit `timeZone`, likely
   sourced from the visitor's browser on the client or a `?tz=` param) that
   would make the `/online/` door's headline claim true rather than requiring
   replacement copy. Owner: whoever picks up `/online/` implementation.
4. **What is the actual cadence for "founder-assisted" onboarding** referenced
   in this document's replacement copy for the create-competition claims? The
   offline-tournaments plan says pilot #1 is founder-assisted but does not
   commit to a turnaround time; the replacement copy above guesses "within
   the week" and should be confirmed or corrected by whoever owns the GTM
   engagement before publishing.
5. **Should the "not built" `/for-games/` claims be replaced with real copy
   at all, or should the whole door be held back** until
   `automated-competitions-mvp` lands its first task? Publishing a page with
   this many "not built" replacements risks reading as thin regardless of how
   honest the copy is.
