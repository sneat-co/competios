package competios

import (
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type executionCommandPayload struct {
	AdapterID contract4competios.AdapterID        `json:"adapterID"`
	Request   contract4competios.ExecutionRequest `json:"request"`
}

func (c *Competition) reserveExecution(commandID string, request contract4competios.ExecutionRequest, now time.Time) (LaunchContestOutcome, bool, error) {
	return c.reserveExecutionAtVersion(commandID, request, unfenced, now)
}

// reserveExecutionAtVersion records the full immutable request before the
// provider is called. A retry therefore has one business command and one
// payload digest, while a conflicting reuse fails closed.
func (c *Competition) reserveExecutionAtVersion(commandID string, request contract4competios.ExecutionRequest, expectedVersion int64, now time.Time) (LaunchContestOutcome, bool, error) {
	const action = "launch-contest"
	payload := executionCommandPayload{AdapterID: request.AdapterID, Request: request}
	hash, outcome, replayed, err := startReservedCommand[LaunchContestOutcome](c, commandID, action, payload, ContestID(request.ContestID))
	if err != nil || replayed {
		return outcome, replayed, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if contest != nil && contest.PendingExecution != nil && contest.PendingExecution.CommandID == commandID {
		if !c.allowsReservation(expectedVersion, contest.PendingExecution.ReservedAggregateVersion) {
			return LaunchContestOutcome{}, false, ErrCompetitionStaleVersion
		}
		return LaunchContestOutcome{}, false, nil
	}
	if !c.allowsVersion(expectedVersion) {
		return LaunchContestOutcome{}, false, ErrCompetitionStaleVersion
	}
	if err := c.launchableContest(contest, commandID, request); err != nil {
		return LaunchContestOutcome{}, false, err
	}
	if contest.PendingExecution != nil {
		return LaunchContestOutcome{}, false, ErrCommandConflict
	}
	contest.Revision++
	c.Version++
	contest.PendingExecution = &PendingExecution{
		CommandID:                commandID,
		AdapterID:                request.AdapterID,
		PayloadHash:              hash,
		Request:                  cloneExecutionRequest(request),
		ReservedAggregateVersion: c.Version,
		RequestedAt:              now,
	}
	return LaunchContestOutcome{}, false, nil
}

// launchableContest refuses a contest that the request cannot launch.
func (c *Competition) launchableContest(contest *Contest, commandID string, request contract4competios.ExecutionRequest) error {
	switch {
	case contest == nil:
		return ErrContestNotFound
	case contest.Status != ContestStatusReady || !contestSlotsResolved(contest):
		return ErrContestNotReady
	}
	if err := validateExecutionRequest(c, contest, commandID, request); err != nil {
		return err
	}
	if contest.ExecutionBinding != nil {
		return ErrCommandConflict
	}
	return nil
}

func (c *Competition) bindExecution(commandID string, request contract4competios.ExecutionRequest, receipt contract4competios.ExecutionReceipt, now time.Time) (LaunchContestOutcome, error) {
	return c.bindExecutionAtVersion(commandID, request, unfenced, receipt, now)
}

// bindExecutionAtVersion replaces the reservation by the provider's receipt.
func (c *Competition) bindExecutionAtVersion(commandID string, request contract4competios.ExecutionRequest, expectedVersion int64, receipt contract4competios.ExecutionReceipt, now time.Time) (LaunchContestOutcome, error) {
	const action = "launch-contest"
	payload := executionCommandPayload{AdapterID: request.AdapterID, Request: request}
	hash, outcome, replayed, err := startReservedCommand[LaunchContestOutcome](c, commandID, action, payload, ContestID(request.ContestID))
	if err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(c.Stages, ContestID(request.ContestID))
	if err := c.launchableContest(contest, commandID, request); err != nil {
		return LaunchContestOutcome{}, err
	}
	if err := contract4competios.ValidateExecutionReceiptForRequest(receipt, request); err != nil {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	pending := contest.PendingExecution
	if pending == nil || pending.CommandID != commandID {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	if !c.allowsReservation(expectedVersion, pending.ReservedAggregateVersion) {
		return LaunchContestOutcome{}, ErrCompetitionStaleVersion
	}
	if c.providerInstanceAlreadyUsed(receipt.ProviderID, receipt.AdapterID, receipt.ProviderInstanceID) {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	contest.ExecutionBinding = &ExecutionBinding{Request: cloneExecutionRequest(request), Receipt: cloneExecutionReceipt(receipt), BoundAt: now}
	contest.PendingExecution = nil
	contest.Revision++
	outcome = LaunchContestOutcome{ContestID: contest.ID, ExecutionRequestID: request.ID, ProviderInstanceID: receipt.ProviderInstanceID}
	c.recordReservedCommand(commandID, action, hash, outcome, pending.ReservedAggregateVersion, now)
	return outcome, nil
}

func validateExecutionRequest(c *Competition, contest *Contest, commandID string, request contract4competios.ExecutionRequest) error {
	if err := contract4competios.ValidateExecutionRequest(request); err != nil || request.CommandID != contract4competios.CommandID(commandID) || request.CompetitionID != contract4competios.CompetitionID(c.ID) || request.ContestID != contract4competios.ContestID(contest.ID) || request.GameID != contract4competios.GameID(c.GameID) || request.RulesetVersion != contract4competios.RulesetVersion(c.RulesetVersion) {
		return ErrInvalidCommand
	}
	switch request.Profile.Kind {
	case contract4competios.ExecutionProfileParticipantScheduled:
		if contest.Scheduling.Status != SchedulingStatusConfirmed || len(contest.Lineups) != len(contest.Slots) || !request.Profile.ParticipantScheduled.StartsAt.Equal(contest.Scheduling.ConfirmedStartAt) || !participantScheduledSlotsMatchContest(contest, request.Profile.ParticipantScheduled.Slots) {
			return ErrInvalidCommand
		}
	case contract4competios.ExecutionProfileProviderExecuted:
		// Provider-executed requests are the one frozen source of participant
		// version/artifact truth. A human lineup would be a competing history.
		if len(contest.Lineups) != 0 || contest.Scheduling.Status != SchedulingStatusNotRequested || !providerSlotsMatchContest(contest, request.Profile.ProviderExecuted.Slots) {
			return ErrInvalidCommand
		}
	default:
		return ErrInvalidCommand
	}
	return nil
}

func participantScheduledSlotsMatchContest(contest *Contest, slots []contract4competios.ParticipantScheduledSlot) bool {
	if len(slots) != len(contest.Lineups) {
		return false
	}
	lineups := make(map[EntryID]LineupSnapshot, len(contest.Lineups))
	for _, lineup := range contest.Lineups {
		lineups[lineup.EntryID] = lineup
	}
	for index, slot := range slots {
		lineup, found := lineups[EntryID(slot.EntryID)]
		if !found || slot.Ordinal != uint16(index) || len(slot.Participants) != len(lineup.Members) {
			return false
		}
		for memberIndex, member := range lineup.Members {
			if contract4competios.ParticipantID(member.UserID) != slot.Participants[memberIndex] {
				return false
			}
		}
	}
	return true
}

func providerSlotsMatchContest(contest *Contest, slots []contract4competios.ExecutionSlot) bool {
	if len(slots) != len(contest.Slots) {
		return false
	}
	for index, slot := range slots {
		if slot.Ordinal != uint16(index) || EntryID(slot.EntryID) != contest.Slots[index].EntryID {
			return false
		}
	}
	return true
}

func (c *Competition) providerInstanceAlreadyUsed(providerID contract4competios.ProviderID, adapterID contract4competios.AdapterID, instanceID contract4competios.ProviderInstanceID) bool {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			for _, binding := range contest.executionBindings() {
				if binding.Receipt.ProviderID == providerID && binding.Receipt.AdapterID == adapterID && binding.Receipt.ProviderInstanceID == instanceID {
					return true
				}
			}
		}
	}
	return false
}

func cloneExecutionRequest(request contract4competios.ExecutionRequest) contract4competios.ExecutionRequest {
	payload := request.Payload()
	payload.RequestedPublicArtifacts = append([]contract4competios.PublicArtifactKind(nil), payload.RequestedPublicArtifacts...)
	if payload.Profile.ProviderExecuted != nil {
		profile := *payload.Profile.ProviderExecuted
		profile.Configuration.Data = append([]byte(nil), profile.Configuration.Data...)
		profile.Slots = append([]contract4competios.ExecutionSlot(nil), profile.Slots...)
		payload.Profile.ProviderExecuted = &profile
	}
	if payload.Profile.ParticipantScheduled != nil {
		profile := *payload.Profile.ParticipantScheduled
		profile.Slots = append([]contract4competios.ParticipantScheduledSlot(nil), profile.Slots...)
		for index := range profile.Slots {
			profile.Slots[index].Participants = append([]contract4competios.ParticipantID(nil), profile.Slots[index].Participants...)
		}
		payload.Profile.ParticipantScheduled = &profile
	}
	// An invalid request has the zero request as its clone, which every
	// validation refuses.
	clone, _ := contract4competios.NewExecutionRequest(payload)
	return clone
}

func cloneExecutionReceipt(receipt contract4competios.ExecutionReceipt) contract4competios.ExecutionReceipt {
	receipt.SafeReferences = append([]contract4competios.SafeReference(nil), receipt.SafeReferences...)
	return receipt
}

func cloneExecutionBinding(binding ExecutionBinding) ExecutionBinding {
	binding.Request = cloneExecutionRequest(binding.Request)
	binding.Receipt = cloneExecutionReceipt(binding.Receipt)
	return binding
}
