package competios

import (
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const executionEventAction = "accept-execution-event"

// acceptExecutionEvent applies the one generic lifecycle machine after the
// ingress has authenticated the opaque transport grant. ExecutionEventID and canonical
// payload are both durable: an identical redelivery replays, while changing a
// body behind the same event identity fails closed.
func (c *Competition) acceptExecutionEvent(commandID string, event contract4competios.ExecutionEvent) (EventAcknowledgementOutcome, error) {
	if commandID == "" || commandID != string(event.CommandID) || contract4competios.ValidateExecutionEvent(event) != nil || event.CompetitionID != contract4competios.CompetitionID(c.ID) {
		return EventAcknowledgementOutcome{}, ErrInvalidCommand
	}
	hash, processed, err := c.checkCommand(commandID, executionEventAction, event)
	if err != nil {
		return EventAcknowledgementOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[EventAcknowledgementOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(c.Stages, ContestID(event.ContestID))
	if contest == nil || contest.ExecutionBinding == nil {
		return EventAcknowledgementOutcome{}, ErrContestNotFound
	}
	binding := contest.ExecutionBinding
	if err := contract4competios.ValidateExecutionEventForExecution(event, binding.Request, binding.Receipt); err != nil {
		return EventAcknowledgementOutcome{}, ErrInvalidCommand
	}
	if c.executionEventIDExists(event.ID) {
		return EventAcknowledgementOutcome{}, ErrCommandConflict
	}
	switch event.Kind {
	case contract4competios.LifecycleEventStarted:
		if contest.Status != ContestStatusReady || !contestSlotsResolved(contest) {
			return EventAcknowledgementOutcome{}, ErrContestNotReady
		}
		if binding.Request.Profile.Kind == contract4competios.ExecutionProfileParticipantScheduled && event.OccurredAt.Before(binding.Request.Profile.ParticipantScheduled.StartsAt) {
			return EventAcknowledgementOutcome{}, ErrInvalidSchedule
		}
		c.markExecutionStarted(contest, event.OccurredAt)
	case contract4competios.LifecycleEventCompleted:
		if contest.Status != ContestStatusStarted && contest.Status != ContestStatusAwaitingTiebreak {
			return EventAcknowledgementOutcome{}, ErrContestNotStarted
		}
		result, err := orderedResultFromExecutionEvent(c, contest, event)
		if err != nil {
			return EventAcknowledgementOutcome{}, err
		}
		if _, err = c.applyResult(result, event.OccurredAt); err != nil {
			return EventAcknowledgementOutcome{}, err
		}
	case contract4competios.LifecycleEventFailed, contract4competios.LifecycleEventCancelled:
		if contest.Status != ContestStatusReady && contest.Status != ContestStatusStarted {
			return EventAcknowledgementOutcome{}, ErrContestNotReady
		}
		contest.Status = ContestStatusAwaitingAdjudication
		contest.Revision++
	default:
		return EventAcknowledgementOutcome{}, ErrInvalidCommand
	}
	contest.ExecutionEvents = append(contest.ExecutionEvents, ExecutionEventAttestation{CommandID: commandID, Event: cloneExecutionEvent(event)})
	outcome := EventAcknowledgementOutcome{ContestID: contest.ID}
	if err := c.recordCommand(commandID, executionEventAction, hash, outcome, event.OccurredAt); err != nil {
		return EventAcknowledgementOutcome{}, err
	}
	return outcome, nil
}

func orderedResultFromExecutionEvent(c *Competition, contest *Contest, event contract4competios.ExecutionEvent) (OrderedResult, error) {
	if event.Result == nil {
		return OrderedResult{}, ErrInvalidResult
	}
	placements := make([]Placement, len(event.Result.Placements))
	for index, placement := range event.Result.Placements {
		placements[index] = Placement{EntryID: EntryID(placement.EntryID), Rank: int(placement.Rank), Status: PlacementStatus(placement.Status)}
	}
	return OrderedResult{
		ID:                 ResultID(event.ID),
		ContestID:          contest.ID,
		RulesetVersion:     c.RulesetVersion,
		ExecutionRequestID: event.RequestID,
		ProviderID:         event.ProviderID,
		AdapterID:          event.AdapterID,
		ProviderInstanceID: event.ProviderInstanceID,
		ExecutionCommandID: event.CommandID,
		ExecutionEventID:   event.ID,
		Evidence:           cloneCompletionEvidence(event.Result.Evidence),
		Placements:         placements,
		SubmittedAt:        event.OccurredAt,
	}, nil
}

func (c *Competition) executionEventIDExists(id contract4competios.ExecutionEventID) bool {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			for _, attestation := range c.Stages[stageIndex].Contests[contestIndex].ExecutionEvents {
				if attestation.Event.ID == id {
					return true
				}
			}
		}
	}
	return false
}

func cloneExecutionEvent(event contract4competios.ExecutionEvent) contract4competios.ExecutionEvent {
	payload := event.Payload()
	if payload.Result != nil {
		result := *payload.Result
		result.Placements = append([]contract4competios.Placement(nil), result.Placements...)
		result.Evidence = cloneCompletionEvidence(result.Evidence)
		payload.Result = &result
	}
	if payload.Failure != nil {
		failure := *payload.Failure
		if failure.Evidence != nil {
			evidence := *failure.Evidence
			if evidence.Replay != nil {
				replay := *evidence.Replay
				evidence.Replay = &replay
			}
			failure.Evidence = &evidence
		}
		payload.Failure = &failure
	}
	clone, err := contract4competios.NewExecutionEvent(payload)
	if err != nil {
		panic("valid execution event clone")
	}
	return clone
}

func cloneCompletionEvidence(evidence contract4competios.CompletionEvidence) contract4competios.CompletionEvidence {
	if evidence.ProviderExecuted != nil {
		provider := *evidence.ProviderExecuted
		provider.ParticipantArtifactDigests = append([]contract4competios.ArtifactDigest(nil), provider.ParticipantArtifactDigests...)
		evidence.ProviderExecuted = &provider
	}
	if evidence.ParticipantScheduled != nil {
		scheduled := *evidence.ParticipantScheduled
		evidence.ParticipantScheduled = &scheduled
	}
	return evidence
}
