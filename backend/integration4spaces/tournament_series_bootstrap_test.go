package integration4spaces

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
)

func TestTournamentSeriesSpaceBootstrap_RechecksRoleReservationAndEnabledModule(t *testing.T) {
	now := time.Date(2026, 8, 6, 16, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{
		ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "series-space", ActorID: "owner",
		Capability: CapabilityNamespace(), Purpose: purposeReferenceBootstrap, Stage: string(series.BootstrapStageSpace),
		IssuedAt: now, ExpiresAt: now.Add(time.Minute), TTL: time.Minute, SpaceRevision: 1,
	}}
	bootstrap, err := NewReferenceBootstrapAuthorizer(stub, []string{"owner"}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	access := new(accessAuthorityStub)
	spaceBootstrap, err := NewTournamentSeriesSpaceBootstrap(bootstrap, access, CapabilityNamespace())
	if err != nil {
		t.Fatal(err)
	}
	request := series.EnsureTournamentSeriesSpaceRequest{
		Spec:       series.TournamentSeriesSpaceSpec{ID: "series-space"},
		Provenance: series.BootstrapProvenance{ActorID: "owner", Stage: series.BootstrapStageSpace},
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "core-spaces-capability-v1", ReservationID: "reservation", EvidenceID: "evidence", CommandDigest: "digest",
			ActorID: "owner", SpaceID: "series-space", Stage: series.BootstrapStageSpace, Revision: "1", ReservedAt: now, ExpiresAt: now.Add(time.Minute),
		},
	}
	if err = spaceBootstrap.EnsureTournamentSeriesSpace(context.Background(), request); err != nil || access.verifiedSpace != "series-space" || access.verifiedModule != CapabilityNamespace() {
		t.Fatalf("ensure err=%v space=%q module=%q", err, access.verifiedSpace, access.verifiedModule)
	}
}
