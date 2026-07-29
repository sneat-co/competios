package matchupstest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

// unsafeDraftRepository deliberately persists a submitted draft before its
// competition and gives every normal start a new draft. The shared suite must
// reject both partial-submit and duplicate-primary behaviour.
type unsafeDraftRepository struct {
	mu           sync.Mutex
	drafts       map[matchups.DraftID]*matchups.Draft
	competitions map[matchups.CompetitionID]*matchups.Competition
}

// overBoundaryCommandRejectingRepository models the legacy-boundary regression
// where an owner can cross the historical scan limit but every subsequent
// command is rejected even though a direct ledger is available.
type overBoundaryCommandRejectingRepository struct {
	*memoryrepo.Repository
}

// overBoundaryReplayRejectingRepository models a bounded-scan implementation
// that incorrectly rejects an already authoritative ledger-backed retry after
// the owner crosses the legacy scan limit.
type overBoundaryReplayRejectingRepository struct {
	*memoryrepo.Repository
	mu              sync.Mutex
	seedReplayCalls int
}

// outcomeAliasingDraftRepository models the exact regression in which an
// additive command-result reader caches snapshot pointers it also returns to
// callers.
type outcomeAliasingDraftRepository struct {
	*memoryrepo.Repository
	started    *matchups.DraftCreationReceipt
	additional *matchups.DraftCreationReceipt
	switched   *matchups.DraftMutationResult
	submitted  *matchups.DraftMutationResult
}

// replayHookLeakingRepository models an adapter that returns a correct replay
// result but still reaches an armed persistence boundary. The conformance must
// reject that false-green implementation independently of outcome semantics.
type replayHookLeakingRepository struct {
	*memoryrepo.Repository
	hook      func(string) error
	operation string
}

// expiryReplayBypassingRepository models the stale-success regression where an
// adapter returns its cached update outcome before evaluating the deterministic
// expiry boundary.
type expiryReplayBypassingRepository struct {
	*memoryrepo.Repository
	updated *matchups.DraftMutationOutcome
}

type expirySubmitReplayBypassingRepository struct {
	*memoryrepo.Repository
	submitted *matchups.DraftSubmissionOutcome
}

// targetPrimaryClosingClaimRepository models the exact M3 regression where
// claim succeeds but then closes the authenticated actor's unrelated primary.
type targetPrimaryClosingClaimRepository struct {
	*memoryrepo.Repository
}

// rollbackLeakingClaimRepository models an adapter that commits the claim and
// then reports a before-commit failure. Retry alone can make this corruption
// look healthy, so M3 conformance must inspect state before retrying.
type rollbackLeakingClaimRepository struct {
	*memoryrepo.Repository
	hook func(string) error
}

func (r *rollbackLeakingClaimRepository) ClaimAndSubmitDraft(
	ctx context.Context,
	command matchups.DraftClaimAndSubmitCommand,
	now time.Time,
) (matchups.DraftSubmissionOutcome, error) {
	point := "before-write:claim-source-owner:remove"
	if r.hook != nil {
		if injected := r.hook(point); injected != nil {
			outcome, err := r.Repository.ClaimAndSubmitDraft(ctx, command, now)
			if err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			return outcome, injected
		}
	}
	return r.Repository.ClaimAndSubmitDraft(ctx, command, now)
}

func (r *targetPrimaryClosingClaimRepository) ClaimAndSubmitDraft(
	ctx context.Context,
	command matchups.DraftClaimAndSubmitCommand,
	now time.Time,
) (matchups.DraftSubmissionOutcome, error) {
	outcome, err := r.Repository.ClaimAndSubmitDraft(ctx, command, now)
	if err != nil || outcome.Replayed {
		return outcome, err
	}
	target, err := command.Target.AuthenticatedPrincipal()
	if err != nil {
		return outcome, err
	}
	primary, err := r.GetPrimaryDraft(ctx, target, "chess-raiders", now)
	if err != nil {
		return outcome, err
	}
	_, err = r.SubmitDraft(ctx, matchups.DraftSubmitCommand{
		CommandID:                "unsafe-close-target-primary",
		Principal:                target,
		Target:                   primary.ID,
		ExpectedAggregateVersion: primary.AggregateVersion,
	}, now.Add(time.Second))
	return outcome, err
}

func (r *expiryReplayBypassingRepository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	if command.CommandID == "expiry-ledger-update" && r.updated != nil {
		outcome := matchups.CloneDraftMutationOutcome(*r.updated)
		outcome.Replayed = true
		return outcome, nil
	}
	outcome, err := r.Repository.UpdateDraft(ctx, command, now)
	if err == nil && command.CommandID == "expiry-ledger-update" {
		cloned := matchups.CloneDraftMutationOutcome(outcome)
		r.updated = &cloned
	}
	return outcome, err
}

func (r replayHookLeakingRepository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	outcome, err := r.Repository.StartOrResumeDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "start" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r replayHookLeakingRepository) CreateAdditionalDraft(ctx context.Context, command matchups.CreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	outcome, err := r.Repository.CreateAdditionalDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "additional" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r replayHookLeakingRepository) MakePrimaryDraft(ctx context.Context, command matchups.MakePrimaryDraftCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	outcome, err := r.Repository.MakePrimaryDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "primary switch" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r replayHookLeakingRepository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	outcome, err := r.Repository.UpdateDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "update" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r replayHookLeakingRepository) AbandonDraft(ctx context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	outcome, err := r.Repository.AbandonDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "abandon" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r replayHookLeakingRepository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	outcome, err := r.Repository.SubmitDraft(ctx, command, now)
	if err == nil && outcome.Replayed && r.operation == "submit" && r.hook != nil {
		_ = r.hook("before-write:synthetic-replay-leak")
	}
	return outcome, err
}

func (r *expirySubmitReplayBypassingRepository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	if command.CommandID == "expiry-ledger-submit" && r.submitted != nil {
		outcome := matchups.CloneDraftSubmissionOutcome(*r.submitted)
		outcome.Replayed = true
		outcome.Draft.Replayed = true
		return outcome, nil
	}
	outcome, err := r.Repository.SubmitDraft(ctx, command, now)
	if err == nil && command.CommandID == "expiry-ledger-submit" {
		cloned := matchups.CloneDraftSubmissionOutcome(outcome)
		r.submitted = &cloned
	}
	return outcome, err
}

func (r *outcomeAliasingDraftRepository) GetDraftCreationReceipt(ctx context.Context, principal matchups.DraftPrincipal, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	if action == matchups.DraftCreationActionStartOrResume && commandID == "outcome-isolation-start" {
		if r.started != nil {
			return *r.started, nil
		}
		result, err := r.Repository.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
		if err == nil {
			r.started = &result
		}
		return result, err
	}
	if action == matchups.DraftCreationActionAdditional && commandID == "outcome-isolation-additional" {
		if r.additional != nil {
			return *r.additional, nil
		}
		result, err := r.Repository.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
		if err == nil {
			r.additional = &result
		}
		return result, err
	}
	return r.Repository.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
}

func (r *outcomeAliasingDraftRepository) GetDraftMutationResult(ctx context.Context, principal matchups.DraftPrincipal, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	if commandID == "outcome-isolation-switch" {
		if r.switched != nil {
			return *r.switched, nil
		}
		result, err := r.Repository.GetDraftMutationResult(ctx, principal, draftID, commandID)
		if err == nil {
			r.switched = &result
		}
		return result, err
	}
	if commandID == "outcome-isolation-submit" {
		if r.submitted != nil {
			return *r.submitted, nil
		}
		result, err := r.Repository.GetDraftMutationResult(ctx, principal, draftID, commandID)
		if err == nil {
			r.submitted = &result
		}
		return result, err
	}
	return r.Repository.GetDraftMutationResult(ctx, principal, draftID, commandID)
}

func (r *overBoundaryReplayRejectingRepository) CreateAdditionalDraft(ctx context.Context, command matchups.CreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	if command.CommandID == "legacy-limit-add-000" {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.seedReplayCalls++
		if r.seedReplayCalls > 1 {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
		}
	}
	return r.Repository.CreateAdditionalDraft(ctx, command, now)
}

func (r overBoundaryCommandRejectingRepository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	if command.CommandID == "legacy-limit-submit" {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraft
	}
	return r.Repository.SubmitDraft(ctx, command, now)
}

func (r *unsafeDraftRepository) StartOrResumeDraft(_ context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	draft, err := matchups.NewDraft(matchups.NewDraftInput{ID: command.DraftID, OwnerSubject: command.Principal.Subject, OwnerSpaceID: command.Principal.SpaceID, GameID: command.GameID, RulesetVersion: command.RulesetVersion, CreatedAt: now})
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	r.drafts[draft.ID] = draft
	return matchups.StartOrResumeDraftOutcome{DraftID: draft.ID, AggregateVersion: draft.AggregateVersion, ContentRevision: draft.ContentRevision, ExpiresAt: draft.ExpiresAt}, nil
}

func (r *unsafeDraftRepository) CreateAdditionalDraft(ctx context.Context, command matchups.CreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	return r.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand(command), now)
}

func (r *unsafeDraftRepository) MakePrimaryDraft(_ context.Context, _ matchups.MakePrimaryDraftCommand, _ time.Time) (matchups.DraftMutationOutcome, error) {
	return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraftCommand
}

func (r *unsafeDraftRepository) GetPrimaryDraft(_ context.Context, _ matchups.DraftPrincipal, _ string, _ time.Time) (*matchups.Draft, error) {
	return nil, matchups.ErrDraftNotFound
}

func (r *unsafeDraftRepository) GetDraft(_ context.Context, _ matchups.DraftPrincipal, draftID matchups.DraftID, _ time.Time) (*matchups.Draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return matchups.CloneDraft(r.drafts[draftID])
}

func (r *unsafeDraftRepository) ListDrafts(_ context.Context, _ matchups.DraftPrincipal, _ time.Time) ([]*matchups.Draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]*matchups.Draft, 0, len(r.drafts))
	for _, draft := range r.drafts {
		clone, err := matchups.CloneDraft(draft)
		if err != nil {
			return nil, err
		}
		result = append(result, clone)
	}
	return result, nil
}

func (r *unsafeDraftRepository) UpdateDraft(_ context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drafts[command.Target].Update(command, now)
}

func (r *unsafeDraftRepository) AbandonDraft(_ context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drafts[command.Target].Abandon(command, now)
}

func (r *unsafeDraftRepository) SubmitDraft(_ context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	submission, err := r.drafts[command.Target].Submit(command, now)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return matchups.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: submission.Outcome.CompetitionID}, nil
}

func (r *unsafeDraftRepository) Create(_ context.Context, competition *matchups.Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions[competition.ID] = competition
	return nil
}

func (r *unsafeDraftRepository) Get(_ context.Context, competitionID matchups.CompetitionID) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	competition := r.competitions[competitionID]
	if competition == nil {
		return nil, matchups.ErrCompetitionNotFound
	}
	return matchups.CloneCompetition(competition)
}

func (r *unsafeDraftRepository) Update(_ context.Context, competitionID matchups.CompetitionID, update func(*matchups.Competition) error) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	competition := r.competitions[competitionID]
	if competition == nil {
		return nil, matchups.ErrCompetitionNotFound
	}
	return competition, update(competition)
}

func TestDraftRepositoryConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckMultiDraftRepository(func(func(string) error) matchups.DraftRepository {
		return &unsafeDraftRepository{drafts: make(map[matchups.DraftID]*matchups.Draft), competitions: make(map[matchups.CompetitionID]*matchups.Competition)}
	})
	if len(violations) < 3 {
		t.Fatalf("unsafe draft repository produced %d violations, want at least 3: %v", len(violations), violations)
	}
}

func TestDraftRepositoryConformanceAcceptsMemoryImplementation(t *testing.T) {
	violations := CheckMultiDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	})
	if len(violations) != 0 {
		t.Fatalf("memory draft repository violations = %v", violations)
	}
}

func TestProvisionalConformanceRejectsTargetPrimaryClosure(t *testing.T) {
	violations := CheckProvisionalDraftRepository(func(func(string) error) matchups.DraftRepository {
		return &targetPrimaryClosingClaimRepository{Repository: memoryrepo.New()}
	})
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "claim replaced authenticated primary") {
			return
		}
	}
	t.Fatalf("target-primary-closing claim escaped conformance: %v", violations)
}

func TestProvisionalConformanceRejectsRollbackLeakBeforeRetry(t *testing.T) {
	violations := CheckProvisionalDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return &rollbackLeakingClaimRepository{
			Repository: memoryrepo.New(),
			hook:       hook,
		}
	})
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "changed source draft before retry") ||
			strings.Contains(violation.Error(), "exposed target draft before retry") {
			return
		}
	}
	t.Fatalf("rollback-leaking claim escaped conformance: %v", violations)
}

func TestLegacyScopedCommandBoundaryConformanceRejectsBrickingImplementation(t *testing.T) {
	violations := checkLegacyScopedCommandBoundary(func(func(string) error) matchups.DraftRepository {
		return overBoundaryCommandRejectingRepository{Repository: memoryrepo.New()}
	}, matchups.DraftPrincipal{Subject: "limit-negative-owner", SpaceID: "limit-negative-space"}, time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "over-limit submit") {
			return
		}
	}
	t.Fatalf("bricking legacy-boundary implementation escaped the specific conformance check: %v", violations)
}

func TestLegacyScopedCommandBoundaryConformanceRequiresLedgerBackedReplay(t *testing.T) {
	violations := checkLegacyScopedCommandBoundary(func(func(string) error) matchups.DraftRepository {
		return &overBoundaryReplayRejectingRepository{Repository: memoryrepo.New()}
	}, matchups.DraftPrincipal{Subject: "limit-replay-negative-owner", SpaceID: "limit-replay-negative-space"}, time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "ledger-backed over-limit replay") {
			return
		}
	}
	t.Fatalf("over-limit replay rejection escaped the exact positive conformance check: %v", violations)
}

func TestOutcomeIsolationConformanceRejectsAliasingImplementation(t *testing.T) {
	violations := checkRepositoryOutcomeIsolation(func(func(string) error) matchups.DraftRepository {
		return &outcomeAliasingDraftRepository{Repository: memoryrepo.New()}
	}, matchups.DraftPrincipal{Subject: "alias-negative-owner", SpaceID: "alias-negative-space"}, time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "start result after caller mutation") {
			return
		}
	}
	t.Fatalf("outcome-aliasing implementation escaped the exact isolation assertion: %v", violations)
}

func TestMilestoneTwoFaultConformanceRejectsHookBlindImplementation(t *testing.T) {
	violations := checkMilestoneTwoFaultRecovery(func(func(string) error) matchups.DraftRepository {
		// This implementation is otherwise a real repository, but it drops the
		// M2 hook entirely. The M2 assertions themselves (not M1's violation
		// count) must reject that missing crash-boundary evidence.
		return memoryrepo.New()
	}, matchups.DraftPrincipal{Subject: "m2-hook-owner", SpaceID: "m2-hook-space"}, time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC), errors.New("injected failure"))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "M2 fault discovery omitted all before-write/before-commit/after-commit points") {
			return
		}
	}
	t.Fatalf("M2 hook-blind implementation did not fail exact M2 discovery: %v", violations)
}

func TestReadOnlyReplayConformanceRejectsEveryHookLeakingCommand(t *testing.T) {
	checks := []struct {
		name  string
		check func(DraftRepositoryFactory, matchups.DraftPrincipal, time.Time) error
	}{
		{name: "start", check: checkStartReplayReadOnly},
		{name: "additional", check: checkAdditionalReplayReadOnly},
		{name: "primary switch", check: checkPrimarySwitchReplayReadOnly},
		{name: "update", check: checkUpdateReplayReadOnly},
		{name: "abandon", check: checkAbandonReplayReadOnly},
		{name: "submit", check: checkSubmitReplayReadOnly},
	}
	for _, test := range checks {
		t.Run(test.name, func(t *testing.T) {
			factory := func(hook func(string) error) matchups.DraftRepository {
				return replayHookLeakingRepository{
					Repository: memoryrepo.NewWithDraftFailureHook(nil),
					hook:       hook,
					operation:  test.name,
				}
			}
			err := test.check(
				factory,
				matchups.DraftPrincipal{Subject: "read-only-negative-owner", SpaceID: "read-only-negative-space"},
				time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC),
			)
			if err == nil || !strings.Contains(err.Error(), test.name+" replay reached physical-write/commit/post-commit hooks") {
				t.Fatalf("%s hook-leaking replay escaped its exact conformance check: %v", test.name, err)
			}
		})
	}
}

func TestUpdateExpiryReplayConformanceRejectsStaleLedgerOutcome(t *testing.T) {
	violations := checkLedgerBackedUpdateReplayExpiry(func(func(string) error) matchups.DraftRepository {
		return &expiryReplayBypassingRepository{Repository: memoryrepo.New()}
	}, matchups.DraftPrincipal{Subject: "expiry-replay-negative-owner", SpaceID: "expiry-replay-negative-space"}, time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "ledger-backed update replay at expiry") {
			return
		}
	}
	t.Fatalf("stale ledger outcome escaped the exact expiry conformance check: %v", violations)
}

func TestSubmitExpiryReplayConformanceRejectsStaleLedgerOutcome(t *testing.T) {
	violations := checkLedgerBackedSubmitReplayExpiry(func(func(string) error) matchups.DraftRepository {
		return &expirySubmitReplayBypassingRepository{Repository: memoryrepo.New()}
	}, matchups.DraftPrincipal{Subject: "expiry-submit-replay-negative-owner", SpaceID: "expiry-submit-replay-negative-space"}, time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "ledger-backed submit replay at expiry") {
			return
		}
	}
	t.Fatalf("stale submit ledger outcome escaped the exact expiry conformance check: %v", violations)
}

func TestMilestoneTwoFaultConformanceRequiresBothPrimaryDraftWrites(t *testing.T) {
	violations := checkMilestoneTwoFaultRecovery(func(hook func(string) error) matchups.DraftRepository {
		draftWrites := 0
		return memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
			if point == memoryrepo.DraftFailureBeforeDraftWrite {
				draftWrites++
				// The primary-switch discovery creates a primary and an
				// additional before it switches. Suppressing the fourth write
				// therefore hides only the previous-primary aggregate write.
				if draftWrites == 4 {
					return nil
				}
			}
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	}, matchups.DraftPrincipal{Subject: "m2-write-owner", SpaceID: "m2-write-space"}, time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC), errors.New("injected failure"))
	for _, violation := range violations {
		if strings.Contains(violation.Error(), "primary switch M2 fault discovery omitted one of both draft aggregate writes") {
			return
		}
	}
	t.Fatalf("M2 duplicate-draft-write blind implementation did not fail exact M2 discovery: %v", violations)
}
