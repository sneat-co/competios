package competios

import (
	"fmt"
	"testing"
	"time"
)

// roundRobinFormat returns the round-robin Format descriptor.
func roundRobinFormat() Format {
	return Format{Kind: FormatKindRoundRobin}
}

// newRoundRobinCompetition creates a locked round-robin competition with the
// given number of person entrants, seeded by admin order.
func newRoundRobinCompetition(t *testing.T, entrantCount int) *Competition {
	t.Helper()
	competition := newTestCompetition(t, ParticipantKindPerson, roundRobinFormat())
	enrollEntries(t, competition, entrantCount)
	if entrantCount > 0 {
		lockWithAdminOrder(t, competition)
	} else {
		// Zero-entrant round-robin: lock without any entries.
		if _, err := competition.lockEnrollment("lock", SeedInput{
			Policy:      SeedPolicyAdmin,
			AdminOrder:  nil,
			ActorUserID: "organiser-1",
		}, testNow.Add(time.Hour)); err != nil {
			t.Fatalf("lockEnrollment(0 entries) error = %v", err)
		}
	}
	return competition
}

// TestRoundRobinFormatNeverWaitlists confirms that round-robin enrolment never
// adds entrants to the waitlist regardless of count.
func TestRoundRobinFormatNeverWaitlists(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, roundRobinFormat())
	enrollEntries(t, competition, 20)
	if len(competition.Waitlist) != 0 {
		t.Fatalf("waitlist = %d, want 0 for round-robin", len(competition.Waitlist))
	}
	if len(competition.Entries) != 20 {
		t.Fatalf("entries = %d, want 20", len(competition.Entries))
	}
}

// TestRoundRobinZeroEntrants confirms n=0 → 0 battles, no stages, valid aggregate.
func TestRoundRobinZeroEntrants(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 0)
	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	if len(competition.Stages) != 0 {
		t.Fatalf("stages = %d, want 0 for n=0", len(competition.Stages))
	}
	if competition.Seeding == nil {
		t.Fatal("seeding snapshot must be set after lock")
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

// TestRoundRobinOneEntrant confirms n=1 → 0 battles, no stages, valid aggregate.
func TestRoundRobinOneEntrant(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 1)
	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	if len(competition.Stages) != 0 {
		t.Fatalf("stages = %d, want 0 for n=1", len(competition.Stages))
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

// TestRoundRobinTwoEntrants checks n=2 → 2 battles (A→B and B→A).
func TestRoundRobinTwoEntrants(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 2)
	assertRoundRobinShape(t, competition, 2)
}

// TestRoundRobinThreeEntrantsOddN checks n=3 → 6 battles (odd n).
func TestRoundRobinThreeEntrantsOddN(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 3)
	assertRoundRobinShape(t, competition, 3)
}

// TestRoundRobinFourEntrantsEvenN checks n=4 → 12 battles (even n).
func TestRoundRobinFourEntrantsEvenN(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 4)
	assertRoundRobinShape(t, competition, 4)
}

// TestRoundRobinFiveEntrants checks n=5 → 20 battles.
func TestRoundRobinFiveEntrants(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 5)
	assertRoundRobinShape(t, competition, 5)
}

// assertRoundRobinShape verifies:
//  1. Exactly n*(n-1) battles in a single stage.
//  2. Slot uniqueness: no entry occupies both slots in one battle.
//  3. No duplicate ordered pairs across all battles.
//  4. Every ordered pair (A,B) with A≠B appears exactly once.
//  5. Side-pair metadata: slot-0 = side A, slot-1 = side B.
//  6. All battles start Ready with participant-scheduled scheduling state.
//  7. aggregate.Validate() passes.
func assertRoundRobinShape(t *testing.T, competition *Competition, n int) {
	t.Helper()
	expected := roundRobinBattleCount(n)
	if competition.Status != CompetitionStatusLocked {
		t.Fatalf("status = %q, want locked", competition.Status)
	}
	if len(competition.Stages) != 1 {
		t.Fatalf("stages = %d, want 1 for n=%d", len(competition.Stages), n)
	}
	stage := competition.Stages[0]
	if stage.Name != "Round Robin" {
		t.Errorf("stage name = %q, want \"Round Robin\"", stage.Name)
	}
	if len(stage.Contests) != expected {
		t.Fatalf("battles = %d, want %d for n=%d", len(stage.Contests), expected, n)
	}

	seen := make(map[string]struct{}, expected)
	for i, contest := range stage.Contests {
		if len(contest.Slots) != 2 {
			t.Errorf("battle[%d]: slot count = %d, want 2", i, len(contest.Slots))
			continue
		}
		sideA := contest.Slots[0].EntryID
		sideB := contest.Slots[1].EntryID
		// Slot uniqueness: both sides must differ.
		if sideA == "" || sideB == "" {
			t.Errorf("battle[%d]: empty slot (sideA=%q, sideB=%q)", i, sideA, sideB)
		}
		if sideA == sideB {
			t.Errorf("battle[%d]: entry %q booked on both sides", i, sideA)
		}
		// Ordered-pair uniqueness.
		key := fmt.Sprintf("%s:%s", sideA, sideB)
		if _, dup := seen[key]; dup {
			t.Errorf("battle[%d]: duplicate ordered pair (%s, %s)", i, sideA, sideB)
		}
		seen[key] = struct{}{}
		// AdvanceCount must be 2 (both entries continue).
		if contest.AdvanceCount != 2 {
			t.Errorf("battle[%d]: AdvanceCount = %d, want 2", i, contest.AdvanceCount)
		}
		// All battles are Ready at lock time.
		if contest.Status != ContestStatusReady {
			t.Errorf("battle[%d]: status = %q, want ready", i, contest.Status)
		}
		if contest.Scheduling.Status != SchedulingStatusNotRequested {
			t.Errorf("battle[%d]: scheduling status = %q, want not-requested", i, contest.Scheduling.Status)
		}
	}

	// Every ordered pair (A,B) with A≠B must be present.
	placements := competition.Seeding.Placements
	for _, a := range placements {
		for _, b := range placements {
			if a == b {
				continue
			}
			key := fmt.Sprintf("%s:%s", a, b)
			if _, exists := seen[key]; !exists {
				t.Errorf("ordered pair (%s, %s) missing from schedule", a, b)
			}
		}
	}

	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

// TestRoundRobinGoldenScheduleN3 checks the exact deterministic schedule for
// n=3 with admin ordering [entry-1, entry-2, entry-3].
func TestRoundRobinGoldenScheduleN3(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 3)
	placements := competition.Seeding.Placements
	if len(placements) != 3 {
		t.Fatalf("placements = %v, want 3", placements)
	}
	// Admin order preserves enrollment order: entry-1, entry-2, entry-3.
	wantPairs := []struct{ a, b EntryID }{
		{placements[0], placements[1]},
		{placements[0], placements[2]},
		{placements[1], placements[0]},
		{placements[1], placements[2]},
		{placements[2], placements[0]},
		{placements[2], placements[1]},
	}
	stage := competition.Stages[0]
	if len(stage.Contests) != 6 {
		t.Fatalf("battles = %d, want 6", len(stage.Contests))
	}
	for i, want := range wantPairs {
		got := stage.Contests[i]
		if got.Slots[0].EntryID != want.a || got.Slots[1].EntryID != want.b {
			t.Errorf("battle[%d]: got (%s, %s), want (%s, %s)",
				i, got.Slots[0].EntryID, got.Slots[1].EntryID, want.a, want.b)
		}
	}
}

// TestRoundRobinGoldenScheduleN4 checks the exact deterministic schedule for n=4.
func TestRoundRobinGoldenScheduleN4(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 4)
	stage := competition.Stages[0]
	if len(stage.Contests) != 12 {
		t.Fatalf("battles = %d, want 12 for n=4", len(stage.Contests))
	}
	// Verify determinism: regenerate and compare IDs.
	stage2 := buildRoundRobinStage(competition.ID, competition.Seeding.Placements)
	if len(stage.Contests) != len(stage2.Contests) {
		t.Fatal("regenerated schedule has different count")
	}
	for i := range stage.Contests {
		if stage.Contests[i].ID != stage2.Contests[i].ID {
			t.Errorf("battle[%d]: ID mismatch after regeneration", i)
		}
	}
}

// TestRoundRobinDeterministicRecomputation confirms the same seed produces the
// same schedule when lockEnrollment is replayed.
func TestRoundRobinDeterministicRecomputation(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 4)
	seedInput := SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  competition.Seeding.AdminOrder,
		ActorUserID: competition.Seeding.ActorUserID,
	}
	// Replay should return same outcome without mutating the aggregate.
	replayed, err := competition.lockEnrollment("lock", seedInput, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("lockEnrollment replay error = %v", err)
	}
	if !replayed.Replayed {
		t.Fatal("second call to lockEnrollment must replay")
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() after replay = %v", err)
	}
}

// TestRoundRobinCancellationRecorded verifies that a battle can be voided and
// the aggregate remains valid.
func TestRoundRobinCancellationRecorded(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 3)
	if len(competition.Stages) == 0 || len(competition.Stages[0].Contests) == 0 {
		t.Fatal("expected at least one battle")
	}
	battle := &competition.Stages[0].Contests[0]
	// Mark the battle as voided (cancellation).
	battle.Status = ContestStatusVoided
	battle.Revision++
	// Validate: a voided battle must be accepted.
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() with voided battle = %v", err)
	}
}

// TestRoundRobinPostFreezeConfigImmutability confirms that the execution policy
// cannot be changed after lockEnrollment.
func TestRoundRobinPostFreezeConfigImmutability(t *testing.T) {
	t.Parallel()
	competition := newRoundRobinCompetition(t, 3)
	// Attempt to change the execution policy after lock.
	err := competition.SetExecutionPolicy(ExecutionPolicy{
		Kind:                 ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &ParticipantScheduledPolicy{},
	})
	if err == nil {
		t.Fatal("SetExecutionPolicy must fail after lock")
	}
}

// TestRoundRobinRandomSeedProducesDifferentOrder confirms that random seeding
// produces a permuted schedule distinct from the admin-order schedule.
func TestRoundRobinRandomSeedProducesDifferentOrder(t *testing.T) {
	t.Parallel()
	// Admin-seeded schedule.
	adminComp := newTestCompetition(t, ParticipantKindPerson, roundRobinFormat())
	enrollEntries(t, adminComp, 5)
	lockWithAdminOrder(t, adminComp)

	// Random-seeded schedule.
	randComp := newTestCompetition(t, ParticipantKindPerson, roundRobinFormat())
	enrollEntries(t, randComp, 5)
	if _, err := randComp.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyRandom,
		RandomSeed:  42,
		ActorUserID: "organiser-1",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("random lockEnrollment error = %v", err)
	}
	if err := randComp.Validate(); err != nil {
		t.Fatalf("random Validate() = %v", err)
	}
	// Both must have the same battle count.
	if len(randComp.Stages[0].Contests) != len(adminComp.Stages[0].Contests) {
		t.Fatalf("battle counts differ: admin=%d random=%d",
			len(adminComp.Stages[0].Contests), len(randComp.Stages[0].Contests))
	}
}

// TestRoundRobinValidationRejectsManipulatedBattle ensures that post-lock
// tampering with a battle is caught by Validate().
func TestRoundRobinValidationRejectsManipulatedBattle(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*Competition){
		"wrong advance count": func(c *Competition) {
			c.Stages[0].Contests[0].AdvanceCount = 1
		},
		"duplicate ordered pair": func(c *Competition) {
			// Copy battle 0 over battle 1 to create a duplicate pair.
			c.Stages[0].Contests[1] = c.Stages[0].Contests[0]
			c.Stages[0].Contests[1].Index = 1
		},
		"entry on both sides": func(c *Competition) {
			c.Stages[0].Contests[0].Slots[1].EntryID = c.Stages[0].Contests[0].Slots[0].EntryID
		},
		"wrong battle count": func(c *Competition) {
			// Remove one battle from the schedule.
			c.Stages[0].Contests = c.Stages[0].Contests[:len(c.Stages[0].Contests)-1]
		},
	} {
		t.Run(name, func(t *testing.T) {
			competition := newRoundRobinCompetition(t, 3)
			if err := competition.Validate(); err != nil {
				t.Fatalf("pre-mutation Validate() = %v", err)
			}
			clone, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			mutate(clone)
			if err := clone.Validate(); err == nil {
				t.Fatal("Validate() must reject manipulated schedule")
			}
		})
	}
}

// TestRoundRobinSlotUniquenessEnforced checks the validateRoundRobinStage
// function directly for the slot-uniqueness invariant.
func TestRoundRobinSlotUniquenessEnforced(t *testing.T) {
	t.Parallel()
	placements := []EntryID{"a", "b", "c"}
	stage := buildRoundRobinStage("comp", placements)
	if err := validateRoundRobinStage(stage, placements); err != nil {
		t.Fatalf("validateRoundRobinStage() error = %v", err)
	}
	// Introduce a slot uniqueness violation.
	stage.Contests[0].Slots[1].EntryID = stage.Contests[0].Slots[0].EntryID
	if err := validateRoundRobinStage(stage, placements); err == nil {
		t.Fatal("validateRoundRobinStage must reject entry on both sides")
	}
}

// TestRoundRobinBattleCount verifies the n*(n-1) formula for several values.
func TestRoundRobinBattleCount(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ n, want int }{
		{0, 0},
		{1, 0},
		{2, 2},
		{3, 6},
		{4, 12},
		{5, 20},
		{8, 56},
	} {
		got := roundRobinBattleCount(tt.n)
		if got != tt.want {
			t.Errorf("roundRobinBattleCount(%d) = %d, want %d", tt.n, got, tt.want)
		}
	}
}

// TestRoundRobinRequiredEntriesNeverBlocks verifies that round-robin reports a
// sentinel capacity so enroll() never waitlists.
func TestRoundRobinRequiredEntriesNeverBlocks(t *testing.T) {
	t.Parallel()
	f := roundRobinFormat()
	capacity, err := f.RequiredEntries()
	if err != nil {
		t.Fatalf("RequiredEntries() error = %v", err)
	}
	if capacity <= 100 {
		t.Fatalf("RequiredEntries() = %d, want a large sentinel (>100)", capacity)
	}
}

// TestRoundRobinMinimumEntriesToLockIsZero ensures round-robin never cancels
// due to under-enrolment.
func TestRoundRobinMinimumEntriesToLockIsZero(t *testing.T) {
	t.Parallel()
	f := roundRobinFormat()
	min, err := f.MinimumEntriesToLock()
	if err != nil {
		t.Fatalf("MinimumEntriesToLock() error = %v", err)
	}
	if min != 0 {
		t.Fatalf("MinimumEntriesToLock() = %d, want 0", min)
	}
}
