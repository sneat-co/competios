package competios

import (
	"slices"
	"sort"
	"time"
)

// applyResult mutates the shared authoritative result/progression lifecycle.
// The caller owns its enclosing durable event receipt: result progression has
// no direct public command path and is reached only after ingress verification.
func (c *Competition) applyResult(result OrderedResult, now time.Time) (SubmitResultOutcome, error) {
	if result.Outcome.Replayed || result.Outcome.AwaitingTiebreak || len(result.Outcome.AdvancedEntryIDs) != 0 || result.Outcome.CompetitionEnded {
		return SubmitResultOutcome{}, ErrInvalidResult
	}
	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive {
		return SubmitResultOutcome{}, ErrCompetitionNotLocked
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
		return outcome, nil
	}

	outcome, err := c.resolveContest(contest, result.ID, ordered, now)
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	result.Outcome = outcome
	contest.Results = append(contest.Results, result)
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
		contest.ExecutionBinding == nil ||
		result.ExecutionRequestID != contest.ExecutionBinding.Request.ID ||
		result.ProviderID != contest.ExecutionBinding.Receipt.ProviderID ||
		result.AdapterID != contest.ExecutionBinding.Receipt.AdapterID ||
		result.ProviderInstanceID != contest.ExecutionBinding.Receipt.ProviderInstanceID ||
		result.ExecutionCommandID == "" || result.ExecutionEventID == "" {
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

	if !validPlacementsForContest(contest, result.Placements) {
		return ErrInvalidResult
	}
	return nil
}

// fillQualificationDestinations moves the qualifiers into their next contests,
// or changes nothing when one of them has no free slot to go to.
func (c *Competition) fillQualificationDestinations(contest *Contest, qualifiers []EntryID) error {
	if err := validateStageGraph(c.Format, c.Stages); err != nil {
		return err
	}
	for _, destination := range contest.Destinations {
		entryID := qualifiers[destination.QualifierIndex]
		for slotIndex, slot := range findContestInStages(c.Stages, destination.DestinationContestID).Slots {
			// The slot must be free, and the entry must not hold another one.
			if slot.EntryID != "" && (slotIndex == destination.SlotIndex) != (slot.EntryID == entryID) {
				return ErrInvalidFormat
			}
		}
	}
	for _, destination := range contest.Destinations {
		target := findContestInStages(c.Stages, destination.DestinationContestID)
		target.Slots[destination.SlotIndex].EntryID = qualifiers[destination.QualifierIndex]
		if target.Status == ContestStatusPending && contestSlotsResolved(target) {
			target.Status = ContestStatusReady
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
	return len(c.Stages) > 0 &&
		!slices.ContainsFunc(c.Stages[len(c.Stages)-1].Contests, func(contest Contest) bool {
			return contest.Status != ContestStatusCompleted
		})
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
