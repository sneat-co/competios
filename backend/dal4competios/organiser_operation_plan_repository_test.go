package dal4competios

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestOrganiserOperationPlanRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
		return NewOrganiserOperationPlanRepository(sneatcoretesting.NewInMemoryTestDB())
	}) {
		t.Error(violation)
	}
}
