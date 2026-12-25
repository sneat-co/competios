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

func (c *Competition) reserveScheduling(commandID string, intent SchedulingIntent, now time.Time) (SchedulingOutcome, bool, error) {
	return c.reserveSchedulingAtVersion(commandID, intent, unfenced, now)
}

// reserveSchedulingAtVersion records the intent before the scheduling provider
// is called. The same command may resume its own reservation.
func (c *Competition) reserveSchedulingAtVersion(
	commandID string,
	intent SchedulingIntent,
	expectedVersion int64,
	now time.Time,
) (SchedulingOutcome, bool, error) {
	const action = "request-scheduling"
	hash, outcome, replayed, err := startReservedCommand[SchedulingOutcome](c, commandID, action, intent, intent.ContestID)
	if err != nil || replayed {
		return outcome, replayed, err
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if contest != nil && contest.PendingScheduling != nil && contest.PendingScheduling.CommandID == commandID {
		if !c.allowsReservation(expectedVersion, contest.PendingScheduling.ReservedAggregateVersion) {
			return SchedulingOutcome{}, false, ErrCompetitionStaleVersion
		}
		return SchedulingOutcome{}, false, nil
	}
	if !c.allowsVersion(expectedVersion) {
		return SchedulingOutcome{}, false, ErrCompetitionStaleVersion
	}
	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive {
		return SchedulingOutcome{}, false, ErrCompetitionNotLocked
	}
	if err := schedulableContest(contest); err != nil {
		return SchedulingOutcome{}, false, err
	}
	if intent.WindowStartsAt.IsZero() ||
		!intent.WindowEndsAt.After(intent.WindowStartsAt) ||
		intent.DeadlineAt.Before(intent.WindowStartsAt) ||
		intent.DeadlineAt.After(intent.WindowEndsAt) {
		return SchedulingOutcome{}, false, ErrInvalidSchedule
	}
	if contest.PendingScheduling != nil {
		return SchedulingOutcome{}, false, ErrCommandConflict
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

// schedulableContest refuses a contest whose scheduling cannot begin.
func schedulableContest(contest *Contest) error {
	switch {
	case contest == nil:
		return ErrContestNotFound
	case contest.Status != ContestStatusReady || !contestSlotsResolved(contest):
		return ErrContestNotReady
	case contest.Scheduling.Status != SchedulingStatusNotRequested:
		return ErrContestAlreadyScheduled
	}
	return nil
}

func (c *Competition) bindScheduling(commandID string, intent SchedulingIntent, requestID string, now time.Time) (SchedulingOutcome, error) {
	return c.bindSchedulingAtVersion(commandID, intent, unfenced, requestID, now)
}

// bindSchedulingAtVersion replaces the reservation by the provider's request.
func (c *Competition) bindSchedulingAtVersion(
	commandID string,
	intent SchedulingIntent,
	expectedVersion int64,
	requestID string,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "request-scheduling"
	hash, outcome, replayed, err := startReservedCommand[SchedulingOutcome](c, commandID, action, intent, intent.ContestID)
	if err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(c.Stages, intent.ContestID)
	if err := schedulableContest(contest); err != nil {
		return SchedulingOutcome{}, err
	}
	pending := contest.PendingScheduling
	if requestID == "" || pending == nil || pending.CommandID != commandID {
		return SchedulingOutcome{}, ErrCommandConflict
	}
	if !c.allowsReservation(expectedVersion, pending.ReservedAggregateVersion) {
		return SchedulingOutcome{}, ErrCompetitionStaleVersion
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
	outcome = SchedulingOutcome{ContestID: intent.ContestID, Status: SchedulingStatusNegotiating}
	c.recordReservedCommand(commandID, action, hash, outcome, pending.ReservedAggregateVersion, now)
	return outcome, nil
}

type confirmScheduleCommandPayload struct {
	ContestID ContestID `json:"contestID"`
	StartsAt  time.Time `json:"startsAt"`
}

func (c *Competition) confirmSchedule(commandID string, contestID ContestID, startsAt time.Time, now time.Time) (SchedulingOutcome, error) {
	return c.confirmScheduleAtVersion(commandID, contestID, startsAt, unfenced, now)
}

func (c *Competition) confirmScheduleAtVersion(
	commandID string,
	contestID ContestID,
	startsAt time.Time,
	expectedVersion int64,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "confirm-schedule"
	payload := confirmScheduleCommandPayload{ContestID: contestID, StartsAt: startsAt}
	hash, outcome, replayed, err := startCommandAtVersion[SchedulingOutcome](c, commandID, action, payload, expectedVersion)
	if err != nil || replayed {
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
	outcome = SchedulingOutcome{
		ContestID: contestID,
		Status:    SchedulingStatusConfirmed,
	}
	c.recordCommand(commandID, action, hash, outcome, now)
	return outcome, nil
}

func (c *Competition) markSchedulingDeadlineMissed(
	commandID string,
	contestID ContestID,
	now time.Time,
) (SchedulingOutcome, error) {
	const action = "mark-scheduling-deadline-missed"
	hash, outcome, replayed, err := startCommand[SchedulingOutcome](c, commandID, action, contestID)
	if err != nil || replayed {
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
	outcome = SchedulingOutcome{
		ContestID: contestID,
		Status:    SchedulingStatusAwaitingAdjudication,
	}
	c.recordCommand(commandID, action, hash, outcome, now)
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
	hash, outcome, replayed, err := startCommand[LockLineupsOutcome](c, commandID, action, payload)
	if err != nil || replayed {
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
	outcome = LockLineupsOutcome{ContestID: contestID}
	c.recordCommand(commandID, action, hash, outcome, now)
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
