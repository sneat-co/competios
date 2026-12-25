package competios

import (
	"slices"
	"time"
)

func (c *Competition) adjudicate(
	commandID string,
	input AdjudicationInput,
	now time.Time,
) (AdjudicationOutcome, error) {
	const action = "adjudicate-contest"
	hash, outcome, replayed, err := startCommand[AdjudicationOutcome](c, commandID, action, input)
	if err != nil || replayed {
		return outcome, err
	}
	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive {
		return AdjudicationOutcome{}, ErrCompetitionNotLocked
	}
	contest := findContestInStages(c.Stages, input.ContestID)
	if contest == nil {
		return AdjudicationOutcome{}, ErrContestNotFound
	}
	if input.ID == "" ||
		input.ActorUserID == "" ||
		input.Reason == "" ||
		input.ExpectedRevision != contest.Revision ||
		adjudicationIDExists(c, input.ID) ||
		contest.Status == ContestStatusCompleted ||
		contest.Status == ContestStatusVoided {
		return AdjudicationOutcome{}, ErrInvalidAdjudication
	}
	if contest.PendingScheduling != nil || contest.PendingExecution != nil {
		return AdjudicationOutcome{}, ErrExternalOperationPending
	}
	decision := Adjudication{
		ID:               input.ID,
		Action:           input.Action,
		ActorUserID:      input.ActorUserID,
		Reason:           input.Reason,
		AffectedRevision: input.ExpectedRevision,
		CreatedAt:        now,
	}
	outcome = AdjudicationOutcome{
		ContestID: contest.ID,
		Action:    input.Action,
	}
	switch input.Action {
	case AdjudicationActionForfeit:
		if input.ForfeitedEntryID == "" || !contestSlotsResolved(contest) ||
			!c.forfeitMatchesPostLockWithdrawal(contest.ID, input.ForfeitedEntryID) {
			return AdjudicationOutcome{}, ErrInvalidAdjudication
		}
		placements := append([]Placement(nil), input.Placements...)
		if len(placements) == 0 && len(contest.Slots) == 2 {
			advancingEntryID := contest.Slots[0].EntryID
			if advancingEntryID == input.ForfeitedEntryID {
				advancingEntryID = contest.Slots[1].EntryID
			}
			placements = []Placement{
				{EntryID: advancingEntryID, Rank: 1, Status: PlacementStatusFinished},
				{EntryID: input.ForfeitedEntryID, Rank: 2, Status: PlacementStatusForfeited},
			}
		}
		if !validAdjudicatedPlacements(contest, input.ForfeitedEntryID, placements) {
			return AdjudicationOutcome{}, ErrInvalidAdjudication
		}
		effectiveResultID := ResultID("adjudication:" + input.ID)
		resolved, err := c.resolveContest(contest, effectiveResultID, placements, now)
		if err != nil {
			return AdjudicationOutcome{}, err
		}
		decision.ForfeitedEntryID = input.ForfeitedEntryID
		decision.EffectiveResultID = effectiveResultID
		decision.Placements = append([]Placement(nil), placements...)
		outcome.AdvancedEntryIDs = resolved.AdvancedEntryIDs
		outcome.CompetitionEnded = resolved.CompetitionEnded

	case AdjudicationActionConfirm:
		if contest.Status != ContestStatusAwaitingAdjudication ||
			contest.Scheduling.Status != SchedulingStatusAwaitingAdjudication ||
			c.hasPostLockWithdrawalForContest(contest.ID) ||
			input.ConfirmedStartAt.IsZero() ||
			input.ConfirmedStartAt.Before(contest.Scheduling.WindowStartsAt) ||
			input.ConfirmedStartAt.After(contest.Scheduling.WindowEndsAt) {
			return AdjudicationOutcome{}, ErrInvalidAdjudication
		}
		contest.Scheduling.Status = SchedulingStatusConfirmed
		contest.Scheduling.ConfirmedStartAt = input.ConfirmedStartAt
		contest.Status = ContestStatusReady
		contest.Revision++
		decision.ConfirmedStartAt = input.ConfirmedStartAt

	case AdjudicationActionReplay:
		if contest.Status != ContestStatusAwaitingTiebreak ||
			contest.Scheduling.Status != SchedulingStatusConfirmed ||
			contest.ExecutionBinding == nil ||
			len(contest.Results) == 0 ||
			!now.After(contest.Results[len(contest.Results)-1].SubmittedAt) {
			return AdjudicationOutcome{}, ErrInvalidAdjudication
		}
		contest.Status = ContestStatusReady
		contest.EffectiveResultID = ""
		contest.ExecutionHistory = append(contest.ExecutionHistory, cloneExecutionBinding(*contest.ExecutionBinding))
		contest.ExecutionBinding = nil
		contest.PendingExecution = nil
		contest.Revision++

	case AdjudicationActionVoid:
		contest.Status = ContestStatusVoided
		contest.EffectiveResultID = ""
		contest.PendingExecution = nil
		contest.Revision++

	default:
		return AdjudicationOutcome{}, ErrInvalidAdjudication
	}
	contest.Adjudications = append(contest.Adjudications, decision)
	outcome.ContestStatus = contest.Status
	c.recordCommand(commandID, action, hash, outcome, now)
	return outcome, nil
}

func (c *Competition) forfeitMatchesPostLockWithdrawal(
	contestID ContestID,
	forfeitedEntryID EntryID,
) bool {
	affecting := c.postLockWithdrawalsOf(contestID)
	return len(affecting) == 0 ||
		len(affecting) == 1 && affecting[0].EntrySnapshot.ID == forfeitedEntryID
}

// postLockWithdrawalsOf returns the withdrawals that left a contest to the
// organiser.
func (c *Competition) postLockWithdrawalsOf(contestID ContestID) []WithdrawalRecord {
	var affecting []WithdrawalRecord
	for _, withdrawal := range c.Withdrawals {
		if withdrawal.PostLock && slices.Contains(withdrawal.AwaitingAdjudicationContestIDs, contestID) {
			affecting = append(affecting, withdrawal)
		}
	}
	return affecting
}

func (c *Competition) hasPostLockWithdrawalForContest(contestID ContestID) bool {
	return len(c.postLockWithdrawalsOf(contestID)) > 0
}

func (c *Competition) hasPostLockWithdrawalForContestAt(
	contestID ContestID,
	at time.Time,
) bool {
	return slices.ContainsFunc(c.postLockWithdrawalsOf(contestID), func(withdrawal WithdrawalRecord) bool {
		return !withdrawal.WithdrawnAt.After(at)
	})
}

func validAdjudicatedPlacements(
	contest *Contest,
	forfeitedEntryID EntryID,
	placements []Placement,
) bool {
	return validPlacementsForContest(contest, placements) &&
		!tieCrossesCutoff(placements, contest.AdvanceCount) &&
		slices.ContainsFunc(placements, func(placement Placement) bool {
			return placement.EntryID == forfeitedEntryID && placement.Status == PlacementStatusForfeited
		})
}

func adjudicationIDExists(competition *Competition, adjudicationID string) bool {
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			for _, adjudication := range competition.Stages[stageIndex].Contests[contestIndex].Adjudications {
				if adjudication.ID == adjudicationID {
					return true
				}
			}
		}
	}
	return false
}
