package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestResultRejectedBeforeContestStarts(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.submitResult(
		"too-early",
		finishedResult("too-early", contest),
		testNow,
	); !errors.Is(err, ErrContestNotStarted) {
		t.Fatalf("submitResult() error = %v, want ErrContestNotStarted", err)
	}
	if len(contest.Results) != 0 {
		t.Fatalf("result stored before start: %+v", contest.Results)
	}
}

func TestFourTeamProgressionCompletesCompetition(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindTeam, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)

	for i := range competition.Stages[0].Contests {
		contest := &competition.Stages[0].Contests[i]
		prepareContestForPlay(t, competition, contest)
		outcome, err := competition.submitResult(
			"result-semifinal-"+string(rune('1'+i)),
			finishedResult(ResultID("semi-"+string(rune('1'+i))), contest),
			testNow,
		)
		if err != nil {
			t.Fatalf("semifinal %d SubmitResult() error = %v", i, err)
		}
		if !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{contest.Slots[0].EntryID}) {
			t.Fatalf("semifinal %d advanced = %v", i, outcome.AdvancedEntryIDs)
		}
	}

	final := &competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady ||
		final.Slots[0].EntryID != "entry-1" ||
		final.Slots[1].EntryID != "entry-3" {
		t.Fatalf("resolved final = %+v", final)
	}
	prepareContestForPlay(t, competition, final)
	finalOutcome, err := competition.submitResult("result-final", finishedResult("final", final), testNow)
	if err != nil {
		t.Fatalf("final SubmitResult() error = %v", err)
	}
	if !finalOutcome.CompetitionEnded || competition.Status != CompetitionStatusCompleted {
		t.Fatalf("final outcome/status = %+v/%q", finalOutcome, competition.Status)
	}
}

func TestPreferans9ProgressesOneFromEachThreePlayerContest(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{Kind: FormatKindPreferans9})
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)

	for i := range competition.Stages[0].Contests {
		contest := &competition.Stages[0].Contests[i]
		prepareContestForPlay(t, competition, contest)
		if _, err := competition.submitResult(
			"result-"+string(rune('1'+i)),
			finishedResult(ResultID("result-"+string(rune('1'+i))), contest),
			testNow,
		); err != nil {
			t.Fatalf("semifinal %d SubmitResult() error = %v", i, err)
		}
	}
	final := competition.Stages[1].Contests[0]
	got := []EntryID{final.Slots[0].EntryID, final.Slots[1].EntryID, final.Slots[2].EntryID}
	want := []EntryID{"entry-1", "entry-4", "entry-7"}
	if final.Status != ContestStatusReady || !reflect.DeepEqual(got, want) {
		t.Fatalf("final status/entries = %q/%v, want ready/%v", final.Status, got, want)
	}
}

func TestTieAcrossCutoffWaitsForSupersedingTiebreak(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)

	tied := finishedResult("tied", contest, 1, 1)
	outcome, err := competition.submitResult("tied-command", tied, testNow)
	if err != nil {
		t.Fatalf("tied SubmitResult() error = %v", err)
	}
	if !outcome.AwaitingTiebreak || contest.Status != ContestStatusAwaitingTiebreak {
		t.Fatalf("tie outcome/status = %+v/%q", outcome, contest.Status)
	}
	if competition.Status == CompetitionStatusCompleted {
		t.Fatal("competition completed across unresolved cutoff tie")
	}

	secondTie := finishedResult("second-tie", contest, 1, 1)
	secondTie.SupersedesResultID = tied.ID
	secondTie.SubmittedAt = testNow.Add(-time.Minute)
	if _, err := competition.submitResult(
		"backdated-second-tie-command",
		secondTie,
		testNow,
	); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("backdated second tie error = %v, want ErrInvalidResult", err)
	}
	secondTie.SubmittedAt = testNow
	outcome, err = competition.submitResult("second-tie-command", secondTie, testNow)
	if err != nil {
		t.Fatalf("second tied SubmitResult() error = %v", err)
	}
	if !outcome.AwaitingTiebreak || contest.EffectiveResultID != secondTie.ID {
		t.Fatalf("second tie outcome/contest = %+v/%+v", outcome, contest)
	}
	backdatedHistory, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	backdatedHistory.Stages[0].Contests[0].Results[1].SubmittedAt =
		testNow.Add(-time.Minute)
	if err := backdatedHistory.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("backdated result history Validate() error = %v, want ErrInvalidCompetition", err)
	}
	staleEffective, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	staleEffective.Stages[0].Contests[0].EffectiveResultID = tied.ID
	if err := staleEffective.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("stale effective result Validate() error = %v, want ErrInvalidCompetition", err)
	}

	resolved := finishedResult("resolved", contest, 1, 2)
	resolved.SupersedesResultID = secondTie.ID
	outcome, err = competition.submitResult("resolved-command", resolved, testNow)
	if err != nil {
		t.Fatalf("resolved SubmitResult() error = %v", err)
	}
	if !outcome.CompetitionEnded || len(contest.Results) != 3 ||
		contest.Results[0].ID != tied.ID ||
		contest.EffectiveResultID != resolved.ID {
		t.Fatalf("resolved outcome/contest = %+v/%+v", outcome, contest)
	}
}

func TestResultInputIsCopiedAndReplayReturnsOriginalSemanticOutcome(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	result := finishedResult("final", contest)
	outcome, err := competition.submitResult("result-command", result, testNow)
	if err != nil {
		t.Fatalf("SubmitResult() error = %v", err)
	}
	result.Placements[0].EntryID = "mutated"
	if got := contest.Results[0].Placements[0].EntryID; got != "entry-1" {
		t.Fatalf("stored result entry = %q, want entry-1", got)
	}

	replayResult := finishedResult("final", contest)
	replay, err := competition.submitResult("result-command", replayResult, testNow.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("SubmitResult() replay error = %v", err)
	}
	if !replay.Replayed || !replay.CompetitionEnded ||
		!reflect.DeepEqual(replay.AdvancedEntryIDs, outcome.AdvancedEntryIDs) {
		t.Fatalf("replay = %+v, original = %+v", replay, outcome)
	}
	durableReplay, err := competition.submitResult(
		"result-command",
		contest.Results[0],
		testNow.AddDate(0, 0, 2),
	)
	if err != nil || !durableReplay.Replayed ||
		!reflect.DeepEqual(durableReplay.AdvancedEntryIDs, outcome.AdvancedEntryIDs) {
		t.Fatalf("durable result replay = %+v, %v", durableReplay, err)
	}
	mutatedDurableResult := contest.Results[0]
	mutatedDurableResult.SubmittedAt =
		mutatedDurableResult.SubmittedAt.Add(time.Minute)
	if _, err := competition.submitResult(
		"result-command",
		mutatedDurableResult,
		testNow.AddDate(0, 0, 3),
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("mutated durable timestamp error = %v, want ErrCommandConflict", err)
	}
	mutatedHistory, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	mutatedHistory.Stages[0].Contests[0].Results[0].SubmittedAt =
		mutatedHistory.Stages[0].Contests[0].Results[0].SubmittedAt.Add(time.Minute)
	if err := mutatedHistory.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("mutated durable timestamp Validate() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestInvalidResultDoesNotPartiallyProgress(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	result := finishedResult("bad", contest)
	result.RulesetVersion = "wrong"
	versionBefore := competition.Version
	if _, err := competition.submitResult("bad-command", result, testNow); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("SubmitResult() error = %v, want ErrInvalidResult", err)
	}
	nonFinishingQualifier := finishedResult("non-finishing-qualifier", contest)
	nonFinishingQualifier.Placements[0].Status = PlacementStatusForfeited
	if _, err := competition.submitResult(
		"non-finishing-qualifier-command",
		nonFinishingQualifier,
		testNow,
	); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("non-finishing qualifier error = %v, want ErrInvalidResult", err)
	}
	final := competition.Stages[1].Contests[0]
	if contest.Status != ContestStatusStarted || final.Slots[0].EntryID != "" ||
		len(contest.Results) != 0 || competition.Version != versionBefore {
		t.Fatalf("state mutated after invalid result: contest=%+v final=%+v version=%d", contest, final, competition.Version)
	}
}

func TestGenericContestCanAdvanceMultipleQualifiers(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	competition.Status = CompetitionStatusLocked
	competition.Entries = []Entry{
		{ID: "a", ParticipantID: "a", Kind: ParticipantKindIndividual},
		{ID: "b", ParticipantID: "b", Kind: ParticipantKindIndividual},
		{ID: "c", ParticipantID: "c", Kind: ParticipantKindIndividual},
		{ID: "d", ParticipantID: "d", Kind: ParticipantKindIndividual},
	}
	competition.Stages = []Stage{
		{
			Index: 0,
			Contests: []Contest{{
				ID:           "source",
				StageIndex:   0,
				Slots:        []Slot{{EntryID: "a"}, {EntryID: "b"}, {EntryID: "c"}, {EntryID: "d"}},
				AdvanceCount: 2,
				Status:       ContestStatusReady,
				Scheduling: SchedulingDetails{
					Status: SchedulingStatusNotRequested,
				},
				Destinations: []QualificationDestination{
					{QualifierIndex: 0, DestinationContestID: "final", SlotIndex: 0},
					{QualifierIndex: 1, DestinationContestID: "final", SlotIndex: 1},
				},
			}},
		},
		{
			Index: 1,
			Contests: []Contest{{
				ID:         "final",
				StageIndex: 1,
				Slots: []Slot{
					{Source: &QualificationSource{ContestID: "source", QualifierIndex: 0}},
					{Source: &QualificationSource{ContestID: "source", QualifierIndex: 1}},
				},
				AdvanceCount: 1,
				Status:       ContestStatusPending,
				Scheduling: SchedulingDetails{
					Status: SchedulingStatusNotRequested,
				},
			}},
		},
	}
	source := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, source)
	result := finishedResult("top-two", source, 1, 2, 3, 4)
	outcome, err := competition.submitResult("top-two-command", result, testNow)
	if err != nil {
		t.Fatalf("SubmitResult() error = %v", err)
	}
	if !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{"a", "b"}) {
		t.Fatalf("advanced = %v, want [a b]", outcome.AdvancedEntryIDs)
	}
	final := competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady ||
		final.Slots[0].EntryID != "a" ||
		final.Slots[1].EntryID != "b" {
		t.Fatalf("final = %+v", final)
	}
}

func TestProgressionRejectsEntryReconvergingIntoSameContest(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:                 FormatKindFixedKnockout,
		KnockoutRounds:       2,
		AllowQualifierFanout: true,
	})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	target := &competition.Stages[1].Contests[0]
	target.Slots[0].EntryID = "entry-1"
	source := &competition.Stages[0].Contests[1]
	source.Destinations = []QualificationDestination{{
		QualifierIndex:       0,
		DestinationContestID: target.ID,
		SlotIndex:            1,
	}}
	target.Slots[1].Source = &QualificationSource{
		ContestID:      source.ID,
		QualifierIndex: 0,
	}

	if err := competition.fillQualificationDestinations(
		source,
		[]EntryID{"entry-1"},
	); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf(
			"fillQualificationDestinations() error = %v, want ErrInvalidFormat",
			err,
		)
	}
	if target.Slots[1].EntryID != "" {
		t.Fatalf("target slot mutated to %q after rejected reconvergence", target.Slots[1].EntryID)
	}
}
