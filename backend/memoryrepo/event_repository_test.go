package memoryrepo

import (
	"testing"

	"github.com/sneat-co/competios/backend/competiostest"
)

func TestEventRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
		return New()
	}) {
		t.Error(violation)
	}
}

// TestEventRepositoryConformanceRejectsDefectiveStores proves the suite has
// teeth: a store that replays as created, leaks drafts publicly or loses the
// Competition mapping must be reported, not quietly passed.
func TestEventRepositoryConformanceRejectsDefectiveStores(t *testing.T) {
	for _, defect := range []competiostest.EventRepositoryDefect{
		competiostest.EventDefectReplaysAsCreated,
		competiostest.EventDefectLeaksDraftsPublicly,
		competiostest.EventDefectForgetsCompetitionMapping,
	} {
		if violations := competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
			return competiostest.WithEventRepositoryDefect(New(), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
