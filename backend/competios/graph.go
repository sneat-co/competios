package competios

import "fmt"

type contestLocation struct {
	stageIndex int
	contest    *Contest
}

func validateStageGraph(format Format, stages []Stage) error {
	if len(stages) == 0 {
		return ErrInvalidFormat
	}
	locations := make(map[ContestID]contestLocation)
	for stageIndex := range stages {
		stage := &stages[stageIndex]
		emptyAllByeOpeningStage := format.Kind == FormatKindByeCapableKnockoutV1 &&
			stageIndex == 0 && len(stages) > 1 && len(stage.Contests) == 0
		if stage.Index != stageIndex || (len(stage.Contests) == 0 && !emptyAllByeOpeningStage) {
			return ErrInvalidFormat
		}
		for contestIndex := range stage.Contests {
			contest := &stage.Contests[contestIndex]
			if contest.ID == "" ||
				contest.StageIndex != stageIndex ||
				contest.Index != contestIndex ||
				len(contest.Slots) < 2 ||
				contest.AdvanceCount < 1 ||
				contest.AdvanceCount > len(contest.Slots) {
				return ErrInvalidFormat
			}
			if _, duplicate := locations[contest.ID]; duplicate {
				return ErrInvalidFormat
			}
			locations[contest.ID] = contestLocation{stageIndex: stageIndex, contest: contest}
			entries := make(map[EntryID]struct{}, len(contest.Slots))
			for _, slot := range contest.Slots {
				if slot.EntryID == "" {
					continue
				}
				if _, duplicate := entries[slot.EntryID]; duplicate {
					return ErrInvalidFormat
				}
				entries[slot.EntryID] = struct{}{}
			}
		}
	}

	destinations := make(map[string]struct{})
	fanout := make(map[string]int)
	for stageIndex := range stages {
		for contestIndex := range stages[stageIndex].Contests {
			contest := &stages[stageIndex].Contests[contestIndex]
			sourcesInContest := make(map[string]struct{}, len(contest.Slots))
			for _, slot := range contest.Slots {
				if slot.Source == nil {
					if stageIndex > 0 && format.Kind != FormatKindByeCapableKnockoutV1 {
						return ErrInvalidFormat
					}
					continue
				}
				source, exists := locations[slot.Source.ContestID]
				if !exists ||
					source.stageIndex >= stageIndex ||
					slot.Source.QualifierIndex < 0 ||
					slot.Source.QualifierIndex >= source.contest.AdvanceCount {
					return ErrInvalidFormat
				}
				sourceKey := fmt.Sprintf("%s:%d", slot.Source.ContestID, slot.Source.QualifierIndex)
				if _, duplicate := sourcesInContest[sourceKey]; duplicate {
					return ErrInvalidFormat
				}
				sourcesInContest[sourceKey] = struct{}{}
			}
			for _, destination := range contest.Destinations {
				target, exists := locations[destination.DestinationContestID]
				if !exists ||
					target.stageIndex <= stageIndex ||
					destination.QualifierIndex < 0 ||
					destination.QualifierIndex >= contest.AdvanceCount ||
					destination.SlotIndex < 0 ||
					destination.SlotIndex >= len(target.contest.Slots) {
					return ErrInvalidFormat
				}
				targetSlot := target.contest.Slots[destination.SlotIndex]
				if targetSlot.Source == nil ||
					targetSlot.Source.ContestID != contest.ID ||
					targetSlot.Source.QualifierIndex != destination.QualifierIndex {
					return ErrInvalidFormat
				}
				destinationKey := graphDestinationKey(target.contest.ID, destination.SlotIndex)
				if _, duplicate := destinations[destinationKey]; duplicate {
					return ErrInvalidFormat
				}
				destinations[destinationKey] = struct{}{}
				qualifierKey := fmt.Sprintf("%s:%d", contest.ID, destination.QualifierIndex)
				fanout[qualifierKey]++
				if fanout[qualifierKey] > 1 && !format.AllowQualifierFanout {
					return ErrInvalidFormat
				}
			}
		}
	}

	for stageIndex := 1; stageIndex < len(stages); stageIndex++ {
		for contestIndex := range stages[stageIndex].Contests {
			contest := stages[stageIndex].Contests[contestIndex]
			for slotIndex, slot := range contest.Slots {
				if slot.Source == nil && format.Kind != FormatKindByeCapableKnockoutV1 {
					return ErrInvalidFormat
				}
				if slot.Source != nil && !slotHasDestination(destinations, contest.ID, slotIndex) {
					return ErrInvalidFormat
				}
			}
		}
	}
	return nil
}

func slotHasDestination(destinations map[string]struct{}, contestID ContestID, slotIndex int) bool {
	_, exists := destinations[graphDestinationKey(contestID, slotIndex)]
	return exists
}

func graphDestinationKey(contestID ContestID, slotIndex int) string {
	return fmt.Sprintf("%s:%d", contestID, slotIndex)
}
