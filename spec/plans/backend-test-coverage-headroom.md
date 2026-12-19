---
format: https://specscore.org/plan-specification
status: Executing
---
# Plan: Backend Test Coverage Headroom

**Status:** Executing
**Source:** none
**Date:** 2026-08-19
**Owner:** alex
**Supersedes:** —

## Summary

`backend/` sits at 77.0% statement coverage against a 77.0% CI floor: zero
headroom, so the next contributor who adds a package is blocked by a
pre-existing condition. This plan buys headroom twice — once by correcting how
coverage is attributed, and once by covering the money-critical and
integrity-critical paths that are genuinely untested today.

The measurement question was settled first, with numbers, before any test was
planned. Two candidate corrections were measured against the real profile:

| Measurement | Aggregate | Δ vs today |
| --- | --- | --- |
| Today's gate: `go test ./... -coverprofile` | **77.03%** | — |
| Exclude the three `*test` support packages | 77.41% | +0.38 |
| Exclude all five test-support packages (adds `memoryrepo`, `seriesmemory`) | 77.15% | +0.12 |
| Add `-coverpkg=./...` (cross-package attribution) | **78.54%** | **+1.51** |
| `-coverpkg=./...` and exclude the three `*test` packages | 78.61% | +1.58 |

**Excluding test-support packages is rejected.** The hypothesis was that the
floor is diluted by counting test fixtures. It is not: the five test-support
packages are covered at 76.62%, against 77.15% for production packages. They
sit at the repository average, so removing them from the denominator moves the
number by a tenth of a point. It buys nothing, and it would stop protecting
6,459 statements of conformance-suite and fake-repository code that every real
test depends on being correct.

**Cross-package attribution is adopted.** Today's profile credits a statement
only when the test that exercised it lives in the same package directory.
`AGENTS.md` mandates the opposite architecture — *"Fake and real adapters must
run the same conformance suite"* — so `competiostest` drives `dal4competios`
and `memoryrepo`, and `seriestest` drives `seriesmemory`. The default
measurement structurally under-reports exactly the design the repository
requires. `-coverpkg=./...` measures the honest question (is this statement
exercised by the test suite at all) rather than a directory-layout question,
and no package loses coverage under it: the gains are `series` +7.7,
`competiostest` +3.0, `api4competios` +2.9, `seriesmemory` +2.9,
`api4competiosapp` +1.5, `competios` +1.3, with the rest flat.

What it stops protecting: the gate can no longer tell "tested by its own
package" from "exercised by some test somewhere", so a new package with no
tests of its own could ride on integration coverage. Task 19 compensates by
re-baselining the floor above the new measurement rather than banking the 1.5
points as slack.

The remaining ~2.5–3 points come from tests, ranked below by what a regression
would cost in the real world, not by how many lines they touch.

## Approach

Task 1 lands the measurement correction and is the only task with dependants.
Tasks 2–18 are independent: each owns exactly one **new** `_test.go` file in
one package, so parallel lanes never edit the same file and never conflict.
Task 19 re-baselines the floor once the fleet has landed.

Every task names **the behaviour protected**, not the lines touched. If a lane
cannot state what regression its test would catch, it must not write the test —
report the finding instead. Assertions go on mechanism and on the invariant in
the referenced acceptance criterion; a test that merely re-states current
output is a change-detector, it makes future refactoring harder, and it is
worse than no test.

Two standing constraints for every lane:

- **Never delete or weaken an existing test to make anything pass.**
- **Never reduce the task's scope to hit its coverage estimate.** The estimates
  below are forecasts, not budgets. If a path turns out to be reachable only
  against the Firestore emulator (several `dal4competios` transaction bodies
  are, and the emulator job runs without coverage), STOP and report that the
  path is unreachable on `dalgo2memory` rather than writing a fake that asserts
  nothing.

Conversion for the estimates: `backend/` has 27,577 statements, so **276 newly
covered statements = +1.00pp**.

### Known measurement limit, deliberately out of scope

`dal4competios` carries thirteen `TestFirestoreEmulator*` conformance tests
that run in the separate `firestore-repository` CI job, which produces no
coverage profile. That work is real and is invisible to the floor:
`UpdateQualificationStateWithCorrectionFence` reads as 0.0% while
`TestFirestoreEmulatorQualifiedRosterCorrectionAndStartBarriers` exercises it.
Merging that job's profile into the gate is a cross-job change in
`strongo/cicd` territory and is not attempted here. The consequence is recorded
so nobody mistakes a 0.0% line in that package for untested behaviour.

### Explicitly declined

These were measured, considered, and left alone. Coverage bought by testing
them would be worthless.

- **`competiostest/*_defects.go` (several functions at 0.0%).** These are the
  deliberately broken negative implementations that prove the conformance
  suites can fail. The uncovered ones are simply not selected by the current
  defect matrix; testing them tests the test harness.
- **`competios/tournament_activity.go` `ValidateEntry` / `ValidateLineups` /
  `ValidateResult` (0.0%, 12 statements across two types).** One-line
  forwarders to `ValidateCompetition`, which is covered, through `delegate`,
  which is covered. Nothing to regress.
- **`Error()`, `String()`, constructors and field getters** throughout.
- **`spec/features/paid-participant-eligibility/` (Draft) and the
  `gameboard-live-contest-scoring` child Feature (Approved).** Neither has any
  backend implementation; there is nothing to cover and writing against an
  unapproved money spec would build on a moving target.
- **Lowering `min_test_coverage_percent`.** Rejected outright as a source of
  headroom.

## Tasks

### Task 1: Measure coverage with cross-package attribution

**Id:** task-1
**Verifies:** —
**Depends-On:** —
**Status:** in_progress

Add a `coverpkg` string input to `strongo/cicd/.github/workflows/workflow.yml`
that is appended to the `Run tests with coverage` step's `go test` invocation,
then set `coverpkg: ./...` on the `backend` job in
`.github/workflows/competios-ci.yml`. Extending the shared workflow is required
rather than working around it in-repo. While in that file, replace the gate's
fragile `go tool cover -func=profile.cov | grep total` with an anchored
`awk '$1 == "total:"'`: a future function whose name contains `total` would
otherwise make the extraction return two values and fail the build for the
wrong reason, a collision this repository has already hit once (see the comment
above `min_test_coverage_percent`). Leave the floor at 77.0 in this task.
Acceptance: the backend job reports 78.5% and stays green; the floor is
unchanged; no test file is added, edited, or deleted.
Estimate: **+1.51pp**, zero new tests.

### Task 2: Version-fenced external scheduling

**Id:** task-2
**Verifies:** event-and-tournament-model#ac:optional-calendar-bindings-remain-distinct
**Depends-On:** —
**Status:** complete
**Implemented-by:** 4a3101f (competios-cov-fences)
**Note:** Version-fenced scheduling: negative-path Service + EventService tests for reserveSchedulingAtVersion/bindSchedulingAtVersion/confirmScheduleAtVersion.

Behaviour protected: an external scheduling provider's request is fenced on the
competition's aggregate version. An exact pending reservation may resume after
a transient provider failure; any intervening mutation of the aggregate makes
the command stale and it must be refused without mutating. Regression caught: a
retried or late scheduling command double-books a contest window, or confirms a
schedule the competition has already moved past, so the contest starts at a
time nobody agreed to.
Target: new `backend/competios/scheduling_at_version_test.go`.
Covers `competios/scheduling.go` `reserveSchedulingAtVersion` (0.0%),
`bindSchedulingAtVersion` (0.0%), `confirmScheduleAtVersion` (0.0%);
`competios/service.go` `RequestSchedulingAtVersion` (0.0%, 37 statements) and
`ConfirmScheduleAtVersion` (0.0%, 25 statements); the `EventService`
`ScheduleTournamentContest` and `ConfirmTournamentSchedule` entry points.
Acceptance: an identical retry at the reserved version replays the same outcome
with `Replayed` set; the same command ID with a different payload hash returns
`ErrCommandConflict`; an `expectedVersion` below the current aggregate version
returns `ErrCompetitionStaleVersion` and leaves the stored competition
byte-identical.
Estimate: ~110 statements, **+0.40pp**.

### Task 3: Qualification correction fence on a non-emulator store

**Id:** task-3
**Verifies:** event-and-tournament-model#ac:assignment-and-reattachment-are-final
**Depends-On:** —
**Status:** complete
**Implemented-by:** ffb97f3 (competios-cov-fences)
**Note:** Qualification correction fence: dalgo2memory-backed negative tests for UpdateQualificationStateWithCorrectionFence and HasStartedContest.

Behaviour protected: a qualified-roster correction must fail closed if a
contest in the target competition has started without a mandatory adjudication,
and the check must be re-evaluated inside the commit transaction rather than
trusted from the preflight. Regression caught: a correction lands after play
began and silently rewrites who qualified, which is the integrity failure the
whole adjudication model exists to prevent.
Target: new `backend/dal4competios/qualification_correction_fence_test.go`,
built on `dalgo2memory` so the coverage-measuring job can see it.
Covers `dal4competios/qualification_repository.go`
`UpdateQualificationStateWithCorrectionFence` (0.0%, 32 statements),
`competitionHasStartedContest` (0.0%), `HasStartedContest` (0.0%),
`CorrectQualifiedEventRoster` (64.9%).
Acceptance: a correction against a competition with a started, unadjudicated
contest returns an error and writes nothing; the same correction with the
adjudication present commits; a missing `SupersedesID` returns
`ErrInvalidQualification` before any transaction opens.
Estimate: ~45 statements, **+0.16pp**.

### Task 4: Interaction command reservation is exactly-once

**Id:** task-4
**Verifies:** competition-drafts-and-presentation#ac4
**Depends-On:** —
**Status:** planning

Behaviour protected: one operation key reserves exactly one command hash. A
re-delivered identical command links to the existing reservation and reports
not-created; a different payload under the same operation key fails closed
rather than overwriting the reservation. Regression caught: a retried organiser
action executes twice, or one actor's in-flight command is stolen by another's
retry.
Target: new `backend/dal4competios/series_interaction_reservation_test.go`.
Covers `dal4competios/series_interaction_repository.go` `ReserveAndLinkCommand`
(45.1%, 50 uncovered statements — the worst-covered large function in the
repository), `decodeOperationClaimPersistence` (0.0%),
`mapInteractionReadError` (0.0%); `seriesinteraction/service.go`
`SameCommandReservation` (0.0%) and `ExecuteInteraction` (69.2%).
Acceptance: double delivery of one command yields one stored command and one
`LastCommandID`; a conflicting reservation under the same operation key is
rejected and the stored command is unchanged; a corrupt persisted claim maps to
a typed read error rather than a partial value.
Estimate: ~65 statements, **+0.24pp**.

### Task 5: Draft claim and primary-slot transfer

**Id:** task-5
**Verifies:** competition-drafts-and-presentation#ac5
**Depends-On:** —
**Status:** planning

Behaviour protected: claiming a provisional (pre-auth) draft binds it to the
authenticated actor and Space, closes the provisional slot, and must not
clobber an existing authenticated primary draft; the final submit creates
exactly one competition in the same transaction that marks the draft submitted.
Regression caught: a Telegram user's throwaway draft silently overwrites a
signed-in organiser's real primary draft, or a retried submit creates two
competitions.
Target: new `backend/dal4competios/draft_claim_primary_transfer_test.go`.
Covers `dal4competios/draft_claim_repository.go` `ClaimAndSubmitDraft` (69.9%,
40 uncovered), `dal4competios/draft_primary_repository.go` `MakePrimaryDraft`
(78.1%, 42 uncovered), `createAdditionalDraftForOwner` (79.3%).
Acceptance: claiming into an owner who already holds a primary draft preserves
the incumbent primary and attaches the claimed draft as additional; a repeated
submit with the same command ID returns the original competition ID and creates
no second competition; a claim whose provisional slot was already consumed
fails without mutating either slot.
Estimate: ~90 statements, **+0.33pp**.

### Task 6: Protected HTTP routing and principal authorisation

**Id:** task-6
**Verifies:** event-and-tournament-model#ac:one-off-event-creation-and-auth-boundary
**Depends-On:** —
**Status:** planning

Behaviour protected: `serveProtected` resolves a route to a principal and an
application call, and rejects everything it should. Regression caught in two
directions: an authorisation hole where an organiser-only route answers an
unauthenticated or non-owning principal, and a routing hole where a valid
canonical URL 404s — the minted-link dead-link failure mode recorded as
backstage lesson L2026-08-13-1220 and still live in the offline-pilot plan's
in-progress task-5.
Target: new `backend/api4competios/protected_routing_test.go`.
Covers `api4competios/api.go` `serveProtected` (72.3%, 76 uncovered statements
— the largest single uncovered block in the repository) and `validWithdraw`
(0.0%).
Acceptance: every protected route in the table is reachable with a valid
principal and returns the mapped status for a missing principal, a malformed
path segment, and an unknown method; a withdrawal command failing validation is
rejected before the application is called.
Estimate: ~110 statements, **+0.40pp**.

### Task 7: Organiser event routes and owner-space resolution

**Id:** task-7
**Verifies:** event-and-tournament-model#ac:finite-canonical-routing-and-collision-registry
**Depends-On:** —
**Status:** planning

Behaviour protected: organiser event routes resolve a desk reference and the
caller's owning Spaces before dispatching; a caller who owns no Space must not
learn whether an Event exists. Regression caught: cross-tenant leakage through
organiser paging, or an organiser locked out of their own event list.
Target: new `backend/api4competios/event_api_routing_test.go`.
Covers `api4competios/event_api.go` `serveOrganiserEvents` (60.8%, 38
uncovered) and `serveEventOwnerSpaces` (11.1% — 16 of 18 statements
uncovered).
Acceptance: a principal with no owning Space gets the same response shape for
an existing and a non-existing event; a valid desk reference dispatches with
the parsed identifiers intact; an unparseable desk reference is rejected before
dispatch.
Estimate: ~50 statements, **+0.18pp**.

### Task 8: Registration failure receipts and per-child resume

**Id:** task-8
**Verifies:** event-and-tournament-model#ac:event-registration-resumes-per-tournament-outcomes
**Depends-On:** —
**Status:** planning

Behaviour protected: the bounded multi-tournament registration command is
idempotent per child. A failed child records a durable failure detail so a
retry resumes only that child, in stable ascending order, while succeeded
children replay their original outcome. Regression caught: a participant
retrying after one tournament failed gets entered twice into the one that
succeeded, or the failure detail is lost and the retry silently does nothing.
Target: new `backend/competios/event_registration_failure_test.go`.
Covers `competios/event_registration_service.go` `failedRegistrationOutcome`
(0.0%), `registrationFailureDetail` (0.0%), `resolveRegistrationChild`
(66.7%), `dispatchDirectChild` (66.7%), `dispatchBookOnlineChild` (70.0%),
`bookOnlineChildOutcome` (72.7%), `contractEnrolmentPolicy` (60.0%).
Acceptance: a two-child submission where the second child fails returns a
failure detail naming that child; the retry replays the first child's outcome
without a second Entry and re-attempts only the second; children are always
dispatched in ascending tournament-ID order.
Estimate: ~60 statements, **+0.22pp**.

### Task 9: Book Online confirmation and late payment

**Id:** task-9
**Verifies:** external-competition-coordination#ac:exact-booking-confirmation-creates-one-entry
**Depends-On:** —
**Status:** planning

Behaviour protected: a trusted booking confirmation, bound to a durable booking
ID and offer checksum, creates exactly one Entry; a re-delivered confirmation
returns the same Entry; a confirmation arriving after the hold expired records
a late payment and creates no Entry. Competios must never re-make the
provider's capacity decision. Regression caught: the "charged but not entered"
and "charged twice" failure class, the sharpest money bug in the codebase.
Target: new `backend/competios/event_registration_book_online_edges_test.go`.
Covers `competios/event_registration_book_online.go` `ValidateBookOnlineEntry`
(68.2%), `ConfirmBookOnlineEntry` (69.0%),
`ValidateBookOnlineEntryCancellation` (72.2%), `recordLatePayment` (75.0%),
`bookOnlineTarget` (68.8%), `latestRegistrationTime` (66.7%).
Acceptance: a double-delivered confirmation yields one Entry and one receipt; a
confirmation whose offer checksum differs from the accepted snapshot is
rejected without creating an Entry; a confirmation past `expiresAt` records the
late payment and leaves the Entry count at zero.
Estimate: ~45 statements, **+0.16pp**.

### Task 10: Series slug identity, catalogue paging and redaction sweep

**Id:** task-10
**Verifies:** event-and-tournament-model#ac:finite-canonical-routing-and-collision-registry
**Depends-On:** —
**Status:** complete
**Implemented-by:** fecb47e

Behaviour protected: the slug-to-ID join is the protected identity boundary
behind every public Series URL, and the redaction sweep must return exactly the
records whose retention has elapsed. Regression caught: one Series' private
data served under another's slug, a catalogue page that skips or repeats
entries across cursors, or private data outliving its retention because the
due-scan silently returns nothing.
Target: new `backend/dal4competios/series_slug_identity_test.go`.
Covers `dal4competios/series_repository.go` `GetSeriesBySlug` (0.0%, 19
statements), `ScanPrivateDataRedactionDue` (0.0%), `createSeries` (73.2%),
`ListSeriesCataloguePage` (59.5%), `UpdateSeries` (70.6%),
`EnsureSeriesCatalogueBootstrap` (78.0%).
Acceptance: an unknown slug returns the not-found error and never a zero-value
Series; two slugs colliding on normalisation cannot both bind; paging the
catalogue with the returned cursor visits every record exactly once; the
redaction scan returns a record at its retention boundary and not before.
Estimate: ~90 statements, **+0.33pp**.

### Task 11: Edition target competition and slug resolution

**Id:** task-11
**Verifies:** event-and-tournament-model#ac:create-series-seeds-exact-totals-once
**Depends-On:** —
**Status:** complete
**Implemented-by:** 2a2b20f

Behaviour protected: an Edition binds to exactly one target Competition,
write-once, and the edition-slug join is scoped to its Space. Regression
caught: one Competition adopted by two Editions, so season standings are
computed from a competition belonging to a different season.
Target: new `backend/dal4competios/reference_bootstrap_edition_test.go`.
Covers `dal4competios/reference_bootstrap_repository.go`
`ResolveEditionIDBySlug` (0.0%, 20 statements) and
`EnsureEditionTargetCompetition` (74.6%, 29 uncovered).
Acceptance: a second `EnsureEditionTargetCompetition` with a different target
is refused and the first binding survives; the same target is idempotent; a
slug resolved under the wrong `SpaceID` returns not-found rather than the other
Space's Edition.
Estimate: ~49 statements, **+0.18pp**.

### Task 12: Waitlist ordering, seeding and entry-lifecycle history

**Id:** task-12
**Verifies:** event-and-tournament-model#ac:event-mixes-free-and-paid-tournament-offers
**Depends-On:** —
**Status:** complete
**Implemented-by:** 01c7e6a

Behaviour protected: capacity and waitlist position are derived from the
recorded attempt history, deterministically, and never from current membership;
seeding order is a pure function of that history. Regression caught: a
withdrawal promotes the wrong person off the waitlist, or two runs of the same
tournament seed differently — both visible to participants, and both look
unarguable when wrong.
Target: new `backend/competios/waitlist_and_seeding_order_test.go`.
Covers `competios/managed_entry_lifecycle.go` `managedWaitlistPositions`
(75.3%) and `reconstructManagedEntryAttempts` (84.3%); `competios/seeding.go`
`seedOrder` (34.6% — 17 of 26 statements uncovered);
`competios/entry_lifecycle.go` `validEntryLifecycleHistory` (71.0%).
Acceptance: reconstructing positions from a shuffled attempt log yields the
same order as from the ordered log; a withdrawal promotes the earliest
waitlisted attempt and no other; a history with a promotion recorded before its
attempt is rejected as invalid rather than silently reordered.
Estimate: ~70 statements, **+0.25pp**.

### Task 13: Qualified-roster correction and post-lock adjudication

**Id:** task-13
**Verifies:** event-and-tournament-model#ac:assignment-and-reattachment-are-final
**Depends-On:** —
**Status:** complete
**Implemented-by:** f675619 (competios-cov-fences)
**Note:** Roster correction + post-lock adjudication: started-contest refusal, cross-contest adjudication-ID uniqueness, forfeit/withdrawal matching.

Behaviour protected: correcting a qualified roster replaces only entries whose
lineups are still safe to change, and a post-lock withdrawal must be resolved
by an appended adjudication (forfeit, replay or void) rather than an edit.
Regression caught: the live offline pilot's correction path — an organiser
fixing a wrong result rewrites the bracket instead of appending an audited
adjudication, and the public bracket in the demo loses its trail.
Target: new `backend/competios/roster_correction_adjudication_test.go`.
Covers `competios/qualified_event_roster_correction.go`
`replaceQualifiedEntryAndSafeLineups` (28.6% — 15 of 21 statements uncovered)
and `ApplyQualifiedEventRosterCorrection` (75.9%);
`competios/adjudication.go` `hasPostLockWithdrawalForContestAt` (57.1%),
`adjudicationIDExists` (66.7%), `validAdjudicatedPlacements` (81.0%);
`competios/organiser_result.go` `recordOrganiserResultAtVersion` (58.3%).
Acceptance: a correction touching an entry whose lineup is already locked is
refused, and the lineups of untouched contests are byte-identical afterwards; a
duplicate adjudication ID is rejected; a forfeit that does not match a recorded
post-lock withdrawal is rejected.
Estimate: ~65 statements, **+0.24pp**.

### Task 14: Organiser operation exact recovery

**Id:** task-14
**Verifies:** competition-drafts-and-presentation#ac4
**Depends-On:** —
**Status:** planning

Behaviour protected: an organiser operation interrupted between commit and
response recovers its exact prior outcome on retry rather than re-executing.
Regression caught: an organiser refreshing after a timeout runs the operation a
second time — the durable-business-ID idempotency guarantee stated in
`AGENTS.md` failing at the application layer, where it is easiest to miss.
Target: new `backend/api4competiosapp/organiser_operation_recovery_test.go`.
Covers `api4competiosapp/organiser_operations.go` `ExecuteOrganiserOperation`
(67.9%) and `recoverExact` (74.6%);
`api4competiosapp/organiser_operation_facts.go`
`DeriveOrganiserOperationSelections` (63.9%), `deriveQualificationSelection`
(69.0%), `relationMatchesCorrectionPlan` (0.0%).
Acceptance: replaying a completed operation returns the recorded outcome and
the underlying service is never called a second time; replaying with a changed
selection is rejected as a conflict; a plan whose relation no longer matches
the stored correction is refused rather than reinterpreted.
Estimate: ~60 statements, **+0.22pp**.

### Task 15: Legacy competition wrapper migration

**Id:** task-15
**Verifies:** event-and-tournament-model#ac:legacy-wrapper-migration-preserves-history-and-redaction
**Depends-On:** —
**Status:** complete
**Implemented-by:** c2ae2c1

Behaviour protected: migrating a pre-Event Competition into an
Event/Tournament wrapper maps rather than copies its state, preserves history
and redaction timers, and never adopts one Competition twice. Regression
caught: the cutover this Feature is mid-flight on quietly duplicating or
truncating the history of competitions that already exist in production.
Target: new `backend/competios/legacy_migration_test.go`.
Covers `competios/event_service.go` `MigrateLegacyCompetition` (69.0%, 22
uncovered). The `dal4competios/event_repository.go`
`EnsureLegacyCompetitionWrapper` twin (68.4%) is exercised through the existing
repository conformance suite; extend that suite's case list rather than adding
a second file in `dal4competios`.
Acceptance: migrating twice returns the original wrapper and creates no second
Tournament; a Competition already adopted by another Event is refused; the
migrated wrapper's redaction timestamp equals the source competition's, not
`now`.
Estimate: ~40 statements, **+0.14pp**.

### Task 16: Rate limiter legacy stored records fail closed

**Id:** task-16
**Verifies:** —
**Depends-On:** —
**Status:** complete
**Implemented-by:** 7fed8fc

Behaviour protected: a persisted rate-limit record from the pre-rotation schema
is accepted only if its keyed signature verifies under the legacy signing
scheme and every rotation-era field is absent; anything else is rejected.
Regression caught: a tampered or corrupt legacy record failing *open* and
lifting the rate limit on a public endpoint — a denial-of-service and
cost-exposure hole that no existing test would notice.
Target: new `backend/dal4competios/rate_limiter_legacy_test.go`.
Covers `dal4competios/rate_limiter.go` `legacyRecordSignature` (0.0%) and
`validLegacyStoredRecord` (0.0%).
Acceptance: a well-formed legacy record round-trips and is accepted; flipping
any signed field, or populating any rotation-era field (`PolicyDigest`,
`PolicyVersion`, `MaxRequests`, `RetentionNanos`), rejects it; a legacy record
whose `RetireAt` does not equal `BucketStart` plus retention is rejected.
Estimate: ~25 statements, **+0.09pp**.

### Task 17: Production factory refuses partial composition

**Id:** task-17
**Verifies:** —
**Depends-On:** —
**Status:** complete
**Implemented-by:** 20ff5c6

Behaviour protected: the production factory owns every durable Competios
repository and, in its own words, "cannot silently fall back to memory state" —
a missing injected port must fail construction, not degrade. Regression caught:
a host deploying with one port unwired and Competios running on memory state in
production, losing every write on the next instance restart.
Target: new `backend/production/factory_composition_test.go`.
Covers `production/factory.go` `New` (71.1%, 26 uncovered) and
`ProjectPendingAttendance` (0.0%);
`api4competiosapp/production_adapters.go` `materializeConfiguredEditions`
(41.9% — 18 of 31 statements uncovered) and `validateDocumentActions` (38.1%).
Acceptance: `New` returns an error naming the missing port for each required
`Config` field left nil, and returns no partially constructed value; a
configured edition whose public document fails `ValidatePublicDocument` aborts
construction rather than materialising.
Estimate: ~55 statements, **+0.20pp**.

### Task 18: Reviewer queue authorises before it reads

**Id:** task-18
**Verifies:** —
**Depends-On:** —
**Status:** complete
**Implemented-by:** 7fed8fc

Behaviour protected: `ReviewerQueue` authorises before reading the aggregate,
so a caller who lost review authority cannot infer whether a Series or
application exists from paging behaviour, and the `afterCreatorID` boundary
stays an internal value. Regression caught: an existence oracle — the exact
leak the function's own comment says it is defending against, with zero tests
behind it.
Target: new `backend/series/reviewer_queue_test.go`.
Covers `series/projection.go` `ReviewerQueue` (0.0%, 27 statements) and
`series/service.go` `ValidatePublicDocument` (0.0%),
`validateCurrentApplicationPrivacyNotice` (0.0%).
Acceptance: an unauthorised caller gets `ErrUnauthorized` identically for an
existing and a non-existing Space, and the repository is never called; a
`limit` outside 1..100 is rejected; a public document failing version or field
validation is refused rather than truncated.
Estimate: ~30 statements, **+0.11pp**.

### Task 19: Re-baseline the coverage floor

**Id:** task-19
**Verifies:** —
**Depends-On:** 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18
**Status:** planning

Measure the landed aggregate and raise `min_test_coverage_percent` in
`.github/workflows/competios-ci.yml` to roughly one point below it, rounded
down to the nearest 0.5 — expected to be **80.0**, from a measured aggregate of
80.5–81.5. Record the measured number and the date in the comment above the
input, replacing the stale "Restore to 78.0 before the next Competios
milestone" note. The floor may only ever increase from there.
Acceptance: the comment states the measured aggregate and the date; the floor
is at least 79.5; CI is green with at least 0.5pp of margin.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/plan-specification*
