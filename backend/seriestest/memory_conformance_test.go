package seriestest_test

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

// The production adapters are deliberately not the only adapters required to
// keep the repository contracts honest. Exercise the complete conformance
// suites against the memory implementations so a host-side refactor cannot
// quietly make their retry, pagination, or target-binding behaviour diverge.
func TestMemoryAdaptersSatisfySeriesConformanceContracts(t *testing.T) {
	t.Run("reference bootstrap ledger", func(t *testing.T) {
		for _, violation := range seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
			return seriesmemory.NewReferenceBootstrapLedger()
		}) {
			t.Error(violation)
		}
	})

	t.Run("edition repository", func(t *testing.T) {
		for _, violation := range seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
			return seriesmemory.NewEditionRepository(clock)
		}) {
			t.Error(violation)
		}
	})

	t.Run("series catalogue repository", func(t *testing.T) {
		if err := seriestest.CheckSeriesCatalogueRepository(
			context.Background(),
			seriesmemory.NewRepository(),
			time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC),
		); err != nil {
			t.Fatal(err)
		}
	})
}
