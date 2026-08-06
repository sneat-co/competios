package api4competiosapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

type adapterEditionStore struct {
	editions map[series.EditionID]series.Edition
	slugs    map[string]series.EditionID
}

func (s adapterEditionStore) GetEdition(_ context.Context, spaceID series.SpaceID, id series.EditionID) (series.Edition, error) {
	value, exists := s.editions[id]
	if !exists || value.SpaceID != spaceID {
		return series.Edition{}, series.ErrEditionNotFound
	}
	return value, nil
}

func (s adapterEditionStore) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	id, exists := s.slugs[slug]
	if !exists {
		return "", series.ErrEditionNotFound
	}
	value, exists := s.editions[id]
	if !exists || value.SpaceID != spaceID {
		return "", series.ErrEditionNotFound
	}
	return id, nil
}

func TestProductionEditionSlugResolverProvesBothDirections(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	edition := adapterEdition(now, "space", "edition-one", "season-one", "Season one", "cup-one")
	durable := seriesmemory.NewEditionRepository(func() time.Time { return now })
	genesis := edition
	genesis.Target = nil
	if _, created, err := durable.EnsureEdition(context.Background(), genesis, now); err != nil || !created {
		t.Fatalf("durable Edition seed = (%v, %v)", created, err)
	}
	durableResolver, err := NewProductionEditionSlugResolver(durable)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := durableResolver.ResolveEditionSlug(context.Background(), "space", "season-one"); err != nil || id != edition.ID {
		t.Fatalf("durable ResolveEditionSlug() = (%q, %v)", id, err)
	}
	store := adapterEditionStore{editions: map[series.EditionID]series.Edition{edition.ID: edition}, slugs: map[string]series.EditionID{edition.Slug: edition.ID}}
	resolver, err := NewProductionEditionSlugResolver(store)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := resolver.ResolveEditionSlug(context.Background(), "space", "season-one"); err != nil || id != edition.ID {
		t.Fatalf("ResolveEditionSlug() = (%q, %v)", id, err)
	}
	if slug, err := resolver.EditionSlug(context.Background(), "space", edition.ID); err != nil || slug != edition.Slug {
		t.Fatalf("EditionSlug() = (%q, %v)", slug, err)
	}

	// A compromised index must not be allowed to substitute an aggregate from
	// another slug: the adapter re-reads and checks the complete closure.
	other := adapterEdition(now, "space", "edition-two", "season-two", "Season two", "cup-two")
	store.editions[other.ID] = other
	store.slugs[edition.Slug] = other.ID
	resolver, _ = NewProductionEditionSlugResolver(store)
	if _, err := resolver.ResolveEditionSlug(context.Background(), "space", edition.Slug); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("mismatched slug identity error = %v, want invalid series", err)
	}
	if _, err := resolver.ResolveEditionSlug(context.Background(), "space", "missing"); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Fatalf("missing edition error = %v, want public not found", err)
	}
}

func TestRepositoryPublicPresentationDerivesPublicMutableFacts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	seriesRepository := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}
	service, err := series.NewService(seriesRepository, spaces, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}}, &seriestest.Editions{Capacity: 2}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, series.CreateSeriesCommand{CommandID: "create", SpaceID: "space", Slug: "series-one", Name: "Series title", Visibility: series.VisibilityPublic, ConfirmedCapacity: 4}); err != nil {
		t.Fatal(err)
	}
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{ID: "cup-one", Name: "Repository competition title", OwnerSpaceID: "space", GameID: "generic-game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindIndividual, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	competitions := memoryrepo.New()
	if err = competitions.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	edition := adapterEdition(now, "space", "edition-one", "season-one", "Repository edition title", competition.ID)
	store := adapterEditionStore{editions: map[series.EditionID]series.Edition{edition.ID: edition}, slugs: map[string]series.EditionID{edition.Slug: edition.ID}}
	presentation, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{
		SeriesService: service, Editions: store, Competitions: competitions,
		Series: []SeriesPresentationConfig{{
			Slug: "series-one", Description: "Host-provided public description", Rules: []string{"Host-provided public rule"},
			Actions:            []Action{{Label: "Privacy", Target: NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "series-one", DocumentVersion: "application-privacy-v1"}}},
			CurrentEditionSlug: "season-one",
			Competitions:       []CompetitionPresentationConfig{{Slug: "cup", EditionSlug: "season-one", LegacyAliases: []string{"old-cup"}}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	seriesView, err := presentation.SeriesPresentation(ctx, "series-one")
	if err != nil || seriesView.CurrentEdition == nil || seriesView.CurrentEdition.Title != "Repository edition title" || seriesView.CurrentEdition.Capacity.Maximum != 4 {
		t.Fatalf("SeriesPresentation() = (%+v, %v)", seriesView, err)
	}
	competitionView, err := presentation.CompetitionPresentation(ctx, "cup")
	if err != nil || competitionView.Title != "Repository competition title" || competitionView.Status != string(competios.CompetitionStatusEnrolling) || competitionView.Revision != "v0" {
		t.Fatalf("CompetitionPresentation() = (%+v, %v)", competitionView, err)
	}
	if alias, err := presentation.CompetitionAlias(ctx, "old-cup"); err != nil || alias != "cup" {
		t.Fatalf("CompetitionAlias() = (%q, %v)", alias, err)
	}

	// Exercise the public facade with the real durable presentation adapters.
	// The HTTP layer must never construct these DTOs from host configuration;
	// every mutable fact above remains resolved from the trusted repositories.
	resolver, err := NewProductionEditionSlugResolver(store)
	if err != nil {
		t.Fatal(err)
	}
	application, err := New(Config{Service: service, Editions: resolver, Public: presentation, Now: func() time.Time { return now }, CursorKey: []byte("public-presentation-cursor-key")})
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := application.PublicCatalogue(ctx)
	if err != nil || len(catalogue.Series) != 1 || catalogue.Series[0].Slug != "series-one" || catalogue.Revision == "" {
		t.Fatalf("PublicCatalogue() = (%+v, %v)", catalogue, err)
	}
	publicSeriesView, err := application.PublicSeries(ctx, "series-one")
	if err != nil || publicSeriesView.CurrentEdition == nil || publicSeriesView.CurrentEdition.CompetitionSlug != "cup" {
		t.Fatalf("PublicSeries() = (%+v, %v)", publicSeriesView, err)
	}
	editionView, err := application.PublicEdition(ctx, "series-one", "season-one")
	if err != nil || editionView.CompetitionSlug != "cup" || editionView.Capacity.Maximum != 4 {
		t.Fatalf("PublicEdition() = (%+v, %v)", editionView, err)
	}
	publicCompetition, err := application.PublicCompetition(ctx, "cup")
	if err != nil || publicCompetition.SeriesSlug != "series-one" || publicCompetition.Title != "Repository competition title" {
		t.Fatalf("PublicCompetition() = (%+v, %v)", publicCompetition, err)
	}
	aliasView, err := application.PublicCompetitionAlias(ctx, "old-cup")
	if err != nil || aliasView.CanonicalSlug != "cup" {
		t.Fatalf("PublicCompetitionAlias() = (%+v, %v)", aliasView, err)
	}
	notice, err := application.CurrentApplicationPrivacyNotice(ctx, "series-one")
	if err != nil || notice.Version != "application-privacy-v1" || len(notice.Blocks) == 0 {
		t.Fatalf("CurrentApplicationPrivacyNotice() = (%+v, %v)", notice, err)
	}

	// Turning off Space visibility makes both the direct Series and configured
	// legacy route indistinguishable from an unknown public resource.
	spaces.Public["space"] = false
	if _, err := presentation.SeriesPresentation(ctx, "series-one"); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Fatalf("unlisted series error = %v", err)
	}
	if _, err := presentation.CompetitionAlias(ctx, "old-cup"); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Fatalf("unlisted alias error = %v", err)
	}
}

func TestRepositoryPublicPresentationRejectsAmbiguousOrMutableRoutes(t *testing.T) {
	service, err := series.NewService(seriesmemory.NewRepository(), &seriestest.Spaces{}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{}, &seriestest.Editions{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	store := adapterEditionStore{}
	competitions := memoryrepo.New()
	_, err = NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{SeriesService: service, Editions: store, Competitions: competitions, Series: []SeriesPresentationConfig{{Slug: "series-one", CurrentEditionSlug: "season-one", Competitions: []CompetitionPresentationConfig{{Slug: "cup", EditionSlug: "season-one", LegacyAliases: []string{"cup"}}}}}})
	if err == nil {
		t.Fatal("ambiguous alias configuration succeeded")
	}
	_, err = NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{SeriesService: service, Editions: store, Competitions: competitions, Series: []SeriesPresentationConfig{{Slug: "series-one", Actions: []Action{{Label: "Mutable document", Target: NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "series-one"}}}}}})
	if err == nil {
		t.Fatal("unversioned document target configuration succeeded")
	}
}

func adapterEdition(now time.Time, spaceID series.SpaceID, id series.EditionID, slug, name string, competitionID competios.CompetitionID) series.Edition {
	created := adapterProvenance("edition-root-"+string(id), series.BootstrapStageEdition)
	target := adapterProvenance("competition-root-"+string(id), series.BootstrapStageCompetition)
	return series.Edition{
		SpaceID: spaceID, ID: id, Slug: slug, Name: name,
		Created: series.EditionCreationAudit{Provenance: created, Authority: adapterAuthority(created, spaceID, now)},
		Target:  &series.EditionCompetitionBinding{CompetitionID: competitionID, Provenance: target, Authority: adapterAuthority(target, spaceID, now)},
	}
}

func adapterProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, stage), ActorID: "organiser", Stage: stage}
}

func adapterAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{ProviderID: "spaces", ReservationID: "reservation-" + provenance.StageCommandID, RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute)}
}
