package competios

import (
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

func TestScheduleConfirmAndLockImmutableLineups(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindTeam, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(24 * time.Hour),
		WindowEndsAt:   testNow.Add(7 * 24 * time.Hour),
		DeadlineAt:     testNow.Add(3 * 24 * time.Hour),
	}
	if outcome, err := competition.requestScheduling("schedule", intent, "togethered-1", testNow); err != nil ||
		outcome.Status != SchedulingStatusNegotiating {
		t.Fatalf("RequestScheduling() = %+v, %v", outcome, err)
	}
	if _, err := competition.requestScheduling("schedule-again", intent, "togethered-2", testNow); !errors.Is(err, ErrContestAlreadyScheduled) {
		t.Fatalf("second requestScheduling() error = %v, want ErrContestAlreadyScheduled", err)
	}
	startsAt := testNow.Add(4 * 24 * time.Hour)
	if outcome, err := competition.confirmSchedule("confirm", contest.ID, startsAt, testNow); err != nil ||
		outcome.Status != SchedulingStatusConfirmed {
		t.Fatalf("ConfirmSchedule() = %+v, %v", outcome, err)
	}
	lineups := []LineupSnapshot{
		{EntryID: "entry-1", Members: []RosterMember{{UserID: "user-1"}}},
		{EntryID: "entry-2", Members: []RosterMember{{UserID: "user-2"}}},
	}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); err != nil {
		t.Fatalf("LockLineups() error = %v", err)
	}
	if _, err := competition.lockLineups("lineups-again", contest.ID, lineups, testNow); !errors.Is(err, ErrLineupsAlreadyLocked) {
		t.Fatalf("second lockLineups() error = %v, want ErrLineupsAlreadyLocked", err)
	}
	lineups[0].Members[0].UserID = "mutated"
	if got := contest.Lineups[0].Members[0].UserID; got != "user-1" {
		t.Fatalf("stored lineup member = %q, want user-1", got)
	}
	if contest.Lineups[0].LockedAt != testNow {
		t.Fatalf("LockedAt = %v, want %v", contest.Lineups[0].LockedAt, testNow)
	}
	contest.GameBinding = &GameBinding{
		AdapterID:       "test-game",
		GameInstanceID:  "game-1",
		LaunchCommandID: "launch-1",
		LaunchedAt:      testNow,
	}
	if _, err := competition.startContest("start-early", contest.ID, startsAt.Add(-time.Second)); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("early startContest() error = %v, want ErrInvalidSchedule", err)
	}
	outcome, err := competition.startContest("start", contest.ID, startsAt)
	if err != nil || outcome.StartedAt != startsAt {
		t.Fatalf("startContest() = %+v, %v", outcome, err)
	}
	replay, err := competition.startContest("start", contest.ID, startsAt.Add(time.Hour))
	if err != nil || !replay.Replayed || replay.StartedAt != startsAt {
		t.Fatalf("startContest() replay = %+v, %v", replay, err)
	}
	if _, err := competition.startContest("start-again", contest.ID, startsAt.Add(time.Hour)); !errors.Is(err, ErrContestAlreadyStarted) {
		t.Fatalf("second startContest() error = %v, want ErrContestAlreadyStarted", err)
	}
}

func TestAcknowledgedContestStartVerifiesBindingAndSchedule(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	startsAt := testNow.Add(time.Hour)
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow,
		WindowEndsAt:   testNow.Add(2 * time.Hour),
		DeadlineAt:     testNow.Add(90 * time.Minute),
	}
	if _, err := competition.requestScheduling("schedule", intent, "togethered-1", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.confirmSchedule("confirm", contest.ID, startsAt, testNow); err != nil {
		t.Fatal(err)
	}
	lineups := []LineupSnapshot{
		{EntryID: contest.Slots[0].EntryID, Members: []RosterMember{{UserID: string(competition.findEntry(contest.Slots[0].EntryID).ParticipantID)}}},
		{EntryID: contest.Slots[1].EntryID, Members: []RosterMember{{UserID: string(competition.findEntry(contest.Slots[1].EntryID).ParticipantID)}}},
	}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); err != nil {
		t.Fatal(err)
	}
	contest.GameBinding = &GameBinding{
		AdapterID:       "chess-raiders",
		GameInstanceID:  "game-1",
		LaunchCommandID: "launch-1",
		LaunchedAt:      testNow,
	}
	start := contract4competios.ContestStart{
		ID:             "start-1",
		CompetitionID:  contract4competios.CompetitionID(competition.ID),
		ContestID:      contract4competios.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      startsAt,
	}
	tooEarly := start
	tooEarly.StartedAt = startsAt.Add(-time.Nanosecond)
	if _, err := competition.acknowledgeContestStart("start-early", tooEarly); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("early acknowledged start error = %v, want ErrInvalidSchedule", err)
	}
	wrongAdapter := start
	wrongAdapter.GameAdapterID = "forged"
	if _, err := competition.acknowledgeContestStart("start-wrong-adapter", wrongAdapter); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("mismatched adapter error = %v, want ErrInvalidCommand", err)
	}
	unknown := start
	unknown.ContestID = "unknown"
	if _, err := competition.acknowledgeContestStart("start-unknown", unknown); !errors.Is(err, ErrContestNotFound) {
		t.Fatalf("unknown contest error = %v, want ErrContestNotFound", err)
	}
	outcome, err := competition.acknowledgeContestStart("start", start)
	if err != nil || outcome.ContestID != contest.ID || outcome.StartedAt != startsAt {
		t.Fatalf("acknowledgeContestStart() = %+v, %v", outcome, err)
	}
	if contest.ContestStartID != start.ID || contest.Status != ContestStatusStarted {
		t.Fatalf("stored contest start = %+v", contest)
	}
	replay, err := competition.acknowledgeContestStart("start", start)
	if err != nil || !replay.Replayed || replay.StartedAt != startsAt {
		t.Fatalf("acknowledgeContestStart() replay = %+v, %v", replay, err)
	}
	conflict := start
	conflict.GameInstanceID = "different-game"
	if _, err := competition.acknowledgeContestStart("start", conflict); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting acknowledged start error = %v, want ErrCommandConflict", err)
	}
}

func TestSchedulingDeadlineFailsClosedIntoAdjudication(t *testing.T) {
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
		WindowEndsAt:   testNow.Add(7 * 24 * time.Hour),
		DeadlineAt:     testNow.Add(24 * time.Hour),
	}
	if _, err := competition.requestScheduling("schedule", intent, "togethered-1", testNow); err != nil {
		t.Fatalf("RequestScheduling() error = %v", err)
	}
	if _, err := competition.confirmSchedule(
		"late-confirm",
		contest.ID,
		intent.DeadlineAt.Add(time.Hour),
		intent.DeadlineAt,
	); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("late ConfirmSchedule() error = %v, want ErrInvalidSchedule", err)
	}
	if _, err := competition.markSchedulingDeadlineMissed(
		"deadline-early",
		contest.ID,
		intent.DeadlineAt.Add(-time.Second),
	); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("early deadline error = %v, want ErrInvalidSchedule", err)
	}
	outcome, err := competition.markSchedulingDeadlineMissed(
		"deadline",
		contest.ID,
		intent.DeadlineAt,
	)
	if err != nil {
		t.Fatalf("MarkSchedulingDeadlineMissed() error = %v", err)
	}
	if outcome.Status != SchedulingStatusAwaitingAdjudication ||
		contest.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("outcome/contest status = %q/%q", outcome.Status, contest.Status)
	}
}

func TestScheduleConfirmationRejectsPostLockWithdrawal(t *testing.T) {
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
	if _, err := competition.withdraw(
		"withdraw-during-negotiation",
		"entry-1",
		testNow.Add(90*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.confirmSchedule(
		"confirm-after-withdrawal",
		contest.ID,
		testNow.Add(2*time.Hour+30*time.Minute),
		testNow.Add(2*time.Hour),
	); !errors.Is(err, ErrContestNotReady) {
		t.Fatalf("confirm after withdrawal error = %v, want ErrContestNotReady", err)
	}
	if contest.Status != ContestStatusAwaitingAdjudication ||
		contest.Scheduling.Status != SchedulingStatusNegotiating {
		t.Fatalf("contest changed after rejected confirmation: %+v", contest)
	}
	assertCompetitionValid(t, competition)
}

func TestLineupRejectsIneligibleRosterMemberWithoutMutation(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindTeam, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(time.Hour),
		WindowEndsAt:   testNow.Add(48 * time.Hour),
		DeadlineAt:     testNow.Add(24 * time.Hour),
	}
	if _, err := competition.requestScheduling("schedule", intent, "togethered-1", testNow); err != nil {
		t.Fatalf("RequestScheduling() error = %v", err)
	}
	if _, err := competition.confirmSchedule(
		"confirm",
		contest.ID,
		testNow.Add(25*time.Hour),
		testNow,
	); err != nil {
		t.Fatalf("ConfirmSchedule() error = %v", err)
	}
	lineups := []LineupSnapshot{
		{EntryID: "entry-1", Members: []RosterMember{{UserID: "outsider"}}},
		{EntryID: "entry-2", Members: []RosterMember{{UserID: "user-2"}}},
	}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); !errors.Is(err, ErrInvalidLineup) {
		t.Fatalf("LockLineups() error = %v, want ErrInvalidLineup", err)
	}
	if len(contest.Lineups) != 0 {
		t.Fatalf("lineups mutated after rejection: %+v", contest.Lineups)
	}
}

func TestGameInstanceCannotBeSharedAcrossContests(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	first := &competition.Stages[0].Contests[0]
	second := &competition.Stages[0].Contests[1]

	firstRequest := prepareContestForLaunch(t, competition, first)
	if _, err := competition.bindGame(
		"launch-"+string(first.ID),
		"test-game",
		firstRequest,
		contract4competios.LaunchOutcome{GameInstanceID: "shared-game"},
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	secondRequest := prepareContestForLaunch(t, competition, second)
	if _, err := competition.bindGame(
		"launch-"+string(second.ID),
		"test-game",
		secondRequest,
		contract4competios.LaunchOutcome{GameInstanceID: "shared-game"},
		testNow.Add(-time.Minute),
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("shared game instance error = %v, want ErrCommandConflict", err)
	}
	if _, err := competition.bindGame(
		"launch-"+string(second.ID),
		"test-game",
		secondRequest,
		contract4competios.LaunchOutcome{GameInstanceID: "second-game"},
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	duplicatePersistedBinding, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	duplicatePersistedBinding.Stages[0].Contests[1].GameBinding.GameInstanceID = "shared-game"
	launchCommandID := "launch-" + string(second.ID)
	processed := duplicatePersistedBinding.ProcessedCommands[launchCommandID]
	processed.Outcome = []byte(
		`{"Replayed":false,"ContestID":"` + string(second.ID) +
			`","AdapterID":"test-game","GameInstanceID":"shared-game"}`,
	)
	duplicatePersistedBinding.ProcessedCommands[launchCommandID] = processed
	if err := duplicatePersistedBinding.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("duplicate persisted game instance Validate() error = %v, want ErrInvalidCompetition", err)
	}
}
