package dal4competios

import (
	"testing"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestOrganiserOperationHandleRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
		return NewOrganiserOperationsRepository(dalgo2memory.New(dalgo2memory.FirestoreProfile()))
	}) {
		t.Error(violation)
	}
}
