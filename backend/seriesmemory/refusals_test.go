package seriesmemory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

func validSeries(id series.SpaceID) *series.Series {
	return &series.Series{SpaceID: id, Slug: "slug-" + string(id), Name: "Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{}}
}

// unencodable is structurally valid but holds a time JSON cannot carry.
func unencodable(id series.SpaceID) *series.Series {
	value := validSeries(id)
	value.Applications["creator"] = series.CreatorApplication{TerminalAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	return value
}

func TestNilClocksDefaultToTheWallClock(t *testing.T) {
	t.Parallel()
	for name, clock := range map[string]func() time.Time{
		"series":   NewRepositoryWithClock(nil).clock,
		"editions": NewEditionRepository(nil).clock,
		"ledger":   NewReferenceBootstrapLedgerWithClock(nil).clock,
	} {
		if drift := time.Since(clock()); drift < 0 || drift > time.Hour {
			t.Errorf("%s clock drift=%v", name, drift)
		}
	}
}

func TestRepositoryRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewRepository()
	if err := repository.Create(ctx, validSeries("space")); err != nil {
		t.Fatal(err)
	}
	keep := func(*series.Series) error { return nil }
	for name, test := range map[string]struct {
		call func() error
		want error // nil accepts any error
	}{
		"create invalid":     {func() error { return repository.Create(ctx, nil) }, series.ErrInvalidSeries},
		"create twice":       {func() error { return repository.Create(ctx, validSeries("space")) }, series.ErrSeriesAlreadyExists},
		"create unencodable": {func() error { return repository.Create(ctx, unencodable("other")) }, nil},
		"empty slug":         {func() error { _, err := repository.GetBySlug(ctx, ""); return err }, series.ErrInvalidSeries},
		"unknown slug":       {func() error { _, err := repository.GetBySlug(ctx, "other"); return err }, series.ErrSeriesNotFound},
		"empty ID":           {func() error { _, err := repository.Get(ctx, ""); return err }, series.ErrInvalidSeries},
		"unknown ID":         {func() error { _, err := repository.Get(ctx, "other"); return err }, series.ErrSeriesNotFound},
		"update unknown":     {func() error { _, err := repository.Update(ctx, "other", keep); return err }, series.ErrSeriesNotFound},
		"bootstrap invalid": {func() error {
			_, _, err := repository.EnsureSeriesCatalogueBootstrap(ctx, nil, series.SeriesCatalogueBootstrapReceipt{})
			return err
		}, series.ErrInvalidSeries},
		"bootstrap unproven": {func() error {
			_, _, err := repository.EnsureSeriesCatalogueBootstrap(ctx, validSeries("other"), series.SeriesCatalogueBootstrapReceipt{})
			return err
		}, series.ErrInvalidSeries},
		"bootstrap unencoded": {func() error {
			_, _, err := repository.EnsureSeriesCatalogueBootstrap(ctx, unencodable("other"), series.SeriesCatalogueBootstrapReceipt{})
			return err
		}, nil},
		"update to invalid": {func() error {
			_, err := repository.Update(ctx, "space", func(value *series.Series) error { value.Name = ""; return nil })
			return err
		}, series.ErrInvalidSeries},
	} {
		if err := test.call(); err == nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s err=%v", name, err)
		}
	}
	values, err := repository.List(ctx)
	if err != nil || len(values) != 1 || values[0].Name != "Series" {
		t.Fatalf("refused calls changed state: %+v err=%v", values, err)
	}
	updated, err := repository.Update(ctx, "space", func(value *series.Series) error { value.Name = "Renamed"; return nil })
	if err != nil || updated.Name != "Renamed" {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	if stored, err := repository.GetBySlug(ctx, "slug-space"); err != nil || stored.Name != "Renamed" || stored == updated {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestRepositoryFailsClosedOnCorruptState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	corrupted := func(corrupt func(*Repository)) *Repository {
		repository := NewRepository()
		if err := repository.Create(ctx, validSeries("space")); err != nil {
			t.Fatal(err)
		}
		corrupt(repository)
		return repository
	}
	missing := corrupted(func(r *Repository) { r.series["space"] = nil })
	if values, err := missing.List(ctx); values != nil || err == nil {
		t.Errorf("list=%+v err=%v", values, err)
	}
	if page, err := missing.ListSeriesCataloguePage(ctx, "", 1); len(page.Entries) != 0 || err == nil {
		t.Errorf("page=%+v err=%v", page, err)
	}
	if value, err := missing.Update(ctx, "space", func(*series.Series) error { return nil }); value != nil || err == nil {
		t.Errorf("update=%+v err=%v", value, err)
	}
	misnumbered := corrupted(func(r *Repository) { r.catalogueOrdinals["space"] = 7 })
	if _, err := misnumbered.ListSeriesCataloguePage(ctx, "", 1); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("misnumbered page err=%v", err)
	}
}

func TestBootstrapReplayRequiresItsOwnGenesis(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewRepositoryWithClock(func() time.Time { return now })
	provenance := integrityProvenance("root", series.BootstrapStageSeries)
	receipt := series.SeriesCatalogueBootstrapReceipt{Provenance: provenance, Authority: integrityAuthority(provenance, now)}
	candidate := bootstrapCandidate(t, now, receipt)
	if _, created, err := repository.EnsureSeriesCatalogueBootstrap(ctx, candidate, receipt); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	delete(repository.bootstrapGenesis, candidate.SpaceID)
	if _, _, err := repository.EnsureSeriesCatalogueBootstrap(ctx, candidate, receipt); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("replayed without genesis err=%v", err)
	}
}

// bootstrapCandidate captures the genesis aggregate the Series service builds.
func bootstrapCandidate(t *testing.T, now time.Time, receipt series.SeriesCatalogueBootstrapReceipt) *series.Series {
	t.Helper()
	capture := &capturingRepository{Repository: NewRepositoryWithClock(func() time.Time { return now })}
	service, err := series.NewService(capture, openPorts{}, openPorts{}, openPorts{}, openPorts{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if err := service.EnsureBootstrapCatalogue(context.Background(), series.EnsureSeriesCatalogueRequest{SpaceID: receipt.Authority.SpaceID, Spec: series.SeriesCatalogueSpec{Slug: "series", Name: "Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 4}, Provenance: receipt.Provenance, AuthorityReservation: receipt.Authority}); err != nil {
		t.Fatal(err)
	}
	return capture.candidate
}

type capturingRepository struct {
	*Repository
	candidate *series.Series
}

func (r *capturingRepository) EnsureSeriesCatalogueBootstrap(ctx context.Context, value *series.Series, receipt series.SeriesCatalogueBootstrapReceipt) (*series.Series, bool, error) {
	r.candidate = value
	return r.Repository.EnsureSeriesCatalogueBootstrap(ctx, value, receipt)
}

// openPorts satisfies the service's ports; bootstrap only authorizes and checks the Space.
type openPorts struct {
	series.AssociationPort
	series.EditionPort
}

func (openPorts) Authorize(context.Context, series.SpaceID, string, series.Capability) error {
	return nil
}
func (openPorts) VerifyTournamentSeriesSpace(context.Context, series.SpaceID) error { return nil }
func (openPorts) IsPublicSpace(context.Context, series.SpaceID) (bool, error)       { return true, nil }

func TestEditionRepositoryRefusesUnknownAndBrokenEditions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository, _ := seededEditionRepository(t)
	if _, err := repository.GetEdition(ctx, "series-space", "absent"); !errors.Is(err, series.ErrEditionNotFound) {
		t.Errorf("absent edition err=%v", err)
	}
	if _, err := repository.GetEditionBySlug(ctx, "series-space", ""); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("empty slug err=%v", err)
	}
	if _, err := repository.GetCompetitionSeriesReference(ctx, "absent"); !errors.Is(err, series.ErrEditionNotFound) {
		t.Errorf("absent competition err=%v", err)
	}
	if page, err := repository.ListEditionSummaries(ctx, "other-space", "", 10); err != nil || len(page.Editions) != 0 {
		t.Errorf("another space's page=%+v err=%v", page, err)
	}
	if id, err := repository.ResolveEditionIDBySlug(ctx, "series-space", "season"); err != nil || id != "edition" {
		t.Errorf("id=%q err=%v", id, err)
	}
	delete(repository.slugIDs, editionSlugKey("series-space", "season"))
	if _, err := repository.GetEdition(ctx, "series-space", "edition"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("unindexed edition err=%v", err)
	}
}

func TestEnsureEditionReplayFailsClosedOnBrokenState(t *testing.T) {
	t.Parallel()
	ctx, key, slugKey := context.Background(), editionKey("series-space", "edition"), editionSlugKey("series-space", "season")
	for name, corrupt := range map[string]func(*EditionRepository){
		"changed summary": func(r *EditionRepository) { r.slugs[slugKey] = series.EditionSummary{Slug: "season", Name: "Other"} },
		"lost edition":    func(r *EditionRepository) { delete(r.editions, key) },
	} {
		repository, _ := seededEditionRepository(t)
		edition := repository.editions[key]
		edition.Target = nil
		corrupt(repository)
		if _, _, err := repository.EnsureEdition(ctx, edition, repository.clock()); !errors.Is(err, series.ErrInvalidSeries) {
			t.Errorf("%s err=%v", name, err)
		}
	}
}

func TestEnsureEditionTargetFailsClosedOnBrokenState(t *testing.T) {
	t.Parallel()
	ctx, key := context.Background(), editionKey("series-space", "edition")
	unbind := func(r *EditionRepository) {
		edition := r.editions[key]
		edition.Target = nil
		r.editions[key] = edition
	}
	for name, test := range map[string]struct {
		corrupt func(*EditionRepository, competios.CompetitionID)
		offered string
		want    error
	}{
		"intact":           {func(*EditionRepository, competios.CompetitionID) {}, "Competition", nil},
		"other name":       {func(*EditionRepository, competios.CompetitionID) {}, "Other", series.ErrCommandConflict},
		"lost edition":     {func(r *EditionRepository, _ competios.CompetitionID) { delete(r.editions, key) }, "Competition", series.ErrEditionNotFound},
		"unindexed":        {func(r *EditionRepository, _ competios.CompetitionID) { clear(r.slugIDs) }, "Competition", series.ErrInvalidSeries},
		"lost receipt":     {func(r *EditionRepository, id competios.CompetitionID) { delete(r.receipts, id) }, "Competition", series.ErrInvalidSeries},
		"lost forward":     {func(r *EditionRepository, _ competios.CompetitionID) { unbind(r) }, "Competition", series.ErrInvalidSeries},
		"orphan":           {func(r *EditionRepository, _ competios.CompetitionID) { unbind(r); clear(r.targets) }, "Competition", series.ErrInvalidSeries},
		"different orphan": {func(r *EditionRepository, _ competios.CompetitionID) { unbind(r); clear(r.targets) }, "Other", series.ErrCommandConflict},
	} {
		repository, competitionID := seededEditionRepository(t)
		binding, receipt := *repository.editions[key].Target, repository.receipts[competitionID]
		competition := integrityCompetition(t, test.offered, binding, repository.clock())
		test.corrupt(repository, competitionID)
		value, created, err := repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition", binding, competition, receipt)
		if created || (value != nil) != (test.want == nil) || !errors.Is(err, test.want) {
			t.Errorf("%s: value=%v created=%v err=%v", name, value != nil, created, err)
		}
	}
}
