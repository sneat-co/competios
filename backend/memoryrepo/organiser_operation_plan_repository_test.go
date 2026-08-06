package memoryrepo

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestOrganiserOperationPlanRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
		return NewOrganiserOperationPlanRepository()
	}) {
		t.Error(violation)
	}
}
