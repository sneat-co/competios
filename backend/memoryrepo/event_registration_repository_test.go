package memoryrepo

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestEventRegistrationRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
		return New()
	}) {
		t.Error(violation)
	}
}

// TestEventRegistrationConformanceRejectsDefectiveStores proves the suite has
// teeth. Each defect is a duplicate-Entry or leaked-authority failure mode, so
// a suite that accepts one would be certifying the exact bug it exists to
// prevent.
func TestEventRegistrationConformanceRejectsDefectiveStores(t *testing.T) {
	for _, defect := range []competiostest.RegistrationRepositoryDefect{
		competiostest.RegistrationDefectMergesChangedSelection,
		competiostest.RegistrationDefectWalksSucceededChildBack,
		competiostest.RegistrationDefectUnpaysAttempt,
		competiostest.RegistrationDefectReopensDeliveredInvitation,
		competiostest.RegistrationDefectStoresUnsafeProjection,
	} {
		if violations := competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
			return competiostest.WithRegistrationRepositoryDefect(New(), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
