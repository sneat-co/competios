package competios

import "time"

type lockLineupsCommandPayload struct {
	ContestID ContestID        `json:"contestID"`
	Lineups   []LineupSnapshot `json:"lineups"`
}

func (c *Competition) requestScheduling(
	commandID string,
	intent SchedulingIntent,
	requestID string,
	now time.Time,
) (SchedulingOutcome, error) {
	outcome, completed, err := c.reserveScheduling(commandID, intent, now)
	if err != nil || completed {
		return outcome, err
	}
	return c.bindScheduling(commandID, intent, requestID, now)
}

func (c *Competition) reserveScheduling(
	commandID string,
	intent SchedulingIntent,
	now time.Time,
) (SchedulingOutcome, bool, error) {
	const action = "request-scheduling"
	hash, processed, err := c.checkReservedCommand(commandID, action, intent)
	if err != nil {
		return SchedulingOutcome{}, false, err
	}
	if processed != nil {
		outcome, err := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, true, err
	}
	if err := c.checkPendingCommand(commandID, action, hash, intent.ContestID); err != nil {
		return SchedulingOutcome{}, false, err
	}
	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive {
		return SchedulingOutcome{}, false, ErrCompetitionNotLocked
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if contest == nil {
		return SchedulingOutcome{}, false, ErrContestNotFound
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return SchedulingOutcome{}, false, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusNotRequested {
		return SchedulingOutcome{}, false, ErrContestAlreadyScheduled
	}
	if intent.WindowStartsAt.IsZero() ||
		!intent.WindowEndsAt.After(intent.WindowStartsAt) ||
		intent.DeadlineAt.Before(intent.WindowStartsAt) ||
		intent.DeadlineAt.After(intent.WindowEndsAt) {
		return SchedulingOutcome{}, false, ErrInvalidSchedule
	}
	if pending := contest.PendingScheduling; pending != nil {
		if pending.CommandID != commandID || pending.PayloadHash != hash {
			return SchedulingOutcome{}, false, ErrCommandConflict
		}
		return SchedulingOutcome{}, false, nil
	}
	contest.Revision++
	c.Version++
	contest.PendingScheduling = &PendingSchedulingRequest{
		CommandID:                commandID,
		PayloadHash:              hash,
		Intent:                   intent,
		ReservedAggregateVersion: c.Version,
		RequestedAt:              now,
	}
	return SchedulingOutcome{}, false, nil
}

func (c *Competition) reserveSchedulingAtVersion(
	commandID string,
	intent SchedulingIntent,
	expectedVersion int64,
	now time.Time,
) (SchedulingOutcome, bool, error) {
	const action = "request-scheduling"
	hash, processed, err := c.checkReservedCommand(commandID, action, intent)
	if err != nil {
		return SchedulingOutcome{}, false, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, true, replayErr
	}
	if err := c.checkPendingCommand(commandID, action, hash, intent.ContestID); err != nil {
		return SchedulingOutcome{}, false, err
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if contest != nil && contest.PendingScheduling != nil &&
		contest.PendingScheduling.CommandID == commandID &&
		contest.PendingScheduling.PayloadHash == hash {
		if contest.PendingScheduling.ReservedAggregateVersion != expectedVersion+1 ||
			c.Version != contest.PendingScheduling.ReservedAggregateVersion {
			return SchedulingOutcome{}, false, ErrCompetitionStaleVersion
		}
		return SchedulingOutcome{}, false, nil
	}
	if expectedVersion < 1 || c.Version != expectedVersion {
		return SchedulingOutcome{}, false, ErrCompetitionStaleVersion
	}
	return c.reserveScheduling(commandID, intent, now)
}

func (c *Competition) bindScheduling(
	commandID string,
	intent SchedulingIntent,
	requestID string,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "request-scheduling"
	hash, processed, err := c.checkReservedCommand(commandID, action, intent)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if err := c.checkPendingCommand(commandID, action, hash, intent.ContestID); err != nil {
		return SchedulingOutcome{}, err
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return SchedulingOutcome{}, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusNotRequested {
		return SchedulingOutcome{}, ErrContestAlreadyScheduled
	}
	pending := contest.PendingScheduling
	if requestID == "" ||
		pending == nil ||
		pending.CommandID != commandID ||
		pending.PayloadHash != hash {
		return SchedulingOutcome{}, ErrCommandConflict
	}
	contest.Scheduling = SchedulingDetails{
		RequestID:      requestID,
		Status:         SchedulingStatusNegotiating,
		WindowStartsAt: intent.WindowStartsAt,
		WindowEndsAt:   intent.WindowEndsAt,
		DeadlineAt:     intent.DeadlineAt,
	}
	contest.PendingScheduling = nil
	contest.Revision++
	outcome := SchedulingOutcome{
		ContestID: intent.ContestID,
		Status:    SchedulingStatusNegotiating,
	}
	if err := c.recordReservedCommand(
		commandID,
		action,
		hash,
		outcome,
		pending.ReservedAggregateVersion,
		now,
	); err != nil {
		return SchedulingOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) bindSchedulingAtVersion(
	commandID string,
	intent SchedulingIntent,
	expectedVersion int64,
	requestID string,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "request-scheduling"
	hash, processed, err := c.checkReservedCommand(commandID, action, intent)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if contest == nil || contest.PendingScheduling == nil ||
		contest.PendingScheduling.CommandID != commandID ||
		contest.PendingScheduling.PayloadHash != hash ||
		contest.PendingScheduling.ReservedAggregateVersion != expectedVersion+1 ||
		c.Version != contest.PendingScheduling.ReservedAggregateVersion {
		return SchedulingOutcome{}, ErrCompetitionStaleVersion
	}
	return c.bindScheduling(commandID, intent, requestID, now)
}

func (c *Competition) confirmSchedule(
	commandID string,
	contestID ContestID,
	startsAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "confirm-schedule"
	payload := struct {
		ContestID ContestID `json:"contestID"`
		StartsAt  time.Time `json:"startsAt"`
	}{ContestID: contestID, StartsAt: startsAt}
	hash, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	contest := findContestInStages(c.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if contest.Scheduling.Status != SchedulingStatusNegotiating {
		return SchedulingOutcome{}, ErrScheduleNotNegotiating
	}
	if contest.Status != ContestStatusReady ||
		c.hasPostLockWithdrawalForContest(contest.ID) {
		return SchedulingOutcome{}, ErrContestNotReady
	}
	if !now.Before(contest.Scheduling.DeadlineAt) {
		return SchedulingOutcome{}, ErrInvalidSchedule
	}
	if startsAt.Before(contest.Scheduling.WindowStartsAt) ||
		startsAt.After(contest.Scheduling.WindowEndsAt) {
		return SchedulingOutcome{}, ErrInvalidSchedule
	}
	contest.Scheduling.Status = SchedulingStatusConfirmed
	contest.Scheduling.ConfirmedStartAt = startsAt
	contest.Revision++
	outcome := SchedulingOutcome{
		ContestID: contestID,
		Status:    SchedulingStatusConfirmed,
	}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return SchedulingOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) confirmScheduleAtVersion(
	commandID string,
	contestID ContestID,
	startsAt time.Time,
	expectedVersion int64,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "confirm-schedule"
	payload := struct {
		ContestID ContestID `json:"contestID"`
		StartsAt  time.Time `json:"startsAt"`
	}{ContestID: contestID, StartsAt: startsAt}
	_, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if expectedVersion < 1 || c.Version != expectedVersion {
		return SchedulingOutcome{}, ErrCompetitionStaleVersion
	}
	return c.confirmSchedule(commandID, contestID, startsAt, now)
}

func (c *Competition) markSchedulingDeadlineMissed(
	commandID string,
	contestID ContestID,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "mark-scheduling-deadline-missed"
	hash, processed, err := c.checkCommand(commandID, action, contestID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	contest := findContestInStages(c.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if contest.Scheduling.Status != SchedulingStatusNegotiating {
		return SchedulingOutcome{}, ErrScheduleNotNegotiating
	}
	if now.Before(contest.Scheduling.DeadlineAt) {
		return SchedulingOutcome{}, ErrInvalidSchedule
	}
	contest.Scheduling.Status = SchedulingStatusAwaitingAdjudication
	contest.Status = ContestStatusAwaitingAdjudication
	contest.Revision++
	outcome := SchedulingOutcome{
		ContestID: contestID,
		Status:    SchedulingStatusAwaitingAdjudication,
	}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return SchedulingOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) lockLineups(
	commandID string,
	contestID ContestID,
	lineups []LineupSnapshot,
	now time.Time,
) (LockLineupsOutcome, error) {
	const action = "lock-lineups"
	payload := lockLineupsCommandPayload{ContestID: contestID, Lineups: lineups}
	hash, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return LockLineupsOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LockLineupsOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	contest := findContestInStages(c.Stages, contestID)
	if contest == nil {
		return LockLineupsOutcome{}, ErrContestNotFound
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return LockLineupsOutcome{}, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusConfirmed {
		return LockLineupsOutcome{}, ErrScheduleNotConfirmed
	}
	if len(contest.Lineups) != 0 {
		return LockLineupsOutcome{}, ErrLineupsAlreadyLocked
	}
	normalized, err := c.validateAndCloneLineups(contest, lineups, now)
	if err != nil {
		return LockLineupsOutcome{}, err
	}
	contest.Lineups = normalized
	contest.Revision++
	outcome := LockLineupsOutcome{ContestID: contestID}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return LockLineupsOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) markExecutionStarted(contest *Contest, startedAt time.Time) {
	contest.Status = ContestStatusStarted
	contest.StartedAt = startedAt
	contest.Revision++
	if c.Status == CompetitionStatusLocked {
		c.Status = CompetitionStatusActive
	}
}

func (c *Competition) validateAndCloneLineups(
	contest *Contest,
	lineups []LineupSnapshot,
	now time.Time,
) ([]LineupSnapshot, error) {
	if len(lineups) != len(contest.Slots) {
		return nil, ErrInvalidLineup
	}
	byEntry := make(map[EntryID]LineupSnapshot, len(lineups))
	for _, lineup := range lineups {
		if lineup.EntryID == "" || len(lineup.Members) == 0 {
			return nil, ErrInvalidLineup
		}
		if _, duplicate := byEntry[lineup.EntryID]; duplicate {
			return nil, ErrInvalidLineup
		}
		byEntry[lineup.EntryID] = lineup
	}
	normalized := make([]LineupSnapshot, len(contest.Slots))
	for slotIndex, slot := range contest.Slots {
		lineup, exists := byEntry[slot.EntryID]
		if !exists {
			return nil, ErrInvalidLineup
		}
		entry := c.findEntry(slot.EntryID)
		if entry == nil || !lineupMembersAreEligible(*entry, lineup.Members) {
			return nil, ErrInvalidLineup
		}
		lineup.Members = append([]RosterMember(nil), lineup.Members...)
		lineup.LockedAt = now
		normalized[slotIndex] = lineup
	}
	return normalized, nil
}

func (c *Competition) findEntry(entryID EntryID) *Entry {
	for i := range c.Entries {
		if c.Entries[i].ID == entryID {
			return &c.Entries[i]
		}
	}
	return nil
}

func lineupMembersAreEligible(entry Entry, members []RosterMember) bool {
	eligible := make(map[string]struct{})
	if entry.Kind == ParticipantKindPerson {
		eligible[string(entry.ParticipantID)] = struct{}{}
	} else {
		for _, member := range entry.Roster {
			eligible[member.UserID] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(members))
	for _, member := range members {
		if member.UserID == "" {
			return false
		}
		if _, exists := eligible[member.UserID]; !exists {
			return false
		}
		if _, duplicate := seen[member.UserID]; duplicate {
			return false
		}
		seen[member.UserID] = struct{}{}
	}
	return true
}

// HasStartedContest reports whether play has begun anywhere in the Competition,
// which closes the corrections that rewrite who may play.
func (c *Competition) HasStartedContest() bool {
	if c == nil {
		return false
	}
	for _, stage := range c.Stages {
		for _, contest := range stage.Contests {
			if !contest.StartedAt.IsZero() || contest.Status == ContestStatusStarted {
				return true
			}
		}
	}
	return false
}
