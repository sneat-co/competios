package dal4competios

import (
	"testing"

	"github.com/dal-go/dalgo2firestore"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestEventSeriesRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
		return New(sneatcoretesting.NewInMemoryTestDB())
	}) {
		t.Error(violation)
	}
}

// The Firestore-backed store must fail the same defect fakes the memory store
// fails, so a passing conformance run cannot be an artefact of the DAL adapter
// answering more loosely than the memory maps.
func TestEventSeriesRepositoryConformanceRejectsDefectiveStores(t *testing.T) {
	t.Parallel()
	for _, defect := range []competiostest.EventSeriesRepositoryDefect{
		competiostest.SeriesDefectReplaysAsCreated,
		competiostest.SeriesDefectMovesTotalsOnHistoricalAdd,
		competiostest.SeriesDefectForgetsAttachmentIndex,
	} {
		if violations := competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
			return competiostest.WithEventSeriesRepositoryDefect(New(sneatcoretesting.NewInMemoryTestDB()), defect)
		}); len(violations) == 0 {
			t.Errorf("conformance suite accepted the %q defect", defect)
		}
	}
}

// TestFirestoreEmulatorEventSeriesRepositoryConformance runs the same contract
// against the real Firestore adapter. Conversion commits a Series, an Event
// revision, a slug claim, a route claim and an attachment index in one
// transaction, and only a real Firestore transaction can show that commit
// holding — the memory adapter cannot fail the way Firestore can.
func TestFirestoreEmulatorEventSeriesRepositoryConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	for _, violation := range competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
		return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
	}) {
		t.Error(violation)
	}
}
