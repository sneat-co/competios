package competios

import (
	"context"
	"errors"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

// ResultSinkAdapter exposes the Competios application service through the
// persistence-neutral game integration contract. Games submit their immutable
// ordered result; this adapter performs only type translation and error mapping.
type ResultSinkAdapter struct {
	Service *Service
}

var _ contract4competios.ResultSink = ResultSinkAdapter{}

func (a ResultSinkAdapter) SubmitResult(
	ctx context.Context,
	commandID string,
	result contract4competios.OrderedResult,
) (contract4competios.ResultAcknowledgement, error) {
	if a.Service == nil ||
		commandID == "" ||
		result.CompetitionID == "" ||
		result.CompletedAt.IsZero() {
		return contract4competios.ResultAcknowledgement{}, ErrInvalidCommand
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
		return contract4competios.ResultAcknowledgement{}, contract4competios.ErrCommandConflict
	}
	if err != nil {
		return contract4competios.ResultAcknowledgement{}, err
	}
	status := contract4competios.ResultAcknowledgementAccepted
	if outcome.Replayed {
		status = contract4competios.ResultAcknowledgementReplayed
	}
	return contract4competios.ResultAcknowledgement{Status: status}, nil
}
