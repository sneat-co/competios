package matchups

import "fmt"

func buildStages(competitionID CompetitionID, format Format, placements []EntryID) ([]Stage, error) {
	required, err := format.RequiredEntries()
	if err != nil || len(placements) != required {
		return nil, ErrInvalidFormat
	}
	switch format.Kind {
	case FormatKindFixedKnockout:
		stages := buildFixedKnockoutStages(competitionID, format.KnockoutRounds, placements)
		if err := validateStageGraph(format, stages); err != nil {
			return nil, err
		}
		return stages, nil
	case FormatKindPreferans9:
		stages := buildPreferans9Stages(competitionID, placements)
		if err := validateStageGraph(format, stages); err != nil {
			return nil, err
		}
		return stages, nil
	default:
		return nil, ErrInvalidFormat
	}
}

func buildFixedKnockoutStages(
	competitionID CompetitionID,
	rounds int,
	placements []EntryID,
) []Stage {
	stages := make([]Stage, rounds)
	for stageIndex := 0; stageIndex < rounds; stageIndex++ {
		contestCount := len(placements) >> (stageIndex + 1)
		stage := Stage{
			Index:    stageIndex,
			Name:     knockoutStageName(rounds, stageIndex),
			Contests: make([]Contest, contestCount),
		}
		for contestIndex := 0; contestIndex < contestCount; contestIndex++ {
			contest := Contest{
				ID:           generatedContestID(competitionID, stageIndex, contestIndex),
				StageIndex:   stageIndex,
				Index:        contestIndex,
				Slots:        make([]Slot, 2),
				AdvanceCount: 1,
				Status:       ContestStatusPending,
				Scheduling: SchedulingDetails{
					Status: SchedulingStatusNotRequested,
				},
			}
			if stageIndex == 0 {
				contest.Slots[0].EntryID = placements[contestIndex*2]
				contest.Slots[1].EntryID = placements[contestIndex*2+1]
				contest.Status = ContestStatusReady
			} else {
				for slotIndex := range contest.Slots {
					sourceContestIndex := contestIndex*2 + slotIndex
					contest.Slots[slotIndex].Source = &QualificationSource{
						ContestID:      generatedContestID(competitionID, stageIndex-1, sourceContestIndex),
						QualifierIndex: 0,
					}
				}
			}
			stage.Contests[contestIndex] = contest
		}
		stages[stageIndex] = stage
	}
	linkStageDestinations(stages)
	return stages
}

func buildPreferans9Stages(competitionID CompetitionID, placements []EntryID) []Stage {
	semifinals := Stage{
		Index:    0,
		Name:     "Semifinals",
		Contests: make([]Contest, 3),
	}
	for contestIndex := range semifinals.Contests {
		slots := make([]Slot, 3)
		for slotIndex := range slots {
			slots[slotIndex].EntryID = placements[contestIndex*3+slotIndex]
		}
		semifinals.Contests[contestIndex] = Contest{
			ID:           generatedContestID(competitionID, 0, contestIndex),
			StageIndex:   0,
			Index:        contestIndex,
			Slots:        slots,
			AdvanceCount: 1,
			Status:       ContestStatusReady,
			Scheduling: SchedulingDetails{
				Status: SchedulingStatusNotRequested,
			},
		}
	}

	finalSlots := make([]Slot, 3)
	for slotIndex := range finalSlots {
		finalSlots[slotIndex].Source = &QualificationSource{
			ContestID:      generatedContestID(competitionID, 0, slotIndex),
			QualifierIndex: 0,
		}
	}
	stages := []Stage{
		semifinals,
		{
			Index: 1,
			Name:  "Final",
			Contests: []Contest{{
				ID:           generatedContestID(competitionID, 1, 0),
				StageIndex:   1,
				Index:        0,
				Slots:        finalSlots,
				AdvanceCount: 1,
				Status:       ContestStatusPending,
				Scheduling: SchedulingDetails{
					Status: SchedulingStatusNotRequested,
				},
			}},
		},
	}
	linkStageDestinations(stages)
	return stages
}

func linkStageDestinations(stages []Stage) {
	for stageIndex := 1; stageIndex < len(stages); stageIndex++ {
		for contestIndex := range stages[stageIndex].Contests {
			for slotIndex, slot := range stages[stageIndex].Contests[contestIndex].Slots {
				if slot.Source == nil {
					continue
				}
				source := findContestInStages(stages, slot.Source.ContestID)
				if source == nil {
					continue
				}
				source.Destinations = append(source.Destinations, QualificationDestination{
					QualifierIndex:       slot.Source.QualifierIndex,
					DestinationContestID: stages[stageIndex].Contests[contestIndex].ID,
					SlotIndex:            slotIndex,
				})
			}
		}
	}
}

func findContestInStages(stages []Stage, contestID ContestID) *Contest {
	for stageIndex := range stages {
		for contestIndex := range stages[stageIndex].Contests {
			if stages[stageIndex].Contests[contestIndex].ID == contestID {
				return &stages[stageIndex].Contests[contestIndex]
			}
		}
	}
	return nil
}

func generatedContestID(competitionID CompetitionID, stageIndex, contestIndex int) ContestID {
	return ContestID(fmt.Sprintf("%s:s%d:c%d", competitionID, stageIndex+1, contestIndex+1))
}

func knockoutStageName(rounds, stageIndex int) string {
	remaining := rounds - stageIndex
	switch remaining {
	case 1:
		return "Final"
	case 2:
		return "Semifinals"
	case 3:
		return "Quarterfinals"
	default:
		return fmt.Sprintf("Round %d", stageIndex+1)
	}
}
