package seriesinteraction

import (
	"context"
	"testing"
	"time"
)

func TestRepositoryConformanceAcceptsMemoryAndRejectsBrokenAdapter(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	good := &MemoryRepository{Now: func() time.Time { return now }}
	if err := CheckRepositoryConformance(context.Background(), good, &now); err != nil {
		t.Fatalf("memory repository: %v", err)
	}
	backing := &MemoryRepository{Now: func() time.Time { return now }}
	broken := brokenReserveLinkRepository{Repository: backing}
	if err := CheckRepositoryConformance(context.Background(), broken, &now); err == nil {
		t.Fatal("conformance suite accepted adapter that never links reservations")
	}
}

type brokenReserveLinkRepository struct{ Repository }

func (brokenReserveLinkRepository) ReserveAndLinkCommand(_ context.Context, _ string, value StoredCommand) (StoredCommand, bool, error) {
	return value, true, nil
}
