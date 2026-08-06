package competios

import (
	"sort"
	"time"
)

type submitResultCommandPayload struct {
	ID                 ResultID    `json:"id"`
	ContestID          ContestID   `json:"contestID"`
	RulesetVersion     string      `json:"rulesetVersion"`
	GameAdapterID      string      `json:"gameAdapterID"`
	GameInstanceID     string      `json:"gameInstanceID"`
	SupersedesResultID ResultID    `json:"supersedesResultID,omitempty"`
	Placements         []Placement `json:"placements"`
	SubmittedAt        time.Time   `json:"submittedAt,omitempty"`
}

func canonicalSubmitResultCommandPayload(result OrderedResult) submitResultCommandPayload {
	submittedAt := result.SubmittedAt
	if result.SubmittedAtDefaulted {
		submittedAt = time.Time{}
	}
	return submitResultCommandPayload{
		ID:                 result.ID,
		ContestID:          result.ContestID,
		RulesetVersion:     result.RulesetVersion,
		GameAdapterID:      result.GameAdapterID,
		GameInstanceID:     result.GameInstanceID,
		SupersedesResultID: result.SupersedesResultID,
		Placements:         append([]Placement(nil), result.Placements...),
		SubmittedAt:        submittedAt,
	}
}

func (c *Competition) submitResult(
	commandID string,
	result OrderedResult,
	now time.Time,
) (SubmitResultOutcome, error) {
	const action = "submit-result"
	payload := canonicalSubmitResultCommandPayload(result)
	hash, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	if processed != nil {
		if result.SubmittedAtDefaulted &&
			!result.SubmittedAt.Equal(processed.ProcessedAt) {
			return SubmitResultOutcome{}, ErrCommandConflict
		}
		outcome, err := replayOutcome[SubmitResultOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if result.SubmitCommandID != "" ||
		result.LaunchCommandID != "" ||
		result.SubmittedAtDefaulted ||
		result.Outcome.Replayed ||
		result.Outcome.AwaitingTiebreak ||
		len(result.Outcome.AdvancedEntryIDs) != 0 ||
		result.Outcome.CompetitionEnded {
		return SubmitResultOutcome{}, ErrInvalidResult
	}
	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive {
		return SubmitResultOutcome{}, ErrCompetitionNotLocked
	}
	if err := validateStageGraph(c.Format, c.Stages); err != nil {
		return SubmitResultOutcome{}, err
	}
	contest := findContestInStages(c.Stages, result.ContestID)
	if contest == nil {
		return SubmitResultOutcome{}, ErrContestNotFound
	}
	if contest.Status == ContestStatusCompleted {
		return SubmitResultOutcome{}, ErrResultAlreadyFinal
	}
	if contest.Status != ContestStatusStarted && contest.Status != ContestStatusAwaitingTiebreak {
		return SubmitResultOutcome{}, ErrContestNotStarted
	}
	if result.SubmittedAt.IsZero() {
		result.SubmittedAt = now
		result.SubmittedAtDefaulted = true
	}
	if result.SubmitCommandID != "" && result.SubmitCommandID != commandID {
		return SubmitResultOutcome{}, ErrInvalidResult
	}
	result.SubmitCommandID = commandID
	if contest.GameBinding != nil {
		if result.LaunchCommandID != "" &&
			result.LaunchCommandID != contest.GameBinding.LaunchCommandID {
			return SubmitResultOutcome{}, ErrInvalidResult
		}
		result.LaunchCommandID = contest.GameBinding.LaunchCommandID
	}
	if err := c.validateResult(contest, result); err != nil {
		return SubmitResultOutcome{}, err
	}
	result.Placements = append([]Placement(nil), result.Placements...)
	ordered := orderedPlacements(result.Placements)
	if tieCrossesCutoff(ordered, contest.AdvanceCount) {
		contest.Results = append(contest.Results, result)
		contest.EffectiveResultID = result.ID
		contest.Status = ContestStatusAwaitingTiebreak
		contest.Revision++
		outcome := SubmitResultOutcome{AwaitingTiebreak: true}
		result.Outcome = outcome
		contest.Results[len(contest.Results)-1] = result
		if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
			return SubmitResultOutcome{}, err
		}
		return outcome, nil
	}

	outcome, err := c.resolveContest(contest, result.ID, ordered, now)
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	result.Outcome = outcome
	contest.Results = append(contest.Results, result)
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return SubmitResultOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) resolveContest(
	contest *Contest,
	effectiveResultID ResultID,
	ordered []Placement,
	now time.Time,
) (SubmitResultOutcome, error) {
	qualifiers := make([]EntryID, contest.AdvanceCount)
	for i := range qualifiers {
		qualifiers[i] = ordered[i].EntryID
	}
	if err := c.fillQualificationDestinations(contest, qualifiers); err != nil {
		return SubmitResultOutcome{}, err
	}
	contest.EffectiveResultID = effectiveResultID
	contest.Status = ContestStatusCompleted
	contest.Revision++
	if c.Status == CompetitionStatusLocked {
		c.Status = CompetitionStatusActive
	}
	ended := c.finalStageCompleted()
	if ended {
		c.Status = CompetitionStatusCompleted
		c.CompletedAt = now
	}
	return SubmitResultOutcome{
		AdvancedEntryIDs: qualifiers,
		CompetitionEnded: ended,
	}, nil
}

func (c *Competition) validateResult(contest *Contest, result OrderedResult) error {
	if result.ID == "" ||
		result.ContestID != contest.ID ||
		result.RulesetVersion != c.RulesetVersion ||
		result.SubmittedAt.IsZero() ||
		result.SubmittedAt.Before(contest.StartedAt) ||
		contest.GameBinding == nil ||
		result.SubmitCommandID == "" ||
		result.LaunchCommandID != contest.GameBinding.LaunchCommandID ||
		result.GameAdapterID != contest.GameBinding.AdapterID ||
		result.GameInstanceID != contest.GameBinding.GameInstanceID ||
		len(result.Placements) != len(contest.Slots) ||
		contest.AdvanceCount < 1 ||
		contest.AdvanceCount > len(contest.Slots) {
		return ErrInvalidResult
	}
	if len(contest.Results) > 0 &&
		result.SubmittedAt.Before(contest.Results[len(contest.Results)-1].SubmittedAt) {
		return ErrInvalidResult
	}
	if contest.Status == ContestStatusAwaitingTiebreak {
		if result.SupersedesResultID == "" || result.SupersedesResultID != contest.EffectiveResultID {
			return ErrInvalidResult
		}
	} else if result.SupersedesResultID != "" {
		return ErrInvalidResult
	}
	if c.resultIDExists(result.ID) {
		return ErrInvalidResult
	}

	expected := make(map[EntryID]struct{}, len(contest.Slots))
	for _, slot := range contest.Slots {
		if slot.EntryID == "" {
			return ErrContestNotReady
		}
		expected[slot.EntryID] = struct{}{}
	}
	previousRank := 0
	for index, placement := range result.Placements {
		if placement.EntryID == "" || placement.Rank < 1 || !validPlacementStatus(placement.Status) {
			return ErrInvalidResult
		}
		if index < contest.AdvanceCount &&
			placement.Status != PlacementStatusFinished {
			return ErrInvalidResult
		}
		if previousRank > placement.Rank {
			return ErrInvalidResult
		}
		previousRank = placement.Rank
		if _, exists := expected[placement.EntryID]; !exists {
			return ErrInvalidResult
		}
		delete(expected, placement.EntryID)
	}
	if len(expected) != 0 {
		return ErrInvalidResult
	}
	return nil
}

func (c *Competition) fillQualificationDestinations(contest *Contest, qualifiers []EntryID) error {
	type assignment struct {
		contest *Contest
		slot    int
		entryID EntryID
	}
	assignments := make([]assignment, 0, len(contest.Destinations))
	qualifierDestinations := make(map[int]struct{}, len(contest.Destinations))
	targetEntries := make(map[*Contest]map[EntryID]int)
	for _, destination := range contest.Destinations {
		if destination.QualifierIndex < 0 ||
			destination.QualifierIndex >= len(qualifiers) ||
			destination.DestinationContestID == "" {
			return ErrInvalidFormat
		}
		if _, duplicate := qualifierDestinations[destination.QualifierIndex]; duplicate &&
			!c.Format.AllowQualifierFanout {
			return ErrInvalidFormat
		}
		qualifierDestinations[destination.QualifierIndex] = struct{}{}
		target := findContestInStages(c.Stages, destination.DestinationContestID)
		if target == nil {
			return ErrInvalidFormat
		}
		if destination.SlotIndex < 0 || destination.SlotIndex >= len(target.Slots) {
			return ErrInvalidFormat
		}
		slot := &target.Slots[destination.SlotIndex]
		if slot.EntryID != "" && slot.EntryID != qualifiers[destination.QualifierIndex] {
			return ErrInvalidFormat
		}
		if slot.Source == nil ||
			slot.Source.ContestID != contest.ID ||
			slot.Source.QualifierIndex != destination.QualifierIndex {
			return ErrInvalidFormat
		}
		entries, exists := targetEntries[target]
		if !exists {
			entries = make(map[EntryID]int, len(target.Slots))
			for slotIndex, targetSlot := range target.Slots {
				if targetSlot.EntryID != "" {
					entries[targetSlot.EntryID] = slotIndex
				}
			}
			targetEntries[target] = entries
		}
		entryID := qualifiers[destination.QualifierIndex]
		if existingSlot, duplicate := entries[entryID]; duplicate &&
			existingSlot != destination.SlotIndex {
			return ErrInvalidFormat
		}
		entries[entryID] = destination.SlotIndex
		assignments = append(assignments, assignment{
			contest: target,
			slot:    destination.SlotIndex,
			entryID: entryID,
		})
	}
	if len(contest.Destinations) > 0 && len(qualifierDestinations) != len(qualifiers) {
		return ErrInvalidFormat
	}
	for _, assignment := range assignments {
		assignment.contest.Slots[assignment.slot].EntryID = assignment.entryID
	}
	for _, assignment := range assignments {
		if assignment.contest.Status == ContestStatusPending &&
			contestSlotsResolved(assignment.contest) {
			assignment.contest.Status = ContestStatusReady
		}
	}
	return nil
}

func orderedPlacements(placements []Placement) []Placement {
	ordered := append([]Placement(nil), placements...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Rank == ordered[j].Rank {
			return ordered[i].EntryID < ordered[j].EntryID
		}
		return ordered[i].Rank < ordered[j].Rank
	})
	return ordered
}

func tieCrossesCutoff(ordered []Placement, advanceCount int) bool {
	return advanceCount > 0 &&
		advanceCount < len(ordered) &&
		ordered[advanceCount-1].Rank == ordered[advanceCount].Rank
}

func validPlacementStatus(status PlacementStatus) bool {
	switch status {
	case PlacementStatusFinished,
		PlacementStatusForfeited,
		PlacementStatusDisqualified,
		PlacementStatusDidNotFinish:
		return true
	default:
		return false
	}
}

func contestSlotsResolved(contest *Contest) bool {
	for _, slot := range contest.Slots {
		if slot.EntryID == "" {
			return false
		}
	}
	return true
}

func (c *Competition) finalStageCompleted() bool {
	if len(c.Stages) == 0 {
		return false
	}
	for _, contest := range c.Stages[len(c.Stages)-1].Contests {
		if contest.Status != ContestStatusCompleted {
			return false
		}
	}
	return true
}

func (c *Competition) resultIDExists(resultID ResultID) bool {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			for _, result := range c.Stages[stageIndex].Contests[contestIndex].Results {
				if result.ID == resultID {
					return true
				}
			}
		}
	}
	return false
}
