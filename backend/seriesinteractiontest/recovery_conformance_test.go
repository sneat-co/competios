package seriesinteractiontest

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/seriesinteraction"
)

func TestServiceRecoveryConformanceAcceptsAtomicAndRejectsBrokenSource(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	good := &seriesinteraction.MemoryRepository{Now: func() time.Time { return now }}
	if err := CheckServiceRecoveryConformance(context.Background(), good, &now, RecoveryOptions{}); err != nil {
		t.Fatalf("atomic source: %v", err)
	}
	now = time.Date(2026, 8, 5, 13, 0, 0, 0, time.UTC)
	broken := &seriesinteraction.MemoryRepository{Now: func() time.Time { return now }}
	if err := CheckServiceRecoveryConformance(context.Background(), broken, &now, RecoveryOptions{DeliberatelyNonIdempotent: true}); err == nil {
		t.Fatal("conformance accepted deliberately non-idempotent source")
	}
}

func TestSeriesReceiptBindingRecoveryConformanceMemory(t *testing.T) {
	now := time.Date(2026, 8, 5, 14, 0, 0, 0, time.UTC)
	repository := &seriesinteraction.MemoryRepository{Now: func() time.Time { return now }}
	if err := CheckSeriesReceiptBindingRecoveryConformance(context.Background(), repository, &now); err != nil {
		t.Fatal(err)
	}
}
