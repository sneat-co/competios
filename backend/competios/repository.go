package competios

import (
	"context"
	"encoding/json"
)

type Repository interface {
	Create(ctx context.Context, competition *Competition) error
	Get(ctx context.Context, competitionID CompetitionID) (*Competition, error)
	// Update MUST execute each callback as one serializable transaction for the
	// competition. Concurrent updates may retry the callback, but they must not
	// interleave or lose a committed state transition. A callback error MUST
	// leave stored state unchanged.
	Update(
		ctx context.Context,
		competitionID CompetitionID,
		update func(competition *Competition) error,
	) (*Competition, error)
}

func CloneCompetition(competition *Competition) (*Competition, error) {
	if competition == nil {
		return nil, ErrInvalidCompetition
	}
	encoded, err := json.Marshal(competition)
	if err != nil {
		return nil, err
	}
	var clone Competition
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}
