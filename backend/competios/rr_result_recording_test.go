package competios

import (
	"fmt"
	"testing"
	"time"
)

// TestRoundRobinIncrementalResultRecording is the regression guard for the
// multi-contest final-stage CompetitionEnded invariant.
//
// A round-robin is a single stage, so that stage is also the final stage and
// every contest satisfies (StageIndex == len(Stages)-1). The pre-fix
// validateStoredResultOutcome demanded CompetitionEnded == true for every such
// result, but recordOrganiserResult only sets CompetitionEnded once the whole
// final stage is complete. The first (non-final) result therefore failed
// aggregate Validate() — the exact gate memoryrepo runs on every persist — so
// round-robin results could not be recorded incrementally at all.
func TestRoundRobinIncrementalResultRecording(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindRoundRobin})
	enrollEntries(t, competition, 3)
	lockWithAdminOrder(t, competition)

	stage := &competition.Stages[len(competition.Stages)-1]
	if len(stage.Contests) <= 1 {
		t.Fatalf("round-robin must have a multi-contest final stage; got %d contests", len(stage.Contests))
	}

	total := len(stage.Contests)
	for i := range stage.Contests {
		contest := &stage.Contests[i]
		recordedAt := testNow.Add(time.Duration(i+1) * time.Hour)
		result := OrganiserContestResult{
			ID:          OrganiserResultID(fmt.Sprintf("or-%d", i)),
			ContestID:   contest.ID,
			ActorUserID: "organiser",
			Placements: []Placement{
				{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
				{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
			},
			RecordedAt: recordedAt,
		}
		if _, err := competition.recordOrganiserResult(fmt.Sprintf("cmd-%d", i), result, recordedAt); err != nil {
			t.Fatalf("recordOrganiserResult contest %d/%d: %v", i+1, total, err)
		}
		// The production persist path (memoryrepo) validates the whole aggregate
		// after every mutation. Pre-fix this rejected the first non-final result.
		if err := competition.Validate(); err != nil {
			t.Fatalf("Validate() after recording result %d/%d: %v", i+1, total, err)
		}
		wantCompleted := i == total-1
		if got := competition.Status == CompetitionStatusCompleted; got != wantCompleted {
			t.Fatalf("after result %d/%d: completed=%v, want %v (Status=%q)", i+1, total, got, wantCompleted, competition.Status)
		}
	}

	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings(): %v", err)
	}
	if len(standings.Rows) != 3 {
		t.Fatalf("standings rows = %d, want 3", len(standings.Rows))
	}
	// At least one entry must have accrued points from the recorded wins.
	var maxPoints int
	for _, row := range standings.Rows {
		if row.Points > maxPoints {
			maxPoints = row.Points
		}
	}
	if maxPoints == 0 {
		t.Fatal("no entry accrued points after recording every round-robin result")
	}
}

// TestKnockoutFinalStillMarksCompetitionEnded is the regression guard for the
// unchanged single-contest final-stage path: a knockout final is the only
// contest in its final stage, so completing it MUST mark CompetitionEnded and
// the aggregate must validate.
func TestKnockoutFinalStillMarksCompetitionEnded(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)

	contest := &competition.Stages[0].Contests[0]
	recordedAt := testNow.Add(time.Hour)
	outcome, err := competition.recordOrganiserResult("cmd-final", OrganiserContestResult{
		ID:          "or-final",
		ContestID:   contest.ID,
		ActorUserID: "organiser",
		Placements: []Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: recordedAt,
	}, recordedAt)
	if err != nil {
		t.Fatalf("recordOrganiserResult(final): %v", err)
	}
	if !outcome.CompetitionEnded {
		t.Fatal("knockout final result: CompetitionEnded = false, want true")
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("Validate() after knockout final: %v", err)
	}
	if competition.Status != CompetitionStatusCompleted {
		t.Fatalf("Status = %q, want completed", competition.Status)
	}
}
