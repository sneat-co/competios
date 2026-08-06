package competiostest_test

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

func TestMemoryOrganiserOperationPlanRepositorySatisfiesConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
		return memoryrepo.NewOrganiserOperationPlanRepository()
	}) {
		t.Error(violation)
	}
}
