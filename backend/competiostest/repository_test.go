package competiostest

import (
	"context"
	"sync"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

type unsafeRepository struct {
	competition *competios.Competition
	mu          sync.Mutex
}

func (r *unsafeRepository) Create(_ context.Context, competition *competios.Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competition = competition
	return nil
}

func (r *unsafeRepository) Get(
	_ context.Context,
	_ competios.CompetitionID,
) (*competios.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.competition, nil
}

func (r *unsafeRepository) Update(
	_ context.Context,
	_ competios.CompetitionID,
	update func(*competios.Competition) error,
) (*competios.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if update == nil {
		return nil, competios.ErrInvalidCommand
	}
	return r.competition, update(r.competition)
}

func TestRepositoryConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckRepository(func() competios.Repository {
		return &unsafeRepository{}
	})
	if len(violations) < 3 {
		t.Fatalf("unsafe repository produced %d violations, want at least 3: %v", len(violations), violations)
	}
}

func TestRepositoryConformanceAcceptsMemoryImplementation(t *testing.T) {
	violations := CheckRepository(func() competios.Repository { return memoryrepo.New() })
	if len(violations) != 0 {
		t.Fatalf("memory repository violations = %v", violations)
	}
}
