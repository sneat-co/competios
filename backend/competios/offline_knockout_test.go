package competios

// offline_knockout_test.go validates that the existing FixedKnockout and
// ByeCapableKnockoutV1 formats work correctly for the offline-tournament
// use case: organiser-entered person participants without individual accounts.
//
// Key properties verified:
//   - Organiser can enrol named person entries on behalf of participants.
//   - Seeding by organiser-specified order (SeedPolicyAdmin) works correctly.
//   - Random draw seeding (SeedPolicyRandom) produces a valid bracket.
//   - An 8-entrant exact-capacity fixed knockout generates a correct bracket.
//   - A non-power-of-two count (e.g. 6-of-8) generates a bye-capable bracket
//     with the right number of recorded byes.
//
// This file does NOT rebuild the bracket generator — it reuses buildStages /
// buildByeCapableKnockoutStages. The organiser's user ID acts as the actor for
// every acceptance record; no separate participant account is required.

import (
	"fmt"
	"testing"
	"time"
)

// organiserEntry creates a person Entry where the organiser is the accepting
// actor, simulating a participant without their own account.
func organiserEntry(index int, organiserUserID string) Entry {
	return Entry{
		ID:            EntryID(fmt.Sprintf("player-%d", index)),
		ParticipantID: ParticipantID(fmt.Sprintf("player-pid-%d", index)),
		Kind:          ParticipantKindPerson,
		Acceptance: EntryAcceptance{
			ActorUserID: organiserUserID,
			ActorRole:   "organiser",
			EvidenceID:  fmt.Sprintf("offline-registration-%d", index),
			AcceptedAt:  testNow.Add(time.Duration(index) * time.Minute),
		},
		// SeedRank is set to index so ranked seeding is also testable.
		SeedRank: index,
	}
}

// enrollOrganiserEntries enrolls n person entries on behalf of the organiser.
func enrollOrganiserEntries(t *testing.T, competition *Competition, count int, organiserUserID string) {
	t.Helper()
	for i := 1; i <= count; i++ {
		if _, err := competition.enroll(
			fmt.Sprintf("enroll-%d", i),
			organiserEntry(i, organiserUserID),
			testNow.Add(time.Duration(i)*time.Minute),
		); err != nil {
			t.Fatalf("enroll organiser entry %d: %v", i, err)
		}
	}
}

// TestOfflineKnockout8EntrantFixedBracket verifies that an organiser can lock
// an exact 8-entrant fixed-knockout bracket using admin-order seeding.
func TestOfflineKnockout8EntrantFixedBracket(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 3,
	})
	enrollOrganiserEntries(t, competition, 8, "organiser-alice")

	// Seed by organiser-specified order.
	adminOrder := make([]EntryID, len(competition.Entries))
	for i, entry := range competition.Entries {
		adminOrder[i] = entry.ID
	}
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  adminOrder,
		ActorUserID: "organiser-alice",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("lockEnrollment: %v", err)
	}

	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	if len(competition.Stages) != 3 {
		t.Fatalf("stages = %d, want 3", len(competition.Stages))
	}
	// 8-entrant bracket: 4 QF + 2 SF + 1 Final = 7 contests.
	totalContests := 0
	for _, stage := range competition.Stages {
		totalContests += len(stage.Contests)
	}
	if totalContests != 7 {
		t.Fatalf("total contests = %d, want 7", totalContests)
	}
	// First round: all slots resolved (no qualification source needed).
	for i, contest := range competition.Stages[0].Contests {
		if contest.Status != ContestStatusReady {
			t.Errorf("QF[%d] status = %q, want ready", i, contest.Status)
		}
		if !contestSlotsResolved(&contest) {
			t.Errorf("QF[%d]: unresolved slots", i)
		}
	}
	// Bye advances must be empty for exact-capacity fixed knockout.
	if byes := competition.ByeAdvances(); len(byes) != 0 {
		t.Fatalf("bye advances = %d, want 0 for exact 8-entrant bracket", len(byes))
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

// TestOfflineKnockout8EntrantRandomDraw verifies that random-draw seeding
// produces a valid 8-entrant fixed bracket.
func TestOfflineKnockout8EntrantRandomDraw(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 3,
	})
	enrollOrganiserEntries(t, competition, 8, "organiser-bob")
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyRandom,
		RandomSeed:  12345,
		ActorUserID: "organiser-bob",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("random lockEnrollment: %v", err)
	}
	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

// TestOfflineKnockoutNonPowerOfTwoWithByes verifies that 6 organiser-entered
// players produce a valid bye-capable 8-slot bracket with 2 recorded byes.
func TestOfflineKnockoutNonPowerOfTwoWithByes(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindByeCapableKnockoutV1,
		KnockoutRounds: 3, // capacity 8
	})
	// Enrol 6 of 8 slots — 2 byes expected.
	enrollOrganiserEntries(t, competition, 6, "organiser-carol")

	adminOrder := make([]EntryID, len(competition.Entries))
	for i, entry := range competition.Entries {
		adminOrder[i] = entry.ID
	}
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  adminOrder,
		ActorUserID: "organiser-carol",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("lockEnrollment: %v", err)
	}

	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	// 8-slot bracket with 6 confirmed → 2 byes.
	byes := competition.ByeAdvances()
	if len(byes) != 2 {
		t.Fatalf("bye advances = %d, want 2 for 6-of-8", len(byes))
	}
	// Each bye must reference a valid downstream contest and entry.
	for i, bye := range byes {
		if bye.EntryID == "" || bye.DestinationContestID == "" {
			t.Errorf("bye[%d]: missing fields %+v", i, bye)
		}
		found := false
		for stageIndex := range competition.Stages {
			for contestIndex := range competition.Stages[stageIndex].Contests {
				if competition.Stages[stageIndex].Contests[contestIndex].ID == bye.DestinationContestID {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("bye[%d]: destination contest %q not found in stages", i, bye.DestinationContestID)
		}
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

// TestOfflineKnockout5of8EntrantsBracket checks a 5-of-8 non-power-of-two case
// with a random draw for seeding.
func TestOfflineKnockout5of8EntrantsBracket(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindByeCapableKnockoutV1,
		KnockoutRounds: 3,
	})
	enrollOrganiserEntries(t, competition, 5, "organiser-dave")
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyRandom,
		RandomSeed:  999,
		ActorUserID: "organiser-dave",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("lockEnrollment: %v", err)
	}
	// 8-slot bracket with 5 confirmed → 3 byes.
	byes := competition.ByeAdvances()
	if len(byes) != 3 {
		t.Fatalf("bye advances = %d, want 3 for 5-of-8", len(byes))
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

// TestOfflineKnockoutOrganiserEntryHasNoRoster confirms person entries
// entered by an organiser carry no roster (person kind has no roster members).
func TestOfflineKnockoutOrganiserEntryHasNoRoster(t *testing.T) {
	t.Parallel()
	entry := organiserEntry(1, "organiser-1")
	if len(entry.Roster) != 0 {
		t.Fatalf("person entry roster = %d members, want 0", len(entry.Roster))
	}
	if entry.Kind != ParticipantKindPerson {
		t.Fatalf("entry kind = %q, want person", entry.Kind)
	}
}
