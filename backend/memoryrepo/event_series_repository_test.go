package memoryrepo

import (
	"testing"

	"github.com/sneat-co/competios/backend/competiostest"
)

func TestEventSeriesRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
		return New()
	}) {
		t.Error(violation)
	}
}

// TestEventSeriesRepositoryConformanceRejectsDefectiveStores proves the suite
// has teeth: a store that replays as created, applies an excluded historical
// edition's delta or forgets the attachment index must be reported.
func TestEventSeriesRepositoryConformanceRejectsDefectiveStores(t *testing.T) {
	for _, defect := range []competiostest.EventSeriesRepositoryDefect{
		competiostest.SeriesDefectReplaysAsCreated,
		competiostest.SeriesDefectMovesTotalsOnHistoricalAdd,
		competiostest.SeriesDefectForgetsAttachmentIndex,
	} {
		if violations := competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
			return competiostest.WithEventSeriesRepositoryDefect(New(), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
