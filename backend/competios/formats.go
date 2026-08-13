package competios

import "fmt"

func buildStages(competitionID CompetitionID, format Format, placements []EntryID) ([]Stage, error) {
	stages, _, err := buildStagesWithByeAdvances(competitionID, format, placements)
	return stages, err
}

// buildScheduleStages is the single entry point used by lockEnrollment. It
// dispatches to the format-specific builder and returns the resulting stages.
// Round-robin produces a single stage (or nil for n<2); knockout formats
// delegate to buildStagesWithByeAdvances.
func buildScheduleStages(
	competitionID CompetitionID,
	format Format,
	placements []EntryID,
) ([]Stage, error) {
	if format.Kind == FormatKindRoundRobin {
		if len(placements) < 2 {
			// Zero or one entrant: no battles, no stages.
			return nil, nil
		}
		stage := buildRoundRobinStage(competitionID, placements)
		return []Stage{stage}, nil
	}
	stages, _, err := buildStagesWithByeAdvances(competitionID, format, placements)
	return stages, err
}

func buildStagesWithByeAdvances(
	competitionID CompetitionID,
	format Format,
	placements []EntryID,
) ([]Stage, []ByeAdvance, error) {
	required, err := format.RequiredEntries()
	if err != nil || len(placements) != required {
		return nil, nil, ErrInvalidFormat
	}
	switch format.Kind {
	case FormatKindFixedKnockout:
		stages := buildFixedKnockoutStages(competitionID, format.KnockoutRounds, placements)
		if err := validateStageGraph(format, stages); err != nil {
			return nil, nil, err
		}
		return stages, nil, nil
	case FormatKindByeCapableKnockoutV1:
		stages, byes := buildByeCapableKnockoutStages(competitionID, format.KnockoutRounds, placements)
		if err := validateStageGraph(format, stages); err != nil {
			return nil, nil, err
		}
		return stages, byes, nil
	case FormatKindPreferans9:
		stages := buildPreferans9Stages(competitionID, placements)
		if err := validateStageGraph(format, stages); err != nil {
			return nil, nil, err
		}
		return stages, nil, nil
	default:
		return nil, nil, ErrInvalidFormat
	}
}

func buildByeCapableKnockoutStages(
	competitionID CompetitionID,
	rounds int,
	placements []EntryID,
) ([]Stage, []ByeAdvance) {
	capacity := len(placements)
	stages := make([]Stage, rounds)
	firstRound := Stage{Index: 0, Name: knockoutStageName(rounds, 0)}
	byes := make([]ByeAdvance, 0, capacity)
	for pair := 0; pair < capacity/2; pair++ {
		left, right := placements[pair*2], placements[pair*2+1]
		switch {
		case left != "" && right != "":
			contest := Contest{
				ID:           generatedContestID(competitionID, 0, pair),
				StageIndex:   0,
				Index:        len(firstRound.Contests),
				Slots:        []Slot{{EntryID: left}, {EntryID: right}},
				AdvanceCount: 1,
				Status:       ContestStatusReady,
				Scheduling:   SchedulingDetails{Status: SchedulingStatusNotRequested},
			}
			firstRound.Contests = append(firstRound.Contests, contest)
		case left != "" || right != "":
			entryID := left
			if entryID == "" {
				entryID = right
			}
			byes = append(byes, ByeAdvance{
				ID:                   fmt.Sprintf("%s:bye:s1:p%d", competitionID, pair+1),
				EntryID:              entryID,
				DestinationContestID: generatedContestID(competitionID, 1, pair/2),
				SlotIndex:            pair % 2,
			})
		}
	}
	// A bye-capable bracket requires at least two entrants, therefore even a
	// one-round bracket always has an actual contest.
	stages[0] = firstRound
	for stageIndex := 1; stageIndex < rounds; stageIndex++ {
		contestCount := capacity >> (stageIndex + 1)
		stage := Stage{Index: stageIndex, Name: knockoutStageName(rounds, stageIndex), Contests: make([]Contest, contestCount)}
		for contestIndex := 0; contestIndex < contestCount; contestIndex++ {
			contest := Contest{
				ID:           generatedContestID(competitionID, stageIndex, contestIndex),
				StageIndex:   stageIndex,
				Index:        contestIndex,
				Slots:        make([]Slot, 2),
				AdvanceCount: 1,
				Status:       ContestStatusPending,
				Scheduling:   SchedulingDetails{Status: SchedulingStatusNotRequested},
			}
			for slotIndex := range contest.Slots {
				sourceContestIndex := contestIndex*2 + slotIndex
				contest.Slots[slotIndex].Source = &QualificationSource{
					ContestID:      generatedContestID(competitionID, stageIndex-1, sourceContestIndex),
					QualifierIndex: 0,
				}
			}
			stage.Contests[contestIndex] = contest
		}
		stages[stageIndex] = stage
	}
	for _, bye := range byes {
		target := findContestInStages(stages, bye.DestinationContestID)
		if target == nil {
			continue
		}
		target.Slots[bye.SlotIndex] = Slot{EntryID: bye.EntryID}
	}
	linkStageDestinations(stages)
	for stageIndex := 1; stageIndex < len(stages); stageIndex++ {
		for contestIndex := range stages[stageIndex].Contests {
			contest := &stages[stageIndex].Contests[contestIndex]
			if contestSlotsResolved(contest) {
				contest.Status = ContestStatusReady
			}
		}
	}
	return stages, byes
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
