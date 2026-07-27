package matchups

import (
	"testing"
	"time"
)

func TestPostLockWithdrawalRequiresAuditedForfeitWithoutReplacement(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]

	withdrawal, err := competition.withdraw(
		"withdraw-after-lock",
		"entry-1",
		testNow.Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("withdraw() error = %v", err)
	}
	if !withdrawal.PostLock ||
		len(withdrawal.AwaitingAdjudicationContestIDs) != 1 ||
		withdrawal.AwaitingAdjudicationContestIDs[0] != contest.ID ||
		withdrawal.PromotedEntryID != "" {
		t.Fatalf("withdrawal outcome = %+v", withdrawal)
	}
	if competition.Entries[0].WithdrawnAt.IsZero() ||
		contest.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("withdrawn entry/contest = %+v/%+v", competition.Entries[0], contest)
	}
	if len(competition.Withdrawals) != 1 ||
		!competition.Withdrawals[0].PostLock ||
		competition.Withdrawals[0].EntrySnapshot.ID != "entry-1" {
		t.Fatalf("withdrawal history = %+v", competition.Withdrawals)
	}

	input := AdjudicationInput{
		ID:               "forfeit-entry-1",
		ContestID:        contest.ID,
		Action:           AdjudicationActionForfeit,
		ActorUserID:      "organiser",
		Reason:           "participant withdrew after the bracket was locked",
		ExpectedRevision: contest.Revision,
		ForfeitedEntryID: "entry-1",
	}
	outcome, err := competition.adjudicate(
		"adjudicate-forfeit",
		input,
		testNow.Add(2*time.Hour),
	)
	if err != nil {
		t.Fatalf("adjudicate() error = %v", err)
	}
	if !outcome.CompetitionEnded ||
		len(outcome.AdvancedEntryIDs) != 1 ||
		outcome.AdvancedEntryIDs[0] != "entry-2" {
		t.Fatalf("adjudication outcome = %+v", outcome)
	}
	if len(contest.Results) != 0 || len(contest.Adjudications) != 1 {
		t.Fatalf(
			"game results/adjudications = %d/%d, want separate 0/1",
			len(contest.Results),
			len(contest.Adjudications),
		)
	}
	decision := contest.Adjudications[0]
	if decision.AffectedRevision != input.ExpectedRevision ||
		decision.EffectiveResultID == "" ||
		len(decision.Placements) != 2 ||
		decision.Placements[1].Status != PlacementStatusForfeited {
		t.Fatalf("stored adjudication = %+v", decision)
	}
	replay, err := competition.adjudicate(
		"adjudicate-forfeit",
		input,
		testNow.Add(3*time.Hour),
	)
	if err != nil || !replay.Replayed || !replay.CompetitionEnded {
		t.Fatalf("adjudicate() replay = %+v, %v", replay, err)
	}
}

func TestThreeParticipantForfeitUsesAuditedOrderedPlacements(t *testing.T) {
	competition := newTestCompetition(
		t,
		ParticipantKindIndividual,
		Format{Kind: FormatKindPreferans9},
	)
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw(
		"withdraw-entry-1",
		"entry-1",
		testNow.Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	outcome, err := competition.adjudicate(
		"adjudicate-three-player-forfeit",
		AdjudicationInput{
			ID:               "three-player-forfeit",
			ContestID:        contest.ID,
			Action:           AdjudicationActionForfeit,
			ActorUserID:      "organiser",
			Reason:           "entry 1 withdrew after seeding",
			ExpectedRevision: contest.Revision,
			ForfeitedEntryID: "entry-1",
			Placements: []Placement{
				{EntryID: "entry-2", Rank: 1, Status: PlacementStatusFinished},
				{EntryID: "entry-3", Rank: 2, Status: PlacementStatusFinished},
				{EntryID: "entry-1", Rank: 3, Status: PlacementStatusForfeited},
			},
		},
		testNow.Add(2*time.Hour),
	)
	if err != nil {
		t.Fatalf("adjudicate() error = %v", err)
	}
	if len(outcome.AdvancedEntryIDs) != 1 || outcome.AdvancedEntryIDs[0] != "entry-2" {
		t.Fatalf("advanced entries = %v, want entry-2", outcome.AdvancedEntryIDs)
	}
	final := competition.Stages[1].Contests[0]
	if final.Slots[0].EntryID != "entry-2" {
		t.Fatalf("first final slot = %q, want entry-2", final.Slots[0].EntryID)
	}
}

func TestConfirmAdjudicationSetsADeadlineMissedSchedule(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(time.Hour),
		WindowEndsAt:   testNow.Add(24 * time.Hour),
		DeadlineAt:     testNow.Add(2 * time.Hour),
	}
	if _, err := competition.requestScheduling(
		"schedule",
		intent,
		"schedule-1",
		testNow,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.markSchedulingDeadlineMissed(
		"deadline",
		contest.ID,
		intent.DeadlineAt,
	); err != nil {
		t.Fatal(err)
	}
	confirmedStart := testNow.Add(3 * time.Hour)
	outcome, err := competition.adjudicate(
		"confirm-schedule",
		AdjudicationInput{
			ID:               "confirm-schedule",
			ContestID:        contest.ID,
			Action:           AdjudicationActionConfirm,
			ActorUserID:      "organiser",
			Reason:           "captains agreed after the automated deadline",
			ExpectedRevision: contest.Revision,
			ConfirmedStartAt: confirmedStart,
		},
		intent.DeadlineAt.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("confirm adjudication error = %v", err)
	}
	if outcome.ContestStatus != ContestStatusReady ||
		contest.Scheduling.Status != SchedulingStatusConfirmed ||
		contest.Scheduling.ConfirmedStartAt != confirmedStart ||
		contest.Adjudications[0].ConfirmedStartAt != confirmedStart {
		t.Fatalf("confirmed contest/outcome = %+v/%+v", contest, outcome)
	}
}

func TestReplayAdjudicationPreservesTiedResultAndReopensLaunch(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	tied := finishedResult("tied-result", contest, 1, 1)
	if _, err := competition.submitResult("submit-tie", tied, testNow); err != nil {
		t.Fatal(err)
	}
	if contest.Status != ContestStatusAwaitingTiebreak {
		t.Fatalf("contest status = %q, want awaiting-tiebreak", contest.Status)
	}
	outcome, err := competition.adjudicate(
		"replay-tied-game",
		AdjudicationInput{
			ID:               "replay-tied-game",
			ContestID:        contest.ID,
			Action:           AdjudicationActionReplay,
			ActorUserID:      "organiser",
			Reason:           "the tied game must be replayed",
			ExpectedRevision: contest.Revision,
		},
		testNow.Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("replay adjudication error = %v", err)
	}
	if outcome.ContestStatus != ContestStatusReady ||
		contest.GameBinding != nil ||
		contest.EffectiveResultID != "" ||
		len(contest.Results) != 1 ||
		contest.Results[0].ID != tied.ID {
		t.Fatalf("reopened contest/outcome = %+v/%+v", contest, outcome)
	}
}

func TestVoidAdjudicationIsAppendOnlyAndIdempotent(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	input := AdjudicationInput{
		ID:               "void-contest",
		ContestID:        contest.ID,
		Action:           AdjudicationActionVoid,
		ActorUserID:      "organiser",
		Reason:           "the contest was created in error",
		ExpectedRevision: contest.Revision,
	}
	outcome, err := competition.adjudicate("void-contest", input, testNow)
	if err != nil || outcome.ContestStatus != ContestStatusVoided {
		t.Fatalf("void adjudication = %+v, %v", outcome, err)
	}
	replay, err := competition.adjudicate("void-contest", input, testNow.Add(time.Hour))
	if err != nil || !replay.Replayed || replay.ContestStatus != ContestStatusVoided {
		t.Fatalf("void replay = %+v, %v", replay, err)
	}
	if len(contest.Adjudications) != 1 {
		t.Fatalf("adjudications = %d, want 1", len(contest.Adjudications))
	}
}
