package competios_test

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
)

func TestEventAndTournamentReceiptEqualityHelpers(t *testing.T) {
	t.Parallel()
	left := competios.EventReceipt{CommandID: "c1", EventID: "e1", PayloadHash: "abc"}
	right := left
	if !competios.EventReceiptsEqual(left, right) {
		t.Fatal("identical Event receipts compared unequal")
	}
	right.PayloadHash = "def"
	if competios.EventReceiptsEqual(left, right) {
		t.Fatal("divergent Event receipts compared equal")
	}
	tLeft := competios.TournamentReceipt{CommandID: "c1", TournamentID: "t1", PayloadHash: "abc"}
	tRight := tLeft
	if !competios.TournamentReceiptsEqual(tLeft, tRight) {
		t.Fatal("identical Tournament receipts compared unequal")
	}
	tRight.PayloadHash = "def"
	if competios.TournamentReceiptsEqual(tLeft, tRight) {
		t.Fatal("divergent Tournament receipts compared equal")
	}
	wLeft := competios.LegacyCompetitionWrapperReceipt{CommandID: "c1", CompetitionID: "cmp1", PayloadHash: "abc"}
	wRight := wLeft
	if !competios.LegacyCompetitionWrapperReceiptsEqual(wLeft, wRight) {
		t.Fatal("identical wrapper receipts compared unequal")
	}
	wRight.PayloadHash = "def"
	if competios.LegacyCompetitionWrapperReceiptsEqual(wLeft, wRight) {
		t.Fatal("divergent wrapper receipts compared equal")
	}
	if got := competios.SeriesCanonicalPath("summer-cup"); got != "/events/summer-cup" {
		t.Fatalf("SeriesCanonicalPath = %q", got)
	}
	series := &competios.EventSeries{Slug: "summer-cup"}
	if got := series.CanonicalPath(); got != "/events/summer-cup" {
		t.Fatalf("EventSeries.CanonicalPath = %q", got)
	}
}
