package competios

// AC: automated-execution-preserves-human-scheduling
//
// Given one participant-scheduled contest without a trusted confirmed time and
// one eligible provider-executed contest in its run window, when each is
// offered for launch, then the human contest remains blocked, the automated
// contest may enter its provider outbox without a ToGethered fact, and neither
// policy can be changed after competition terms freeze.

import (
	"errors"
	"testing"
	"time"
)

// TestAutomatedExecutionPreservesHumanScheduling is the conformance test for
// competitions#ac:automated-execution-preserves-human-scheduling.
func TestAutomatedExecutionPreservesHumanScheduling(t *testing.T) {
	t.Parallel()
	t.Run("participant-scheduled contest is blocked without confirmed schedule", func(t *testing.T) {
		// Given: a locked participant-scheduled competition with no confirmed start time.
		competition := newTestCompetitionWithPolicy(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1},
			ExecutionPolicy{Kind: ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &ParticipantScheduledPolicy{}})
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)

		contest := &competition.Stages[0].Contests[0]

		// The contest has no confirmed schedule and no lineups.
		if contest.Scheduling.Status != SchedulingStatusNotRequested {
			t.Fatalf("pre-condition: want no scheduling, got %s", contest.Scheduling.Status)
		}
		if len(contest.Lineups) != 0 {
			t.Fatalf("pre-condition: want no lineups, got %d", len(contest.Lineups))
		}

		// When: a participant-scheduled execution request is attempted.
		// Then: the contest remains blocked — no request can be built.
		_, buildErr := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch-blocked", nil)
		if !errors.Is(buildErr, ErrInvalidCommand) {
			t.Fatalf("participant-scheduled launch without confirmed schedule = %v, want ErrInvalidCommand", buildErr)
		}

		// The competition is still valid.
		assertCompetitionValid(t, competition)
	})

	t.Run("provider-executed contest is eligible for outbox inside run window", func(t *testing.T) {
		// Given: a locked provider-executed competition whose run window is open.
		runWindowStart := testNow.Add(-time.Hour)
		runWindowEnd := testNow.Add(24 * time.Hour)
		policy := ExecutionPolicy{
			Kind: ExecutionPolicyKindProviderExecuted,
			ProviderExecuted: &ProviderExecutedPolicy{
				RunWindowStart: runWindowStart,
				RunWindowEnd:   runWindowEnd,
			},
		}
		competition := newTestCompetitionWithPolicy(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}, policy)
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)

		contest := &competition.Stages[0].Contests[0]

		// The contest has no scheduling or lineups (required by provider-executed policy).
		if contest.Scheduling.Status != SchedulingStatusNotRequested || len(contest.Lineups) != 0 {
			t.Fatalf("pre-condition: provider-executed contest must have no scheduling/lineups, got status=%s lineups=%d", contest.Scheduling.Status, len(contest.Lineups))
		}

		// When: the run window is checked at testNow (inside the window).
		// Then: the contest is eligible for the provider outbox.
		if !competition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(testNow) {
			t.Fatalf("provider-executed contest inside run window is not eligible for outbox at %v; window=[%v, %v)", testNow, runWindowStart, runWindowEnd)
		}

		// The automated contest requires no ToGethered scheduling fact: the contest
		// scheduling status remains SchedulingStatusNotRequested (not Confirmed).
		if contest.Scheduling.Status != SchedulingStatusNotRequested || contest.Scheduling.RequestID != "" {
			t.Fatalf("provider-executed contest must not carry a ToGethered request; got status=%s requestID=%q", contest.Scheduling.Status, contest.Scheduling.RequestID)
		}

		// Outside the run window, outbox eligibility is denied.
		if competition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(runWindowEnd) {
			t.Fatal("provider-executed contest at or after RunWindowEnd must not be eligible for outbox")
		}
		if competition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(runWindowStart.Add(-time.Nanosecond)) {
			t.Fatal("provider-executed contest before RunWindowStart must not be eligible for outbox")
		}

		assertCompetitionValid(t, competition)
	})

	t.Run("neither policy can be changed after competition terms freeze", func(t *testing.T) {
		// Given: a participant-scheduled competition that has been locked.
		psPolicy := ExecutionPolicy{Kind: ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &ParticipantScheduledPolicy{}}
		competition := newTestCompetitionWithPolicy(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}, psPolicy)
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)

		if competition.Status != CompetitionStatusLocked {
			t.Fatalf("pre-condition: competition must be locked, got %s", competition.Status)
		}

		// When: the policy is mutated after freeze.
		// Then: ErrExecutionPolicyImmutable is returned — the lock is permanent.
		newPolicy := ExecutionPolicy{
			Kind: ExecutionPolicyKindProviderExecuted,
			ProviderExecuted: &ProviderExecutedPolicy{
				RunWindowStart: testNow,
				RunWindowEnd:   testNow.Add(time.Hour),
			},
		}
		if err := competition.SetExecutionPolicy(newPolicy); !errors.Is(err, ErrExecutionPolicyImmutable) {
			t.Fatalf("SetExecutionPolicy after lock = %v, want ErrExecutionPolicyImmutable", err)
		}

		// The stored policy is still the original participant-scheduled value.
		if competition.ExecutionPolicy.Kind != ExecutionPolicyKindParticipantScheduled {
			t.Fatalf("policy was mutated after freeze: got %s", competition.ExecutionPolicy.Kind)
		}

		// Repeat for a provider-executed competition — immutability is symmetric.
		pePolicy := ExecutionPolicy{
			Kind: ExecutionPolicyKindProviderExecuted,
			ProviderExecuted: &ProviderExecutedPolicy{
				RunWindowStart: testNow.Add(-time.Hour),
				RunWindowEnd:   testNow.Add(24 * time.Hour),
			},
		}
		peCompetition := newTestCompetitionWithPolicy(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}, pePolicy)
		enrollEntries(t, peCompetition, 2)
		lockWithAdminOrder(t, peCompetition)

		if err := peCompetition.SetExecutionPolicy(psPolicy); !errors.Is(err, ErrExecutionPolicyImmutable) {
			t.Fatalf("SetExecutionPolicy on locked provider-executed competition = %v, want ErrExecutionPolicyImmutable", err)
		}
		if peCompetition.ExecutionPolicy.Kind != ExecutionPolicyKindProviderExecuted {
			t.Fatalf("provider-executed policy was mutated after freeze: got %s", peCompetition.ExecutionPolicy.Kind)
		}

		assertCompetitionValid(t, competition)
		assertCompetitionValid(t, peCompetition)
	})
}
