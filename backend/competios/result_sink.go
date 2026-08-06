package competios

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/competioscontract"
)

// ResultSinkAdapter exposes the Competios application service through the
// persistence-neutral game integration contract. Games submit their immutable
// ordered result; this adapter performs only type translation and error mapping.
type ResultSinkAdapter struct {
	Service *Service
}

var _ competioscontract.ResultSink = ResultSinkAdapter{}

func (a ResultSinkAdapter) SubmitResult(
	ctx context.Context,
	commandID string,
	result competioscontract.OrderedResult,
) (competioscontract.ResultAcknowledgement, error) {
	if a.Service == nil ||
		commandID == "" ||
		result.CompetitionID == "" ||
		result.CompletedAt.IsZero() {
		return competioscontract.ResultAcknowledgement{}, ErrInvalidCommand
	}
	internal := OrderedResult{
		ID:                 ResultID(result.ID),
		ContestID:          ContestID(result.ContestID),
		RulesetVersion:     result.RulesetVersion,
		GameAdapterID:      result.GameAdapterID,
		GameInstanceID:     result.GameInstanceID,
		SupersedesResultID: ResultID(result.SupersedesResultID),
		Placements:         make([]Placement, len(result.Placements)),
		// Completion time is part of the immutable game result, so it is also
		// the deterministic submitted-at value on every delivery retry.
		SubmittedAt: result.CompletedAt,
	}
	for i, placement := range result.Placements {
		internal.Placements[i] = Placement{
			EntryID: EntryID(placement.EntryID),
			Rank:    placement.Rank,
			Status:  PlacementStatus(placement.Status),
		}
	}
	outcome, err := a.Service.SubmitResult(
		ctx,
		CompetitionID(result.CompetitionID),
		commandID,
		internal,
		result.CompletedAt,
	)
	if errors.Is(err, ErrCommandConflict) {
		return competioscontract.ResultAcknowledgement{}, competioscontract.ErrCommandConflict
	}
	if err != nil {
		return competioscontract.ResultAcknowledgement{}, err
	}
	status := competioscontract.ResultAcknowledgementAccepted
	if outcome.Replayed {
		status = competioscontract.ResultAcknowledgementReplayed
	}
	return competioscontract.ResultAcknowledgement{Status: status}, nil
}
