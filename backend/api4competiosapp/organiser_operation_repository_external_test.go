package api4competiosapp_test

import (
	"testing"

	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestMemoryOrganiserOperationHandleRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
		return new(api4competiosapp.MemoryOrganiserOperationHandleRepository)
	}) {
		t.Error(violation)
	}
}
