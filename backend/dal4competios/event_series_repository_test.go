package dal4competios

import (
	"testing"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestEventSeriesRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
		return New(dalgo2memory.NewDB())
	}) {
		t.Error(violation)
	}
}

// The Firestore-backed store must fail the same defect fakes the memory store
// fails, so a passing conformance run cannot be an artefact of the DAL adapter
// answering more loosely than the memory maps.
func TestEventSeriesRepositoryConformanceRejectsDefectiveStores(t *testing.T) {
	for _, defect := range []competiostest.EventSeriesRepositoryDefect{
		competiostest.SeriesDefectReplaysAsCreated,
		competiostest.SeriesDefectMovesTotalsOnHistoricalAdd,
		competiostest.SeriesDefectForgetsAttachmentIndex,
	} {
		if violations := competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
			return competiostest.WithEventSeriesRepositoryDefect(New(dalgo2memory.NewDB()), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}
