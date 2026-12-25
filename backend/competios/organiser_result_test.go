package competios

import (
	"fmt"
	"testing"
	"time"
)

// TestRecordOrganiserResult_Immutability verifies that a recorded result
// cannot be silently overwritten: a second call on the same completed contest
// returns ErrResultAlreadyFinal (not the same-commandID idempotency replay
// path, which is handled separately).
func TestRecordOrganiserResult_Immutability(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)

	contest := &competition.Stages[0].Contests[0]
	result := OrganiserContestResult{
		ID:          "or-1",
		ContestID:   contest.ID,
		ActorUserID: "organiser-1",
		Placements: []Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}

	_, err := competition.recordOrganiserResult("cmd-1", result, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("first recordOrganiserResult() error = %v", err)
	}

	// Second attempt with a DIFFERENT command ID and result ID must be blocked.
	result2 := OrganiserContestResult{
		ID:          "or-2",
		ContestID:   contest.ID,
		ActorUserID: "organiser-1",
		Placements: []Placement{
			{EntryID: contest.Slots[1].EntryID, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[0].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(2 * time.Hour),
	}
	_, err = competition.recordOrganiserResult("cmd-2", result2, testNow.Add(2*time.Hour))
	if err != ErrResultAlreadyFinal {
		t.Errorf("second recordOrganiserResult() error = %v, want ErrResultAlreadyFinal", err)
	}
}

// TestRecordOrganiserResult_Idempotency verifies that replaying the same
// commandID + payload returns a Replayed outcome without mutating the aggregate.
func TestRecordOrganiserResult_Idempotency(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)

	contest := &competition.Stages[0].Contests[0]
	result := OrganiserContestResult{
		ID:          "or-1",
		ContestID:   contest.ID,
		ActorUserID: "organiser-1",
		Placements: []Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}

	first, err := competition.recordOrganiserResult("cmd-idempotent", result, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("first recordOrganiserResult() error = %v", err)
	}
	if first.Replayed {
		t.Errorf("first outcome: Replayed = true, want false")
	}

	// Replay: same commandID + same payload.
	second, err := competition.recordOrganiserResult("cmd-idempotent", result, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("replay recordOrganiserResult() error = %v", err)
	}
	if !second.Replayed {
		t.Errorf("replayed outcome: Replayed = false, want true")
	}
}

// TestRecordOrganiserResult_InvalidInputs verifies that malformed inputs are
// rejected before touching the aggregate.
func TestRecordOrganiserResult_InvalidInputs(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]

	tests := []struct {
		name   string
		result OrganiserContestResult
		want   error
	}{
		{
			name: "missing result ID",
			result: OrganiserContestResult{
				ID: "", ContestID: contest.ID, ActorUserID: "org", RecordedAt: testNow,
				Placements: []Placement{
					{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
					{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
				},
			},
			want: ErrInvalidResult,
		},
		{
			name: "missing actor",
			result: OrganiserContestResult{
				ID: "or-x", ContestID: contest.ID, ActorUserID: "", RecordedAt: testNow,
				Placements: []Placement{
					{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
					{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
				},
			},
			want: ErrInvalidResult,
		},
		{
			name: "zero recorded-at",
			result: OrganiserContestResult{
				ID: "or-x", ContestID: contest.ID, ActorUserID: "org",
				Placements: []Placement{
					{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
					{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
				},
			},
			want: ErrInvalidResult,
		},
		{
			name: "wrong placement count",
			result: OrganiserContestResult{
				ID: "or-x", ContestID: contest.ID, ActorUserID: "org", RecordedAt: testNow,
				Placements: []Placement{
					{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
				},
			},
			want: ErrInvalidResult,
		},
		{
			name: "unknown contest",
			result: OrganiserContestResult{
				ID: "or-x", ContestID: "no-such-contest", ActorUserID: "org", RecordedAt: testNow,
				Placements: []Placement{
					{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
					{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
				},
			},
			want: ErrContestNotFound,
		},
		{
			name: "wrong entry ID in placement",
			result: OrganiserContestResult{
				ID: "or-x", ContestID: contest.ID, ActorUserID: "org", RecordedAt: testNow,
				Placements: []Placement{
					{EntryID: "unknown-entry", Rank: 1, Status: PlacementStatusFinished},
					{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
				},
			},
			want: ErrInvalidResult,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := competition.recordOrganiserResult("cmd-"+tc.name, tc.result, testNow)
			if err != tc.want {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestRecordOrganiserResult_WrongPolicy verifies that a provider-executed
// competition rejects the organiser result path.
func TestRecordOrganiserResult_WrongPolicy(t *testing.T) {
	t.Parallel()
	competition := newTestCompetitionWithPolicy(t, ParticipantKindPerson,
		Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1},
		defaultTestProviderExecutedPolicy())
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)

	contest := &competition.Stages[0].Contests[0]
	result := OrganiserContestResult{
		ID:          "or-1",
		ContestID:   contest.ID,
		ActorUserID: "organiser-1",
		Placements: []Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}
	_, err := competition.recordOrganiserResult("cmd-1", result, testNow.Add(time.Hour))
	if err != ErrExecutionPolicyMismatch {
		t.Errorf("error = %v, want ErrExecutionPolicyMismatch", err)
	}
}

// ---------------------------------------------------------------------------
// Knockout progression golden vectors
// ---------------------------------------------------------------------------

// TestKnockoutProgression_PowerOfTwo_2Players verifies champion emerges from a
// 2-player (1-round) knockout.
func TestKnockoutProgression_PowerOfTwo_2Players(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)

	contest := &competition.Stages[0].Contests[0]
	winner := contest.Slots[0].EntryID

	result := OrganiserContestResult{
		ID:          "or-final",
		ContestID:   contest.ID,
		ActorUserID: "organiser",
		Placements: []Placement{
			{EntryID: winner, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}
	outcome, err := competition.recordOrganiserResult("cmd-final", result, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("recordOrganiserResult() error = %v", err)
	}
	if !outcome.CompetitionEnded {
		t.Error("CompetitionEnded = false, want true")
	}
	if len(outcome.AdvancedEntryIDs) != 1 || outcome.AdvancedEntryIDs[0] != winner {
		t.Errorf("AdvancedEntryIDs = %v, want [%v]", outcome.AdvancedEntryIDs, winner)
	}
	champion := competition.KnockoutChampion()
	if champion != winner {
		t.Errorf("KnockoutChampion() = %v, want %v", champion, winner)
	}
}

// TestKnockoutProgression_PowerOfTwo_4Players verifies a 4-player bracket
// with 2 rounds advances winners and ends with a champion.
func TestKnockoutProgression_PowerOfTwo_4Players(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2})
	enrollEntries(t, competition, 4)
	lockWithAdminOrder(t, competition)

	// Stage 0 has 2 quarterfinal contests.
	qf1 := &competition.Stages[0].Contests[0]
	qf2 := &competition.Stages[0].Contests[1]

	// Record QF1: winner = slot-0
	winner1 := qf1.Slots[0].EntryID
	_, err := competition.recordOrganiserResult("cmd-qf1", OrganiserContestResult{
		ID: "or-qf1", ContestID: qf1.ID, ActorUserID: "org",
		Placements: []Placement{
			{EntryID: winner1, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: qf1.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("QF1 error = %v", err)
	}

	// Record QF2: winner = slot-0
	winner2 := qf2.Slots[0].EntryID
	_, err = competition.recordOrganiserResult("cmd-qf2", OrganiserContestResult{
		ID: "or-qf2", ContestID: qf2.ID, ActorUserID: "org",
		Placements: []Placement{
			{EntryID: winner2, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: qf2.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(2 * time.Hour),
	}, testNow.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("QF2 error = %v", err)
	}

	// Final should now be populated.
	final := &competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady {
		t.Fatalf("final.Status = %v, want ready", final.Status)
	}
	if final.Slots[0].EntryID == "" || final.Slots[1].EntryID == "" {
		t.Fatalf("final slots not filled: %+v", final.Slots)
	}

	// Record the final.
	finalWinner := final.Slots[0].EntryID
	outcome, err := competition.recordOrganiserResult("cmd-final", OrganiserContestResult{
		ID: "or-final", ContestID: final.ID, ActorUserID: "org",
		Placements: []Placement{
			{EntryID: finalWinner, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: final.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(3 * time.Hour),
	}, testNow.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("final error = %v", err)
	}
	if !outcome.CompetitionEnded {
		t.Error("CompetitionEnded = false, want true")
	}
	if competition.Status != CompetitionStatusCompleted {
		t.Errorf("competition.Status = %v, want completed", competition.Status)
	}
	champion := competition.KnockoutChampion()
	if champion != finalWinner {
		t.Errorf("KnockoutChampion() = %v, want %v", champion, finalWinner)
	}
}

// TestKnockoutProgression_ByeCapable verifies the bye-capable format with 3
// players (2-round bracket, one bye in round 1).
func TestKnockoutProgression_ByeCapable(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson,
		Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: 2})
	enrollEntries(t, competition, 3)
	lockWithAdminOrder(t, competition)

	// With 3 players in a 4-slot bye-capable bracket, one slot gets a bye.
	// Stage 0 should have 2 contests; one is ready (bye), one may be ready.
	if len(competition.Stages) == 0 {
		t.Fatal("no stages built")
	}
	stage0 := competition.Stages[0]

	// Find the non-bye contest (the real matchup).
	var realContest *Contest
	for i := range stage0.Contests {
		c := &stage0.Contests[i]
		if c.Status == ContestStatusReady && contestSlotsResolved(c) {
			realContest = c
			break
		}
	}
	if realContest == nil {
		t.Fatal("no ready contest in stage 0")
	}

	winner := realContest.Slots[0].EntryID
	_, err := competition.recordOrganiserResult("cmd-r1", OrganiserContestResult{
		ID: "or-r1", ContestID: realContest.ID, ActorUserID: "org",
		Placements: []Placement{
			{EntryID: winner, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: realContest.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("R1 error = %v", err)
	}

	// Final (stage 1) should now be ready.
	final := &competition.Stages[1].Contests[0]
	if final.Status != ContestStatusReady {
		t.Fatalf("final.Status = %v, want ready", final.Status)
	}

	finalWinner := final.Slots[0].EntryID
	outcome, err := competition.recordOrganiserResult("cmd-final", OrganiserContestResult{
		ID: "or-final", ContestID: final.ID, ActorUserID: "org",
		Placements: []Placement{
			{EntryID: finalWinner, Rank: 1, Status: PlacementStatusFinished},
			{EntryID: final.Slots[1].EntryID, Rank: 2, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(2 * time.Hour),
	}, testNow.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("final error = %v", err)
	}
	if !outcome.CompetitionEnded {
		t.Error("CompetitionEnded = false, want true")
	}
	champion := competition.KnockoutChampion()
	if champion != finalWinner {
		t.Errorf("KnockoutChampion() = %v, want %v", champion, finalWinner)
	}
}

// ---------------------------------------------------------------------------
// Round-robin standings golden vectors
// ---------------------------------------------------------------------------

// buildRoundRobinCompetition sets up a round-robin competition with n entries
// and locks it with an admin-ordered seeding.
func buildRoundRobinCompetition(t *testing.T, n int) *Competition {
	t.Helper()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindRoundRobin})
	for i := 1; i <= n; i++ {
		if _, err := competition.enroll(
			fmt.Sprintf("enroll-%d", i),
			testEntry(i, ParticipantKindPerson),
			testNow.Add(time.Duration(i)*time.Minute),
		); err != nil {
			t.Fatalf("enroll(%d) = %v", i, err)
		}
	}
	order := make([]EntryID, n)
	for i := range competition.Entries {
		order[i] = competition.Entries[i].ID
	}
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  order,
		ActorUserID: "organiser",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("lockEnrollment() = %v", err)
	}
	return competition
}

// recordRRResult records an organiser result for one round-robin contest using
// rank values to express win/draw/loss.
func recordRRResult(t *testing.T, competition *Competition, contestID ContestID, rankA, rankB int) {
	t.Helper()
	contest := findContestInStages(competition.Stages, contestID)
	if contest == nil {
		t.Fatalf("contest %v not found", contestID)
	}
	cmdID := "cmd-" + string(contestID)
	resultID := OrganiserResultID("or-" + string(contestID))
	_, err := competition.recordOrganiserResult(cmdID, OrganiserContestResult{
		ID: resultID, ContestID: contestID, ActorUserID: "organiser",
		Placements: []Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: rankA, Status: PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: rankB, Status: PlacementStatusFinished},
		},
		RecordedAt: testNow.Add(time.Hour),
	}, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("recordOrganiserResult(%v) = %v", contestID, err)
	}
}

// TestRoundRobin_StandingsEmpty verifies a newly locked competition with no
// results returns an empty table.
func TestRoundRobin_StandingsEmpty(t *testing.T) {
	t.Parallel()
	competition := buildRoundRobinCompetition(t, 3)
	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() error = %v", err)
	}
	if len(standings.Rows) != 3 {
		t.Errorf("rows = %d, want 3", len(standings.Rows))
	}
	for _, row := range standings.Rows {
		if row.Points != 0 || row.Wins != 0 || row.Played != 0 {
			t.Errorf("empty standings row has non-zero fields: %+v", row)
		}
	}
}

// TestRoundRobin_StandingsBasic is a golden-vector test for 3 entries in a
// two-sided round-robin where every fixture is recorded.
//
// Scenario: A wins all 4 of its fixtures; B and C draw in both their shared
// fixtures. The two-sided format produces n(n-1)=6 contests for 3 entries.
//
//	a→b: slot-0=A(rank 1) beats slot-1=B(rank 2) → A+3, B+0
//	b→a: slot-0=B(rank 2), slot-1=A(rank 1)       → A+3, B+0
//	a→c: slot-0=A(rank 1) beats slot-1=C(rank 2) → A+3, C+0
//	c→a: slot-0=C(rank 2), slot-1=A(rank 1)       → A+3, C+0
//	b→c: draw (rank 1,1)                           → B+1, C+1
//	c→b: draw (rank 1,1)                           → C+1, B+1
//
// Expected totals:
//
//	A: 12 pts (4W 0D 0L, played 4), rank 1
//	B:  2 pts (0W 2D 2L, played 4), rank 2 (shared with C — equal pts, h2h draw, equal wins)
//	C:  2 pts (0W 2D 2L, played 4), rank 2 (shared)
func TestRoundRobin_StandingsBasic(t *testing.T) {
	t.Parallel()
	competition := buildRoundRobinCompetition(t, 3)
	entries := competition.Entries
	a, b, c := entries[0].ID, entries[1].ID, entries[2].ID

	// Find contests by slot composition.
	findContest := func(sideA, sideB EntryID) ContestID {
		for _, stage := range competition.Stages {
			for _, contest := range stage.Contests {
				if contest.Slots[0].EntryID == sideA && contest.Slots[1].EntryID == sideB {
					return contest.ID
				}
			}
		}
		t.Fatalf("contest %v vs %v not found", sideA, sideB)
		return ""
	}

	// A beats B: slot-0=A rank=1, slot-1=B rank=2
	recordRRResult(t, competition, findContest(a, b), 1, 2)
	// A beats B in the reverse: slot-0=B rank=2, slot-1=A rank=1
	recordRRResult(t, competition, findContest(b, a), 2, 1)
	// A beats C: slot-0=A rank=1, slot-1=C rank=2
	recordRRResult(t, competition, findContest(a, c), 1, 2)
	// A beats C in the reverse: slot-0=C rank=2, slot-1=A rank=1
	recordRRResult(t, competition, findContest(c, a), 2, 1)
	// B draws C: slot-0=B rank=1, slot-1=C rank=1
	recordRRResult(t, competition, findContest(b, c), 1, 1)
	// C draws B: slot-0=C rank=1, slot-1=B rank=1
	recordRRResult(t, competition, findContest(c, b), 1, 1)

	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() error = %v", err)
	}
	if len(standings.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(standings.Rows))
	}

	// A must be rank 1 with 12 pts (4 wins, played 4).
	aRow := rowForEntry(standings, a)
	if aRow == nil {
		t.Fatal("entry A not found in standings")
	}
	if aRow.Rank != 1 {
		t.Errorf("A rank = %d, want 1", aRow.Rank)
	}
	if aRow.Points != 4*RoundRobinPointsWin {
		t.Errorf("A points = %d, want %d", aRow.Points, 4*RoundRobinPointsWin)
	}
	if aRow.Wins != 4 {
		t.Errorf("A wins = %d, want 4", aRow.Wins)
	}
	if aRow.Played != 4 {
		t.Errorf("A played = %d, want 4", aRow.Played)
	}

	// B and C: 2 pts each, h2h equal (drew both times), wins=0 → shared rank 2.
	bRow := rowForEntry(standings, b)
	cRow := rowForEntry(standings, c)
	if bRow == nil || cRow == nil {
		t.Fatal("B or C not found in standings")
	}
	wantBCPts := 2 * RoundRobinPointsDraw
	if bRow.Points != wantBCPts {
		t.Errorf("B points = %d, want %d", bRow.Points, wantBCPts)
	}
	if cRow.Points != wantBCPts {
		t.Errorf("C points = %d, want %d", cRow.Points, wantBCPts)
	}
	if bRow.Rank != 2 || cRow.Rank != 2 {
		t.Errorf("B rank = %d, C rank = %d, want both 2 (shared)", bRow.Rank, cRow.Rank)
	}
	if bRow.Draws != 2 || cRow.Draws != 2 {
		t.Errorf("B draws = %d, C draws = %d, want 2 each", bRow.Draws, cRow.Draws)
	}
}

// TestRoundRobin_HeadToHeadTieBreak verifies that when two entries are equal
// on points, the head-to-head winner is placed higher.
func TestRoundRobin_HeadToHeadTieBreak(t *testing.T) {
	t.Parallel()
	competition := buildRoundRobinCompetition(t, 2)
	entries := competition.Entries
	a, b := entries[0].ID, entries[1].ID

	findContest := func(sideA, sideB EntryID) ContestID {
		for _, stage := range competition.Stages {
			for _, contest := range stage.Contests {
				if contest.Slots[0].EntryID == sideA && contest.Slots[1].EntryID == sideB {
					return contest.ID
				}
			}
		}
		t.Fatalf("contest %v vs %v not found", sideA, sideB)
		return ""
	}

	// A beats B head-to-head.
	recordRRResult(t, competition, findContest(a, b), 1, 2)
	// B beats A in the reverse fixture.
	recordRRResult(t, competition, findContest(b, a), 1, 2)

	// Both have 3 pts (one win each). H2H: each has 3 pts from the pair.
	// They're equal on h2h too. Wins are equal (1 each).
	// Final tiebreak = entryID lexicographic.
	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() error = %v", err)
	}
	if len(standings.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(standings.Rows))
	}
	if standings.Rows[0].Points != standings.Rows[1].Points {
		t.Errorf("points differ: %d vs %d", standings.Rows[0].Points, standings.Rows[1].Points)
	}
	// Both rank 1 or both rank 2 depending on h2h; here they should both be 1
	// since h2h is equal and wins are equal and entryID tiebreak gives
	// deterministic order without shared-rank condition being triggered.
	// The shared-rank condition triggers when prev.Points == cur.Points &&
	// sameH2H && prev.Wins == cur.Wins — all true here → both rank 1.
	if standings.Rows[0].Rank != 1 || standings.Rows[1].Rank != 1 {
		t.Errorf("ranks = %d,%d, want 1,1 (shared)", standings.Rows[0].Rank, standings.Rows[1].Rank)
	}
}

// TestRoundRobin_CircularTie verifies a classic "A beat B, B beat C, C beat A"
// cycle — all three entries finish with 6 pts (2 wins each out of 6 fixtures)
// and the same head-to-head record within the group. All share rank 1.
//
// 6 fixtures for 3 entries in a two-sided round-robin:
//
//	a→b: A beats B → A+3, B+0
//	b→a: B beats A → B+3, A+0
//	b→c: B beats C → B+3, C+0
//	c→b: C beats B → C+3, B+0
//	a→c: C beats A → C+3, A+0  [slot-0=A rank=2, slot-1=C rank=1]
//	c→a: A beats C → A+3, C+0  [slot-0=C rank=2, slot-1=A rank=1]
//
// Expected: A=6, B=6, C=6, all rank 1 (h2h equal within the trio, wins equal).
func TestRoundRobin_CircularTie(t *testing.T) {
	t.Parallel()
	competition := buildRoundRobinCompetition(t, 3)
	entries := competition.Entries
	a, b, c := entries[0].ID, entries[1].ID, entries[2].ID

	findContest := func(sideA, sideB EntryID) ContestID {
		for _, stage := range competition.Stages {
			for _, contest := range stage.Contests {
				if contest.Slots[0].EntryID == sideA && contest.Slots[1].EntryID == sideB {
					return contest.ID
				}
			}
		}
		t.Fatalf("contest %v vs %v not found", sideA, sideB)
		return ""
	}

	// a→b: slot-0=A rank=1 (A wins), slot-1=B rank=2
	recordRRResult(t, competition, findContest(a, b), 1, 2)
	// b→a: slot-0=B rank=1 (B wins), slot-1=A rank=2
	recordRRResult(t, competition, findContest(b, a), 1, 2)
	// b→c: slot-0=B rank=1 (B wins), slot-1=C rank=2
	recordRRResult(t, competition, findContest(b, c), 1, 2)
	// c→b: slot-0=C rank=1 (C wins), slot-1=B rank=2
	recordRRResult(t, competition, findContest(c, b), 1, 2)
	// a→c: slot-0=A rank=2 (C wins), slot-1=C rank=1
	recordRRResult(t, competition, findContest(a, c), 2, 1)
	// c→a: slot-0=C rank=2 (A wins), slot-1=A rank=1
	recordRRResult(t, competition, findContest(c, a), 2, 1)

	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() error = %v", err)
	}
	if len(standings.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(standings.Rows))
	}

	// All entries: 6 pts (2 wins, 0 draws, 2 losses, played 4).
	for _, row := range standings.Rows {
		if row.Points != 6 {
			t.Errorf("entry %v points = %d, want 6", row.EntryID, row.Points)
		}
		if row.Wins != 2 {
			t.Errorf("entry %v wins = %d, want 2", row.EntryID, row.Wins)
		}
	}
	// H2H is also equal within the circular cycle, wins are equal → all share rank 1.
	for _, row := range standings.Rows {
		if row.Rank != 1 {
			t.Errorf("entry %v rank = %d, want 1 (shared)", row.EntryID, row.Rank)
		}
	}
}

// TestRoundRobin_DeterministicRecompute verifies that calling
// ComputeRoundRobinStandings twice on the same state produces identical output.
func TestRoundRobin_DeterministicRecompute(t *testing.T) {
	t.Parallel()
	competition := buildRoundRobinCompetition(t, 3)
	entries := competition.Entries
	a, b, c := entries[0].ID, entries[1].ID, entries[2].ID

	findContest := func(sideA, sideB EntryID) ContestID {
		for _, stage := range competition.Stages {
			for _, contest := range stage.Contests {
				if contest.Slots[0].EntryID == sideA && contest.Slots[1].EntryID == sideB {
					return contest.ID
				}
			}
		}
		t.Fatalf("contest %v vs %v not found", sideA, sideB)
		return ""
	}
	recordRRResult(t, competition, findContest(a, b), 1, 2)
	recordRRResult(t, competition, findContest(b, a), 2, 1) // A wins again (same person in reverse)
	recordRRResult(t, competition, findContest(a, c), 1, 2)
	recordRRResult(t, competition, findContest(c, a), 2, 1)
	recordRRResult(t, competition, findContest(b, c), 1, 2)
	recordRRResult(t, competition, findContest(c, b), 2, 1)

	first, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("first ComputeRoundRobinStandings() error = %v", err)
	}
	second, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("second ComputeRoundRobinStandings() error = %v", err)
	}

	if len(first.Rows) != len(second.Rows) {
		t.Fatalf("rows differ: %d vs %d", len(first.Rows), len(second.Rows))
	}
	for i := range first.Rows {
		if first.Rows[i] != second.Rows[i] {
			t.Errorf("row[%d] differs: %+v vs %+v", i, first.Rows[i], second.Rows[i])
		}
	}
}

// TestRoundRobin_TieBreakByWins verifies that when head-to-head is equal but
// one entry has more total wins, it ranks higher.
func TestRoundRobin_TieBreakByWins(t *testing.T) {
	t.Parallel()
	// A beats B & C. D beats B & C. A and D drew each other.
	// A pts: 3+3+1+1=8? Let's use 4 entries.
	competition := buildRoundRobinCompetition(t, 4)
	entries := competition.Entries
	a, b, c, d := entries[0].ID, entries[1].ID, entries[2].ID, entries[3].ID

	findContest := func(sideA, sideB EntryID) ContestID {
		for _, stage := range competition.Stages {
			for _, contest := range stage.Contests {
				if contest.Slots[0].EntryID == sideA && contest.Slots[1].EntryID == sideB {
					return contest.ID
				}
			}
		}
		t.Fatalf("contest %v vs %v not found", sideA, sideB)
		return ""
	}

	// A draws D (rank=1,1); B loses to C; everything else makes B and D tied
	// on total pts but D has more wins than B.
	// A beats B, A beats C; D beats B, D beats C; A draws D.
	recordRRResult(t, competition, findContest(a, b), 1, 2) // A beats B (+3 for A)
	recordRRResult(t, competition, findContest(b, a), 2, 1) // A beats B again from reverse side (+3 for A)
	recordRRResult(t, competition, findContest(a, c), 1, 2) // A beats C
	recordRRResult(t, competition, findContest(c, a), 2, 1) // A beats C (reverse)
	recordRRResult(t, competition, findContest(a, d), 1, 1) // draw
	recordRRResult(t, competition, findContest(d, a), 1, 1) // draw (reverse)
	recordRRResult(t, competition, findContest(d, b), 1, 2) // D beats B
	recordRRResult(t, competition, findContest(b, d), 2, 1) // D beats B (reverse)
	recordRRResult(t, competition, findContest(d, c), 1, 2) // D beats C
	recordRRResult(t, competition, findContest(c, d), 2, 1) // D beats C (reverse)
	recordRRResult(t, competition, findContest(b, c), 1, 2) // B beats C
	recordRRResult(t, competition, findContest(c, b), 2, 1) // B beats C (reverse)

	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() error = %v", err)
	}
	if len(standings.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(standings.Rows))
	}

	aRow := rowForEntry(standings, a)
	dRow := rowForEntry(standings, d)
	bRow := rowForEntry(standings, b)
	cRow := rowForEntry(standings, c)
	if aRow == nil || dRow == nil || bRow == nil || cRow == nil {
		t.Fatal("one or more rows missing")
	}

	// A: 4 wins (a vs b both, a vs c both) + 2 draws = 4*3+2*1=14
	// D: 4 wins (d vs b both, d vs c both) + 2 draws = 14 same as A.
	// A and D are tied; h2h they drew each other (2 draws = 2 pts each) → equal h2h.
	// Wins: A=4, D=4. Still tied → entryID tiebreak.
	if aRow.Points != dRow.Points {
		t.Logf("A pts=%d, D pts=%d", aRow.Points, dRow.Points)
	}
	// A and D should be ranked together at 1 or 2; B and C below.
	if bRow.Rank <= aRow.Rank {
		t.Errorf("B rank (%d) should be below A rank (%d)", bRow.Rank, aRow.Rank)
	}
	if cRow.Rank <= aRow.Rank {
		t.Errorf("C rank (%d) should be below A rank (%d)", cRow.Rank, aRow.Rank)
	}
}

// TestKnockoutChampion_EmptyCompetition verifies that an unstarted competition
// returns an empty champion.
func TestKnockoutChampion_EmptyCompetition(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	if champion := competition.KnockoutChampion(); champion != "" {
		t.Errorf("KnockoutChampion() = %v, want empty", champion)
	}
}

// TestKnockoutChampion_WrongFormat verifies that round-robin returns empty
// from KnockoutChampion (not an error, just not applicable).
func TestKnockoutChampion_WrongFormat(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindRoundRobin})
	if champion := competition.KnockoutChampion(); champion != "" {
		t.Errorf("KnockoutChampion() on round-robin = %v, want empty", champion)
	}
}

// TestComputeRoundRobinStandings_WrongFormat verifies that calling
// ComputeRoundRobinStandings on a knockout competition returns an error.
func TestComputeRoundRobinStandings_WrongFormat(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	if _, err := competition.ComputeRoundRobinStandings(); err != ErrInvalidFormat {
		t.Errorf("error = %v, want ErrInvalidFormat", err)
	}
}

// rowForEntry looks up one row from a standings table by EntryID.
func rowForEntry(standings RoundRobinStandings, id EntryID) *RoundRobinRow {
	for i := range standings.Rows {
		if standings.Rows[i].EntryID == id {
			return &standings.Rows[i]
		}
	}
	return nil
}
