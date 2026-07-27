package matchups

import (
	"errors"
	"testing"
	"time"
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
