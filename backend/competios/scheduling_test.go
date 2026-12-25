package competios

import (
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestScheduleAndLineupsAreImmutableExecutionInputs(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindTeam, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(time.Hour), WindowEndsAt: testNow.Add(4 * time.Hour), DeadlineAt: testNow.Add(2 * time.Hour)}
	if _, err := competition.requestScheduling("schedule", intent, "schedule-1", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.requestScheduling("schedule-again", intent, "schedule-2", testNow); !errors.Is(err, ErrContestAlreadyScheduled) {
		t.Fatalf("duplicate schedule = %v, want ErrContestAlreadyScheduled", err)
	}
	startsAt := testNow.Add(90 * time.Minute)
	if _, err := competition.confirmSchedule("confirm", contest.ID, startsAt, testNow); err != nil {
		t.Fatal(err)
	}
	lineups := []LineupSnapshot{{EntryID: "entry-1", Members: []RosterMember{{UserID: "user-1"}}}, {EntryID: "entry-2", Members: []RosterMember{{UserID: "user-2"}}}}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.lockLineups("lineups-again", contest.ID, lineups, testNow); !errors.Is(err, ErrLineupsAlreadyLocked) {
		t.Fatalf("duplicate lineup lock = %v, want ErrLineupsAlreadyLocked", err)
	}
	lineups[0].Members[0].UserID = "mutated"
	if contest.Lineups[0].Members[0].UserID != "user-1" {
		t.Fatalf("lineups aliased: %+v", contest.Lineups)
	}
	if !contest.Lineups[0].LockedAt.Equal(testNow) {
		t.Fatalf("lineup locked at = %v, want %v", contest.Lineups[0].LockedAt, testNow)
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch", testExecutionProvider{})
	if err != nil || request.Profile.ParticipantScheduled.StartsAt != startsAt {
		t.Fatalf("request = %+v, %v", request, err)
	}
	assertCompetitionValid(t, competition)
}

func TestSchedulingDeadlineFailsClosed(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(time.Hour), WindowEndsAt: testNow.Add(3 * time.Hour), DeadlineAt: testNow.Add(2 * time.Hour)}
	if _, err := competition.requestScheduling("schedule", intent, "schedule", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.markSchedulingDeadlineMissed("early", contest.ID, intent.DeadlineAt.Add(-time.Nanosecond)); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("early deadline = %v", err)
	}
	if _, err := competition.markSchedulingDeadlineMissed("deadline", contest.ID, intent.DeadlineAt); err != nil || contest.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("deadline = %v, contest=%+v", err, contest)
	}
}

func TestProviderInstanceCannotBeSharedAcrossContests(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	first, second := &competition.Stages[0].Contests[0], &competition.Stages[0].Contests[1]
	firstRequest := prepareContestForLaunch(t, competition, first)
	if _, err := competition.bindExecution("launch-"+string(first.ID), firstRequest, ExecutionReceiptForTest(firstRequest, "shared-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	secondRequest := prepareContestForLaunch(t, competition, second)
	if _, err := competition.bindExecution("launch-"+string(second.ID), secondRequest, ExecutionReceiptForTest(secondRequest, "shared-instance"), testNow); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("shared provider instance = %v", err)
	}
	if _, err := competition.bindExecution("launch-"+string(second.ID), secondRequest, ExecutionReceiptForTest(secondRequest, "second-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
}

// TestAcknowledgedExecutionStartVerifiesBindingAndSchedule preserves the
// former callback contract through the sole generic event lifecycle ingress:
// no event may select a different adapter, instance, or schedule.
func TestAcknowledgedExecutionStartVerifiesBindingAndSchedule(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	request := prepareContestForLaunch(t, competition, contest)
	if _, err := competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "scheduled-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	early := mustExecutionEvent(t, executionStartedPayload(competition, contest, "started-early", testNow.Add(-time.Nanosecond)))
	if _, err := competition.acceptExecutionEvent("started-early", early); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("early execution event = %v, want ErrInvalidSchedule", err)
	}
	wrongAdapterPayload := executionStartedPayload(competition, contest, "started-wrong-adapter", testNow)
	wrongAdapterPayload.AdapterID = "forged-adapter"
	wrongAdapter := mustExecutionEvent(t, wrongAdapterPayload)
	if _, err := competition.acceptExecutionEvent("started-wrong-adapter", wrongAdapter); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("wrong adapter event = %v, want ErrInvalidCommand", err)
	}
	unknownPayload := executionStartedPayload(competition, contest, "started-unknown", testNow)
	unknownPayload.ContestID = "unknown-contest"
	if _, err := competition.acceptExecutionEvent("started-unknown", mustExecutionEvent(t, unknownPayload)); !errors.Is(err, ErrContestNotFound) {
		t.Fatalf("unknown contest event = %v, want ErrContestNotFound", err)
	}
	valid := mustExecutionEvent(t, executionStartedPayload(competition, contest, "started", testNow))
	outcome, err := competition.acceptExecutionEvent("started", valid)
	if err != nil || outcome.ContestID != contest.ID || contest.Status != ContestStatusStarted {
		t.Fatalf("accepted start = %+v, %v, contest=%+v", outcome, err, contest)
	}
	replay, err := competition.acceptExecutionEvent("started", valid)
	if err != nil || !replay.Replayed || len(contest.ExecutionEvents) != 1 {
		t.Fatalf("start replay = %+v, %v, events=%+v", replay, err, contest.ExecutionEvents)
	}
	changed := valid
	changed.OccurredAt = changed.OccurredAt.Add(time.Minute)
	changed.TypedPayloadDigest, err = contract4competios.DigestExecutionEventPayload(changed.Payload())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := competition.acceptExecutionEvent("started", changed); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("same command changed event = %v, want ErrCommandConflict", err)
	}
	if contest.ExecutionEvents[0].Event.AdapterID != contract4competios.AdapterID("test-adapter") {
		t.Fatalf("durable event adapter = %+v", contest.ExecutionEvents[0])
	}
}

func TestScheduleConfirmationRejectsPostLockWithdrawal(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(2 * time.Hour), WindowEndsAt: testNow.Add(4 * time.Hour), DeadlineAt: testNow.Add(3 * time.Hour)}
	if _, err := competition.requestScheduling("schedule-before-withdrawal", intent, "schedule-request", testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw("withdraw-during-negotiation", "entry-1", testNow.Add(90*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.confirmSchedule("confirm-after-withdrawal", contest.ID, testNow.Add(150*time.Minute), testNow.Add(2*time.Hour)); !errors.Is(err, ErrContestNotReady) {
		t.Fatalf("confirm after withdrawal = %v, want ErrContestNotReady", err)
	}
	if contest.Status != ContestStatusAwaitingAdjudication || contest.Scheduling.Status != SchedulingStatusNegotiating {
		t.Fatalf("withdrawal mutated schedule confirmation state = %+v", contest)
	}
	assertCompetitionValid(t, competition)
}

func TestLineupRejectsIneligibleRosterMemberWithoutMutation(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindTeam, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow.Add(time.Hour), WindowEndsAt: testNow.Add(48 * time.Hour), DeadlineAt: testNow.Add(24 * time.Hour)}
	if _, err := competition.requestScheduling("schedule", intent, "schedule-request", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.confirmSchedule("confirm", contest.ID, testNow.Add(25*time.Hour), testNow); err != nil {
		t.Fatal(err)
	}
	lineups := []LineupSnapshot{{EntryID: "entry-1", Members: []RosterMember{{UserID: "outsider"}}}, {EntryID: "entry-2", Members: []RosterMember{{UserID: "user-2"}}}}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); !errors.Is(err, ErrInvalidLineup) {
		t.Fatalf("ineligible lineup = %v, want ErrInvalidLineup", err)
	}
	if len(contest.Lineups) != 0 {
		t.Fatalf("lineups mutated after rejection: %+v", contest.Lineups)
	}
}
