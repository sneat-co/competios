package dal4competios

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestEventRegistrationRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
		return New(sneatcoretesting.NewInMemoryTestDB())
	}) {
		t.Error(violation)
	}
}

// The persisted store must fail the same defect fakes the in-memory maps fail.
// Otherwise a green conformance run would only prove the DAL adapter answers
// loosely, which is exactly where a duplicate Entry would come from.
func TestEventRegistrationConformanceRejectsDefectiveStores(t *testing.T) {
	t.Parallel()
	for _, defect := range []competiostest.RegistrationRepositoryDefect{
		competiostest.RegistrationDefectMergesChangedSelection,
		competiostest.RegistrationDefectWalksSucceededChildBack,
		competiostest.RegistrationDefectUnpaysAttempt,
		competiostest.RegistrationDefectReopensDeliveredInvitation,
		competiostest.RegistrationDefectStoresUnsafeProjection,
	} {
		if violations := competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
			return competiostest.WithRegistrationRepositoryDefect(New(sneatcoretesting.NewInMemoryTestDB()), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
