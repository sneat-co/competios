package dal4competios

import (
	"testing"

	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestOrganiserOperationHandleRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
		return NewOrganiserOperationsRepository(sneatcoretesting.NewInMemoryTestDB())
	}) {
		t.Error(violation)
	}
}
