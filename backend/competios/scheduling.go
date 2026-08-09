package competios

import (
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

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

func (c *Competition) startContest(
	commandID string,
	contestID ContestID,
	now time.Time,
) (StartContestOutcome, error) {
	const action = "start-contest"
	hash, processed, err := c.checkCommand(commandID, action, contestID)
	if err != nil {
		return StartContestOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[StartContestOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	contest := findContestInStages(c.Stages, contestID)
	if contest == nil {
		return StartContestOutcome{}, ErrContestNotFound
	}
	if contest.Status == ContestStatusStarted {
		return StartContestOutcome{}, ErrContestAlreadyStarted
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return StartContestOutcome{}, ErrContestNotReady
	}
	if len(contest.StartAttestations) != 0 {
		return StartContestOutcome{}, ErrInvalidCommand
	}
	if contest.Scheduling.Status != SchedulingStatusConfirmed {
		return StartContestOutcome{}, ErrScheduleNotConfirmed
	}
	if len(contest.Lineups) != len(contest.Slots) {
		return StartContestOutcome{}, ErrInvalidLineup
	}
	if contest.GameBinding == nil {
		return StartContestOutcome{}, ErrContestNotReady
	}
	if now.Before(contest.Scheduling.ConfirmedStartAt) {
		return StartContestOutcome{}, ErrInvalidSchedule
	}
	c.markContestStarted(contest, now)
	outcome := StartContestOutcome{ContestID: contestID, StartedAt: now}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return StartContestOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) acknowledgeContestStart(
	commandID string,
	start contract4competios.ContestStart,
) (StartContestOutcome, error) {
	const action = "acknowledge-contest-start"
	hash, processed, err := c.checkCommand(commandID, action, start)
	if err != nil {
		return StartContestOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[StartContestOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if start.ID == "" ||
		start.CompetitionID != contract4competios.CompetitionID(c.ID) ||
		start.ContestID == "" ||
		start.GameAdapterID == "" ||
		start.GameInstanceID == "" ||
		start.StartedAt.IsZero() {
		return StartContestOutcome{}, ErrInvalidCommand
	}
	contest := findContestInStages(c.Stages, ContestID(start.ContestID))
	if contest == nil {
		return StartContestOutcome{}, ErrContestNotFound
	}
	if c.contestStartIDExists(start.ID) {
		return StartContestOutcome{}, ErrCommandConflict
	}
	if contest.Status == ContestStatusStarted {
		return StartContestOutcome{}, ErrContestAlreadyStarted
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return StartContestOutcome{}, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusConfirmed {
		return StartContestOutcome{}, ErrScheduleNotConfirmed
	}
	if len(contest.Lineups) != len(contest.Slots) {
		return StartContestOutcome{}, ErrInvalidLineup
	}
	if contest.GameBinding == nil ||
		start.GameAdapterID != contest.GameBinding.AdapterID ||
		start.GameInstanceID != contest.GameBinding.GameInstanceID {
		return StartContestOutcome{}, ErrInvalidCommand
	}
	if start.StartedAt.Before(contest.Scheduling.ConfirmedStartAt) {
		return StartContestOutcome{}, ErrInvalidSchedule
	}
	contest.ContestStartID = start.ID
	contest.StartAttestations = append(
		contest.StartAttestations,
		ContestStartAttestation{CommandID: commandID, Start: start},
	)
	c.markContestStarted(contest, start.StartedAt)
	outcome := StartContestOutcome{ContestID: contest.ID, StartedAt: start.StartedAt}
	if err := c.recordCommand(commandID, action, hash, outcome, start.StartedAt); err != nil {
		return StartContestOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) contestStartIDExists(
	startID contract4competios.ContestStartID,
) bool {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			for _, attestation := range c.Stages[stageIndex].Contests[contestIndex].StartAttestations {
				if attestation.Start.ID == startID {
					return true
				}
			}
		}
	}
	return false
}

func (c *Competition) markContestStarted(contest *Contest, startedAt time.Time) {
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
	if entry.Kind == ParticipantKindIndividual {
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
