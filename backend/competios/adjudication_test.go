package competios

import (
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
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
	wrongForfeit := input
	wrongForfeit.ID = "forfeit-entry-2"
	wrongForfeit.ForfeitedEntryID = "entry-2"
	if _, err := competition.adjudicate(
		"adjudicate-wrong-forfeit",
		wrongForfeit,
		testNow.Add(2*time.Hour),
	); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("wrong withdrawal forfeit error = %v, want ErrInvalidAdjudication", err)
	}
	if contest.Status != ContestStatusAwaitingAdjudication ||
		contest.Revision != input.ExpectedRevision {
		t.Fatalf("contest mutated after wrong forfeit: %+v", contest)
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

	wrongForfeitAudit, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	decision = wrongForfeitAudit.Stages[0].Contests[0].Adjudications[0]
	decision.ForfeitedEntryID = "entry-2"
	decision.Placements = []Placement{
		{EntryID: "entry-1", Rank: 1, Status: PlacementStatusFinished},
		{EntryID: "entry-2", Rank: 2, Status: PlacementStatusForfeited},
	}
	wrongForfeitAudit.Stages[0].Contests[0].Adjudications[0] = decision
	if err := wrongForfeitAudit.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("wrong forfeit audit Validate() error = %v, want ErrInvalidCompetition", err)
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
	if _, err := competition.adjudicate(
		"advance-forfeited-entry",
		AdjudicationInput{
			ID:               "advance-forfeited-entry",
			ContestID:        contest.ID,
			Action:           AdjudicationActionForfeit,
			ActorUserID:      "organiser",
			Reason:           "invalid placement order",
			ExpectedRevision: contest.Revision,
			ForfeitedEntryID: "entry-1",
			Placements: []Placement{
				{EntryID: "entry-1", Rank: 1, Status: PlacementStatusForfeited},
				{EntryID: "entry-2", Rank: 2, Status: PlacementStatusFinished},
				{EntryID: "entry-3", Rank: 3, Status: PlacementStatusFinished},
			},
		},
		testNow.Add(2*time.Hour),
	); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("advancing forfeited entry error = %v, want ErrInvalidAdjudication", err)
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

func TestSecondPostLockWithdrawalCannotStrandContest(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw(
		"withdraw-entry-1",
		"entry-1",
		testNow.Add(2*time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	tamperedSecondWithdrawal, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	secondWithdrawalAt := testNow.Add(3 * time.Hour)
	tamperedSecondWithdrawal.Entries[1].WithdrawnAt = secondWithdrawalAt
	tamperedContest := &tamperedSecondWithdrawal.Stages[0].Contests[0]
	tamperedContest.Revision++
	secondWithdrawalOutcome := WithdrawalOutcome{
		PostLock:                       true,
		AwaitingAdjudicationContestIDs: []ContestID{tamperedContest.ID},
	}
	tamperedSecondWithdrawal.Withdrawals = append(
		tamperedSecondWithdrawal.Withdrawals,
		WithdrawalRecord{
			CommandID:                      "tampered-second-withdrawal",
			EntrySnapshot:                  cloneEntry(tamperedSecondWithdrawal.Entries[1]),
			PostLock:                       true,
			AwaitingAdjudicationContestIDs: []ContestID{tamperedContest.ID},
			WithdrawnAt:                    secondWithdrawalAt,
		},
	)
	hash, hashErr := commandPayloadHash("withdraw", EntryID("entry-2"))
	if hashErr != nil {
		t.Fatal(hashErr)
	}
	if err := tamperedSecondWithdrawal.recordCommand(
		"tampered-second-withdrawal",
		"withdraw",
		hash,
		secondWithdrawalOutcome,
		secondWithdrawalAt,
	); err != nil {
		t.Fatal(err)
	}
	if err := tamperedSecondWithdrawal.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("tampered second withdrawal Validate() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := competition.withdraw(
		"withdraw-entry-2",
		"entry-2",
		testNow.Add(3*time.Hour),
	); !errors.Is(err, ErrWithdrawalConflict) {
		t.Fatalf("second withdrawal error = %v, want ErrWithdrawalConflict", err)
	}
	if !competition.Entries[1].WithdrawnAt.IsZero() {
		t.Fatalf("second entry mutated after rejected withdrawal: %+v", competition.Entries[1])
	}
	outcome, err := competition.adjudicate(
		"forfeit-only-withdrawal",
		AdjudicationInput{
			ID:               "forfeit-only-withdrawal",
			ContestID:        contest.ID,
			Action:           AdjudicationActionForfeit,
			ActorUserID:      "organiser",
			Reason:           "the first entrant withdrew",
			ExpectedRevision: contest.Revision,
			ForfeitedEntryID: "entry-1",
		},
		testNow.Add(4*time.Hour),
	)
	if err != nil {
		t.Fatalf("forfeit after rejected second withdrawal error = %v", err)
	}
	if !outcome.CompetitionEnded || contest.Status != ContestStatusCompleted {
		t.Fatalf("forfeit outcome/contest = %+v/%+v", outcome, contest)
	}
	assertCompetitionValid(t, competition)
}

func TestSchedulingConfirmationCannotBypassPostLockWithdrawal(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(2 * time.Hour),
		WindowEndsAt:   testNow.Add(4 * time.Hour),
		DeadlineAt:     testNow.Add(3 * time.Hour),
	}
	if _, err := competition.requestScheduling(
		"schedule-before-withdrawal",
		intent,
		"schedule-request",
		testNow.Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.markSchedulingDeadlineMissed(
		"missed-scheduling-deadline",
		contest.ID,
		testNow.Add(3*time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw(
		"withdraw-after-scheduling-deadline",
		"entry-1",
		testNow.Add(3*time.Hour+30*time.Minute),
	); err != nil {
		t.Fatal(err)
	}

	if _, err := competition.adjudicate(
		"confirm-after-withdrawal",
		AdjudicationInput{
			ID:               "confirm-after-withdrawal",
			ContestID:        contest.ID,
			Action:           AdjudicationActionConfirm,
			ActorUserID:      "organiser",
			Reason:           "attempt to retain the old schedule",
			ExpectedRevision: contest.Revision,
			ConfirmedStartAt: testNow.Add(3*time.Hour + 45*time.Minute),
		},
		testNow.Add(3*time.Hour+45*time.Minute),
	); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("confirm after withdrawal error = %v, want ErrInvalidAdjudication", err)
	}
	if _, err := competition.adjudicate(
		"backdated-confirm-after-withdrawal",
		AdjudicationInput{
			ID:               "backdated-confirm-after-withdrawal",
			ContestID:        contest.ID,
			Action:           AdjudicationActionConfirm,
			ActorUserID:      "organiser",
			Reason:           "attempt to backdate the old schedule",
			ExpectedRevision: contest.Revision,
			ConfirmedStartAt: testNow.Add(3*time.Hour + 45*time.Minute),
		},
		testNow.Add(3*time.Hour+15*time.Minute),
	); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("backdated confirm after withdrawal error = %v, want ErrInvalidAdjudication", err)
	}
	if contest.Status != ContestStatusAwaitingAdjudication ||
		contest.Scheduling.Status != SchedulingStatusAwaitingAdjudication {
		t.Fatalf("contest changed after rejected confirmation: %+v", contest)
	}
	assertCompetitionValid(t, competition)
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
	if _, err := competition.withdraw(
		"withdraw-after-confirmation",
		"entry-1",
		intent.DeadlineAt.Add(2*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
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
	preReplayBinding := *contest.GameBinding
	preReplayBinding.Assignments = cloneContractAssignments(contest.GameBinding.Assignments)
	replayInput := AdjudicationInput{
		ID:               "replay-tied-game",
		ContestID:        contest.ID,
		Action:           AdjudicationActionReplay,
		ActorUserID:      "organiser",
		Reason:           "the tied game must be replayed",
		ExpectedRevision: contest.Revision,
	}
	if _, err := competition.adjudicate(
		"stale-replay-tied-game",
		replayInput,
		testNow.Add(-time.Minute),
	); !errors.Is(err, ErrInvalidAdjudication) {
		t.Fatalf("stale replay timestamp error = %v, want ErrInvalidAdjudication", err)
	}
	outcome, err := competition.adjudicate(
		"replay-tied-game",
		replayInput,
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
	assertCompetitionValid(t, competition)

	missingReplaySchedule, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	missingReplaySchedule.Stages[0].Contests[0].Scheduling = SchedulingDetails{
		Status: SchedulingStatusNotRequested,
	}
	if err := missingReplaySchedule.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("replay without schedule Validate() error = %v, want ErrInvalidCompetition", err)
	}

	missingReplayLineups, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	missingReplayLineups.Stages[0].Contests[0].Lineups = nil
	if err := missingReplayLineups.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("replay without lineups Validate() error = %v, want ErrInvalidCompetition", err)
	}

	tamperedHistoricalGame, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	tamperedHistoricalGame.Stages[0].Contests[0].Results[0].GameInstanceID =
		"forged-unused-game"
	if err := tamperedHistoricalGame.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("tampered historical game Validate() error = %v, want ErrInvalidCompetition", err)
	}

	staleBinding, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	staleBinding.Stages[0].Contests[0].GameBinding = &preReplayBinding
	if err := staleBinding.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("stale replay binding Validate() error = %v, want ErrInvalidCompetition", err)
	}

	request, err := buildLaunchRequest(*competition, *contest, "launch-replay", []SideAssignmentInput{
		{EntryID: contest.Slots[0].EntryID, Side: "white"},
		{EntryID: contest.Slots[1].EntryID, Side: "black"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveGameLaunch(
		"launch-replay",
		"test-game",
		request,
		testNow.Add(90*time.Minute),
	); err != nil || completed {
		t.Fatalf("reserve replay launch = completed=%v, err=%v", completed, err)
	}
	tamperedPendingLaunch, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	tamperedPendingLaunch.Stages[0].Contests[0].PendingGameLaunch.PayloadHash =
		"0000000000000000000000000000000000000000000000000000000000000000"
	if err := tamperedPendingLaunch.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("tampered pending launch Validate() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := competition.bindGame(
		"launch-replay",
		"test-game",
		request,
		contract4competios.LaunchOutcome{GameInstanceID: preReplayBinding.GameInstanceID},
		testNow.Add(90*time.Minute),
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("historical game reuse error = %v, want ErrCommandConflict", err)
	}
	if _, err := competition.bindGame(
		"launch-replay",
		"test-game",
		request,
		contract4competios.LaunchOutcome{GameInstanceID: "replayed-game"},
		testNow.Add(90*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.startContest(
		"start-replay",
		contest.ID,
		testNow.Add(2*time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	startedWithStaleBinding, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	startedWithStaleBinding.Stages[0].Contests[0].GameBinding = &preReplayBinding
	if err := startedWithStaleBinding.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("started contest with pre-replay binding Validate() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := competition.submitResult(
		"result-after-replay",
		finishedResult("result-after-replay", contest),
		testNow.Add(3*time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
}

func TestContestStartIDCannotBeReusedAfterReplay(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	initialRequest := prepareContestForLaunch(t, competition, contest)
	if _, err := competition.bindGame(
		"launch-"+string(contest.ID),
		"test-game",
		initialRequest,
		contract4competios.LaunchOutcome{GameInstanceID: "initial-game"},
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	initialStart := contract4competios.ContestStart{
		ID:             "durable-start",
		CompetitionID:  contract4competios.CompetitionID(competition.ID),
		ContestID:      contract4competios.ContestID(contest.ID),
		GameAdapterID:  "test-game",
		GameInstanceID: "initial-game",
		StartedAt:      testNow,
	}
	if _, err := competition.acknowledgeContestStart(
		"initial-start-command",
		initialStart,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.submitResult(
		"initial-tie",
		finishedResult("initial-tie", contest, 1, 1),
		testNow,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.adjudicate(
		"replay-for-start-id",
		AdjudicationInput{
			ID:               "replay-for-start-id",
			ContestID:        contest.ID,
			Action:           AdjudicationActionReplay,
			ActorUserID:      "organiser",
			Reason:           "replay the tied game",
			ExpectedRevision: contest.Revision,
		},
		testNow.Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	replayRequest, err := buildLaunchRequest(
		*competition,
		*contest,
		"launch-replayed-start",
		[]SideAssignmentInput{
			{EntryID: contest.Slots[0].EntryID, Side: "white"},
			{EntryID: contest.Slots[1].EntryID, Side: "black"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveGameLaunch(
		"launch-replayed-start",
		"test-game",
		replayRequest,
		testNow.Add(90*time.Minute),
	); err != nil || completed {
		t.Fatalf("reserve replayed start game = completed=%v, err=%v", completed, err)
	}
	if _, err := competition.bindGame(
		"launch-replayed-start",
		"test-game",
		replayRequest,
		contract4competios.LaunchOutcome{GameInstanceID: "replayed-game"},
		testNow.Add(90*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	replayedStart := initialStart
	replayedStart.GameInstanceID = "replayed-game"
	replayedStart.StartedAt = testNow.Add(2 * time.Hour)
	if _, err := competition.acknowledgeContestStart(
		"conflicting-replayed-start-command",
		replayedStart,
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("reused contest start ID error = %v, want ErrCommandConflict", err)
	}
	replayedStart.ID = "durable-start-2"
	if _, err := competition.acknowledgeContestStart(
		"replayed-start-command",
		replayedStart,
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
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
