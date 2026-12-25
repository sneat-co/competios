package competios

import (
	"errors"
	"testing"
)

func TestStageGraphRejectsMalformedStableReferences(t *testing.T) {
	t.Parallel()
	valid, err := buildStages("cup", Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 2,
	}, []EntryID{"a", "b", "c", "d"})
	if err != nil {
		t.Fatalf("buildStages() error = %v", err)
	}
	tests := map[string]func([]Stage){
		"duplicate contest ID": func(stages []Stage) {
			stages[1].Contests[0].ID = stages[0].Contests[0].ID
		},
		"missing source": func(stages []Stage) {
			stages[1].Contests[0].Slots[0].Source.ContestID = "missing"
		},
		"missing destination": func(stages []Stage) {
			stages[0].Contests[0].Destinations = nil
		},
		"duplicate entry in contest": func(stages []Stage) {
			stages[0].Contests[0].Slots[1].EntryID = stages[0].Contests[0].Slots[0].EntryID
		},
		"backward destination": func(stages []Stage) {
			stages[0].Contests[0].Destinations[0].DestinationContestID = stages[0].Contests[1].ID
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			stages := cloneStagesForTest(valid)
			mutate(stages)
			if err := validateStageGraph(Format{
				Kind:           FormatKindFixedKnockout,
				KnockoutRounds: 2,
			}, stages); !errors.Is(err, ErrInvalidFormat) {
				t.Fatalf("validateStageGraph() error = %v, want ErrInvalidFormat", err)
			}
		})
	}
}

func TestStageGraphQualifierFanoutMustBeExplicit(t *testing.T) {
	t.Parallel()
	stages := fanoutStages()
	format := Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2}
	if err := validateStageGraph(format, cloneStagesForTest(stages)); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("fanout without opt-in error = %v, want ErrInvalidFormat", err)
	}
	format.AllowQualifierFanout = true
	if err := validateStageGraph(format, cloneStagesForTest(stages)); err != nil {
		t.Fatalf("explicit fanout validateStageGraph() error = %v", err)
	}
}

func cloneStagesForTest(stages []Stage) []Stage {
	competition := &Competition{Stages: stages}
	clone, err := CloneCompetition(competition)
	if err != nil {
		panic(err)
	}
	return clone.Stages
}

func fanoutStages() []Stage {
	sourceA := Contest{
		ID:           "source-a",
		StageIndex:   0,
		Index:        0,
		Slots:        []Slot{{EntryID: "a"}, {EntryID: "b"}, {EntryID: "c"}, {EntryID: "d"}},
		AdvanceCount: 2,
		Status:       ContestStatusReady,
		Destinations: []QualificationDestination{
			{QualifierIndex: 0, DestinationContestID: "next-a", SlotIndex: 0},
			{QualifierIndex: 0, DestinationContestID: "next-b", SlotIndex: 0},
		},
	}
	sourceB := Contest{
		ID:           "source-b",
		StageIndex:   0,
		Index:        1,
		Slots:        []Slot{{EntryID: "e"}, {EntryID: "f"}, {EntryID: "g"}, {EntryID: "h"}},
		AdvanceCount: 2,
		Status:       ContestStatusReady,
		Destinations: []QualificationDestination{
			{QualifierIndex: 0, DestinationContestID: "next-a", SlotIndex: 1},
			{QualifierIndex: 1, DestinationContestID: "next-b", SlotIndex: 1},
		},
	}
	return []Stage{
		{Index: 0, Contests: []Contest{sourceA, sourceB}},
		{
			Index: 1,
			Contests: []Contest{
				{
					ID:         "next-a",
					StageIndex: 1,
					Index:      0,
					Slots: []Slot{
						{Source: &QualificationSource{ContestID: "source-a", QualifierIndex: 0}},
						{Source: &QualificationSource{ContestID: "source-b", QualifierIndex: 0}},
					},
					AdvanceCount: 1,
					Status:       ContestStatusPending,
				},
				{
					ID:         "next-b",
					StageIndex: 1,
					Index:      1,
					Slots: []Slot{
						{Source: &QualificationSource{ContestID: "source-a", QualifierIndex: 0}},
						{Source: &QualificationSource{ContestID: "source-b", QualifierIndex: 1}},
					},
					AdvanceCount: 1,
					Status:       ContestStatusPending,
				},
			},
		},
	}
}
