package matchups

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestFormatRequiredEntries(t *testing.T) {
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
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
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
}

func TestWaitlistedEntryCanWithdrawWithoutChangingActiveEntries(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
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

func TestCommandIDConflictFailsClosed(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	if _, err := competition.enroll("same-command", testEntry(1, ParticipantKindIndividual), testNow); err != nil {
		t.Fatalf("first Enroll() error = %v", err)
	}
	if _, err := competition.enroll("same-command", testEntry(2, ParticipantKindIndividual), testNow); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting Enroll() error = %v, want ErrCommandConflict", err)
	}
	if len(competition.Entries) != 1 {
		t.Fatalf("entries = %d, want 1 after conflict", len(competition.Entries))
	}
}

func TestUnderfilledLockCancelsIdempotently(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{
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
