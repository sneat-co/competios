package competiostest

import (
	"context"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

type droppingManagedUpdateRepository struct {
	competios.Repository
}

func (r droppingManagedUpdateRepository) Update(
	ctx context.Context,
	competitionID competios.CompetitionID,
	update func(*competios.Competition) error,
) (*competios.Competition, error) {
	current, err := r.Get(ctx, competitionID)
	if err != nil {
		return nil, err
	}
	candidate, err := competios.CloneCompetition(current)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	// Deliberately violate the repository contract by acknowledging the
	// candidate without committing it.
	return candidate, nil
}

func TestIndividualEnrollmentApplicationConformanceAcceptsMemoryRepository(
	t *testing.T,
) {
	violations := CheckIndividualEnrollmentApplication(
		func() competios.Repository {
			return memoryrepo.New()
		},
	)
	if len(violations) != 0 {
		t.Fatalf("memory repository violations = %v", violations)
	}
}

func TestManagedEnrollmentApplicationConformanceAcceptsMemoryRepository(
	t *testing.T,
) {
	violations := CheckManagedEnrollmentApplication(
		func() competios.Repository {
			return memoryrepo.New()
		},
	)
	if len(violations) != 0 {
		t.Fatalf("managed memory repository violations = %v", violations)
	}
}

func TestManagedEnrollmentApplicationConformanceRejectsDroppedUpdates(
	t *testing.T,
) {
	violations := CheckManagedEnrollmentApplication(
		func() competios.Repository {
			return droppingManagedUpdateRepository{
				Repository: memoryrepo.New(),
			}
		},
	)
	if len(violations) == 0 {
		t.Fatal("broken managed repository unexpectedly passed conformance")
	}
}
