package competios

import (
	"reflect"
	"testing"
)

func TestStandardBracketSeedPositions(t *testing.T) {
	t.Parallel()
	got := standardBracketSeedPositions(8)
	want := []int{1, 8, 4, 5, 2, 7, 3, 6}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("standardBracketSeedPositions(8) = %v, want %v", got, want)
	}
}

func TestFixedKnockoutShapesOneThroughEightRounds(t *testing.T) {
	t.Parallel()
	for rounds := 1; rounds <= 8; rounds++ {
		entryCount := 1 << rounds
		placements := make([]EntryID, entryCount)
		for i := range placements {
			placements[i] = EntryID(string(rune(i + 1)))
		}
		stages, err := buildStages("cup", Format{
			Kind:           FormatKindFixedKnockout,
			KnockoutRounds: rounds,
		}, placements)
		if err != nil {
			t.Fatalf("rounds %d: buildStages() error = %v", rounds, err)
		}
		if len(stages) != rounds {
			t.Fatalf("rounds %d: got %d stages", rounds, len(stages))
		}
		totalContests := 0
		for stageIndex, stage := range stages {
			wantContests := entryCount >> (stageIndex + 1)
			if len(stage.Contests) != wantContests {
				t.Fatalf("rounds %d stage %d: got %d contests, want %d", rounds, stageIndex, len(stage.Contests), wantContests)
			}
			totalContests += len(stage.Contests)
		}
		if totalContests != entryCount-1 {
			t.Fatalf("rounds %d: got %d contests, want %d", rounds, totalContests, entryCount-1)
		}
	}
}

func TestFourTeamBracketUsesStableQualificationMappings(t *testing.T) {
	t.Parallel()
	placements := []EntryID{"a", "b", "c", "d"}
	stages, err := buildStages("cup", Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	}, placements)
	if err != nil {
		t.Fatalf("buildStages() error = %v", err)
	}
	if len(stages[0].Contests) != 2 || len(stages[1].Contests) != 1 {
		t.Fatalf("unexpected bracket shape: %+v", stages)
	}
	final := stages[1].Contests[0]
	for i, semifinal := range stages[0].Contests {
		if len(semifinal.Destinations) != 1 {
			t.Fatalf("semifinal %d destinations = %d, want 1", i, len(semifinal.Destinations))
		}
		destination := semifinal.Destinations[0]
		if destination.DestinationContestID != final.ID || destination.SlotIndex != i {
			t.Fatalf("semifinal %d destination = %+v", i, destination)
		}
		if final.Slots[i].Source == nil || final.Slots[i].Source.ContestID != semifinal.ID {
			t.Fatalf("final slot %d source = %+v", i, final.Slots[i].Source)
		}
	}
}

func TestPreferans9BuildsThreeSemifinalsAndThreePlayerFinal(t *testing.T) {
	t.Parallel()
	placements := []EntryID{"1", "2", "3", "4", "5", "6", "7", "8", "9"}
	stages, err := buildStages("pref", Format{Kind: FormatKindPreferans9}, placements)
	if err != nil {
		t.Fatalf("buildStages() error = %v", err)
	}
	if len(stages) != 2 || len(stages[0].Contests) != 3 || len(stages[1].Contests) != 1 {
		t.Fatalf("unexpected Preferans shape: %+v", stages)
	}
	if got := len(stages[1].Contests[0].Slots); got != 3 {
		t.Fatalf("final slots = %d, want 3", got)
	}
}

func TestRankedSeedingIsAuditableAndDeterministic(t *testing.T) {
	t.Parallel()
	entries := make([]Entry, 8)
	for i := range entries {
		entries[i] = testEntry(i+1, ParticipantKindPerson)
	}
	got, err := seedEntries(entries, SeedInput{
		Policy:            SeedPolicyRanked,
		RankingSnapshotID: "ratings-2026-07-27",
		ActorUserID:       "organiser-1",
	})
	if err != nil {
		t.Fatalf("seedEntries() error = %v", err)
	}
	want := []EntryID{"entry-1", "entry-8", "entry-4", "entry-5", "entry-2", "entry-7", "entry-3", "entry-6"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ranked placements = %v, want %v", got, want)
	}
}
