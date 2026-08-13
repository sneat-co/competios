package competios

import "fmt"

// buildRoundRobinStage produces a single-stage fixed complete two-sided
// round-robin schedule from an ordered placement slice.
//
// Two-sided means each unordered pair {A, B} appears twice: once with A in
// slot-0 (side A) and B in slot-1 (side B), and once with the sides swapped.
// This yields n(n-1) battles for n entrants. The ordering is deterministic and
// derived solely from the placement slice, making the schedule a pure function
// of the locked seeding snapshot.
//
// Slot uniqueness: within any single battle no entry occupies more than one
// slot (enforced trivially by construction because each battle is a distinct
// ordered pair). Duplicate ordered-pair battles are impossible by construction.
//
// Side-pair metadata: slot 0 = side A, slot 1 = side B. The pairing is
// recorded in the immutable Contest.Slots stored on the aggregate; no
// additional field is needed.
//
// Post-freeze immutability: the schedule references the competition's frozen
// ExecutionPolicy. The policy is recorded on the Competition and may not
// change after lockEnrollment; each Contest therefore inherits that immutability
// by referencing its parent aggregate.
//
// Cancellation: each Contest has an independent Status field; cancelled battles
// are recorded by setting Status = ContestStatusVoided.
//
// Zero/one entry: returns a Stage with zero Contests (no battles possible).
// The caller is responsible for deciding how to represent a stage-less
// round-robin (see lockEnrollment).
func buildRoundRobinStage(competitionID CompetitionID, placements []EntryID) Stage {
	stage := Stage{
		Index:    0,
		Name:     "Round Robin",
		Contests: make([]Contest, 0, roundRobinBattleCount(len(placements))),
	}
	contestIndex := 0
	for sideA := 0; sideA < len(placements); sideA++ {
		for sideB := 0; sideB < len(placements); sideB++ {
			if sideA == sideB {
				continue
			}
			contest := Contest{
				ID:           roundRobinContestID(competitionID, placements[sideA], placements[sideB]),
				StageIndex:   0,
				Index:        contestIndex,
				Slots:        []Slot{{EntryID: placements[sideA]}, {EntryID: placements[sideB]}},
				AdvanceCount: 2, // both entries remain eligible after the battle
				Status:       ContestStatusReady,
				Scheduling:   SchedulingDetails{Status: SchedulingStatusNotRequested},
			}
			stage.Contests = append(stage.Contests, contest)
			contestIndex++
		}
	}
	return stage
}

// roundRobinBattleCount returns n*(n-1) for n entries.
func roundRobinBattleCount(n int) int {
	if n < 2 {
		return 0
	}
	return n * (n - 1)
}

// roundRobinContestID produces a stable, human-readable contest identifier
// that encodes the ordered side pair. IDs are unique within the competition
// because no two battles share the same ordered (sideA, sideB) pair.
func roundRobinContestID(competitionID CompetitionID, sideA, sideB EntryID) ContestID {
	return ContestID(fmt.Sprintf("%s:rr:%s:vs:%s", competitionID, sideA, sideB))
}

// validateRoundRobinStages is the Competition method that validateStages()
// delegates to for round-robin competitions. It checks the persisted stage
// slice against a freshly generated schedule and validates each battle's
// structural invariants. Called only when len(c.Stages) > 0 (i.e. n >= 2).
func (c *Competition) validateRoundRobinStages() bool {
	if c.Seeding == nil || len(c.Stages) == 0 {
		return false
	}
	placements := c.Seeding.Placements
	expectedStage := buildRoundRobinStage(c.ID, placements)
	if len(c.Stages) != 1 {
		return false
	}
	if err := validateRoundRobinStage(c.Stages[0], placements); err != nil {
		return false
	}
	// Verify the topology matches the freshly generated stage (IDs, slots,
	// advance counts). Slot assignments are re-derived; runtime state
	// (Status, Scheduling, Results, etc.) is not compared here because it
	// evolves after lock.
	if len(c.Stages[0].Contests) != len(expectedStage.Contests) {
		return false
	}
	for i, generated := range expectedStage.Contests {
		actual := c.Stages[0].Contests[i]
		if actual.ID != generated.ID ||
			actual.AdvanceCount != generated.AdvanceCount ||
			len(actual.Slots) != len(generated.Slots) {
			return false
		}
		for j, gs := range generated.Slots {
			if actual.Slots[j].EntryID != gs.EntryID {
				return false
			}
		}
	}
	// Verify structural invariants of each battle.
	entries := make(map[EntryID]Entry, len(c.Entries))
	for _, entry := range c.Entries {
		entries[entry.ID] = entry
	}
	resultIDs := make(map[ResultID]struct{})
	adjudicationIDs := make(map[string]struct{})
	executionEventIDs := make(map[string]struct{})
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			if !c.validateContest(
				contest,
				entries,
				resultIDs,
				adjudicationIDs,
				executionEventIDs,
			) {
				return false
			}
		}
	}
	return true
}

// validateRoundRobinStage checks the structural invariants of a persisted
// round-robin stage without replaying the generation algorithm. It verifies:
//   - AdvanceCount == 2 for every battle.
//   - No entry appears in both slots of a single battle (slot uniqueness).
//   - No ordered pair appears more than once (duplicate-battle guard).
//   - The battle count equals n(n-1) for the entry set size inferred from the
//     placement snapshot.
func validateRoundRobinStage(stage Stage, placements []EntryID) error {
	n := len(placements)
	expected := roundRobinBattleCount(n)
	if len(stage.Contests) != expected {
		return ErrInvalidFormat
	}
	seen := make(map[string]struct{}, expected)
	for _, contest := range stage.Contests {
		if len(contest.Slots) != 2 {
			return ErrInvalidFormat
		}
		a, b := contest.Slots[0].EntryID, contest.Slots[1].EntryID
		if a == "" || b == "" || a == b {
			return ErrInvalidFormat
		}
		if contest.AdvanceCount != 2 {
			return ErrInvalidFormat
		}
		key := fmt.Sprintf("%s:%s", a, b)
		if _, dup := seen[key]; dup {
			return ErrInvalidFormat
		}
		seen[key] = struct{}{}
	}
	return nil
}
