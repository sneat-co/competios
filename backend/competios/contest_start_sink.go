package competios

import (
	"context"
	"errors"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

// ContestStartSinkAdapter exposes the Competios application service through the
// persistence-neutral game integration contract. Authorizer is deliberately a
// separate configured port: matching fields in a caller-provided payload never
// proves that its game service is trusted.
type ContestStartSinkAdapter struct {
	Service    *Service
	Authorizer ContestStartAuthorizer
}

var _ contract4competios.ContestStartSink = ContestStartSinkAdapter{}

func (a ContestStartSinkAdapter) SubmitContestStart(
	ctx context.Context,
	commandID string,
	start contract4competios.ContestStart,
) (contract4competios.ContestStartAcknowledgement, error) {
	if a.Service == nil ||
		a.Authorizer == nil ||
		commandID == "" ||
		start.ID == "" ||
		start.CompetitionID == "" ||
		start.ContestID == "" ||
		start.GameAdapterID == "" ||
		start.GameInstanceID == "" ||
		start.StartedAt.IsZero() {
		return contract4competios.ContestStartAcknowledgement{}, ErrInvalidCommand
	}
	competition, err := a.Service.GetCompetition(ctx, CompetitionID(start.CompetitionID))
	if err != nil {
		return contract4competios.ContestStartAcknowledgement{}, err
	}
	contest := findContestInStages(competition.Stages, ContestID(start.ContestID))
	if contest == nil {
		return contract4competios.ContestStartAcknowledgement{}, ErrContestNotFound
	}
	// Authorize before service invocation, including a replay. The service then
	// revalidates the binding and time inside its repository transaction.
	if err := a.Authorizer.AuthorizeContestStart(ctx, *competition, *contest, start); err != nil {
		return contract4competios.ContestStartAcknowledgement{}, err
	}
	outcome, err := a.Service.acknowledgeContestStart(ctx, commandID, start)
	if errors.Is(err, ErrCommandConflict) {
		return contract4competios.ContestStartAcknowledgement{}, contract4competios.ErrCommandConflict
	}
	if err != nil {
		return contract4competios.ContestStartAcknowledgement{}, err
	}
	status := contract4competios.ContestStartAcknowledgementAccepted
	if outcome.Replayed {
		status = contract4competios.ContestStartAcknowledgementReplayed
	}
	return contract4competios.ContestStartAcknowledgement{Status: status}, nil
}
