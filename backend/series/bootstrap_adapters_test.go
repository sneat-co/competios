package series_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestServiceCatalogueBootstrapPortBindsAuthorityAndConvergesAcrossRoots(t *testing.T) {
	now := seriestest.Now
	repository := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	service, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 4}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	port, err := series.NewServiceCatalogueBootstrapPort(service)
	if err != nil {
		t.Fatal(err)
	}
	request := catalogueBootstrapRequest("root-a", now)
	if err := port.EnsureSeriesCatalogue(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	request = catalogueBootstrapRequest("root-b", now)
	if err := port.EnsureSeriesCatalogue(context.Background(), request); err != nil {
		t.Fatalf("equal different-root catalogue = %v", err)
	}
	request.Spec.Name = "Conflicting catalogue"
	if err := port.EnsureSeriesCatalogue(context.Background(), request); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("catalogue payload conflict = %v", err)
	}
}

func TestServiceCatalogueBootstrapPortValidatesExpiryAtRepositoryCommit(t *testing.T) {
	now := seriestest.Now
	commitNow := now.Add(2 * time.Minute)
	repository := seriesmemory.NewRepositoryWithClock(func() time.Time { return commitNow })
	service, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 4}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	port, _ := series.NewServiceCatalogueBootstrapPort(service)
	if err := port.EnsureSeriesCatalogue(context.Background(), catalogueBootstrapRequest("expired-at-commit", now)); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("expired repository authority = %v", err)
	}
	if _, err := repository.Get(context.Background(), "space"); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Fatalf("expired catalogue persisted = %v", err)
	}
}

func catalogueBootstrapRequest(root string, now time.Time) series.EnsureSeriesCatalogueRequest {
	provenance := series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, series.BootstrapStageSeries), ActorID: "organiser", Stage: series.BootstrapStageSeries}
	return series.EnsureSeriesCatalogueRequest{
		SpaceID: "space", Spec: series.SeriesCatalogueSpec{Slug: "series", Name: "Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 4}, Provenance: provenance,
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "spaces", ReservationID: "reservation-" + root, RootCommandID: root, StageCommandID: provenance.StageCommandID,
			ActorID: "organiser", SpaceID: "space", Stage: series.BootstrapStageSeries, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
	}
}
