package dal4competios

import (
	"testing"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestEventRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
		return New(dalgo2memory.New(dalgo2memory.FirestoreProfile()))
	}) {
		t.Error(violation)
	}
}

// The Firestore-backed store must fail the same defect fakes the memory store
// fails, so a passing conformance run cannot be an artefact of the DAL adapter
// answering more loosely than the memory maps.
func TestEventRepositoryConformanceRejectsDefectiveStores(t *testing.T) {
	for _, defect := range []competiostest.EventRepositoryDefect{
		competiostest.EventDefectReplaysAsCreated,
		competiostest.EventDefectLeaksDraftsPublicly,
		competiostest.EventDefectForgetsCompetitionMapping,
	} {
		if violations := competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
			return competiostest.WithEventRepositoryDefect(New(dalgo2memory.New(dalgo2memory.FirestoreProfile())), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
