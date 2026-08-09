package competios

import (
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

type SideAssignmentInput struct {
	EntryID EntryID
	Side    string
}

type launchCommandPayload struct {
	AdapterID string                           `json:"adapterID"`
	Request   contract4competios.LaunchRequest `json:"request"`
}

func (c *Competition) reserveGameLaunch(
	commandID, adapterID string,
	request contract4competios.LaunchRequest,
	now time.Time,
) (LaunchContestOutcome, bool, error) {
	const action = "launch-contest"
	payload := launchCommandPayload{AdapterID: adapterID, Request: request}
	hash, processed, err := c.checkReservedCommand(commandID, action, payload)
	if err != nil {
		return LaunchContestOutcome{}, false, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LaunchContestOutcome](processed)
		outcome.Replayed = true
		return outcome, true, err
	}
	if err := c.checkPendingCommand(
		commandID,
		action,
		hash,
		ContestID(request.ContestID),
	); err != nil {
		return LaunchContestOutcome{}, false, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if contest == nil {
		return LaunchContestOutcome{}, false, ErrContestNotFound
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return LaunchContestOutcome{}, false, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusConfirmed {
		return LaunchContestOutcome{}, false, ErrScheduleNotConfirmed
	}
	if len(contest.Lineups) != len(contest.Slots) {
		return LaunchContestOutcome{}, false, ErrInvalidLineup
	}
	if err := validateLaunchRequest(c, contest, commandID, adapterID, request); err != nil {
		return LaunchContestOutcome{}, false, err
	}
	if contest.GameBinding != nil {
		return LaunchContestOutcome{}, false, ErrCommandConflict
	}
	if pending := contest.PendingGameLaunch; pending != nil {
		if pending.CommandID != commandID ||
			pending.AdapterID != adapterID ||
			pending.PayloadHash != hash {
			return LaunchContestOutcome{}, false, ErrCommandConflict
		}
		return LaunchContestOutcome{}, false, nil
	}
	contest.Revision++
	c.Version++
	contest.PendingGameLaunch = &PendingGameLaunch{
		CommandID:                commandID,
		AdapterID:                adapterID,
		PayloadHash:              hash,
		Request:                  cloneLaunchRequest(request),
		ReservedAggregateVersion: c.Version,
		RequestedAt:              now,
	}
	return LaunchContestOutcome{}, false, nil
}

func (c *Competition) reserveGameLaunchAtVersion(commandID, adapterID string, request contract4competios.LaunchRequest, expectedVersion int64, now time.Time) (LaunchContestOutcome, bool, error) {
	const action = "launch-contest"
	payload := launchCommandPayload{AdapterID: adapterID, Request: request}
	hash, processed, err := c.checkReservedCommand(commandID, action, payload)
	if err != nil {
		return LaunchContestOutcome{}, false, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LaunchContestOutcome](processed)
		outcome.Replayed = true
		return outcome, true, err
	}
	if err := c.checkPendingCommand(commandID, action, hash, ContestID(request.ContestID)); err != nil {
		return LaunchContestOutcome{}, false, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if contest != nil && contest.PendingGameLaunch != nil && contest.PendingGameLaunch.CommandID == commandID && contest.PendingGameLaunch.AdapterID == adapterID && contest.PendingGameLaunch.PayloadHash == hash {
		if contest.PendingGameLaunch.ReservedAggregateVersion != expectedVersion+1 || c.Version != contest.PendingGameLaunch.ReservedAggregateVersion {
			return LaunchContestOutcome{}, false, ErrCompetitionStaleVersion
		}
		return LaunchContestOutcome{}, false, nil
	}
	if c.Version != expectedVersion {
		return LaunchContestOutcome{}, false, ErrCompetitionStaleVersion
	}
	return c.reserveGameLaunch(commandID, adapterID, request, now)
}

func (c *Competition) bindGame(
	commandID, adapterID string,
	request contract4competios.LaunchRequest,
	launch contract4competios.LaunchOutcome,
	now time.Time,
) (LaunchContestOutcome, error) {
	const action = "launch-contest"
	payload := launchCommandPayload{AdapterID: adapterID, Request: request}
	hash, processed, err := c.checkReservedCommand(commandID, action, payload)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LaunchContestOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if err := c.checkPendingCommand(
		commandID,
		action,
		hash,
		ContestID(request.ContestID),
	); err != nil {
		return LaunchContestOutcome{}, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
		return LaunchContestOutcome{}, ErrContestNotReady
	}
	if contest.Scheduling.Status != SchedulingStatusConfirmed {
		return LaunchContestOutcome{}, ErrScheduleNotConfirmed
	}
	if len(contest.Lineups) != len(contest.Slots) {
		return LaunchContestOutcome{}, ErrInvalidLineup
	}
	if contest.GameBinding != nil {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	if err := validateLaunchRequest(c, contest, commandID, adapterID, request); err != nil {
		return LaunchContestOutcome{}, err
	}
	if launch.GameInstanceID == "" {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	if c.gameInstanceAlreadyUsed(contest.ID, adapterID, launch.GameInstanceID) {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	pending := contest.PendingGameLaunch
	if pending == nil ||
		pending.CommandID != commandID ||
		pending.AdapterID != adapterID ||
		pending.PayloadHash != hash {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	assignments := cloneContractAssignments(request.Assignments)
	contest.GameBinding = &GameBinding{
		AdapterID:       adapterID,
		GameInstanceID:  launch.GameInstanceID,
		LaunchCommandID: commandID,
		Assignments:     assignments,
		LaunchedAt:      now,
	}
	contest.PendingGameLaunch = nil
	contest.Revision++
	outcome := LaunchContestOutcome{
		ContestID:      contest.ID,
		AdapterID:      adapterID,
		GameInstanceID: launch.GameInstanceID,
	}
	if err := c.recordReservedCommand(
		commandID,
		action,
		hash,
		outcome,
		pending.ReservedAggregateVersion,
		now,
	); err != nil {
		return LaunchContestOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) bindGameAtVersion(commandID, adapterID string, request contract4competios.LaunchRequest, expectedVersion int64, launch contract4competios.LaunchOutcome, now time.Time) (LaunchContestOutcome, error) {
	const action = "launch-contest"
	payload := launchCommandPayload{AdapterID: adapterID, Request: request}
	hash, processed, err := c.checkReservedCommand(commandID, action, payload)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LaunchContestOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if contest == nil || contest.PendingGameLaunch == nil || contest.PendingGameLaunch.CommandID != commandID || contest.PendingGameLaunch.AdapterID != adapterID || contest.PendingGameLaunch.PayloadHash != hash || contest.PendingGameLaunch.ReservedAggregateVersion != expectedVersion+1 || c.Version != contest.PendingGameLaunch.ReservedAggregateVersion {
		return LaunchContestOutcome{}, ErrCompetitionStaleVersion
	}
	return c.bindGame(commandID, adapterID, request, launch, now)
}

func (c *Competition) gameInstanceAlreadyUsed(
	targetContestID ContestID,
	adapterID, gameInstanceID string,
) bool {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			if contest.ID != targetContestID &&
				contest.GameBinding != nil &&
				contest.GameBinding.AdapterID == adapterID &&
				contest.GameBinding.GameInstanceID == gameInstanceID {
				return true
			}
			for _, result := range contest.Results {
				if result.GameAdapterID == adapterID &&
					result.GameInstanceID == gameInstanceID {
					return true
				}
			}
		}
	}
	return false
}

func validateLaunchRequest(
	competition *Competition,
	contest *Contest,
	commandID, adapterID string,
	request contract4competios.LaunchRequest,
) error {
	if adapterID == "" ||
		request.CommandID != commandID ||
		request.CompetitionID != contract4competios.CompetitionID(competition.ID) ||
		request.ContestID != contract4competios.ContestID(contest.ID) ||
		request.GameID != competition.GameID ||
		request.RulesetVersion != competition.RulesetVersion ||
		!request.StartsAt.Equal(contest.Scheduling.ConfirmedStartAt) ||
		!assignmentsMatchContest(contest, request.Assignments) {
		return ErrInvalidCommand
	}
	return nil
}

func assignmentsMatchContest(
	contest *Contest,
	assignments []contract4competios.SideAssignment,
) bool {
	if len(assignments) != len(contest.Slots) {
		return false
	}
	expectedLineups := make(map[EntryID][]RosterMember, len(contest.Lineups))
	for _, lineup := range contest.Lineups {
		expectedLineups[lineup.EntryID] = lineup.Members
	}
	seenEntries := make(map[EntryID]struct{}, len(assignments))
	seenSides := make(map[string]struct{}, len(assignments))
	for _, assignment := range assignments {
		entryID := EntryID(assignment.EntryID)
		if entryID == "" || assignment.Side == "" {
			return false
		}
		if _, duplicate := seenEntries[entryID]; duplicate {
			return false
		}
		seenEntries[entryID] = struct{}{}
		if _, duplicate := seenSides[assignment.Side]; duplicate {
			return false
		}
		seenSides[assignment.Side] = struct{}{}
		expected, exists := expectedLineups[entryID]
		if !exists || len(expected) != len(assignment.Lineup) {
			return false
		}
		for i := range expected {
			if expected[i].UserID != assignment.Lineup[i].UserID {
				return false
			}
		}
	}
	return len(seenEntries) == len(expectedLineups)
}

func cloneContractAssignments(
	assignments []contract4competios.SideAssignment,
) []contract4competios.SideAssignment {
	cloned := make([]contract4competios.SideAssignment, len(assignments))
	for i, assignment := range assignments {
		assignment.Lineup = append([]contract4competios.LineupMember(nil), assignment.Lineup...)
		cloned[i] = assignment
	}
	return cloned
}

func cloneLaunchRequest(request contract4competios.LaunchRequest) contract4competios.LaunchRequest {
	request.Assignments = cloneContractAssignments(request.Assignments)
	return request
}
