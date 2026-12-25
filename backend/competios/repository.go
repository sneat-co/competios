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
	return cloneJSON(competition)
}

// cloneJSON returns a copy that shares nothing with the original.
func cloneJSON[T any](value *T) (*T, error) {
	encoded, err := json.Marshal(value)
	clone := new(T)
	if err == nil {
		err = json.Unmarshal(encoded, clone)
	}
	if err != nil {
		return nil, err
	}
	return clone, nil
}
