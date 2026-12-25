package competios

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateCompetitionID(t *testing.T) {
	t.Parallel()
	for _, id := range []CompetitionID{
		"cup-1",
		"Cup_2026",
		CompetitionID(strings.Repeat("a", maxCompetitionIDLength)),
	} {
		if err := ValidateCompetitionID(id); err != nil {
			t.Errorf("ValidateCompetitionID(%q) error = %v", id, err)
		}
	}
	for _, id := range []CompetitionID{
		"",
		"a/b",
		"a%2Fb",
		"cup.1",
		CompetitionID(strings.Repeat("a", maxCompetitionIDLength+1)),
	} {
		if err := ValidateCompetitionID(id); !errors.Is(err, ErrInvalidCompetition) {
			t.Errorf(
				"ValidateCompetitionID(%q) error = %v, want ErrInvalidCompetition",
				id,
				err,
			)
		}
	}
}

func TestCompetitionValidate(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	for name, mutate := range map[string]func(*Competition){
		"missing constructor field": func(candidate *Competition) {
			candidate.Name = ""
		},
		"negative version": func(candidate *Competition) {
			candidate.Version = -1
		},
		"unexplained version": func(candidate *Competition) {
			candidate.Version = 100
		},
		"invalid enrolling timestamp": func(candidate *Competition) {
			candidate.LockedAt = testNow
		},
		"unknown status": func(candidate *Competition) {
			candidate.Status = CompetitionStatus("unknown")
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			mutate(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestCompetitionValidateAcceptsEveryPersistedLifecycleState(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	assertCompetitionValid(t, competition)

	enrollEntries(t, competition, 2)
	assertCompetitionValid(t, competition)
	lockWithAdminOrder(t, competition)
	assertCompetitionValid(t, competition)

	contest := &competition.Stages[0].Contests[0]
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(-time.Hour),
		WindowEndsAt:   testNow.Add(time.Hour),
		DeadlineAt:     testNow.Add(30 * time.Minute),
	}
	if _, err := competition.requestScheduling("schedule", intent, "schedule-1", testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
	if _, err := competition.confirmSchedule("confirm", contest.ID, testNow, testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	lineups := make([]LineupSnapshot, len(contest.Slots))
	for index, slot := range contest.Slots {
		entry := competition.findEntry(slot.EntryID)
		lineups[index] = LineupSnapshot{
			EntryID: slot.EntryID,
			Members: []RosterMember{{UserID: string(entry.ParticipantID)}},
		}
	}
	if _, err := competition.lockLineups("lineups", contest.ID, lineups, testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, "launch", testExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveExecution("launch", request, testNow); err != nil || completed {
		t.Fatalf("reserveExecution() = completed=%v, err=%v", completed, err)
	}
	assertCompetitionValid(t, competition)
	if _, err := competition.bindExecution("launch", request, ExecutionReceiptForTest(request, "instance-1"), testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
	if _, err := competition.acceptExecutionEvent("start", mustExecutionEvent(t, executionStartedPayload(competition, contest, "start", testNow))); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	lockedAfterStart, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	lockedAfterStart.Status = CompetitionStatusLocked
	if err := lockedAfterStart.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("locked-after-start Validate() error = %v, want ErrInvalidCompetition", err)
	}

	if _, err := submitCompletedExecutionEvent(t, competition, "result", finishedResult("result-1", contest), testNow); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	wrongReplayOutcome, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	processedResult := wrongReplayOutcome.ProcessedCommands["result"]
	processedResult.Outcome, err = json.Marshal(SubmitResultOutcome{
		AdvancedEntryIDs: []EntryID{"entry-2"},
		CompetitionEnded: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongReplayOutcome.ProcessedCommands["result"] = processedResult
	if err := wrongReplayOutcome.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("wrong replay outcome Validate() error = %v, want ErrInvalidCompetition", err)
	}

	selfSuperseding, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	selfSuperseding.Stages[0].Contests[0].Results[0].SupersedesResultID = "result-1"
	if err := selfSuperseding.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("self-superseding result Validate() error = %v, want ErrInvalidCompetition", err)
	}

	missingSupersession, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	secondResult := missingSupersession.Stages[0].Contests[0].Results[0]
	secondResult.ID = "result-2"
	secondResult.SupersedesResultID = ""
	secondResult.SubmittedAt = secondResult.SubmittedAt.Add(time.Minute)
	missingSupersession.Stages[0].Contests[0].Results = append(
		missingSupersession.Stages[0].Contests[0].Results,
		secondResult,
	)
	if err := missingSupersession.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("missing-supersession Validate() error = %v, want ErrInvalidCompetition", err)
	}

	swappedVersions, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	scheduleCommand := swappedVersions.ProcessedCommands["schedule"]
	confirmCommand := swappedVersions.ProcessedCommands["confirm"]
	scheduleCommand.AggregateVersion, confirmCommand.AggregateVersion =
		confirmCommand.AggregateVersion, scheduleCommand.AggregateVersion
	swappedVersions.ProcessedCommands["schedule"] = scheduleCommand
	swappedVersions.ProcessedCommands["confirm"] = confirmCommand
	if err := swappedVersions.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("swapped command versions Validate() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestCompetitionValidateAcceptsPostLockWithdrawal(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	if _, err := competition.withdraw("withdraw", "entry-1", testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)
}

func TestCompetitionValidateRejectsMalformedAggregateFields(t *testing.T) {
	t.Parallel()
	locked := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, locked, 4)
	lockWithAdminOrder(t, locked)

	for name, mutate := range map[string]func(*Competition){
		"duplicate participant": func(candidate *Competition) {
			candidate.Entries[1].ParticipantID = candidate.Entries[0].ParticipantID
		},
		"invalid seeding placement": func(candidate *Competition) {
			candidate.Seeding.Placements[0] = "not-an-entry"
		},
		"broken qualification source": func(candidate *Competition) {
			candidate.Stages[1].Contests[0].Slots[0].Source.ContestID = "missing"
		},
		"swapped generated semifinals": func(candidate *Competition) {
			candidate.Stages[0].Contests[0], candidate.Stages[0].Contests[1] =
				candidate.Stages[0].Contests[1], candidate.Stages[0].Contests[0]
		},
		"impossible ready state": func(candidate *Competition) {
			candidate.Stages[0].Contests[0].StartedAt = testNow
		},
		"malformed processed command": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["enroll-1"]
			processed.Outcome = []byte(`{"Replayed":false}`)
			candidate.ProcessedCommands["enroll-1"] = processed
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(locked)
			if err != nil {
				t.Fatal(err)
			}
			mutate(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}

	t.Run("malformed waitlist entry", func(t *testing.T) {
		competition := newTestCompetition(t, ParticipantKindPerson, Format{
			Kind:           FormatKindFixedKnockout,
			KnockoutRounds: 1,
		})
		enrollEntries(t, competition, 3)
		competition.Waitlist[0].Acceptance.EvidenceID = ""
		if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
			t.Fatalf("Validate() error = %v, want ErrInvalidCompetition", err)
		}
	})

	t.Run("duplicate team roster member", func(t *testing.T) {
		competition := newTestCompetition(t, ParticipantKindTeam, Format{
			Kind:           FormatKindFixedKnockout,
			KnockoutRounds: 1,
		})
		enrollEntries(t, competition, 2)
		competition.Entries[1].Roster[0] = competition.Entries[0].Roster[0]
		if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
			t.Fatalf("Validate() error = %v, want ErrInvalidCompetition", err)
		}
	})
}

func assertCompetitionValid(t *testing.T, competition *Competition) {
	t.Helper()
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestFormatRequiredEntries(t *testing.T) {
	t.Parallel()
	for rounds := 1; rounds <= 8; rounds++ {
		got, err := (Format{
			Kind:           FormatKindFixedKnockout,
			KnockoutRounds: rounds,
		}).RequiredEntries()
		if err != nil {
			t.Fatalf("rounds %d: unexpected error: %v", rounds, err)
		}
		want := 1 << rounds
		if got != want {
			t.Fatalf("rounds %d: got %d entries, want %d", rounds, got, want)
		}
	}
	for _, rounds := range []int{0, 9} {
		if _, err := (Format{
			Kind:           FormatKindFixedKnockout,
			KnockoutRounds: rounds,
		}).RequiredEntries(); !errors.Is(err, ErrInvalidFormat) {
			t.Fatalf("rounds %d: got error %v, want ErrInvalidFormat", rounds, err)
		}
	}
	if got, err := (Format{Kind: FormatKindPreferans9}).RequiredEntries(); err != nil || got != 9 {
		t.Fatalf("Preferans 9 required entries = %d, %v; want 9, nil", got, err)
	}
}

func TestNewCompetitionRejectsInvalidTeamRosterPolicy(t *testing.T) {
	t.Parallel()
	_, err := NewCompetition(NewCompetitionInput{
		ID:               "cup-1",
		Name:             "Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  ParticipantKindTeam,
		Visibility:       VisibilityPublic,
		EnrollmentPolicy: EnrollmentPolicyOpen,
		Format:           Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1},
		CreatedAt:        testNow,
	})
	if !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("NewCompetition() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestEnrollTeamOfOneAndProtectRosterSnapshot(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindTeam, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	entry := testEntry(1, ParticipantKindTeam)
	if _, err := competition.enroll("enroll-1", entry, testNow); err != nil {
		t.Fatalf("Enroll() error = %v", err)
	}
	entry.Roster[0].UserID = "mutated"
	if got := competition.Entries[0].Roster[0].UserID; got != "user-1" {
		t.Fatalf("stored roster member = %q, want immutable user-1", got)
	}
}

func TestEnrollRejectsDuplicateRosterMemberAcrossTeams(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindTeam, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	first := testEntry(1, ParticipantKindTeam)
	if _, err := competition.enroll("enroll-1", first, testNow); err != nil {
		t.Fatalf("first Enroll() error = %v", err)
	}
	second := testEntry(2, ParticipantKindTeam)
	second.Roster[0] = first.Roster[0]
	if _, err := competition.enroll("enroll-2", second, testNow); !errors.Is(err, ErrDuplicateRosterMember) {
		t.Fatalf("second Enroll() error = %v, want ErrDuplicateRosterMember", err)
	}
}

func TestWaitlistWithdrawalPromotesNextEntryAndReplayReturnsSameOutcome(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 3)
	if len(competition.Entries) != 2 || len(competition.Waitlist) != 1 {
		t.Fatalf("entries/waitlist = %d/%d, want 2/1", len(competition.Entries), len(competition.Waitlist))
	}
	outcome, err := competition.withdraw("withdraw-1", "entry-1", testNow)
	if err != nil {
		t.Fatalf("Withdraw() error = %v", err)
	}
	if outcome.PromotedEntryID != "entry-3" {
		t.Fatalf("promoted = %q, want entry-3", outcome.PromotedEntryID)
	}
	if len(competition.Withdrawals) != 1 ||
		competition.Withdrawals[0].EntrySnapshot.ID != "entry-1" ||
		competition.Withdrawals[0].WasWaitlisted {
		t.Fatalf("withdrawal history = %+v", competition.Withdrawals)
	}
	replay, err := competition.withdraw("withdraw-1", "entry-1", testNow.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("Withdraw() replay error = %v", err)
	}
	if !replay.Replayed || replay.PromotedEntryID != "entry-3" {
		t.Fatalf("replay = %+v, want replayed original outcome", replay)
	}
	if _, err := competition.withdraw(
		"withdraw-promoted",
		"entry-3",
		testNow.AddDate(0, 0, 2),
	); err != nil {
		t.Fatalf("Withdraw(promoted) error = %v", err)
	}
	assertCompetitionValid(t, competition)

	missingAudit, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	missingAudit.Withdrawals = missingAudit.Withdrawals[1:]
	if err := missingAudit.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("missing withdrawal audit Validate() error = %v, want ErrInvalidCompetition", err)
	}

	falsePromotion, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	processed := falsePromotion.ProcessedCommands["withdraw-1"]
	processed.Outcome, err = json.Marshal(WithdrawalOutcome{})
	if err != nil {
		t.Fatal(err)
	}
	falsePromotion.ProcessedCommands["withdraw-1"] = processed
	if err := falsePromotion.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("false promotion receipt Validate() error = %v, want ErrInvalidCompetition", err)
	}

	wrongEntryAudit, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	wrongEntryAudit.Withdrawals[0].EntrySnapshot.ID = "entry-2"
	if err := wrongEntryAudit.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("wrong withdrawal entry Validate() error = %v, want ErrInvalidCompetition", err)
	}

	wrongTimestampAudit, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	wrongTimestampAudit.Withdrawals[0].WithdrawnAt =
		wrongTimestampAudit.Withdrawals[0].WithdrawnAt.Add(time.Minute)
	if err := wrongTimestampAudit.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("wrong withdrawal timestamp Validate() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestReserveSchedulingRejectsCommandIDAcrossContests(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)
	first := &competition.Stages[0].Contests[0]
	second := &competition.Stages[0].Contests[1]
	intent := func(contestID ContestID) SchedulingIntent {
		return SchedulingIntent{
			ContestID:      contestID,
			WindowStartsAt: testNow,
			WindowEndsAt:   testNow.Add(time.Hour),
			DeadlineAt:     testNow.Add(30 * time.Minute),
		}
	}
	if _, completed, err := competition.reserveScheduling(
		"shared-command",
		intent(first.ID),
		testNow,
	); err != nil || completed {
		t.Fatalf("first reservation = completed=%v, err=%v", completed, err)
	}
	tamperedPending, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	tamperedPending.Stages[0].Contests[0].PendingScheduling.PayloadHash =
		"0000000000000000000000000000000000000000000000000000000000000000"
	if err := tamperedPending.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("tampered pending scheduling Validate() error = %v, want ErrInvalidCompetition", err)
	}
	if _, _, err := competition.reserveScheduling(
		"shared-command",
		intent(second.ID),
		testNow,
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("second reservation error = %v, want ErrCommandConflict", err)
	}

	duplicatePending, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	copyOfPending := *duplicatePending.Stages[0].Contests[0].PendingScheduling
	duplicatePending.Version++
	copyOfPending.Intent = intent(second.ID)
	copyOfPending.ReservedAggregateVersion = duplicatePending.Version
	duplicatePending.Stages[0].Contests[1].PendingScheduling = &copyOfPending
	if err := duplicatePending.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("duplicate pending command Validate() error = %v, want ErrInvalidCompetition", err)
	}

	secondIntent := intent(second.ID)
	if _, completed, err := competition.reserveScheduling(
		"schedule-second",
		secondIntent,
		testNow,
	); err != nil || completed {
		t.Fatalf("second contest reservation = completed=%v, err=%v", completed, err)
	}
	if _, err := competition.bindScheduling(
		"schedule-second",
		secondIntent,
		"request-second",
		testNow,
	); err != nil {
		t.Fatalf("second contest bind error = %v", err)
	}
	if _, err := competition.confirmSchedule(
		"shared-command",
		second.ID,
		testNow.Add(45*time.Minute),
		testNow,
	); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("pending command reused by confirm error = %v, want ErrCommandConflict", err)
	}
	if second.Scheduling.Status != SchedulingStatusNegotiating {
		t.Fatalf("second contest scheduling status = %q, want negotiating", second.Scheduling.Status)
	}
	assertCompetitionValid(t, competition)
}

func TestWaitlistedEntryCanWithdrawWithoutChangingActiveEntries(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 3)
	before := []EntryID{competition.Entries[0].ID, competition.Entries[1].ID}
	outcome, err := competition.withdraw("withdraw-waitlisted", "entry-3", testNow)
	if err != nil {
		t.Fatalf("Withdraw(waitlisted) error = %v", err)
	}
	if !outcome.WasWaitlisted || outcome.PromotedEntryID != "" {
		t.Fatalf("Withdraw(waitlisted) outcome = %+v", outcome)
	}
	if len(competition.Waitlist) != 0 {
		t.Fatalf("waitlist = %+v, want empty", competition.Waitlist)
	}
	if len(competition.Withdrawals) != 1 ||
		competition.Withdrawals[0].EntrySnapshot.ID != "entry-3" ||
		!competition.Withdrawals[0].WasWaitlisted {
		t.Fatalf("withdrawal history = %+v", competition.Withdrawals)
	}
	after := []EntryID{competition.Entries[0].ID, competition.Entries[1].ID}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("active entries changed: before=%v after=%v", before, after)
	}
	replay, err := competition.withdraw(
		"withdraw-waitlisted",
		"entry-3",
		testNow.Add(time.Hour),
	)
	if err != nil || !replay.Replayed || !replay.WasWaitlisted {
		t.Fatalf("Withdraw(waitlisted) replay = %+v, %v", replay, err)
	}
}

func TestPersistedTimestampValidationUsesInstantEquality(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	offsetTime := testNow.In(time.FixedZone("UTC+05:30", 5*60*60+30*60))
	entry := testEntry(1, ParticipantKindPerson)
	if _, err := competition.enroll("offset-enroll", entry, offsetTime); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw(
		"offset-withdraw",
		entry.ID,
		offsetTime.Add(time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	persisted, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, persisted)
}

func TestCommandIDConflictFailsClosed(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	if _, err := competition.enroll("same-command", testEntry(1, ParticipantKindPerson), testNow); err != nil {
		t.Fatalf("first Enroll() error = %v", err)
	}
	if _, err := competition.enroll("same-command", testEntry(2, ParticipantKindPerson), testNow); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting Enroll() error = %v, want ErrCommandConflict", err)
	}
	if len(competition.Entries) != 1 {
		t.Fatalf("entries = %d, want 1 after conflict", len(competition.Entries))
	}
}

func TestUnderfilledLockCancelsIdempotently(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	})
	enrollEntries(t, competition, 3)
	seed := SeedInput{Policy: SeedPolicyRandom, RandomSeed: 7, ActorUserID: "organiser-1"}
	outcome, err := competition.lockEnrollment("lock", seed, testNow)
	if err != nil {
		t.Fatalf("LockEnrollment() error = %v", err)
	}
	if !outcome.Cancelled || outcome.RequiredEntries != 4 ||
		competition.Status != CompetitionStatusCancelled {
		t.Fatalf("outcome/status = %+v/%q, want cancelled with four required", outcome, competition.Status)
	}
	replay, err := competition.lockEnrollment("lock", seed, testNow.AddDate(0, 0, 1))
	if err != nil || !replay.Replayed || !replay.Cancelled {
		t.Fatalf("replay = %+v, %v; want replayed cancellation", replay, err)
	}
}
