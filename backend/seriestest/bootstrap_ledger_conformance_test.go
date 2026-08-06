package seriestest

import (
	"context"
	"testing"

	"github.com/sneat-co/competios/backend/series"
)

type nonConformingReferenceBootstrapLedger struct{}

func (nonConformingReferenceBootstrapLedger) ClaimReferenceBootstrap(context.Context, series.ReferenceBootstrapClaim, series.ReferenceBootstrapAuthorityReservation) error {
	return nil
}

func TestReferenceBootstrapLedgerConformanceRejectsNonConformingImplementation(t *testing.T) {
	if violations := CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
		return nonConformingReferenceBootstrapLedger{}
	}); len(violations) == 0 {
		t.Fatal("non-conforming ledger passed conformance")
	}
}
