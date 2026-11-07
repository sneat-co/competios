package dal4competios

import (
	"testing"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestOrganiserOperationPlanRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
		return NewOrganiserOperationPlanRepository(dalgo2memory.New(dalgo2memory.FirestoreProfile()))
	}) {
		t.Error(violation)
	}
}
