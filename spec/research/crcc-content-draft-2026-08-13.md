# CRCC configuration & content draft — for founder approval

Every item names the exact config field it fills. Approve/amend per numbered
item; on approval this becomes one sneat-go wiring PR (values are non-secret
deployment facts, Go literals per the `chessAPIAllowedOrigins` precedent).

## 1. Series authority (`TournamentSeriesAuthorityConfig`)

| Field | Value |
|---|---|
| `ModuleID` | `integration4spaces.CapabilityNamespace()` (= "competios") |
| `PublicSpaces` | `["ChessRaidersCreatorsCup"]` (the founder-selected Core Space, `series4chess.CreatorsCupSeriesSpaceID`) |
| `CapabilityRoles` | see table |

| Capability | Roles | Reasoning |
|---|---|---|
| `manage-series` | owner, admin | series configuration is organiser power |
| `review-creator-programme` | owner, admin, contributor | reviewers work at contributor tier |
| `moderate-creator-programme` | owner, admin | moderation hides public content |
| `ingest-creator-metrics` | owner, admin, contributor | metrics ingestion is routine organiser work |
| `redact-private` | owner | destructive privacy action, narrowest tier |

(Actual people get these roles in the Space itself — the spec's "bootstrap
accepts configured principals and must fail closed when absent" stays true.)

## 2. Edition policy (`ConfiguredEditionPolicyConfig`)

| Field | Value |
|---|---|
| `SpaceID` | `ChessRaidersCreatorsCup` |
| `CurrentApplicationNoticeVersion` | `crcc-privacy-v1` |
| `Editions` | one: `season-1`, `ConfirmedCapacity: 16`, requirements doc `crcc-participation-v1`, `Eligibility`: allow (Competios' aggregate already enforces approved/qualified state; game-side eligibility is enforced at qualification, not application) |

**Privacy notice `crcc-privacy-v1` (draft copy):**

> **Chess Raiders Creators Cup — application privacy notice (v1).**
> Your application is visible to the Cup's organisers and reviewers. If your
> application is approved, your public creator card shows only the profile
> facts you explicitly consented to share; public metrics are self-reported
> and marked with their source until a verification policy is announced.
> If you withdraw, your public presence in the Cup is hidden immediately.
> Application records that are not public are retained for operations and
> dispute resolution and are redacted 90 days after the Cup edition reaches a
> terminal state. Signing in is required only when you submit; browsing the
> Cup never requires an account.

**Participation requirements `crcc-participation-v1` (draft copy):**

> **Season 1 participation requirements (v1).**
> An entry is a team of exactly two: one creator and one community champion.
> The creator applies with their channel and community; the community
> champion qualifies through the community battle results recorded for that
> creator's programme. Entries are confirmed by the organisers up to the
> edition capacity of 16. Matches are played on the Chess Raiders web app;
> Telegram surfaces provide discovery and status only. By entering you accept
> the published match schedule, the ruleset pinned for this edition, and the
> adjudication process for disputes.

## 3. Public presentation (`SeriesPresentationConfig`)

| Field | Value |
|---|---|
| `Slug` | `crcc` |
| `CurrentEditionSlug` | `season-1` |
| `HistoryEditionSlugs` | `[]` (first edition) |
| `Competitions` | one: `{Slug: "season-1", EditionSlug: "season-1"}` |
| `Actions` | none for launch (deep links to Chess Raiders surfaces come with the web journeys task) |

**`Description` (draft):**

> The Chess Raiders Creators Cup pairs content creators with champions from
> their own communities. Creators apply with their channel; their community
> battles decide who stands beside them; the qualified pairs meet in a
> knockout bracket played on Chess Raiders.

**`Rules` (draft, one string per line):**

1. "Teams of two: one creator, one community champion."
2. "Champions qualify through recorded community battle results — never by invitation."
3. "Knockout bracket; byes are seeded and recorded, never fabricated games."
4. "Matches are played on the Chess Raiders web app."
5. "Browsing is open to everyone; an account is needed only to participate."
6. "Disputes are resolved by organiser adjudication and recorded permanently."

## 4. Remaining host values

| Field | Value | Note |
|---|---|---|
| `DeploymentScope` | `sneat-app-eur3-1` | must equal the outbox job's DeploymentID |
| `QualificationOutboxJob` | `{DeploymentID: "sneat-app-eur3-1", JobID: "competios-qualification-outbox", Purpose: QualificationOutboxRepairPurpose}` | registered with cronsweep (wiring already landed) |
| `RateLimit` | `{Version: "crcc-v1", Window: 1m, MaxRequests: 60, Retention: 24h}` | per earlier recommendation, founder-adjustable anytime |
| `TrustedClientID` | `competios-web` | matches the required pattern |
| `AllowedOrigins` | leave unset | defaults to competios.com/www.competios.com |
| `AppCheckMode` / `ClientAppCheckConfigured` | `Disabled` / `false` | per approved host-binding decision 5, until the Cloudflare Worker site key is confirmed published |

## 5. Explicitly NOT in this draft

- Season 1 dates/timeline — the spec marks them non-blocking; omit timeline
  cards until you set dates.
- CRCC prize copy — no founder decision exists for Creators Cup prizes (the
  €250 split is the **Bots** Cup); nothing is published until you decide.
- Channel-verification policy — metrics stay explicitly self-reported, as
  the privacy notice states.
- `SchedulingAuthority` — deferred; composition keeps failing closed on it
  until the ToGethered implementation lands, which blocks only human-match
  scheduling, not applications, review, or public pages.

## Approval asks

1. Capability-role table (§1) — yes/no or amend rows.
2. Privacy notice copy — approve or edit.
3. Participation requirements copy — approve or edit (capacity 16 confirmed?).
4. Description + rules copy — approve or edit.
5. Host values (§4) — yes/no.
