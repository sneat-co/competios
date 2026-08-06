package competios

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/competioscontract"
)

// ContestStartSinkAdapter exposes the Competios application service through the
// persistence-neutral game integration contract. Authorizer is deliberately a
// separate configured port: matching fields in a caller-provided payload never
// proves that its game service is trusted.
type ContestStartSinkAdapter struct {
	Service    *Service
	Authorizer ContestStartAuthorizer
}

var _ competioscontract.ContestStartSink = ContestStartSinkAdapter{}

func (a ContestStartSinkAdapter) SubmitContestStart(
	ctx context.Context,
	commandID string,
	start competioscontract.ContestStart,
) (competioscontract.ContestStartAcknowledgement, error) {
	if a.Service == nil ||
		a.Authorizer == nil ||
		commandID == "" ||
		start.ID == "" ||
		start.CompetitionID == "" ||
		start.ContestID == "" ||
		start.GameAdapterID == "" ||
		start.GameInstanceID == "" ||
		start.StartedAt.IsZero() {
		return competioscontract.ContestStartAcknowledgement{}, ErrInvalidCommand
	}
	competition, err := a.Service.GetCompetition(ctx, CompetitionID(start.CompetitionID))
	if err != nil {
		return competioscontract.ContestStartAcknowledgement{}, err
	}
	contest := findContestInStages(competition.Stages, ContestID(start.ContestID))
	if contest == nil {
		return competioscontract.ContestStartAcknowledgement{}, ErrContestNotFound
	}
	// Authorize before service invocation, including a replay. The service then
	// revalidates the binding and time inside its repository transaction.
	if err := a.Authorizer.AuthorizeContestStart(ctx, *competition, *contest, start); err != nil {
		return competioscontract.ContestStartAcknowledgement{}, err
	}
	outcome, err := a.Service.acknowledgeContestStart(ctx, commandID, start)
	if errors.Is(err, ErrCommandConflict) {
		return competioscontract.ContestStartAcknowledgement{}, competioscontract.ErrCommandConflict
	}
	if err != nil {
		return competioscontract.ContestStartAcknowledgement{}, err
	}
	status := competioscontract.ContestStartAcknowledgementAccepted
	if outcome.Replayed {
		status = competioscontract.ContestStartAcknowledgementReplayed
	}
	return competioscontract.ContestStartAcknowledgement{Status: status}, nil
}
