package competios

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var testNow = time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)

func newTestCompetition(t *testing.T, kind ParticipantKind, format Format) *Competition {
	t.Helper()
	return newTestCompetitionWithPolicy(t, kind, format, defaultTestParticipantScheduledPolicy())
}

// defaultTestParticipantScheduledPolicy returns a participant-scheduled policy
// suitable for most unit tests. Tests that exercise the provider-executed path
// must call newTestCompetitionWithPolicy directly.
func defaultTestParticipantScheduledPolicy() ExecutionPolicy {
	return ExecutionPolicy{
		Kind:                 ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &ParticipantScheduledPolicy{},
	}
}

// defaultTestProviderExecutedPolicy returns a provider-executed policy with a
// run window centred on testNow. Used by provider-executed fixture helpers.
func defaultTestProviderExecutedPolicy() ExecutionPolicy {
	return ExecutionPolicy{
		Kind: ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &ProviderExecutedPolicy{
			RunWindowStart: testNow.Add(-2 * time.Hour),
			RunWindowEnd:   testNow.Add(24 * time.Hour),
		},
	}
}

func newTestCompetitionWithPolicy(t *testing.T, kind ParticipantKind, format Format, policy ExecutionPolicy) *Competition {
	t.Helper()
	rosterPolicy := RosterPolicy{}
	if kind == ParticipantKindTeam {
		rosterPolicy = RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}
	}
	competition, err := NewCompetition(NewCompetitionInput{
		ID:               "cup-1",
		Name:             "Chess Raiders Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  kind,
		Visibility:       VisibilityPublic,
		EnrollmentPolicy: EnrollmentPolicyApprovalRequired,
		Format:           format,
		RosterPolicy:     rosterPolicy,
		ExecutionPolicy:  policy,
		CreatedAt:        testNow,
	})
	if err != nil {
		t.Fatalf("NewCompetition() error = %v", err)
	}
	return competition
}

func testEntry(index int, kind ParticipantKind) Entry {
	entry := Entry{
		ID:            EntryID(fmt.Sprintf("entry-%d", index)),
		ParticipantID: ParticipantID(fmt.Sprintf("participant-%d", index)),
		Kind:          kind,
		Acceptance: EntryAcceptance{
			ActorUserID: fmt.Sprintf("user-%d", index),
			ActorRole:   "captain",
			EvidenceID:  fmt.Sprintf("authority-%d", index),
			AcceptedAt:  testNow,
		},
		SeedRank: index,
	}
	if kind == ParticipantKindTeam {
		entry.Roster = []RosterMember{{UserID: fmt.Sprintf("user-%d", index)}}
	}
	return entry
}

func enrollEntries(t *testing.T, competition *Competition, count int) {
	t.Helper()
	for i := 1; i <= count; i++ {
		if _, err := competition.enroll(
			fmt.Sprintf("enroll-%d", i),
			testEntry(i, competition.ParticipantKind),
			testNow.Add(time.Duration(i)*time.Minute),
		); err != nil {
			t.Fatalf("Enroll(%d) error = %v", i, err)
		}
	}
}

func lockWithAdminOrder(t *testing.T, competition *Competition) {
	t.Helper()
	order := make([]EntryID, len(competition.Entries))
	for i := range competition.Entries {
		order[i] = competition.Entries[i].ID
	}
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  order,
		ActorUserID: "organiser-1",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("LockEnrollment() error = %v", err)
	}
}

func finishedResult(id ResultID, contest *Contest, ranks ...int) OrderedResult {
	placements := make([]Placement, len(contest.Slots))
	for i, slot := range contest.Slots {
		rank := i + 1
		if i < len(ranks) {
			rank = ranks[i]
		}
		placements[i] = Placement{
			EntryID: slot.EntryID,
			Rank:    rank,
			Status:  PlacementStatusFinished,
		}
	}
	result := OrderedResult{
		ID:             id,
		ContestID:      contest.ID,
		RulesetVersion: "standard-v1",
		Placements:     placements,
	}
	if contest.ExecutionBinding != nil {
		result.ExecutionRequestID = contest.ExecutionBinding.Request.ID
		result.ProviderID = contest.ExecutionBinding.Receipt.ProviderID
		result.AdapterID = contest.ExecutionBinding.Receipt.AdapterID
		result.ProviderInstanceID = contest.ExecutionBinding.Receipt.ProviderInstanceID
	}
	return result
}

func prepareContestForPlay(t *testing.T, competition *Competition, contest *Contest) {
	t.Helper()
	request := prepareContestForLaunch(t, competition, contest)
	prefix := string(contest.ID)
	receipt := contract4competios.ExecutionReceipt{
		RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID,
		AdapterID: request.AdapterID, ProviderInstanceID: contract4competios.ProviderInstanceID("instance-" + prefix),
		Status: contract4competios.ReceiptAccepted,
	}
	if _, err := competition.bindExecution("launch-"+prefix, request, receipt, testNow.Add(-time.Minute)); err != nil {
		t.Fatalf("bindExecution(%s) error = %v", contest.ID, err)
	}
	if _, err := competition.acceptExecutionEvent("start-"+prefix, mustExecutionEvent(t, contract4competios.ExecutionEventPayload{
		ID: contract4competios.ExecutionEventID("start-" + prefix), Kind: contract4competios.LifecycleEventStarted,
		CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
		RequestID: request.ID, ProviderID: receipt.ProviderID, AdapterID: receipt.AdapterID, ProviderInstanceID: receipt.ProviderInstanceID,
		CommandID: contract4competios.CommandID("start-" + prefix), OccurredAt: testNow,
	})); err != nil {
		t.Fatalf("acceptExecutionEvent start(%s) error = %v", contest.ID, err)
	}
}

func mustExecutionEvent(t *testing.T, payload contract4competios.ExecutionEventPayload) contract4competios.ExecutionEvent {
	t.Helper()
	event, err := contract4competios.NewExecutionEvent(payload)
	if err != nil {
		t.Fatalf("NewExecutionEvent(%s) error = %v", payload.Kind, err)
	}
	return event
}

func ExecutionReceiptForTest(request contract4competios.ExecutionRequest, instance string) contract4competios.ExecutionReceipt {
	return contract4competios.ExecutionReceipt{
		RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID,
		AdapterID: request.AdapterID, ProviderInstanceID: contract4competios.ProviderInstanceID(instance),
		Status: contract4competios.ReceiptAccepted,
	}
}

func executionStartedPayload(competition *Competition, contest *Contest, commandID string, occurredAt time.Time) contract4competios.ExecutionEventPayload {
	binding := contest.ExecutionBinding
	return contract4competios.ExecutionEventPayload{
		ID: contract4competios.ExecutionEventID(commandID), Kind: contract4competios.LifecycleEventStarted,
		CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
		RequestID: binding.Request.ID, ProviderID: binding.Receipt.ProviderID, AdapterID: binding.Receipt.AdapterID,
		ProviderInstanceID: binding.Receipt.ProviderInstanceID, CommandID: contract4competios.CommandID(commandID), OccurredAt: occurredAt,
	}
}

func submitCompletedExecutionEvent(t *testing.T, competition *Competition, commandID string, result OrderedResult, occurredAt time.Time) (SubmitResultOutcome, error) {
	t.Helper()
	contest := findContestInStages(competition.Stages, result.ContestID)
	if contest == nil || contest.ExecutionBinding == nil {
		return SubmitResultOutcome{}, ErrContestNotFound
	}
	binding := contest.ExecutionBinding
	placements := make([]contract4competios.Placement, len(result.Placements))
	for index, placement := range result.Placements {
		slotOrdinal := -1
		for contestSlotIndex, slot := range contest.Slots {
			if slot.EntryID == placement.EntryID {
				slotOrdinal = contestSlotIndex
				break
			}
		}
		if slotOrdinal < 0 {
			return SubmitResultOutcome{}, ErrInvalidResult
		}
		placements[index] = contract4competios.Placement{SlotOrdinal: uint16(slotOrdinal), EntryID: contract4competios.EntryID(placement.EntryID), Rank: uint16(placement.Rank), Status: contract4competios.PlacementStatus(placement.Status)}
	}
	event, err := contract4competios.NewExecutionEvent(contract4competios.ExecutionEventPayload{
		ID: contract4competios.ExecutionEventID(result.ID), Kind: contract4competios.LifecycleEventCompleted,
		CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
		RequestID: binding.Request.ID, ProviderID: binding.Receipt.ProviderID, AdapterID: binding.Receipt.AdapterID,
		ProviderInstanceID: binding.Receipt.ProviderInstanceID, CommandID: contract4competios.CommandID(commandID), OccurredAt: occurredAt,
		Result: &contract4competios.ExecutionResult{Placements: placements, Evidence: contract4competios.CompletionEvidence{
			ProfileKind:          contract4competios.ExecutionProfileParticipantScheduled,
			Replay:               contract4competios.TerminalReplay{State: contract4competios.ReplayAvailable, Reference: contract4competios.ReplayReference("replay:test-" + string(result.ID))},
			ParticipantScheduled: &contract4competios.ParticipantScheduledCompletionEvidence{},
		}},
	})
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	acknowledgement, err := competition.acceptExecutionEvent(commandID, event)
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	stored := resultWithID(contest.Results, ResultID(event.ID))
	if stored == nil {
		return SubmitResultOutcome{}, ErrInvalidResult
	}
	outcome := stored.Outcome
	outcome.Replayed = acknowledgement.Replayed
	return outcome, nil
}

func prepareContestForLaunch(
	t *testing.T,
	competition *Competition,
	contest *Contest,
) contract4competios.ExecutionRequest {
	t.Helper()
	prefix := string(contest.ID)
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(-time.Hour),
		WindowEndsAt:   testNow.Add(time.Hour),
		DeadlineAt:     testNow.Add(30 * time.Minute),
	}
	if _, err := competition.requestScheduling(
		"request-"+prefix,
		intent,
		"schedule-"+prefix,
		testNow.Add(-2*time.Hour),
	); err != nil {
		t.Fatalf("requestScheduling(%s) error = %v", contest.ID, err)
	}
	if _, err := competition.confirmSchedule(
		"confirm-"+prefix,
		contest.ID,
		testNow,
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("confirmSchedule(%s) error = %v", contest.ID, err)
	}
	lineups := make([]LineupSnapshot, len(contest.Slots))
	for i, slot := range contest.Slots {
		entry := competition.findEntry(slot.EntryID)
		if entry == nil {
			t.Fatalf("entry %q not found for contest %s", slot.EntryID, contest.ID)
		}
		members := entry.Roster
		if entry.Kind == ParticipantKindPerson {
			members = []RosterMember{{UserID: string(entry.ParticipantID)}}
		}
		lineups[i] = LineupSnapshot{
			EntryID: entry.ID,
			Members: append([]RosterMember(nil), members...),
		}
	}
	if _, err := competition.lockLineups(
		"lineups-"+prefix,
		contest.ID,
		lineups,
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("lockLineups(%s) error = %v", contest.ID, err)
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch-"+prefix, testExecutionProvider{})
	if err != nil {
		t.Fatalf("buildParticipantScheduledExecutionRequest(%s) error = %v", contest.ID, err)
	}
	if _, completed, err := competition.reserveExecution("launch-"+prefix, request, testNow.Add(-time.Minute)); err != nil || completed {
		t.Fatalf(
			"reserveExecution(%s) = completed=%v, err=%v",
			contest.ID,
			completed,
			err,
		)
	}
	return request
}

type testExecutionProvider struct{}

func (testExecutionProvider) IssueExecutionLaunchEnvelope(context.Context, contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	return contract4competios.ExecutionLaunchEnvelope{}, nil
}

func (testExecutionProvider) LaunchRawExecution(context.Context, contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	return contract4competios.ExecutionReceipt{}, nil
}

func (testExecutionProvider) ProviderID() contract4competios.ProviderID { return "test-provider" }
func (testExecutionProvider) AdapterID() contract4competios.AdapterID   { return "test-adapter" }
func (testExecutionProvider) GameID() string                            { return "chess-raiders" }
func (testExecutionProvider) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
