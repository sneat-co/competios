package competios

import "time"

func (c *Competition) adjudicate(
	commandID string,
	input AdjudicationInput,
	now time.Time,
) (AdjudicationOutcome, error) {
	const action = "adjudicate-contest"
	hash, processed, err := c.checkCommand(commandID, action, input)
	if err != nil {
		return AdjudicationOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[AdjudicationOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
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
	outcome := AdjudicationOutcome{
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
			var advancingEntryID EntryID
			for _, slot := range contest.Slots {
				if slot.EntryID != input.ForfeitedEntryID {
					advancingEntryID = slot.EntryID
				}
			}
			if advancingEntryID != "" {
				placements = []Placement{
					{EntryID: advancingEntryID, Rank: 1, Status: PlacementStatusFinished},
					{EntryID: input.ForfeitedEntryID, Rank: 2, Status: PlacementStatusForfeited},
				}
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
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return AdjudicationOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) forfeitMatchesPostLockWithdrawal(
	contestID ContestID,
	forfeitedEntryID EntryID,
) bool {
	associatedWithdrawals := 0
	matchesForfeitedEntry := false
	for _, withdrawal := range c.Withdrawals {
		if !withdrawal.PostLock {
			continue
		}
		for _, affectedContestID := range withdrawal.AwaitingAdjudicationContestIDs {
			if affectedContestID != contestID {
				continue
			}
			associatedWithdrawals++
			if withdrawal.EntrySnapshot.ID == forfeitedEntryID {
				matchesForfeitedEntry = true
			}
		}
	}
	return associatedWithdrawals == 0 ||
		(associatedWithdrawals == 1 && matchesForfeitedEntry)
}

func (c *Competition) hasPostLockWithdrawalForContest(contestID ContestID) bool {
	for _, withdrawal := range c.Withdrawals {
		if !withdrawal.PostLock {
			continue
		}
		for _, affectedContestID := range withdrawal.AwaitingAdjudicationContestIDs {
			if affectedContestID == contestID {
				return true
			}
		}
	}
	return false
}

func (c *Competition) hasPostLockWithdrawalForContestAt(
	contestID ContestID,
	at time.Time,
) bool {
	for _, withdrawal := range c.Withdrawals {
		if !withdrawal.PostLock || withdrawal.WithdrawnAt.After(at) {
			continue
		}
		for _, affectedContestID := range withdrawal.AwaitingAdjudicationContestIDs {
			if affectedContestID == contestID {
				return true
			}
		}
	}
	return false
}

func validAdjudicatedPlacements(
	contest *Contest,
	forfeitedEntryID EntryID,
	placements []Placement,
) bool {
	if len(placements) != len(contest.Slots) ||
		!contestHasEntry(contest, forfeitedEntryID) {
		return false
	}
	expected := make(map[EntryID]struct{}, len(contest.Slots))
	for _, slot := range contest.Slots {
		expected[slot.EntryID] = struct{}{}
	}
	previousRank := 0
	sawForfeit := false
	for index, placement := range placements {
		if placement.Rank < 1 ||
			placement.Rank < previousRank ||
			!validPlacementStatus(placement.Status) {
			return false
		}
		if index < contest.AdvanceCount &&
			placement.Status != PlacementStatusFinished {
			return false
		}
		previousRank = placement.Rank
		if _, exists := expected[placement.EntryID]; !exists {
			return false
		}
		delete(expected, placement.EntryID)
		if placement.EntryID == forfeitedEntryID {
			if placement.Status != PlacementStatusForfeited ||
				index < contest.AdvanceCount {
				return false
			}
			sawForfeit = true
		}
	}
	return len(expected) == 0 &&
		sawForfeit &&
		!tieCrossesCutoff(placements, contest.AdvanceCount)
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
