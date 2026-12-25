package competios

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func byeCapableFormat(rounds int) Format {
	return Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: rounds}
}

func TestByeCapableKnockoutLocksDeterministicAuditableByes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		rounds   int
		entrants int
	}{
		{rounds: 2, entrants: 2},
		{rounds: 2, entrants: 3},
		{rounds: 3, entrants: 4},
		{rounds: 3, entrants: 5},
		{rounds: 4, entrants: 8},
		{rounds: 4, entrants: 9},
		{rounds: 4, entrants: 10},
		{rounds: 4, entrants: 12},
		{rounds: 4, entrants: 15},
	} {
		t.Run(fmt.Sprintf("%d-of-%d", test.entrants, 1<<test.rounds), func(t *testing.T) {
			capacity := 1 << test.rounds
			competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(test.rounds))
			enrollEntries(t, competition, test.entrants)
			lockWithAdminOrder(t, competition)

			if competition.Status != CompetitionStatusLocked || len(competition.Seeding.Placements) != capacity {
				t.Fatalf("locked snapshot = %+v", competition)
			}
			if got, want := len(competition.ByeAdvances()), capacity-test.entrants; got != want {
				t.Fatalf("bye advances = %d, want %d", got, want)
			}
			actualFirstRoundContests := len(competition.Stages[0].Contests)
			if got, want := actualFirstRoundContests, test.entrants-capacity/2; got != want {
				t.Fatalf("actual first-round contests = %d, want %d", got, want)
			}
			for _, contest := range competition.Stages[0].Contests {
				if !contestSlotsResolved(&contest) || contest.Status != ContestStatusReady ||
					len(contest.Results) != 0 || contest.ExecutionBinding != nil {
					t.Fatalf("first-round contest fabricated gameplay state: %+v", contest)
				}
			}
			if err := competition.Validate(); err != nil {
				t.Fatalf("locked bye bracket Validate() = %v", err)
			}

			clone, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(clone.ByeAdvances(), competition.ByeAdvances()) {
				t.Fatalf("bye audit evidence did not survive cloning: %+v", clone.ByeAdvances())
			}
		})
	}
}

func TestByeCapableKnockoutAdvancesWithoutFakeFirstRoundContest(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)

	if got := len(competition.Stages[0].Contests); got != 1 {
		t.Fatalf("first-round contests = %d, want one real seed-8-v-seed-9 contest", got)
	}
	quarterfinal := &competition.Stages[1].Contests[0]
	if quarterfinal.Slots[0].EntryID == "" || quarterfinal.Slots[0].Source != nil || quarterfinal.Slots[1].Source == nil {
		t.Fatalf("quarterfinal should join explicit bye to real contest qualifier: %+v", quarterfinal)
	}
	realContest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, realContest)
	if _, err := submitCompletedExecutionEvent(t, competition, "result-real", finishedResult("result-real", realContest), testNow.Add(time.Minute)); err != nil {
		t.Fatalf("submit real contest = %v", err)
	}
	if quarterfinal.Status != ContestStatusReady || !contestSlotsResolved(quarterfinal) {
		t.Fatalf("bye-plus-result quarterfinal = %+v", quarterfinal)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("advanced bye bracket Validate() = %v", err)
	}
}

func TestByeAdvanceWithdrawalUsesOrdinaryDownstreamForfeitAdjudication(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	byeEntry := competition.ByeAdvances()[0].EntryID
	quarterfinal := &competition.Stages[1].Contests[0]
	realContest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, realContest)
	if _, err := submitCompletedExecutionEvent(t, competition, "result-before-bye-withdrawal", finishedResult("result-before-bye-withdrawal", realContest), testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !contestSlotsResolved(quarterfinal) || quarterfinal.Status != ContestStatusReady {
		t.Fatalf("downstream contest before withdrawal = %+v", quarterfinal)
	}
	if _, err := competition.withdraw("withdraw-bye-forfeit", byeEntry, testNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if quarterfinal.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("withdrawn bye target = %+v", quarterfinal)
	}
	outcome, err := competition.adjudicate("forfeit-bye", AdjudicationInput{
		ID: "forfeit-bye", ContestID: quarterfinal.ID, Action: AdjudicationActionForfeit,
		ActorUserID: "organiser", Reason: "withdrawn", ExpectedRevision: quarterfinal.Revision, ForfeitedEntryID: byeEntry,
	}, testNow.Add(3*time.Minute))
	if err != nil || quarterfinal.Status != ContestStatusCompleted || len(outcome.AdvancedEntryIDs) != 1 || outcome.AdvancedEntryIDs[0] == byeEntry {
		t.Fatalf("downstream bye forfeit = %+v, %+v, %v", quarterfinal, outcome, err)
	}
	if len(quarterfinal.Results) != 0 || len(quarterfinal.Adjudications) != 1 {
		t.Fatalf("bye forfeit must append adjudication without fake game result: %+v", quarterfinal)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("adjudicated bye withdrawal Validate() = %v", err)
	}
}

func TestByeWithdrawalCannotBeResurrectedWhenUpstreamOpponentAdvances(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)

	byeEntry := competition.ByeAdvances()[0].EntryID
	quarterfinal := &competition.Stages[1].Contests[0]
	realContest := &competition.Stages[0].Contests[0]
	if _, err := competition.withdraw("withdraw-bye-before-result", byeEntry, testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if quarterfinal.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("withdrawn bye target = %+v", quarterfinal)
	}

	prepareContestForPlay(t, competition, realContest)
	if _, err := submitCompletedExecutionEvent(t, competition,
		"result-after-bye-withdrawal",
		finishedResult("result-after-bye-withdrawal", realContest),
		testNow.Add(2*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if quarterfinal.Status != ContestStatusAwaitingAdjudication || !contestSlotsResolved(quarterfinal) {
		t.Fatalf("upstream advance resurrected withdrawn bye target: %+v", quarterfinal)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("advanced withdrawn bye bracket Validate() = %v", err)
	}
}

func TestByeCapableKnockoutRejectsMalformedByeEvidenceAndRetainsLegacyExactRule(t *testing.T) {
	t.Parallel()
	legacy := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 4})
	enrollEntries(t, legacy, 9)
	if outcome, err := legacy.lockEnrollment("legacy-lock", SeedInput{Policy: SeedPolicyAdmin, AdminOrder: entryIDs(legacy.Entries), ActorUserID: "organiser"}, testNow); err != nil || !outcome.Cancelled {
		t.Fatalf("legacy undersubscribed lock = %+v, %v; want unchanged exact-capacity cancellation", outcome, err)
	}

	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	for name, mutate := range map[string]func(*Competition){
		"unmapped bye entry": func(candidate *Competition) {
			candidate.Stages[1].Contests[0].Slots[0].EntryID = "entry-9"
		},
		"mutated bye seed placement": func(candidate *Competition) {
			candidate.Seeding.Placements[0] = "entry-9"
		},
		"bye attached to source": func(candidate *Competition) {
			slot := &candidate.Stages[1].Contests[0].Slots[0]
			slot.Source = &QualificationSource{ContestID: candidate.Stages[0].Contests[0].ID, QualifierIndex: 0}
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			mutate(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want malformed persisted bye state rejected", err)
			}
		})
	}
}

func TestByeCapableLockIsReplaySafeAndPostLockWithdrawalUsesOnlyActualContests(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	input := SeedInput{Policy: SeedPolicyAdmin, AdminOrder: entryIDs(competition.Entries), ActorUserID: "organiser"}
	first, err := competition.lockEnrollment("lock", input, testNow)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := competition.lockEnrollment("lock", input, testNow.Add(time.Hour))
	if err != nil || !replayed.Replayed || replayed != (LockEnrollmentOutcome{Replayed: true, RequiredEntries: first.RequiredEntries}) {
		t.Fatalf("retry-safe lock replay = %+v, %v", replayed, err)
	}

	byeEntry := competition.ByeAdvances()[0].EntryID
	withdrawal, err := competition.withdraw("withdraw-bye", byeEntry, testNow.Add(time.Minute))
	if err != nil || !withdrawal.PostLock {
		t.Fatalf("withdraw bye entry = %+v, %v", withdrawal, err)
	}
	if len(withdrawal.AwaitingAdjudicationContestIDs) == 0 {
		t.Fatal("withdrawal should require adjudication only for the actual downstream contest")
	}
	for _, contestID := range withdrawal.AwaitingAdjudicationContestIDs {
		if contestID == "" {
			t.Fatal("withdrawal returned an empty contest ID")
		}
		for _, firstRoundContest := range competition.Stages[0].Contests {
			if contestID == firstRoundContest.ID {
				t.Fatalf("withdrawal referred to synthetic bye contest %q", contestID)
			}
		}
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("withdrawn bye bracket Validate() = %v", err)
	}
}

func TestByeCapableAllowsHalfOfConfiguredCapacityAndWaitlistsAtCapacity(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(3))
	enrollEntries(t, competition, 3)
	if outcome, err := competition.lockEnrollment("too-few", SeedInput{Policy: SeedPolicyAdmin, AdminOrder: entryIDs(competition.Entries), ActorUserID: "organiser"}, testNow); err != nil || !outcome.Cancelled {
		t.Fatalf("lower-half lock = %+v, %v", outcome, err)
	}

	half := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(3))
	enrollEntries(t, half, 4)
	if outcome, err := half.lockEnrollment("exact-half", SeedInput{Policy: SeedPolicyAdmin, AdminOrder: entryIDs(half.Entries), ActorUserID: "organiser"}, testNow); err != nil || outcome.Cancelled {
		t.Fatalf("exact-half lock = %+v, %v", outcome, err)
	}
	if got := len(half.ByeAdvances()); got != 4 {
		t.Fatalf("exact-half bye advances = %d, want 4", got)
	}

	full := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(3))
	enrollEntries(t, full, 9)
	if got := len(full.Entries); got != 8 || len(full.Waitlist) != 1 {
		t.Fatalf("capacity waitlist = entries %d, waitlist %d", len(full.Entries), len(full.Waitlist))
	}
}

func TestLegacyFixedKnockoutDecodesWithoutByeSnapshot(t *testing.T) {
	t.Parallel()
	legacy := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2})
	enrollEntries(t, legacy, 4)
	lockWithAdminOrder(t, legacy)
	encoded, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) == 0 || len(legacy.ByeAdvances()) != 0 {
		t.Fatal("legacy fixture unexpectedly acquired bye evidence")
	}
	var decoded Competition
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := decoded.Validate(); err != nil || len(decoded.ByeAdvances()) != 0 {
		t.Fatalf("legacy decode = %+v, %v", decoded.Seeding, err)
	}
}
