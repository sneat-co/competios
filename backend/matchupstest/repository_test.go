package matchupstest

import (
	"context"
	"sync"
	"testing"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

type unsafeRepository struct {
	competition *matchups.Competition
	mu          sync.Mutex
}

func (r *unsafeRepository) Create(_ context.Context, competition *matchups.Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competition = competition
	return nil
}

func (r *unsafeRepository) Get(
	_ context.Context,
	_ matchups.CompetitionID,
) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.competition, nil
}

func (r *unsafeRepository) Update(
	_ context.Context,
	_ matchups.CompetitionID,
	update func(*matchups.Competition) error,
) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if update == nil {
		return nil, matchups.ErrInvalidCommand
	}
	return r.competition, update(r.competition)
}

func TestRepositoryConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckRepository(func() matchups.Repository {
		return &unsafeRepository{}
	})
	if len(violations) < 3 {
		t.Fatalf("unsafe repository produced %d violations, want at least 3: %v", len(violations), violations)
	}
}

func TestRepositoryConformanceAcceptsMemoryImplementation(t *testing.T) {
	violations := CheckRepository(func() matchups.Repository { return memoryrepo.New() })
	if len(violations) != 0 {
		t.Fatalf("memory repository violations = %v", violations)
	}
}
