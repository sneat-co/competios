# Research: Competios production host binding

**Date:** 2026-08-12

**Scope:** the authoritative `sneat-go` composition mapping for
`competios/backend/production.New` — every required port, its concrete
supplier, the `/v0/api4competios` route mount, key/secret delivery, the gaps
that must be built, and the decisions the founder must make. Answers the
"Which production integration configuration binds Competios to the Sneat Go
host?" open question in
[tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md#open-questions).

**Evidence base:** `sneat-go` read at `origin/main` (418f0460, fetched fresh;
local `main` was 3 commits behind and left untouched), `competios` at `main`
(ce9f0b0), plus `chessraiders`, `ext-competios`, `sneat-core-modules`,
`togethered`, `sneat-firebase` on their checked-out branches (not re-fetched —
flagged where that matters). Items that could not be verified are marked
unverified.

---

## 1. Port-by-port mapping

`production.Config` (`competios/backend/production/factory.go`) is the
authoritative port list. Sneat Go's `CompositionConfig`/
`ExecutionCompositionConfig` (`sneat-go/pkg/modules/competios/production_composition.go`,
merged 2026-08-12 as PR #976) wrap it 1:1.

| Field | Concrete supplier | Status |
|---|---|---|
| `DB` | `facade.GetSneatDB(ctx)` (`sneat-go-core/facade`) — same call chess/sportius/togethered use | **Ready** — one line |
| `Spaces` (`series.SpacePort`) + `SeriesAuth` (`series.AuthorityPort`) | one `integration4spaces.NewTournamentSeriesAuthority(...)` instance implements both | **Ready adapter, needs policy**: which Core roles map to `CapabilityManageSeries`/`Review`/`Moderate`/`IngestMetrics`/`RedactPrivate`, and which Space IDs are public |
| `Associations` + `BootstrapAssociation` | one `integration4spaces.NewOfficialAssociationAuthority(facade4linkage.NewSpaceLinkReader(), ...)` implements both | **Ready adapter, needs a real Core Linkage edge** for "official Chess Raiders ↔ CRCC". *Unverified*: no evidence the edge is provisioned in production |
| `Editions` (`series.EditionPort`) | `production.NewConfiguredEditionPolicy(...)` | **Ready adapter, needs content**: CRCC Space ID, privacy-notice and participation copy, `ConfirmedCapacity` (spec: 16 max), an `EditionEligibility` func (trivial always-allow is defensible — the aggregate already enforces approved/qualified state) |
| `Enrollment` (`EnrollmentAuthorizer`) | none in the org | **MISSING** — small, product policy; `competios` or `sneat-go` |
| `Adjudication` (`AdjudicationAuthorizer`) | none | **MISSING** — same scope |
| `Rulesets` (`RulesetValidator`) | none — `chessraiders` defines only the chess *move* ruleset `series4chess.CreatorsCupRuleset`, not this structural entry/lineup/result validator | **MISSING** — recommend `chessraiders` (owns `RulesetRef.GameID` policy) |
| `Teams` | `sportiusmodule.NewCompetitionTeamRosterAuthority(config.DB)` | **Done**, already wired |
| `Scheduling` | `togethered.NewCompetitionSchedulingService(db, config.SchedulingAuthority)` | Wired, blocked on `SchedulingAuthority` |
| `SchedulingAuthority` (`scheduling4togd.Authority`) | none — only the interface in `togethered` | **MISSING** — repo `togethered`. The interface forbids a browser-session stand-in; an automated Cup needs a founder call on what a "trusted server agreement" means |
| `ExecutionProvider` | `NewCompetitionExecutionProvider(db, config.Execution)` → `facade4chess.NewChessExecutionProvider(...)` | Wired, blocked on the grant ports below |
| `Execution.ProviderID` | literal (fixture uses `chess-raiders-provider`) | Naming pick |
| `Execution.LaunchIssuer`/`LaunchVerifier` | none — only interfaces + test stubs | **MISSING** — per Decision 0007 Competios issues, Chess verifies |
| `Execution.EventIssuer`/`EventVerifier` | same, opposite direction | **MISSING** — Chess issues, Competios verifies |
| `Execution.LaunchRoute`/`EventRoute` | literals | **Signed route-binding facts, not HTTP endpoints** — both `LaunchRawExecution` and the outbox relay call in-process (same binary, same container). No new route needed |
| `QualificationAuth` | none | **MISSING** — `competios/backend/integration4spaces`, reusing the proven `ReferenceBootstrapAuthorizer`/`CompetitionCreationAuthority` pattern |
| `QualificationEvidence` | none | **MISSING** — `competios` (in-process repository read) |
| `QualificationMirror` | none | **MISSING** — needs a decision on where a qualification fact mirrors to (Core Linkage? Sportius profile? nowhere for MVP?) |
| `QualificationOutboxAuthority` | none | **MISSING but trivial** — static comparison; can live locally in `production_composition.go` |
| `QualificationOutboxJob` | literal `{DeploymentID, JobID, Purpose}` | Naming pick; must then register with `pkg/cronsweep` — **not wired anywhere today** |
| `QualificationOutboxLimits` | `DefaultQualificationOutboxRepairLimits()` | **Ready** |
| `OrganiserAuthority` | `integration4spaces.NewOrganiserOperationAuthority(<same SeriesAuth>)` | **Ready adapter** |
| `BootstrapSpaces` | `integration4spaces.NewTournamentSeriesSpaceBootstrap(bootstrapAuthority, ...)` | **Ready — and a free simplification**: `bootstrapAuthority` is already built locally inside `NewProductionApplication`; the composition currently demands it from the caller instead |
| `BootstrapCompetitionAuthority` | the local `bootstrapCompetitionValidator` already built via `integration4spaces.NewCompetitionCreationAuthority(...)` — it satisfies both interfaces | **Same finding**: reuse the local instance instead of the unfilled external field |
| `Presentation` | literal CRCC copy (slug `crcc`, `CurrentEditionSlug: season-1`) | Content, not engineering |
| `PlatformCryptoKey` | `PlatformCryptoKeyFromEnv()` | **Done** |
| `DeploymentScope` | literal; must equal `QualificationOutboxJob.DeploymentID` | Naming pick |
| `RateLimit` | literal; no shipped default | Founder pick; suggested start `{Version: "crcc-v1", Window: 1m, MaxRequests: 60, Retention: 24h}` |
| `Now` | `time.Now` | **Currently nil** — `environment.go` builds `CompositionConfig{PlatformCryptoKey: key}` only. One-line fix |
| `AllowedOrigins` | literal | **Ready** — `normalizeOrigins` already defaults to competios.com/www |
| `AppCheckMode` / `ClientAppCheckConfigured` | literal **consistent pair** | Must mirror whether the Cloudflare Worker publishes `FIREBASE_APP_CHECK_SITE_KEY`; mismatch fails closed by design. *Unverified* whether the key is published |
| `TrustedClientID` | literal matching `^[a-z0-9][a-z0-9._-]{2,63}$` | Naming pick, e.g. `competios-web` |

## 2. Route mount

**No new route is needed.** `/v0/api4competios` is already wired exactly like
every other module: `pkg/modules/competios/module.go`'s `Module.Extension()`
returns `extension.NewExtension(contract4competios.ExtensionID,
extension.RegisterRoutes(m.RegisterHTTPRoutes), ...)` mounting
`/v0/api4competios/*path` — structurally identical to
`pkg/modules/chess/web_api.go`. `pkg/sneatmain/sneat_main.go`'s
`appendCompetiosExtension` already appends it to the shared `extraModules`
list. The mounted handler set is `production.Application.API`
(`*api4competiosapp.Application`), assembled inside competios' own
`production.New`; sneat-go adds only CORS/App-Check/trusted-client wrapping,
which already exists.

**The real gap is scheduler registration.** `NewOutboxSweep` (the
Chess→Competios lifecycle-event relay) and `Application.QualificationOutboxCron`
are never called or registered. `pkg/cronsweep.Register` is the existing
registration point and `OutboxSweep.Sweep` already matches `SweepFunc`, but
`environment.go` returns only `*Module` and discards `*production.Application`,
so no plumbing path reaches those callbacks from the composition root. This
matches the still-planning Task 5 of the host-composition child plan.

## 3. Keys and secrets

`SNEAT_PLATFORM_CRYPTO_KEY` is fully wired today: GitHub Actions repo secret →
idempotently synced into GCP Secret Manager in project `sneat-eur3-1` by
`deploy-cloudrun.yml` → bound to the revision via `--set-secrets` → read by
`platform_crypto_key.go`, base64-decoded, length-checked to 32 bytes. Same name
at every hop by convention, and the same pattern every other secret-gated
module uses. The legacy App Engine path also sets it, harmlessly: that
deployment never receives the rest of the Cup composition.

Additional configuration needed:

- **New secrets**: signing key material for the launch and event grant
  issuer/verifier pairs once built — at least two key pairs, possibly four if
  issuer and verifier sides use distinct keys per Decision 0007. Decision 0007
  forbids reusing `SNEAT_PLATFORM_CRYPTO_KEY` or any existing credential.
  *Unverified*: exact key count and rotation scheme await the issuer design.
- **New non-secret config**: `DeploymentScope`, `RateLimit`, `TrustedClientID`,
  `AppCheckMode` — either Cloud Run env vars (as
  `CHESS_CRAZYGAMES_EXPECTED_GAME_ID` does) or Go literals following the
  `chessAPIAllowedOrigins` precedent, since they are not secrets and do not
  vary per environment today.
- **Firebase project**: `sneat-eur3-1` is already the Cloud Run deploy project
  (`GCLOUD_PROJECT_ID: sneat-eur3-1`, region `europe-west3`, service
  `sneat-app`), consistent with the founder's 2026-08-12 decision. Two gaps:
  `sneat-firebase/firebase/deploy-firestore-indexes.ps1` still names the
  `sneat-euTODO1` placeholder, and `firestore.indexes.json` defines no
  qualification-outbox composite index at all.

## 4. Gaps

| # | Gap | Repo | Size |
|---|---|---|---|
| 1 | Four grant issuer/verifier implementations | `competios` + `chessraiders` | Medium — same-binary today, so signing/verifying in-process, not an OAuth server |
| 2 | `EnrollmentAuthorizer`, `AdjudicationAuthorizer` | `competios` or `sneat-go` | Small |
| 3 | `RulesetValidator` for the chess `RulesetRef` | `chessraiders` | Medium |
| 4 | `QualificationAuthorizer`, `EvidenceVerifier`, `LinkMirror` | `competios` | Medium; mirror target needs a decision first |
| 5 | `scheduling4togd.Authority` | `togethered` | Small–medium; needs a founder call on its meaning for an automated Cup |
| 6 | `QualificationOutboxAuthority` adapter | `sneat-go` | Trivial |
| 7 | Reuse the local bootstrap instances for `BootstrapSpaces`/`BootstrapCompetitionAuthority` | `sneat-go` | Trivial simplification |
| 8 | Set `Now`; expose `*production.Application` from `environment.go` | `sneat-go` | Small |
| 9 | Register the outbox sweep and qualification cron with `cronsweep` | `sneat-go` | Small, depends on 8 |
| 10 | Fix `sneat-euTODO1` → `sneat-eur3-1`; add and deploy the outbox composite index | `sneat-firebase` | Small |
| 11 | Provision the CRCC Space and official Linkage edge | Core data bootstrap | *Unverified* whether it exists |
| 12 | CRCC copy: privacy notice, participation requirements, catalogue | Product | Sign-off |
| 13 | Secret Manager entries for grant key material | `sneat-go` + GCP | Small once 1 lands |
| 14 | Align `AppCheckMode` with the Cloudflare Worker's site key | `competios/web` + `sneat-go` | Coordination |

## 5. Decisions for the founder

1. **Reuse the existing `integration4spaces`/`sneat-core-modules` adapters for
   every Space/role/association/edition/bootstrap port instead of writing new
   sneat-go adapters?** *Recommend yes* — covers 8 of ~17 ports with zero new
   Go code; only configuration values are missing.
2. **Ship the first production cut with `Associations` returning "not
   official" (empty config) rather than blocking on the Core Linkage edge?**
   *Recommend yes unless that Space/Linkage already exists* — avoids blocking
   the composition on unprovisioned data, at the cost of no "official" badge
   at launch.
3. **Build the grant issuer/verifier as an in-process, same-binary
   asymmetric-key implementation for Season 1, deferring cross-service
   OAuth/JWKS?** *Recommend yes* — Chess and Competios share one Cloud Run
   container today, so this satisfies Decision 0007's purpose separation
   without an OAuth server.
4. **Execute the recorded Firebase decision now** — correct the
   `sneat-euTODO1` placeholder to `sneat-eur3-1` and add the missing
   qualification-outbox composite index? *Recommend yes.*
5. **Ship `AppCheckMode=Disabled`/`ClientAppCheckConfigured=false` unless the
   Cloudflare Worker's `FIREBASE_APP_CHECK_SITE_KEY` is confirmed published?**
   *Recommend yes* — mismatched values fail closed by design, so the pair needs
   one explicit decision checked against the live Worker state.
