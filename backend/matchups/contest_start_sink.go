package matchups

import (
	"context"
	"errors"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

// ContestStartSinkAdapter exposes the MatchUps application service through the
// persistence-neutral game integration contract. Authorizer is deliberately a
// separate configured port: matching fields in a caller-provided payload never
// proves that its game service is trusted.
type ContestStartSinkAdapter struct {
	Service    *Service
	Authorizer ContestStartAuthorizer
}

var _ matchupscontract.ContestStartSink = ContestStartSinkAdapter{}

func (a ContestStartSinkAdapter) SubmitContestStart(
	ctx context.Context,
	commandID string,
	start matchupscontract.ContestStart,
) (matchupscontract.ContestStartAcknowledgement, error) {
	if a.Service == nil ||
		a.Authorizer == nil ||
		commandID == "" ||
		start.ID == "" ||
		start.CompetitionID == "" ||
		start.ContestID == "" ||
		start.GameAdapterID == "" ||
		start.GameInstanceID == "" ||
		start.StartedAt.IsZero() {
		return matchupscontract.ContestStartAcknowledgement{}, ErrInvalidCommand
	}
	competition, err := a.Service.GetCompetition(ctx, CompetitionID(start.CompetitionID))
	if err != nil {
		return matchupscontract.ContestStartAcknowledgement{}, err
	}
	contest := findContestInStages(competition.Stages, ContestID(start.ContestID))
	if contest == nil {
		return matchupscontract.ContestStartAcknowledgement{}, ErrContestNotFound
	}
	// Authorize before service invocation, including a replay. The service then
	// revalidates the binding and time inside its repository transaction.
	if err := a.Authorizer.AuthorizeContestStart(ctx, *competition, *contest, start); err != nil {
		return matchupscontract.ContestStartAcknowledgement{}, err
	}
	outcome, err := a.Service.acknowledgeContestStart(ctx, commandID, start)
	if errors.Is(err, ErrCommandConflict) {
		return matchupscontract.ContestStartAcknowledgement{}, matchupscontract.ErrCommandConflict
	}
	if err != nil {
		return matchupscontract.ContestStartAcknowledgement{}, err
	}
	status := matchupscontract.ContestStartAcknowledgementAccepted
	if outcome.Replayed {
		status = matchupscontract.ContestStartAcknowledgementReplayed
	}
	return matchupscontract.ContestStartAcknowledgement{Status: status}, nil
}
