package seriesmemory_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestReferenceBootstrapLedgerConformance(t *testing.T) {
	if violations := seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
		return seriesmemory.NewReferenceBootstrapLedger()
	}); len(violations) != 0 {
		t.Fatalf("reference bootstrap ledger conformance: %v", violations)
	}
}

func TestReferenceBootstrapLedgerRejectsMissingAuthorityGate(t *testing.T) {
	ledger := seriesmemory.NewReferenceBootstrapLedger()
	err := ledger.ClaimReferenceBootstrap(context.Background(), series.ReferenceBootstrapClaim{CommandID: "command", Fingerprint: "fingerprint"}, series.ReferenceBootstrapAuthorityReservation{})
	if !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("missing authority gate = %v", err)
	}
}

func TestReferenceBootstrapLedgerBoundsClaimAndAuthorityPayloads(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	valid := func() (series.ReferenceBootstrapClaim, series.ReferenceBootstrapAuthorityReservation) {
		claim := series.ReferenceBootstrapClaim{CommandID: "command", Fingerprint: strings.Repeat("a", series.ReferenceBootstrapFingerprintLength)}
		return claim, series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "spaces", ReservationID: "reservation", RootCommandID: claim.CommandID,
			StageCommandID: series.BootstrapStageCommandID(claim.CommandID, series.BootstrapStageClaim),
			ActorID:        "organiser", SpaceID: "space", Stage: series.BootstrapStageClaim, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		}
	}
	for _, test := range []struct {
		name   string
		mutate func(*series.ReferenceBootstrapClaim, *series.ReferenceBootstrapAuthorityReservation)
	}{
		{name: "command", mutate: func(claim *series.ReferenceBootstrapClaim, _ *series.ReferenceBootstrapAuthorityReservation) {
			claim.CommandID = strings.Repeat("x", 129)
		}},
		{name: "fingerprint length", mutate: func(claim *series.ReferenceBootstrapClaim, _ *series.ReferenceBootstrapAuthorityReservation) {
			claim.Fingerprint = "aa"
		}},
		{name: "fingerprint case", mutate: func(claim *series.ReferenceBootstrapClaim, _ *series.ReferenceBootstrapAuthorityReservation) {
			claim.Fingerprint = strings.Repeat("A", 64)
		}},
		{name: "provider", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.ProviderID = strings.Repeat("x", 257)
		}},
		{name: "reservation", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.ReservationID = strings.Repeat("x", 257)
		}},
		{name: "actor", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.ActorID = strings.Repeat("x", 129)
		}},
		{name: "Space", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.SpaceID = series.SpaceID(strings.Repeat("x", 129))
		}},
		{name: "revision", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.Revision = strings.Repeat("x", 257)
		}},
		{name: "evidence", mutate: func(_ *series.ReferenceBootstrapClaim, authority *series.ReferenceBootstrapAuthorityReservation) {
			authority.EvidenceID = strings.Repeat("x", 257)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			claim, authority := valid()
			test.mutate(&claim, &authority)
			ledger := seriesmemory.NewReferenceBootstrapLedgerWithClock(func() time.Time { return now })
			if err := ledger.ClaimReferenceBootstrap(context.Background(), claim, authority); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("oversized ledger field = %v", err)
			}
		})
	}
}
