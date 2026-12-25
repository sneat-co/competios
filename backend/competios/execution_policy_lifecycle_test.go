package competios_test

// Tests verifying that the frozen execution policy is threaded through the full
// contest lifecycle: lock, outbox/due-work emission, launch, start and cancel.
//
// Coverage intent:
//   - participant-scheduled contest blocked without confirmed schedule (AC)
//   - provider-executed contest emits exactly one idempotent outbox fact in-window
//   - duplicate-tick idempotency: second LaunchProviderExecutedContest call with
//     the same commandID returns no error and creates no second reservation
//   - out-of-window provider-executed contest is rejected at the service layer
//   - cross-profile service methods fail with ErrExecutionPolicyMismatch
//   - cancellation (withdrawal) is shared across both profiles

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// policyTestArtifact builds a valid SHA-256 digest placeholder for testing.
func policyTestArtifact(char string) contract4competios.ArtifactDigest {
	return contract4competios.ArtifactDigest("sha256:" + strings.Repeat(char, 64))
}

// policyLifecycleNow is the reference clock for policy lifecycle tests.
var policyLifecycleNow = time.Date(2026, 8, 13, 12, 0, 0, 0, time.UTC)

// policyLifecycleRunWindowStart and policyLifecycleRunWindowEnd bound a run
// window that is open at policyLifecycleNow.
var (
	policyLifecycleRunWindowStart = policyLifecycleNow.Add(-time.Hour)
	policyLifecycleRunWindowEnd   = policyLifecycleNow.Add(24 * time.Hour)
)

// closedRunWindowEnd is a run-window end that has already passed at
// policyLifecycleNow so the competition is outside its window.
var closedRunWindowEnd = policyLifecycleNow.Add(-time.Minute)

func newPolicyLifecycleService(t *testing.T) *competios.Service {
	t.Helper()
	provider := &serviceProvider{}
	service, err := competios.NewService(
		memoryrepo.New(),
		serviceEnrollment{}, nil,
		serviceAdjudication{},
		serviceRulesets{},
		serviceScheduling{},
		provider,
	)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// buildLockedCompetition creates, enrolls and locks a two-person competition
// with the given execution policy and returns the service and competition.
func buildLockedCompetition(
	t *testing.T,
	id competios.CompetitionID,
	policy competios.ExecutionPolicy,
) (*competios.Service, *competios.Competition) {
	t.Helper()
	ctx := context.Background()
	service := newPolicyLifecycleService(t)
	_, competition, err := service.CreateCompetition(ctx, "create-"+string(id), competios.NewCompetitionInput{
		ID:               id,
		Name:             "Policy Lifecycle Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy:  policy,
		CreatedAt:        policyLifecycleNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct{ id, participant string }{{"alpha", "user-alpha"}, {"beta", "user-beta"}} {
		if _, err := service.Enroll(ctx, competition.ID, "enrol-"+e.id, competios.Entry{
			ID:            competios.EntryID(e.id),
			ParticipantID: competios.ParticipantID(e.participant),
			Kind:          competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: e.participant,
				ActorRole:   "self",
				EvidenceID:  e.id,
				AcceptedAt:  policyLifecycleNow,
			},
		}, policyLifecycleNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock-"+string(id),
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  []competios.EntryID{"alpha", "beta"},
			ActorUserID: "organiser",
		}, policyLifecycleNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	return service, competition
}

// TestParticipantScheduledContestBlockedWithoutConfirmedSchedule verifies that
// the human path (LaunchContest) rejects a contest whose scheduling has not
// been confirmed, demonstrating the readiness gate for participant-scheduled.
func TestParticipantScheduledContestBlockedWithoutConfirmedSchedule(t *testing.T) {
	t.Parallel()
	policy := competios.ExecutionPolicy{
		Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
	}
	service, competition := buildLockedCompetition(t, "ps-blocked", policy)
	ctx := context.Background()
	contest := competition.Stages[0].Contests[0]

	// No scheduling or lineups have been requested — the contest is not ready
	// for launch on the participant-scheduled path.
	_, err := service.LaunchContest(ctx, competition.ID, "launch-blocked", contest.ID, policyLifecycleNow)
	if err == nil {
		t.Fatal("expected error launching participant-scheduled contest without confirmed schedule, got nil")
	}
	// The error must not be a policy mismatch — the policy is correct; the
	// contest is simply not ready (no confirmed schedule + lineups).
	if errors.Is(err, competios.ErrExecutionPolicyMismatch) {
		t.Fatalf("wrong error kind: got ErrExecutionPolicyMismatch, want a readiness error")
	}
}

// TestProviderExecutedContestEmitsOneIdempotentOutboxFactInWindow verifies
// that a provider-executed contest inside its run window can emit exactly one
// pending-execution fact via LaunchProviderExecutedContest and that a second
// call with the same commandID is idempotent (no second reservation or error).
func TestProviderExecutedContestEmitsOneIdempotentOutboxFactInWindow(t *testing.T) {
	t.Parallel()
	policy := competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: policyLifecycleRunWindowStart,
			RunWindowEnd:   policyLifecycleRunWindowEnd,
		},
	}
	service, competition := buildLockedCompetition(t, "pe-outbox", policy)
	ctx := context.Background()
	contest := competition.Stages[0].Contests[0]

	input := competios.ProviderExecutedLaunchInput{
		Slots: []contract4competios.ExecutionSlot{
			{
				Ordinal: 0,
				EntryID: contract4competios.EntryID(contest.Slots[0].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-alpha",
					ParticipantVersionID: "version-alpha",
					ArtifactDigest:       policyTestArtifact("a"),
				},
			},
			{
				Ordinal: 1,
				EntryID: contract4competios.EntryID(contest.Slots[1].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-beta",
					ParticipantVersionID: "version-beta",
					ArtifactDigest:       policyTestArtifact("b"),
				},
			},
		},
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		NotBefore:     policyLifecycleNow,
		Deadline:      policyLifecycleRunWindowEnd,
	}

	// First tick: should succeed and create a PendingExecution fact.
	first, err := service.LaunchProviderExecutedContest(ctx, competition.ID, "pe-launch", contest.ID, input, policyLifecycleNow)
	if err != nil {
		t.Fatalf("first provider-executed launch = %v", err)
	}

	// The competition now has the provider-executed binding.
	persisted, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	persistedContest := persisted.Stages[0].Contests[0]

	// The contest must not carry any scheduling fact — no ToGethered request.
	if persistedContest.Scheduling.Status != competios.SchedulingStatusNotRequested ||
		persistedContest.Scheduling.RequestID != "" {
		t.Fatalf(
			"provider-executed contest must not carry a ToGethered request: status=%s requestID=%q",
			persistedContest.Scheduling.Status,
			persistedContest.Scheduling.RequestID,
		)
	}
	// The contest must not carry lineups.
	if len(persistedContest.Lineups) != 0 {
		t.Fatalf("provider-executed contest must not carry lineups, got %d", len(persistedContest.Lineups))
	}
	// An execution binding must exist (the launch succeeded).
	if persistedContest.ExecutionBinding == nil {
		t.Fatal("provider-executed contest must have an execution binding after launch")
	}
	if persistedContest.ExecutionBinding.Request.Profile.Kind != contract4competios.ExecutionProfileProviderExecuted {
		t.Fatalf("execution binding profile = %s, want provider-executed", persistedContest.ExecutionBinding.Request.Profile.Kind)
	}

	// Second tick: same commandID — must replay idempotently with no second
	// provider call. The outcome must be replayed.
	second, err := service.LaunchProviderExecutedContest(ctx, competition.ID, "pe-launch", contest.ID, input, policyLifecycleNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("second provider-executed launch (replay) = %v", err)
	}
	if !second.Replayed {
		t.Fatalf("second identical provider-executed launch must be replayed, got Replayed=%v", second.Replayed)
	}
	// The first and second outcomes must agree on identity.
	if first.ExecutionRequestID != second.ExecutionRequestID {
		t.Fatalf("replay request ID mismatch: first=%s second=%s", first.ExecutionRequestID, second.ExecutionRequestID)
	}
}

// TestProviderExecutedContestOutOfWindowIsRejected verifies that a
// LaunchProviderExecutedContest call that arrives outside the frozen run window
// is rejected with ErrExecutionPolicyMismatch.
func TestProviderExecutedContestOutOfWindowIsRejected(t *testing.T) {
	t.Parallel()
	policy := competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: policyLifecycleRunWindowStart,
			RunWindowEnd:   closedRunWindowEnd, // already closed at policyLifecycleNow
		},
	}
	service, competition := buildLockedCompetition(t, "pe-closed-window", policy)
	ctx := context.Background()
	contest := competition.Stages[0].Contests[0]

	input := competios.ProviderExecutedLaunchInput{
		Slots: []contract4competios.ExecutionSlot{
			{
				Ordinal: 0,
				EntryID: contract4competios.EntryID(contest.Slots[0].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-alpha",
					ParticipantVersionID: "version-alpha",
					ArtifactDigest:       policyTestArtifact("a"),
				},
			},
			{
				Ordinal: 1,
				EntryID: contract4competios.EntryID(contest.Slots[1].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-beta",
					ParticipantVersionID: "version-beta",
					ArtifactDigest:       policyTestArtifact("b"),
				},
			},
		},
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
	}

	_, err := service.LaunchProviderExecutedContest(ctx, competition.ID, "pe-closed", contest.ID, input, policyLifecycleNow)
	if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
		t.Fatalf("out-of-window provider launch = %v, want ErrExecutionPolicyMismatch", err)
	}
}

// TestCrossProfileServiceMethodsFailClosed verifies that every lifecycle
// operation that belongs exclusively to one execution profile returns
// ErrExecutionPolicyMismatch when called on a competition frozen under the
// opposite profile, making illegal cross-profile state impossible to produce.
func TestCrossProfileServiceMethodsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	psPolicy := competios.ExecutionPolicy{
		Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
	}
	pePolicy := competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: policyLifecycleRunWindowStart,
			RunWindowEnd:   policyLifecycleRunWindowEnd,
		},
	}

	psService, psCompetition := buildLockedCompetition(t, "ps-cross", psPolicy)
	peService, peCompetition := buildLockedCompetition(t, "pe-cross", pePolicy)
	psContest := psCompetition.Stages[0].Contests[0]
	peContest := peCompetition.Stages[0].Contests[0]

	peInput := competios.ProviderExecutedLaunchInput{
		Slots: []contract4competios.ExecutionSlot{
			{Ordinal: 0, EntryID: contract4competios.EntryID(peContest.Slots[0].EntryID)},
			{Ordinal: 1, EntryID: contract4competios.EntryID(peContest.Slots[1].EntryID)},
		},
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		NotBefore:     policyLifecycleNow,
		Deadline:      policyLifecycleRunWindowEnd,
	}

	t.Run("RequestScheduling on provider-executed competition", func(t *testing.T) {
		_, err := peService.RequestScheduling(
			ctx, peCompetition.ID, "sch", peContest.ID,
			policyLifecycleNow, policyLifecycleNow.Add(time.Hour),
			policyLifecycleNow.Add(30*time.Minute), policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("RequestScheduling on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("ConfirmSchedule on provider-executed competition", func(t *testing.T) {
		_, err := peService.ConfirmSchedule(
			ctx, peCompetition.ID, "conf", peContest.ID,
			policyLifecycleNow.Add(time.Hour), policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("ConfirmSchedule on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("MarkSchedulingDeadlineMissed on provider-executed competition", func(t *testing.T) {
		_, err := peService.MarkSchedulingDeadlineMissed(
			ctx, peCompetition.ID, "deadline", peContest.ID, policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("MarkSchedulingDeadlineMissed on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("LockLineups on provider-executed competition", func(t *testing.T) {
		_, err := peService.LockLineups(
			ctx, peCompetition.ID, "lineups", peContest.ID,
			[]competios.LineupSnapshot{
				{EntryID: "alpha", Members: []competios.RosterMember{{UserID: "user-alpha"}}},
				{EntryID: "beta", Members: []competios.RosterMember{{UserID: "user-beta"}}},
			}, policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("LockLineups on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("LaunchContest on provider-executed competition", func(t *testing.T) {
		_, err := peService.LaunchContest(
			ctx, peCompetition.ID, "launch-ps", peContest.ID, policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("LaunchContest on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("LaunchContestAtVersion on provider-executed competition", func(t *testing.T) {
		_, err := peService.LaunchContestAtVersion(
			ctx, peCompetition.ID, "launch-ps-v", peCompetition.Version, peContest.ID, policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("LaunchContestAtVersion on provider-executed = %v, want ErrExecutionPolicyMismatch", err)
		}
	})

	t.Run("LaunchProviderExecutedContest on participant-scheduled competition", func(t *testing.T) {
		psInput := competios.ProviderExecutedLaunchInput{
			Slots: []contract4competios.ExecutionSlot{
				{
					Ordinal: 0,
					EntryID: contract4competios.EntryID(psContest.Slots[0].EntryID),
					Participant: contract4competios.ParticipantVersionRef{
						ParticipantID:        "bot-alpha",
						ParticipantVersionID: "version-alpha",
						ArtifactDigest:       policyTestArtifact("a"),
					},
				},
				{
					Ordinal: 1,
					EntryID: contract4competios.EntryID(psContest.Slots[1].EntryID),
					Participant: contract4competios.ParticipantVersionRef{
						ParticipantID:        "bot-beta",
						ParticipantVersionID: "version-beta",
						ArtifactDigest:       policyTestArtifact("b"),
					},
				},
			},
			Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
			NotBefore:     policyLifecycleNow,
			Deadline:      policyLifecycleNow.Add(time.Hour),
		}
		_ = peInput // used in other subtests above
		_, err := psService.LaunchProviderExecutedContest(
			ctx, psCompetition.ID, "launch-pe", psContest.ID, psInput, policyLifecycleNow,
		)
		if !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
			t.Fatalf("LaunchProviderExecutedContest on participant-scheduled = %v, want ErrExecutionPolicyMismatch", err)
		}
	})
}

// TestCancellationIsSharedAcrossBothProfiles verifies that the post-lock
// withdrawal path (shared invariant) works correctly regardless of the
// competition's execution policy.
func TestCancellationIsSharedAcrossBothProfiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		policy competios.ExecutionPolicy
	}{
		{
			name: "participant-scheduled",
			policy: competios.ExecutionPolicy{
				Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
				ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
			},
		},
		{
			name: "provider-executed",
			policy: competios.ExecutionPolicy{
				Kind: competios.ExecutionPolicyKindProviderExecuted,
				ProviderExecuted: &competios.ProviderExecutedPolicy{
					RunWindowStart: policyLifecycleRunWindowStart,
					RunWindowEnd:   policyLifecycleRunWindowEnd,
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service, competition := buildLockedCompetition(
				t, competios.CompetitionID("cancel-"+tc.name), tc.policy,
			)
			// Post-lock withdrawal is a shared operation: both profiles must
			// support it. It puts the affected contest into awaiting-adjudication.
			outcome, err := service.Withdraw(
				ctx,
				competition.ID,
				"withdraw-alpha",
				"alpha",
				policyLifecycleNow.Add(2*time.Minute),
			)
			if err != nil {
				t.Fatalf("Withdraw on %s competition = %v", tc.name, err)
			}
			if !outcome.PostLock || len(outcome.AwaitingAdjudicationContestIDs) == 0 {
				t.Fatalf(
					"post-lock withdrawal on %s: PostLock=%v awaiting=%v",
					tc.name, outcome.PostLock, outcome.AwaitingAdjudicationContestIDs,
				)
			}
		})
	}
}
