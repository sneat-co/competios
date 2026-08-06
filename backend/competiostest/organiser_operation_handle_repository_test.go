package competiostest

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
)

// generationBlindOrganiserRepository is deliberately unsafe: it lets a stale
// worker complete by silently replacing the supplied lease generation.
type generationBlindOrganiserRepository struct {
	*api4competiosapp.MemoryOrganiserOperationHandleRepository
}

func (r generationBlindOrganiserRepository) CompleteOrganiserOperation(ctx context.Context, hash, commandDigest string, _ int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	current, err := r.GetOrganiserOperation(ctx, hash)
	if err != nil {
		return err
	}
	return r.MemoryOrganiserOperationHandleRepository.CompleteOrganiserOperation(ctx, hash, commandDigest, current.RedemptionGeneration, outcome, observed)
}

func TestOrganiserOperationHandleRepositoryConformanceRejectsGenerationBlindFake(t *testing.T) {
	violations := CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
		return generationBlindOrganiserRepository{MemoryOrganiserOperationHandleRepository: new(api4competiosapp.MemoryOrganiserOperationHandleRepository)}
	})
	if len(violations) == 0 {
		t.Fatal("generation-blind repository unexpectedly passed conformance")
	}
}
