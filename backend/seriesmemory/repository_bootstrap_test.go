package seriesmemory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestRepositoryBootstrapCatalogueBindsGenesisAndAuthorityReplay(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true, "other-space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{},
		&seriestest.Editions{Capacity: 4},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	first := seriesCatalogueBootstrapRequest("space", "root-a", now)
	if err = service.EnsureBootstrapCatalogue(ctx, first); err != nil {
		t.Fatalf("first bootstrap = %v", err)
	}
	if err = service.EnsureBootstrapCatalogue(ctx, seriesCatalogueBootstrapRequest("space", "root-b", now)); err != nil {
		t.Fatalf("equivalent new-root bootstrap = %v", err)
	}

	changedReceipt := first
	changedReceipt.AuthorityReservation.EvidenceID = "different-evidence"
	if err = service.EnsureBootstrapCatalogue(ctx, changedReceipt); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("same-stage authority change = %v", err)
	}
	changedPayload := seriesCatalogueBootstrapRequest("space", "root-c", now)
	changedPayload.Spec.Name = "Other Series"
	if err = service.EnsureBootstrapCatalogue(ctx, changedPayload); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("stable catalogue payload change = %v", err)
	}
	if err = service.EnsureBootstrapCatalogue(ctx, seriesCatalogueBootstrapRequest("other-space", "root-d", now)); !errors.Is(err, series.ErrSeriesSlugTaken) {
		t.Fatalf("global slug collision = %v", err)
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil || stored.Name != first.Spec.Name || stored.Version != 1 || len(stored.Commands) != 1 {
		t.Fatalf("stored bootstrap aggregate = %+v, %v", stored, err)
	}
}

func seriesCatalogueBootstrapRequest(spaceID series.SpaceID, root string, now time.Time) series.EnsureSeriesCatalogueRequest {
	provenance := series.BootstrapProvenance{
		RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, series.BootstrapStageSeries),
		ActorID: "organiser", Stage: series.BootstrapStageSeries,
	}
	return series.EnsureSeriesCatalogueRequest{
		SpaceID: spaceID,
		Spec: series.SeriesCatalogueSpec{
			Slug: "series", Name: "Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 4,
		},
		Provenance: provenance,
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "spaces", ReservationID: "reservation-" + root, RootCommandID: root,
			StageCommandID: provenance.StageCommandID, ActorID: "organiser", SpaceID: spaceID,
			Stage: series.BootstrapStageSeries, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
	}
}
