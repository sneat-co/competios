# Research: PlayHex tournaments — analysis for a pluggable tournament capability

**Date:** 2026-08-12

**Scope:** PlayHex open-source tournament system (formats, creation form,
lifecycle, pairing, standings, UX), generic-vs-game-specific classification,
gap analysis for an embeddable any-game tournament widget, and online/offline
event requirements. Feeds the
[embeddable tournaments widget Idea](../ideas/embeddable-tournaments-widget.md).

---


## Method and evidence base

`https://playhex.org/tournaments` and `https://playhex.org/tournaments/create` are a client-rendered Vue SPA with no server-side rendering: both `WebFetch` and a real browser session (`Claude_Browser`, JS execution enabled) returned only the loading shell (`"Loading…"`), never the hydrated page, across multiple attempts. No sign-in, account creation, or form submission was attempted anywhere, per instructions.

Per the fallback method, the analysis below is built from PlayHex's own open-source repository, **`github.com/playhex/playhex`** (cloned locally, MIT-licensed Vue + Node/TypeORM app). This is treated as authoritative for structure and mechanics: entity/model files, the `TournamentController`/`TournamentBanController` HTTP APIs, the `AppTournamentForm.vue` creation-form template, the tournament-lifecycle state machine in `ActiveTournament.ts`, and — critically for exact UI copy — the Cypress end-to-end test (`cypress/e2e/tournaments.cy.ts`, which asserts literal rendered strings like `"Check-in now to play this tournament!"`) and the English locale file (`src/shared/app/i18n/locales/en.json`). A hand-drawn lifecycle diagram at `docs/tournament-states.excalidraw.png` was read directly and corroborates the state machine derived from code. All file paths below are relative to the cloned repo root (locally at `/private/tmp/claude-501/-Users-alex-projects/e3221b82-7f7e-4198-9aab-d33211d82048/scratchpad/playhex/`).

Anything not directly backed by source, literal string, or the diagram is marked **unverified**.

---

## 1. What PlayHex offers

### Formats
Four formats are live: **single-elimination, double-elimination, swiss, round-robin** (`src/shared/app/tournamentUtils.ts:7-14`, `availableStage1Formats`). Two more (`stepladder`, `double-round-robin`) exist as commented-out array entries and already have translated labels in the locale file, i.e. roadmapped but not shipped. The schema also models a second tournament stage (`Tournament.stage2Format`), but its value list is empty and the field carries the comment *"Unused feature for now. The plan was to support 2-stages tournaments."* (`src/shared/app/models/Tournament.ts:136-145`) — multi-stage tournaments are designed-for but not implemented.

### Creation-form field inventory
From `src/client/vue/tournaments/components/AppTournamentForm.vue`, rendered by `PageCreateTournament.vue` (route `/tournaments/create`):

| Field | Type / control | Default | Notes |
|---|---|---|---|
| Tournament name | text | — | drives auto-slug |
| Tournament url name (slug) | text, hidden behind "change it" link | derived from name | editing breaks old links; app warns explicitly |
| Tournament format | 4-way illustrated radio | single-elimination | |
| Consolation | checkbox (single-elim only) | true | adds 3rd-place match |
| Rounds | integer, optional (swiss only) | empty = auto (`ceil(log2(participants))`) | |
| Start date | `datetime-local` + read-only UTC echo | — | |
| Check-in Opens | duration-before-start input | 900s (15 min) | |
| Start automatically | 3-way radio: Yes / Delay / Never, each with help text | Yes (delay=0) | Delay sub-field default 30s |
| Require account | checkbox | false | disallows guest participants |
| Board size | integer, bounded | 11 | `RANKED_BOARDSIZE_MIN/MAX` |
| Time control | sub-component, Fischer or Byo-yomi family | "normal" cadence | |
| Ranked | checkbox | true | feeds Glicko-2 rating |
| Allow exploration | checkbox | false | enables analysis/conditional moves/Hexworld link in games |
| Description | markdown textarea | empty | |
| Players seeding | 3-way radio: Rating / Rating with partial randomness / Random | Rating with partial randomness | |
| Tournament admins | — | — | **not on the create form**; explicit copy: *"You will be able to add admins after tournament is created, on Manage tournament page"* |

### Core entities
`Tournament`, `TournamentParticipant`, `TournamentMatch`, `TournamentSubscription`, `TournamentAdmin`, `TournamentBannedPlayer`, `TournamentHistory`, `TournamentListItemDto` (all under `src/shared/app/models/`).

### Lifecycle states
`Tournament.state: 'created' | 'running' | 'ended' | 'canceled'` (`Tournament.ts:22-49`), confirmed by `docs/tournament-states.excalidraw.png`: `created →(host starts / auto-start)→ running →(engine reports finished)→ ended`; `created` or `running` →(admin) → `canceled` (terminal, explicitly *not* shown in the "ended tournaments" archive). The diagram also notes the running engine state is **in-memory**, with the DB copy "probably outdated" until the next save — a real operational caveat.

`TournamentMatch.state: 'waiting' | 'playing' | 'done'` is a separate, per-match state machine (`TournamentMatch.ts:34-53`) that can regress (a `playing` match whose underlying game gets canceled is recreated and stays `playing`).

Enrolment sub-states live on `TournamentSubscription` (`subscribedAt`, `checkedIn`), not on `Tournament` itself.

### Pairing / scheduling mechanics
Pairing is delegated behind an interface, `TournamentEngineInterface` (`src/server/tournaments/organizers/TournamentEngineInterface.ts`), with one implementation, `SlashinftyTournamentOrganizer`, wrapping the third-party npm package `tournament-organizer` (`package.json:99`, pinned `^3.9.1`; README flags it as fragile: *"tournament-organizer <4: needs many api rewrite and test everything"*, `README.md:232`).

`ActiveTournament.iterateTournament()` (`src/server/tournaments/ActiveTournament.ts:364-423`) is the workflow tick: mark finished games as `done` → report winners to the engine → ask the engine for newly-available matches → start any match whose two players are known and passes `checkBeforeStart()` → recompute standings → check `isFinished()`. Byes are explicit `TournamentMatch.bye=true` rows with no game created. `winnerPath`/`loserPath` encode bracket progression (double-elim), and are `null` for swiss/round-robin. A round-robin-specific guard (`checkBeforeStartRoundRobinLiveTournamentMatch`) prevents a player being double-booked into two simultaneous live matches (correspondence tournaments are exempt, since players there can hold many games at once).

### Standings and tie-breaks
Score/tiebreak are engine-computed for swiss/round-robin: `score` = match points (usually wins), `tiebreak` = median Buchholz, taken straight from the `tournament-organizer` library's `standings()` call (`SlashinftyTournamentOrganizer.ts:548-607`). Double-elimination ranking is instead computed by hand in `rankParticipantsDoubleElimination` (`tournamentUtils.ts:270-357`) because the library's raw win-count is skewed by byes. Single-elimination gets a manual score bump so 1st/2nd/3rd/4th are always well-defined even mid-tournament. Ties share a rank (`sortAndRankParticipants`, `tournamentUtils.ts:195-220`).

### Player journey
Discover (list page, three buckets: Playing / Upcoming / Past) → subscribe (*"I am interested!"*) → optional push-notification opt-in for check-in opening → check-in once the window is open (*"Check-in now to play this tournament!"* → *"Your participation is confirmed!"*) → auto/delayed/manual start → matches auto-created and auto-started as the bracket advances → play or spectate → standings/podium at the end. If `accountRequired` is set and the visitor is a guest, a warning blocks check-in (*"This tournament requires an account… guests are disallowed"*).

### Spectator experience
List-page "Playing" cards show a live match count next to a red dot icon and participant count (`PageTournaments.vue:104-147`, unverified visually but present in template + copy). A running tournament's page shows a live bracket (`AppTournamentBracket.vue`), a format-specific standings table (`AppTournamentStandings.vue` dispatches to per-format sub-components), a tournament-scoped chat channel (`AppChannel :channels="'tournament-' + slug"`), and a history-log feed. No login is required to spectate.

### Ratings interaction
`ranked` is a per-tournament boolean; when true, `createGameOptionsForTournament` (`tournamentUtils.ts:68-77`) copies it into each match's `HostedGameOptions`, so those games feed PlayHex's normal Glicko-2 rating pipeline. Seeding (`rating` / `rating_random` / `random`) reads live player rating + rating deviation, with `rating_random` (the default) applying Gaussian jitter proportional to deviation (`SlashinftyTournamentOrganizer.ts:43-63`, `gaussianRandom`). There is no separate tournament-only rating/points ladder.

### History / archive
`TournamentHistory` records discrete typed events — `created, edited, player_subscribed, player_unsubscribed, player_checked_in, player_kicked, player_banned, changed_admins, started, match_canceled_recreated, match_ended, ended` (`TournamentHistory.ts:6-19`) — each with a JSON parameter blob and a timestamp. Edits are diffed field-by-field with old/new values (`ActiveTournament.editTournament`, `ActiveTournament.ts:880-1143`). Ended tournaments are listed via a dedicated archive endpoint (`GET /api/tournaments`, ended-only, `TournamentController.ts:44-50`) and rendered as compact champion cards (`TournamentListItemDto`: rank-1 participant, participant count, end date). Canceled tournaments are explicitly excluded from that archive.

### Notifications
Subscribing prompts an opt-in for browser push notifications tied to the event key `'tournament_checkin_opens'` (`enableNotificationsAfterTournamentSubscribe.ts`). The server emits `tournamentCheckInOpen` once, exactly when the check-in window opens (`ActiveTournament.autoNotifyCheckInPeriodOpens`, `notifier.ts:48-51`), riding on PlayHex's general player-notification/push system.

### Organizer / admin (host) powers
One organizer (creator) plus an optional co-admin list with equal powers, addable only *after* creation (`PUT /api/tournaments/:slug/admins`). Pre-start: edit any setting (locked once running/ended), kick a subscriber, ban a player (persists independently of subscription, revocable), start early, cancel. Running: forfeit a specific player in a specific match, "reset & recreate" a completed match's result — explicitly bounded so a match can't be reset once its downstream (next-round) matches are already resolved (`TooDeepResetError`) — force-progress the workflow if it looks stuck (*"Progress now… In case tournament seems stuck (next games not starting), this button should fix it"*), or cancel outright (force-cancels any in-flight games too). Every host action is journaled.

### API surface
All under `/api/tournaments` (`TournamentController.ts`, `TournamentBanController.ts`):
`GET /active?playerPublicId&featured`, `GET /` (archive), `GET /:slug`, `POST /` (create), `PATCH /:publicId` (edit, organizer-only), `PUT /:slug/subscriptions` (subscribe/check-in), `DELETE /:slug/subscriptions/:playerPublicId` (self-unsub or host-kick), `POST /:slug/start`, `POST /:slug/games/:hostedGamePublicId/players/:playerPublicId/forfeit`, `POST /:slug/games/:hostedGamePublicId/reset-recreate`, `POST /:slug/iterate`, `DELETE /:slug` (cancel), `PUT /:slug/admins`, `GET /:slug/banned-players`, `PUT|DELETE /:slug/banned-players/:playerPublicId`.

---

## 2. What makes it feel nice

- **Three-bucket temporal grouping** (Playing / Upcoming / Past) on the list page orients a visitor instantly — status is spatial layout, not a filter dropdown.
- **Cheap live-ness signals**: a colored dot + live match count on "Playing" cards, a countdown on "Upcoming" cards — no heavy real-time dashboard needed to feel alive.
- **Personal-status color coding**: list rows get a left border colored by *your* relationship to that tournament (subscribed = info/blue, must-check-in = warning/amber, checked-in = success/green) — one glance answers "do I need to act."
- **Low-friction defaults + progressive disclosure**: the create form pre-fills every field (11×11 board, 15-min check-in window, default seeding, default time control) so submitting immediately is a valid choice; format-specific fields (consolation, rounds) only render when relevant to the chosen format.
- **Auto-slug with one explicit escape hatch**: the URL is generated silently from the title; a single "change it" link reveals manual control, paired with an honest warning about breaking already-shared links.
- **Help text lives inline, not in tooltips**: every non-obvious control (rounds, seeding methods, start-delay choices) has a plain-English sentence directly under it, reducing "what does this do" support load.
- **Explicit tri-state start policy** (auto-at-date / delayed grace period / never-automatic) with distinct help copy per option — no ambiguous default behavior about who can start what, when.
- **Clone tournament**: reuses all settings of a past tournament via a URL hash that pre-fills the create form (`#clone-{slug}`) — makes "run this again" trivial without a dedicated recurring-tournament feature.
- **Copy-driven flow, not icon-only**: *"I am interested!" → "Check-in now to play this tournament!" → "Your participation is confirmed!"* carries the whole subscribe/check-in state machine in friendly, jargon-free language.
- **Honest manual escape hatches**: "Progress now" on the manage page admits automation can stall and gives organizers a direct fix, instead of hiding the failure mode.
- **Bounded undo for results**: "reset & recreate" a match result is deliberately limited to matches whose children aren't resolved yet — protects bracket integrity while still giving a real undo for the common case (wrong click, disputed game).
- **Visible audit trail**: every host action writes to a per-tournament history feed with old/new values — cheap trust layer that doubles as a public changelog.
- **Social layer attached to the object**: a dedicated chat channel is scoped per tournament and placed next to the standings, not bolted onto a separate global chat.

---

## 3. Hex-specific vs generic

**Purely generic (any game/competition):**
- Tournament state machine (`created`/`running`/`ended`/`canceled`) and match state machine (`waiting`/`playing`/`done`) with bye handling.
- The four pairing formats themselves (single/double-elim, swiss, round-robin) — algorithm is delegated to a third-party library and is game-agnostic.
- Subscription + check-in window model (`checkInOpenOffsetSeconds`).
- Start policy (auto-at-date / delayed / manual-only).
- Seeding-method *pattern* (rating-based / random / hybrid) — the mechanism is generic even though the input value (a rating) is platform-specific.
- Organizer + co-admin roles, ban/kick, cancel.
- History/audit log — event types are almost entirely generic (`created`, `edited`, `player_subscribed/unsubscribed/checked_in/kicked/banned`, `changed_admins`, `started`, `ended`); only `match_ended`/`match_canceled_recreated` reference "match" abstractly.
- Standings model: score + tiebreak + rank, tie-handling, Buchholz-style tiebreak — a generic Swiss/round-robin algorithm, not Hex-specific.
- Title/description/slug/featured-flag/notify-on-check-in-open.
- Consolation/third-place toggle — generic bracket feature.
- The API shape itself (create/edit/list/subscribe/unsubscribe/start/cancel/iterate/admins/bans) is already game-agnostic.

**Parameterized-generic (needs a per-game adapter):**
- **Time control** (Fischer/Byo-yomi families with numeric params): the *concept* "pace per match" is universal, but the concrete families/units are turn-based-game-specific; a generic widget needs a pluggable "match pacing" adapter (could be a shot clock, sets-to-win, wall-clock deadline, etc. for other games).
- **Board size / match ruleset config**: the general idea "match configuration variant" is universal; the concrete `boardsize: number` field is Hex-specific and must become an opaque, game-owned options blob.
- **Ranked flag**: the concept "does this feed a rating system" is generic; the concrete wiring into Glicko-2 is PlayHex-specific and needs a "does this game/platform have ratings, how do results feed them" adapter contract.
- **Exploration allowed** (conditional moves, analysis, Hexworld link): generic idea "spectator/player analysis tooling toggle," Hex-only implementation.
- **Result shape**: PlayHex's `winnerIndex: 0 | 1` is a strict 2-player, no-draw model. The generic idea "who won" is universal, but the binary/no-draw assumption is a Hex-specific simplification — a generic widget must generalize to N-player free-for-alls, draws, score margins, and disqualifications.
- **Match creation** (`hostedGameAccessor.createHostedGameServer`): the generic idea "spin up a playable instance for two paired participants" is universal; concretely it's wired straight into PlayHex's own live game server. This exact seam is where a generic adapter/webhook boundary must be inserted.

**Hex-specific (not reusable as-is):**
- `HostedGameServer`/`hosted-game-accessor` in-process integration between the tournament engine and the Hex game server.
- Glicko-2 rating computation and rating-deviation-jittered seeding tied to PlayHex's own rating store.
- Board-size bounds, Hexworld link, "allow exploration" semantics.
- Tournament-scoped chat channel tied to PlayHex's own chat/notification stack.
- PlayHex-branded assets (podium sounds, icons) and UI chrome.

---

## 4. Gap analysis for a pluggable SaaS widget

PlayHex's domain model maps cleanly onto Competios's stated vocabulary — competitions ≈ `Tournament`, stages ≈ `stage1Format` (+ an unused `stage2`), N-participant contests ≈ participants + matches, enrolment ≈ subscription + check-in, seeding ≈ `seedingMethod`, deadlines ≈ `startOfficialAt`/`checkInOpenOffsetSeconds`/`startDelayInSeconds`, ordered results ≈ score/tiebreak/rank, qualification ≈ bracket advancement via `winnerPath`, standings ≈ `AppTournamentStandings`, adjudication ≈ forfeit/reset-recreate/organizer edit. That's a strong signal the core competition domain model generalizes well. The gaps are almost entirely at the *edges*:

- **Multi-tenancy — absent.** PlayHex has one implicit tenant (itself); no `tenant_id`/organization scoping exists anywhere in the schema, no per-tenant admin roles, isolation, or config. A SaaS plugin needs tenant scoping on every entity plus per-tenant visibility rules before it's a plugin at all.
- **Identity handoff between host game and tournament service — absent.** PlayHex participants *are* PlayHex accounts (`Player` entity, session auth via `AuthenticatedPlayer()`); `accountRequired` assumes it fully owns the identity system. A widget embedded in a third-party game needs a federated-identity or signed-token handoff (e.g., a host-signed assertion "this session is player X in game Y") — nothing like this exists in the reference.
- **Result-submission API/webhooks — absent by design.** Results flow entirely in-process: `HostedGameServer`'s own `ended`/`canceled` events wire directly into `ActiveTournament` via a plain `EventEmitter` (`listenHostedGameServer`, `ActiveTournament.ts:724-757`), same codebase, same process. PlayHex never had to publish an outward-facing "report your game's result to me" contract because it always owns the game. An embeddable widget serving third-party games needs an authenticated result-submission API and/or outbound webhooks (`match_created`, `match_ready`, `match_result_needed`) — this is the single largest structural gap.
- **Match/board handoff — absent as a generic contract.** PlayHex creates the actual playable game and links straight to its own board. A widget needs a generic `matchCreated(matchId, participants[], config) → gameUrl | null` adapter per integrated game, with a way to accept results asynchronously (arbiter entry, external API) when the widget doesn't own gameplay. PlayHex's `TournamentEngineInterface` is a good precedent for *how* to build this seam (see Recommendations) — it just doesn't exist one layer further out, at the game boundary.
- **Embeddable UI vs API-only — absent.** PlayHex ships one full Vue SPA on its own domain; there's no web-component/iframe embed target, no CSS-scoping/theming layer, no postMessage bridge, and no headless/API-only consumption path independent of the reference UI.
- **Theming/whitelabel — absent.** No theming hooks found; styling is Bootstrap + scoped Stylus with hard-coded PlayHex branding, icons, and sound assets. A SaaS widget needs CSS custom-property theming, logo/branding slots, and tenant-level locale/timezone as config rather than browser-derived locale only.
- **Payments/entry fees/capacity limits — absent.** No `maxParticipants`, no fee model anywhere in the schema; flag as absent in the reference, not necessarily as a required Competios feature.
- **Visibility/discovery scoping — thin.** All tournaments are globally public with a single admin-only "featured" boolean (`featuredFromInSeconds`); there's no per-tenant "unlisted," "invite-only," or "restricted to this game's player base" visibility model.
- **Provider-contract versioning — absent.** `TournamentController` is a bespoke internal API, not a documented/versioned external integration contract in the way `ext-competios` expects game providers to integrate; nothing here models contract versioning or backward compatibility for third-party consumers.
- **Rate limiting/abuse controls** exist only as a single global `rate-limiters.ts` sized for one trusted community — unproven for arbitrary third-party SaaS traffic.

---

## 5. Online AND offline events

PlayHex is 100% online, and every mechanism assumes it: the tournament engine creates the actual playable game itself, a match starts automatically the instant both players are known, results arrive because the game server fired an event, and every participant is already addressable via a platform account (or guest session) that is also how they get paired into the next match.

**What offline/in-person events must add (none of this exists in PlayHex):**
- **Venue/schedule fields.** PlayHex has one flat `startOfficialAt` plus automatic per-round timing derived from when matches finish — no venue/room/table metadata and no per-round scheduled wall-clock time slots.
- **On-site check-in.** PlayHex check-in is strictly self-service, browser-based, within a time window (`isCheckInOpen`/`checkedIn` timestamp). Offline needs staff/arbiter-operated check-in — a roster ticked off at a desk, badge scan, or a TD-facing bulk check-in screen — not just a player-facing button.
- **Manual result entry by arbiters.** Results in PlayHex always come from `hostedGame.winner`, set by the live game server (`getStrictWinnerIndex`) — there is no "type in the winner" UI, no draws, no score sheets, no dispute/appeal flow. Offline needs a manual result-entry form (winner/draw/forfeit/DQ, notes/evidence) restricted to a TD/arbiter role. PlayHex's bounded `reset-recreate` (blocked once downstream matches are resolved, fully logged) is a reasonable pattern to extend for corrections.
- **Printed pairings.** PlayHex only renders pairings live in-browser (bracket/standings components); offline events need a print/export view of "round N pairings" and "current standings" refreshed each round.
- **Round timers without a server-driven game link.** PlayHex's `createNextGames()` immediately spins up a real networked game the moment two players are known; an offline match isn't playable through the platform at all. "A match exists" must decouple from "a game object exists" — the match needs a clock/deadline and a result slot with no `gameUrl`.
- **Hybrid events** (some rounds played online via a linked game, others at a physical board) require the per-match "create a game" step to become optional/pluggable per round or per pairing rather than mandatory — a direct extension of the matchCreated → `gameUrl | null` adapter gap above.
- **Placeholder/walk-in participants.** PlayHex requires every participant to be a real `Player` (account or guest session) created through its own auth. Offline arbiters routinely need to add a name-only placeholder participant at the table before, or without, any account.

**What stays identical online vs offline (validated, reusable as-is):**
- The state machine (`created → running → ended`, `+ canceled`) — venue and result-entry mode don't change what state a competition is in.
- Pairing algorithms (swiss/round-robin/elimination via the `tournament-organizer` engine) are indifferent to *how* a result was obtained — they just need a "winner reported" call. This is the strongest argument for preserving PlayHex's `TournamentEngineInterface.reportWinner()` seam exactly as designed: online and offline become two different callers of the same method.
- Standings/tiebreak computation (score, tiebreak, rank sorting) is purely a function of reported results.
- Subscription/roster, organizer + admin roles, ban/kick, cancel, and the history/audit log are all identical; only the *check-in mechanism* and *identity provisioning* need offline-specific variants.
- The bracket/standings display concept carries over unchanged; it just also needs a print/export path for offline use.

---

## 6. Recommendations (ranked shortlist)

1. [generic] Reuse PlayHex's engine-abstraction pattern — a swappable `TournamentEngineInterface` wrapping a third-party pairing library — as the template for Competios's own pairing/format engine seam.
2. [adapter] Extend that same seam one layer further into a `GameAdapterInterface` (create match, cancel match, report result, match URL) — PlayHex hard-wires this directly to its own game server, which is exactly the gap Competios must fill for third-party games.
3. [generic] Copy the `created → running → ended(+canceled)` tournament state machine and the independent per-match `waiting → playing → done` state machine essentially as-is; both are already game-agnostic in the reference.
4. [generic] Copy the subscribe-then-check-in-window enrolment model (`checkInOpenOffsetSeconds`, subscribed-at/checked-in timestamps) — it cleanly separates "interested" from "committed."
5. [offline-relevant] Reuse the same check-in *model* but add a staff/arbiter-operated bulk check-in surface for on-site events, since PlayHex's self-service-only check-in doesn't cover walk-ins.
6. [generic] Adopt the field-level edit-diff history log (`{field, oldValue, newValue, timestamp}` per change) as Competios's audit trail — cheap to build, doubles as a public changelog and dispute record.
7. [offline-relevant] Generalize `reportWinner`/`reset-recreate` into a manual result-entry-plus-bounded-correction flow for arbiters (winner/draw/forfeit/DQ, correction blocked once downstream matches are resolved).
8. [generic] Borrow the three-bucket list UX (Playing / Upcoming / Past) plus personal-status color-coding (subscribed / must-check-in / checked-in) — a cheap, format-agnostic clarity win validated in a live product.
9. [generic] Borrow the creation-form pattern of sensible full defaults plus progressive disclosure (format-conditional fields appear only when relevant) so a generic creation wizard doesn't read like a spec form.
10. [adapter] Model match pacing/time control as an opaque, game-owned config blob (family + options), the way PlayHex already does for Fischer/Byo-yomi, rather than a fixed Competios-level schema.
11. [generic] Borrow the tri-state auto-start policy (auto-at-date / delayed grace period / manual-only) with per-option help copy — directly reusable for any competition, online or offline.
12. [adapter] Build the identity-handoff contract PlayHex never needed: a signed token/OAuth assertion from the host game or site so a widget-embedded tournament can resolve "this session is player X in game Y" without owning its own account system.
13. [adapter] Add multi-tenancy (tenant-scoped entities, per-tenant visibility/branding) — entirely absent in PlayHex's single-tenant schema and required before this can function as a SaaS plugin at all.
14. [offline-relevant] Add a print/export view of current-round pairings and standings — PlayHex only renders live in-browser, which is insufficient for a physical event.
15. [generic] Borrow the clone-tournament pattern (prefill a new creation form from a past tournament's settings) as a cheap way to support recurring competitions without a dedicated "recurring event" feature.
16. [offline-relevant] Decouple "match exists" from "playable game object exists" (make the game/board link optional per match) so hybrid and fully-offline rounds can share the same pairing/standings pipeline as online ones.
