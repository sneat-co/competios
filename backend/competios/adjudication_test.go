package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPostLockWithdrawalRequiresAuditedForfeit(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw("withdraw-after-lock", "entry-1", testNow.Add(time.Hour)); err != nil || contest.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("withdrawal = %v, contest=%+v", err, contest)
	}
	input := AdjudicationInput{ID: "forfeit", ContestID: contest.ID, Action: AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "withdrawn", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-1"}
	outcome, err := competition.adjudicate("forfeit", input, testNow.Add(2*time.Hour))
	if err != nil || contest.Status != ContestStatusCompleted || len(outcome.AdvancedEntryIDs) != 1 {
		t.Fatalf("forfeit = %+v, %v, contest=%+v", outcome, err, contest)
	}
	if len(contest.Results) != 0 || len(contest.Adjudications) != 1 {
		t.Fatalf("forfeit mixed game results/adjudications = %d/%d", len(contest.Results), len(contest.Adjudications))
	}
	decision := contest.Adjudications[0]
	if decision.AffectedRevision != input.ExpectedRevision || decision.EffectiveResultID == "" || len(decision.Placements) != 2 || decision.Placements[1].Status != PlacementStatusForfeited {
		t.Fatalf("durable forfeit audit = %+v", decision)
	}
	tampered, cloneErr := CloneCompetition(competition)
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	tamperedDecision := tampered.Stages[0].Contests[0].Adjudications[0]
	tamperedDecision.ForfeitedEntryID = "entry-2"
	tamperedDecision.Placements = []Placement{{EntryID: "entry-1", Rank: 1, Status: PlacementStatusFinished}, {EntryID: "entry-2", Rank: 2, Status: PlacementStatusForfeited}}
	tampered.Stages[0].Contests[0].Adjudications[0] = tamperedDecision
	if err := tampered.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("corrupt forfeit audit = %v, want ErrInvalidCompetition", err)
	}
	assertCompetitionValid(t, competition)
}

func TestReplayRetainsHistoricExecutionBindingAndAcceptsNewExecution(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	if _, err := submitCompletedExecutionEvent(t, competition, "completed-tie", finishedResult("tie", contest, 1, 1), testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	before := *contest.ExecutionBinding
	if _, err := competition.adjudicate("replay-tie", AdjudicationInput{ID: "replay-tie", ContestID: contest.ID, Action: AdjudicationActionReplay, ActorUserID: "organiser", Reason: "retry", ExpectedRevision: contest.Revision}, testNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if contest.ExecutionBinding != nil || len(contest.ExecutionHistory) != 1 || contest.ExecutionHistory[0].Receipt.ProviderInstanceID != before.Receipt.ProviderInstanceID {
		t.Fatalf("replay history = %+v", contest)
	}
	missingSchedule, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	missingSchedule.Stages[0].Contests[0].Scheduling = SchedulingDetails{Status: SchedulingStatusNotRequested}
	if err := missingSchedule.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("replay missing schedule = %v, want ErrInvalidCompetition", err)
	}
	tamperedHistory, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	tamperedHistory.Stages[0].Contests[0].ExecutionHistory[0].Receipt.ProviderInstanceID = "forged-historical-instance"
	if err := tamperedHistory.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("tampered execution history = %v, want ErrInvalidCompetition", err)
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch-replay", testExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveExecution("launch-replay", request, testNow.Add(3*time.Minute)); err != nil || completed {
		t.Fatalf("reserve replay execution = completed=%t err=%v", completed, err)
	}
	if _, err := competition.bindExecution("launch-replay", request, ExecutionReceiptForTest(request, string(before.Receipt.ProviderInstanceID)), testNow.Add(3*time.Minute)); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("historical provider instance reuse = %v, want ErrCommandConflict", err)
	}
	receipt := ExecutionReceiptForTest(request, "instance-replay")
	if _, err := competition.bindExecution("launch-replay", request, receipt, testNow.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.acceptExecutionEvent("started-replay", mustExecutionEvent(t, executionStartedPayload(competition, contest, "started-replay", testNow.Add(4*time.Minute)))); err != nil {
		t.Fatal(err)
	}
	if _, err := submitCompletedExecutionEvent(t, competition, "completed-replay", finishedResult("resolved", contest), testNow.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
}

func TestAdjudicationRejectsStaleRevisionAndReplaysReceipt(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	input := AdjudicationInput{ID: "void", ContestID: contest.ID, Action: AdjudicationActionVoid, ActorUserID: "organiser", Reason: "invalid fixture", ExpectedRevision: contest.Revision}
	outcome, err := competition.adjudicate("void", input, testNow)
	if err != nil || outcome.ContestStatus != ContestStatusVoided {
		t.Fatalf("void = %+v, %v", outcome, err)
	}
	if len(contest.Adjudications) != 1 || contest.Adjudications[0].Action != AdjudicationActionVoid {
		t.Fatalf("void adjudication audit = %+v", contest.Adjudications)
	}
	replay, err := competition.adjudicate("void", input, testNow.Add(time.Hour))
	if err != nil || !replay.Replayed || len(contest.Adjudications) != 1 {
		t.Fatalf("void replay = %+v, %v", replay, err)
	}
	if _, err = competition.adjudicate("stale", AdjudicationInput{ID: "stale", ContestID: contest.ID, Action: AdjudicationActionVoid, ActorUserID: "organiser", Reason: "again", ExpectedRevision: 0}, testNow.Add(2*time.Hour)); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("stale adjudication = %v", err)
	}
}

func TestThreeParticipantForfeitUsesAuditedOrderedPlacements(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindPreferans9})
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw("withdraw-entry-1", "entry-1", testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	invalid := AdjudicationInput{ID: "invalid-three-player-forfeit", ContestID: contest.ID, Action: AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "forfeit cannot qualify", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-1", Placements: []Placement{{EntryID: "entry-1", Rank: 1, Status: PlacementStatusForfeited}, {EntryID: "entry-2", Rank: 2, Status: PlacementStatusFinished}, {EntryID: "entry-3", Rank: 3, Status: PlacementStatusFinished}}}
	if _, err := competition.adjudicate("invalid-three-player-forfeit", invalid, testNow.Add(2*time.Hour)); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("advancing forfeited entry = %v, want ErrInvalidAdjudication", err)
	}
	outcome, err := competition.adjudicate("three-player-forfeit", AdjudicationInput{ID: "three-player-forfeit", ContestID: contest.ID, Action: AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "entry 1 withdrew", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-1", Placements: []Placement{{EntryID: "entry-2", Rank: 1, Status: PlacementStatusFinished}, {EntryID: "entry-3", Rank: 2, Status: PlacementStatusFinished}, {EntryID: "entry-1", Rank: 3, Status: PlacementStatusForfeited}}}, testNow.Add(2*time.Hour))
	if err != nil || !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{"entry-2"}) {
		t.Fatalf("three participant forfeit = %+v, %v", outcome, err)
	}
	if final := competition.Stages[1].Contests[0]; final.Slots[0].EntryID != "entry-2" {
		t.Fatalf("forfeit progression final = %+v", final)
	}
}

func TestSecondPostLockWithdrawalCannotStrandContest(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw("withdraw-entry-1", "entry-1", testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw("withdraw-entry-2", "entry-2", testNow.Add(2*time.Hour)); !errors.Is(err, ErrWithdrawalConflict) {
		t.Fatalf("second withdrawal = %v, want ErrWithdrawalConflict", err)
	}
	if !competition.Entries[1].WithdrawnAt.IsZero() {
		t.Fatalf("second withdrawal mutated entry: %+v", competition.Entries[1])
	}
	outcome, err := competition.adjudicate("forfeit-only-withdrawal", AdjudicationInput{ID: "forfeit-only-withdrawal", ContestID: contest.ID, Action: AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "first entrant withdrew", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-1"}, testNow.Add(3*time.Hour))
	if err != nil || !outcome.CompetitionEnded || contest.Status != ContestStatusCompleted {
		t.Fatalf("forfeit after rejected withdrawal = %+v, %v, contest=%+v", outcome, err, contest)
	}
}

func TestSchedulingConfirmationCannotBypassPostLockWithdrawal(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(2 * time.Hour), WindowEndsAt: testNow.Add(4 * time.Hour), DeadlineAt: testNow.Add(3 * time.Hour)}
	if _, err := competition.requestScheduling("schedule", intent, "schedule-request", testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.markSchedulingDeadlineMissed("deadline", contest.ID, intent.DeadlineAt); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw("withdraw", "entry-1", intent.DeadlineAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	input := AdjudicationInput{ID: "confirm-after-withdrawal", ContestID: contest.ID, Action: AdjudicationActionConfirm, ActorUserID: "organiser", Reason: "cannot retain schedule", ExpectedRevision: contest.Revision, ConfirmedStartAt: intent.DeadlineAt.Add(30 * time.Minute)}
	if _, err := competition.adjudicate("confirm-after-withdrawal", input, intent.DeadlineAt.Add(30*time.Minute)); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("confirmation after withdrawal = %v, want ErrInvalidAdjudication", err)
	}
	if contest.Status != ContestStatusAwaitingAdjudication || contest.Scheduling.Status != SchedulingStatusAwaitingAdjudication {
		t.Fatalf("rejected confirmation mutated contest: %+v", contest)
	}
}

func TestConfirmAdjudicationSetsDeadlineMissedSchedule(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(time.Hour), WindowEndsAt: testNow.Add(24 * time.Hour), DeadlineAt: testNow.Add(2 * time.Hour)}
	if _, err := competition.requestScheduling("schedule", intent, "schedule-request", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.markSchedulingDeadlineMissed("deadline", contest.ID, intent.DeadlineAt); err != nil {
		t.Fatal(err)
	}
	confirmed := testNow.Add(3 * time.Hour)
	outcome, err := competition.adjudicate("confirm", AdjudicationInput{ID: "confirm", ContestID: contest.ID, Action: AdjudicationActionConfirm, ActorUserID: "organiser", Reason: "captains agreed after deadline", ExpectedRevision: contest.Revision, ConfirmedStartAt: confirmed}, intent.DeadlineAt.Add(time.Minute))
	if err != nil || outcome.ContestStatus != ContestStatusReady || contest.Scheduling.Status != SchedulingStatusConfirmed || !contest.Scheduling.ConfirmedStartAt.Equal(confirmed) {
		t.Fatalf("deadline adjudication confirmation = %+v, %v, contest=%+v", outcome, err, contest)
	}
}

func TestExecutionEventIDCannotBeReusedAfterReplay(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	request := prepareContestForLaunch(t, competition, contest)
	if _, err := competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "initial-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	initialPayload := executionStartedPayload(competition, contest, "initial-start", testNow)
	initialPayload.ID = "durable-start-event"
	if _, err := competition.acceptExecutionEvent("initial-start", mustExecutionEvent(t, initialPayload)); err != nil {
		t.Fatal(err)
	}
	if _, err := submitCompletedExecutionEvent(t, competition, "initial-tie", finishedResult("initial-tie", contest, 1, 1), testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.adjudicate("replay", AdjudicationInput{ID: "replay", ContestID: contest.ID, Action: AdjudicationActionReplay, ActorUserID: "organiser", Reason: "tiebreak", ExpectedRevision: contest.Revision}, testNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch-replay", testExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveExecution("launch-replay", request, testNow.Add(3*time.Minute)); err != nil || completed {
		t.Fatalf("reserve replay = %t, %v", completed, err)
	}
	if _, err := competition.bindExecution("launch-replay", request, ExecutionReceiptForTest(request, "replayed-instance"), testNow.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	reusedPayload := executionStartedPayload(competition, contest, "reused-start", testNow.Add(4*time.Minute))
	reusedPayload.ID = "durable-start-event"
	if _, err := competition.acceptExecutionEvent("reused-start", mustExecutionEvent(t, reusedPayload)); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("historical event ID reuse = %v, want ErrCommandConflict", err)
	}
	if contest.Status != ContestStatusReady || len(contest.ExecutionHistory) != 1 || len(contest.ExecutionEvents) != 2 {
		t.Fatalf("reused event mutated replay state: %+v", contest)
	}
}
