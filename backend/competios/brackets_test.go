package competios

import (
	"errors"
	"reflect"
	"testing"
)

func TestRankedSeedingOfAFieldThatFitsNoBracket(t *testing.T) {
	t.Parallel()
	entries := []Entry{{ID: "third", SeedRank: 3}, {ID: "first", SeedRank: 1}, {ID: "second", SeedRank: 2}}
	input := SeedInput{Policy: SeedPolicyRanked, RankingSnapshotID: "snapshot-1", ActorUserID: "organiser"}

	got, err := seedFormatEntries(Format{Kind: FormatKindRoundRobin}, entries, input)
	if want := []EntryID{"first", "second", "third"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("round robin of three = %v, %v, want the order of the ranks %v", got, err, want)
	}
	// A bracket has no place for a third seed.
	if got, err := seedFormatEntries(knockout, entries, input); got != nil || !errors.Is(err, ErrInvalidSeeding) {
		t.Errorf("knockout of three = %v, %v, want ErrInvalidSeeding", got, err)
	}
	if got, err := seedFormatEntries(Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: 1}, entries, input); got != nil || !errors.Is(err, ErrInvalidSeeding) {
		t.Errorf("bracket of two for three = %v, %v, want ErrInvalidSeeding", got, err)
	}
}

func TestStagesFollowThePlacements(t *testing.T) {
	t.Parallel()
	bracket := Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: 2}
	if stages, byes, err := buildStagesWithByeAdvances("cup", bracket, []EntryID{"a", "b"}); stages != nil || byes != nil || !errors.Is(err, ErrInvalidFormat) {
		t.Errorf("two placements for four places = %v, %v, %v, want ErrInvalidFormat", stages, byes, err)
	}
	// The better seed normally comes first; a stored snapshot can hold any order.
	_, byes, err := buildStagesWithByeAdvances("cup", bracket, []EntryID{"a", "b", "", "c"})
	want := []ByeAdvance{{ID: "cup:bye:s1:p2", EntryID: "c", DestinationContestID: generatedContestID("cup", 1, 0), SlotIndex: 1}}
	if err != nil || !reflect.DeepEqual(byes, want) {
		t.Errorf("byes = %+v, %v, want %+v", byes, err, want)
	}
	// A bye out of the only round leads nowhere.
	bracket.KnockoutRounds = 1
	stages, _, err := buildStagesWithByeAdvances("cup", bracket, []EntryID{"a", ""})
	if err != nil || len(stages) != 1 || len(stages[0].Contests) != 0 {
		t.Errorf("one entrant = %+v, %v, want one round without contests", stages, err)
	}
	if byes := (*Competition)(nil).ByeAdvances(); byes != nil {
		t.Errorf("byes of no Competition = %v", byes)
	}
}

func TestBracketPositionWithoutAPosition(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	for name, competition := range map[string]*Competition{"missing": nil, "invalid": {}} {
		if position, err := competition.CurrentEntryBracketPosition("entry-1"); position != nil || !errors.Is(err, ErrInvalidCompetition) {
			t.Errorf("%s: %+v, %v, want ErrInvalidCompetition", name, position, err)
		}
	}
	if position, err := fixtures["individual entries"].CurrentEntryBracketPosition("entry-1"); position != nil || err != nil {
		t.Errorf("before the lock: %+v, %v, want nothing", position, err)
	}
	// The winner of a semifinal waits in a final that is no bye.
	position, err := fixtures["play"].CurrentEntryBracketPosition("entry-1")
	if err != nil || position == nil || position.Kind != EntryBracketPositionPairing || position.Contest.StageIndex != 1 {
		t.Errorf("semifinal winner: %+v, %v, want a pairing in the final", position, err)
	}
}

func TestKnockoutChampionNeedsADecidedFinal(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	if got := fixtures["play"].KnockoutChampion(); got != "" {
		t.Errorf("champion before the final = %q", got)
	}
	competition := fixtures["managed withdrawal after the lock"]
	if got := competition.KnockoutChampion(); got != "managed-entry-2" {
		t.Errorf("champion by forfeit = %q, want managed-entry-2", got)
	}
	competition.Stages[0].Contests[0].Adjudications = nil
	if got := competition.KnockoutChampion(); got != "" {
		t.Errorf("champion of a final without a decision = %q", got)
	}
}

func TestRoundRobinCircleSharesARank(t *testing.T) {
	t.Parallel()
	// The first three entries beat each other in a circle, and all beat the last.
	competition := buildRoundRobinCompetition(t, 4)
	index := make(map[EntryID]int)
	for i, entry := range competition.Entries {
		index[entry.ID] = i
	}
	for _, contest := range competition.Stages[0].Contests {
		left, right := index[contest.Slots[0].EntryID], index[contest.Slots[1].EntryID]
		ranks := [2]int{1, 2}
		if left == 3 || right != 3 && (left+1)%3 != right {
			ranks = [2]int{2, 1}
		}
		recordRRResult(t, competition, contest.ID, ranks[0], ranks[1])
	}
	// The order used to depend on the iteration order of a map.
	for range 20 {
		standings, err := competition.ComputeRoundRobinStandings()
		if err != nil {
			t.Fatal(err)
		}
		for i, row := range standings.Rows {
			wantRank := 1
			if i == 3 {
				wantRank = 4
			}
			if row.EntryID != competition.Entries[i].ID || row.Rank != wantRank {
				t.Fatalf("row %d = %+v, want %s with rank %d", i, row, competition.Entries[i].ID, wantRank)
			}
		}
	}
	standings, err := buildRoundRobinCompetition(t, 1).ComputeRoundRobinStandings()
	if err != nil || standings.Rows == nil || len(standings.Rows) != 0 {
		t.Errorf("standings without contests = %+v, %v, want no rows", standings, err)
	}
}
