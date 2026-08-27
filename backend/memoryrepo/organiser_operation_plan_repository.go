package memoryrepo

import (
	"context"
	"sync"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type OrganiserOperationPlanRepository struct {
	mu    sync.RWMutex
	plans map[organiserOperationPlanKey]*competios.OrganiserOperationPlan
}

type organiserOperationPlanKey struct {
	spaceID   competios.SpaceID
	editionID string
}

func NewOrganiserOperationPlanRepository() *OrganiserOperationPlanRepository {
	return &OrganiserOperationPlanRepository{plans: make(map[organiserOperationPlanKey]*competios.OrganiserOperationPlan)}
}

var _ competios.OrganiserOperationPlanRepository = (*OrganiserOperationPlanRepository)(nil)

func (r *OrganiserOperationPlanRepository) CreateOrganiserOperationPlan(_ context.Context, value *competios.OrganiserOperationPlan) error {
	clone, err := competios.CloneOrganiserOperationPlan(value)
	if err != nil {
		return err
	}
	key := organiserOperationPlanKey{spaceID: clone.SeriesSpaceID, editionID: clone.EditionID}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plans == nil {
		r.plans = make(map[organiserOperationPlanKey]*competios.OrganiserOperationPlan)
	}
	if _, exists := r.plans[key]; exists {
		return competios.ErrCommandConflict
	}
	r.plans[key] = clone
	return nil
}

func (r *OrganiserOperationPlanRepository) GetOrganiserOperationPlan(_ context.Context, spaceID competios.SpaceID, editionID string) (*competios.OrganiserOperationPlan, error) {
	if r == nil || spaceID == "" || editionID == "" {
		return nil, competios.ErrInvalidCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value := r.plans[organiserOperationPlanKey{spaceID: spaceID, editionID: editionID}]
	if value == nil {
		return nil, contract4competios.ErrNotFound
	}
	return competios.CloneOrganiserOperationPlan(value)
}

func (r *OrganiserOperationPlanRepository) UpdateOrganiserOperationPlan(_ context.Context, spaceID competios.SpaceID, editionID string, update func(*competios.OrganiserOperationPlan) error) (*competios.OrganiserOperationPlan, error) {
	if r == nil || spaceID == "" || editionID == "" || update == nil {
		return nil, competios.ErrInvalidCommand
	}
	key := organiserOperationPlanKey{spaceID: spaceID, editionID: editionID}
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.plans[key]
	if current == nil {
		return nil, contract4competios.ErrNotFound
	}
	candidate, err := competios.CloneOrganiserOperationPlan(current)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	if candidate.SeriesSpaceID != spaceID || candidate.EditionID != editionID || candidate.Version != current.Version+1 || candidate.Validate() != nil {
		return nil, competios.ErrInvalidCommand
	}
	committed, err := competios.CloneOrganiserOperationPlan(candidate)
	if err != nil {
		return nil, err
	}
	r.plans[key] = committed
	return competios.CloneOrganiserOperationPlan(committed)
}
