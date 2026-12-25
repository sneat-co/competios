package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestCompletedExecutionEventRejectsBeforeStart(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForLaunch(t, competition, contest)
	request := contest.PendingExecution.Request
	receipt := ExecutionReceiptForTest(request, "instance-before-start")
	if _, err := competition.bindExecution("launch-"+string(contest.ID), request, receipt, testNow); err != nil {
		t.Fatal(err)
	}
	_, err := submitCompletedExecutionEvent(t, competition, "completed-before-start", finishedResult("before-start", contest), testNow)
	if !errors.Is(err, ErrContestNotStarted) || len(contest.Results) != 0 {
		t.Fatalf("completed before start = %v, results=%+v", err, contest.Results)
	}
}

func TestExecutionEventsProgressKnockoutAndFinishCompetition(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindTeam, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	for index := range competition.Stages[0].Contests {
		contest := &competition.Stages[0].Contests[index]
		prepareContestForPlay(t, competition, contest)
		outcome, err := submitCompletedExecutionEvent(t, competition, "completed-semi-"+string(rune('1'+index)), finishedResult(ResultID("semi-"+string(rune('1'+index))), contest), testNow.Add(time.Duration(index+1)*time.Minute))
		if err != nil || !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{contest.Slots[0].EntryID}) {
			t.Fatalf("semi %d = %+v, %v", index, outcome, err)
		}
	}
	final := &competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady || final.Slots[0].EntryID != "entry-1" || final.Slots[1].EntryID != "entry-3" {
		t.Fatalf("resolved final = %+v", final)
	}
	prepareContestForPlay(t, competition, final)
	outcome, err := submitCompletedExecutionEvent(t, competition, "completed-final", finishedResult("final", final), testNow.Add(4*time.Minute))
	if err != nil || !outcome.CompetitionEnded || competition.Status != CompetitionStatusCompleted {
		t.Fatalf("final = %+v, %v, status=%s", outcome, err, competition.Status)
	}
	assertCompetitionValid(t, competition)
}

func TestExecutionEventTiebreakAndReplayAreIdempotent(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	tied := finishedResult("tie", contest, 1, 1)
	outcome, err := submitCompletedExecutionEvent(t, competition, "completed-tie", tied, testNow.Add(time.Minute))
	if err != nil || !outcome.AwaitingTiebreak || contest.Status != ContestStatusAwaitingTiebreak {
		t.Fatalf("tie = %+v, %v, status=%s", outcome, err, contest.Status)
	}
	// A durable identical event replays without a second result or version.
	beforeVersion, beforeResults := competition.Version, len(contest.Results)
	if _, err = submitCompletedExecutionEvent(t, competition, "completed-tie", tied, testNow.Add(time.Minute)); err != nil || competition.Version != beforeVersion || len(contest.Results) != beforeResults {
		t.Fatalf("event replay = %v, version=%d results=%d", err, competition.Version, len(contest.Results))
	}
	if _, err = competition.adjudicate("replay-tie", AdjudicationInput{ID: "replay-tie", ContestID: contest.ID, Action: AdjudicationActionReplay, ActorUserID: "organiser", Reason: "tiebreak must be a new execution", ExpectedRevision: contest.Revision}, testNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	request, buildErr := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch-tiebreak", testExecutionProvider{})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	if _, completed, reserveErr := competition.reserveExecution("launch-tiebreak", request, testNow.Add(3*time.Minute)); reserveErr != nil || completed {
		t.Fatalf("reserve tiebreak = %t, %v", completed, reserveErr)
	}
	if _, bindErr := competition.bindExecution("launch-tiebreak", request, ExecutionReceiptForTest(request, "tiebreak-instance"), testNow.Add(3*time.Minute)); bindErr != nil {
		t.Fatal(bindErr)
	}
	if _, startErr := competition.acceptExecutionEvent("started-tiebreak", mustExecutionEvent(t, executionStartedPayload(competition, contest, "started-tiebreak", testNow.Add(4*time.Minute)))); startErr != nil {
		t.Fatal(startErr)
	}
	resolved := finishedResult("resolved", contest)
	outcome, err = submitCompletedExecutionEvent(t, competition, "completed-resolution", resolved, testNow.Add(5*time.Minute))
	if err != nil || !outcome.CompetitionEnded || contest.EffectiveResultID != resolved.ID {
		t.Fatalf("resolved = %+v, %v, contest=%+v", outcome, err, contest)
	}
	assertCompetitionValid(t, competition)
}

func TestCompletedEventCannotPartiallyProgressInvalidResult(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	bad := finishedResult("bad", contest)
	bad.Placements[0].Status = PlacementStatusForfeited
	version := competition.Version
	if _, err := submitCompletedExecutionEvent(t, competition, "bad-completed", bad, testNow.Add(time.Minute)); !errors.Is(err, ErrInvalidResult) || contest.Status != ContestStatusStarted || competition.Version != version {
		t.Fatalf("invalid completed event = %v, contest=%+v version=%d", err, contest, competition.Version)
	}
}

func TestPreferans9ExecutionEventsProgressOneFromEachThreeParticipantContest(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindPreferans9})
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	if len(competition.Stages) < 2 || len(competition.Stages[0].Contests) != 3 {
		t.Fatalf("preferans fixture = %+v", competition.Stages)
	}
	for index := range competition.Stages[0].Contests {
		contest := &competition.Stages[0].Contests[index]
		prepareContestForPlay(t, competition, contest)
		outcome, err := submitCompletedExecutionEvent(t, competition, "completed-group-"+string(rune('1'+index)), finishedResult(ResultID("group-"+string(rune('1'+index))), contest, 1, 2, 3), testNow.Add(time.Duration(index+1)*time.Minute))
		if err != nil || !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{contest.Slots[0].EntryID}) {
			t.Fatalf("group %d completion = %+v, %v", index, outcome, err)
		}
	}
	final := &competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady || len(final.Slots) != 3 || final.Slots[0].EntryID == "" || final.Slots[1].EntryID == "" || final.Slots[2].EntryID == "" {
		t.Fatalf("preferans final = %+v", final)
	}
	assertCompetitionValid(t, competition)
}

func TestCompletedExecutionEventCopiesInputAndReplaysOriginalSemanticOutcome(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	result := finishedResult("final", contest)
	outcome, err := submitCompletedExecutionEvent(t, competition, "completed-final", result, testNow)
	if err != nil {
		t.Fatal(err)
	}
	result.Placements[0].EntryID = "mutated"
	if got := contest.Results[0].Placements[0].EntryID; got != "entry-1" {
		t.Fatalf("stored execution result entry = %q, want entry-1", got)
	}
	replay, err := submitCompletedExecutionEvent(t, competition, "completed-final", finishedResult("final", contest), testNow)
	if err != nil || !replay.Replayed || !replay.CompetitionEnded || !reflect.DeepEqual(replay.AdvancedEntryIDs, outcome.AdvancedEntryIDs) {
		t.Fatalf("completed event replay = %+v, %v; original=%+v", replay, err, outcome)
	}
	if _, err := submitCompletedExecutionEvent(t, competition, "completed-final", finishedResult("conflicting-event-id", contest), testNow); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("changed event body on command replay = %v, want ErrCommandConflict", err)
	}
}

func TestGenericExecutionContestCanAdvanceMultipleQualifiers(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	competition.Status = CompetitionStatusLocked
	competition.Entries = []Entry{{ID: "a", ParticipantID: "a", Kind: ParticipantKindPerson}, {ID: "b", ParticipantID: "b", Kind: ParticipantKindPerson}, {ID: "c", ParticipantID: "c", Kind: ParticipantKindPerson}, {ID: "d", ParticipantID: "d", Kind: ParticipantKindPerson}}
	competition.Stages = []Stage{{Index: 0, Contests: []Contest{{ID: "source", StageIndex: 0, Slots: []Slot{{EntryID: "a"}, {EntryID: "b"}, {EntryID: "c"}, {EntryID: "d"}}, AdvanceCount: 2, Status: ContestStatusReady, Scheduling: SchedulingDetails{Status: SchedulingStatusNotRequested}, Destinations: []QualificationDestination{{QualifierIndex: 0, DestinationContestID: "final", SlotIndex: 0}, {QualifierIndex: 1, DestinationContestID: "final", SlotIndex: 1}}}}}, {Index: 1, Contests: []Contest{{ID: "final", StageIndex: 1, Slots: []Slot{{Source: &QualificationSource{ContestID: "source", QualifierIndex: 0}}, {Source: &QualificationSource{ContestID: "source", QualifierIndex: 1}}}, AdvanceCount: 1, Status: ContestStatusPending, Scheduling: SchedulingDetails{Status: SchedulingStatusNotRequested}}}}}
	source := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, source)
	outcome, err := submitCompletedExecutionEvent(t, competition, "completed-top-two", finishedResult("top-two", source, 1, 2, 3, 4), testNow)
	if err != nil || !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{"a", "b"}) {
		t.Fatalf("multi-qualifier execution = %+v, %v", outcome, err)
	}
	final := competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady || final.Slots[0].EntryID != "a" || final.Slots[1].EntryID != "b" {
		t.Fatalf("multi-qualifier final = %+v", final)
	}
}

func TestProgressionRejectsEntryReconvergingIntoSameContest(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2, AllowQualifierFanout: true})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	target := &competition.Stages[1].Contests[0]
	target.Slots[0].EntryID = "entry-1"
	source := &competition.Stages[0].Contests[1]
	source.Destinations = []QualificationDestination{{QualifierIndex: 0, DestinationContestID: target.ID, SlotIndex: 1}}
	target.Slots[1].Source = &QualificationSource{ContestID: source.ID, QualifierIndex: 0}
	if err := competition.fillQualificationDestinations(source, []EntryID{"entry-1"}); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("reconvergent progression = %v, want ErrInvalidFormat", err)
	}
	if target.Slots[1].EntryID != "" {
		t.Fatalf("target slot mutated after rejected reconvergence: %+v", target.Slots[1])
	}
}
