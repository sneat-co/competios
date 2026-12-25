package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func init() {
	storeSuites["series bootstrap"] = story(func(t *storyT, db dal.DB) {
		ctx := context.Background()
		repository := NewSeriesRepository(NewWithReferenceBootstrapClock(db, func() time.Time { return storeSuiteTime }))
		service := newSeriesCatalogueBootstrapTestService(t, repository, storeSuiteTime)
		request := dalSeriesCatalogueBootstrapRequest("root", storeSuiteTime)
		for _, step := range []string{"bootstrap", "replay"} {
			t.want(step, service.EnsureBootstrapCatalogue(ctx, request), nil)
		}
		stored, err := repository.Get(ctx, request.SpaceID)
		t.want("get", err, nil)
		if err == nil && stored.Name != request.Spec.Name {
			t.Errorf("stored Series = %+v", stored)
		}
	})
}

type editionTargetFixture struct {
	db          dal.DB
	repository  *Repository
	edition     series.EnsureEditionRequest
	binding     series.EditionCompetitionBinding
	competition *competios.Competition
	receipt     competios.CompetitionCreationReceipt
}

func newEditionTargetFixture(t *testing.T) *editionTargetFixture {
	t.Helper()
	now := func() time.Time { return storeSuiteTime }
	f := &editionTargetFixture{db: sneatcoretesting.NewInMemoryTestDB(), edition: dalEditionRequest("root", "edition", "season", storeSuiteTime)}
	f.repository = NewWithReferenceBootstrapClock(f.db, now)
	service, err := series.NewEditionService(f.repository, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.EnsureEdition(context.Background(), f.edition); err != nil {
		t.Fatal(err)
	}
	f.binding, f.competition, f.receipt = dalEditionTargetCreation(t, "target-root", "competition", storeSuiteTime)
	return f
}

func (f *editionTargetFixture) ensure() (*competios.Competition, bool, error) {
	return f.repository.EnsureEditionTargetCompetition(context.Background(), f.edition.SpaceID, f.edition.Spec.ID, f.binding, f.competition, f.receipt)
}

func (f *editionTargetFixture) bind(t *testing.T) {
	t.Helper()
	if _, created, err := f.ensure(); err != nil || !created {
		t.Fatalf("binding = %t, %v", created, err)
	}
}

func (f *editionTargetFixture) rename(t *testing.T) {
	f.binding, f.competition, f.receipt = dalEditionTargetCreationNamed(t, "target-root", "competition", "Another name", storeSuiteTime)
}

func TestEditionTargetRefusals(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		prepare func(*testing.T, *editionTargetFixture)
		want    error
	}{
		"other Competition in the binding": {func(_ *testing.T, f *editionTargetFixture) { f.binding.CompetitionID = "other" }, competios.ErrInvalidCompetition},
		"revoked organiser": {func(_ *testing.T, f *editionTargetFixture) {
			f.repository.competitionCreationValidator = &competitionCreationRevocationFence{err: errors.New("revoked")}
		}, series.ErrInvalidSeries},
		"other terms of the bound Competition": {func(t *testing.T, f *editionTargetFixture) {
			f.bind(t)
			f.rename(t)
		}, series.ErrCommandConflict},
		"target that the Edition does not name": {func(t *testing.T, f *editionTargetFixture) {
			plant(t, f.db, row(newSeriesEditionTargetEntry("competition"), persistedSeriesEditionTarget{
				SchemaVersion: referenceBootstrapSchemaVersion, CompetitionID: "competition",
				Reference: series.CompetitionSeriesReference{SeriesSpaceID: f.edition.SpaceID, EditionID: f.edition.Spec.ID},
			}))
		}, series.ErrInvalidSeries},
		"target of another Edition": {func(t *testing.T, f *editionTargetFixture) {
			plant(t, f.db, row(newSeriesEditionTargetEntry("competition"), persistedSeriesEditionTarget{
				SchemaVersion: referenceBootstrapSchemaVersion, CompetitionID: "competition",
				Reference: series.CompetitionSeriesReference{SeriesSpaceID: f.edition.SpaceID, EditionID: "other"},
			}))
		}, series.ErrEditionTargetConflict},
		"same Competition without an Edition": {func(t *testing.T, f *editionTargetFixture) {
			if err := f.repository.Create(context.Background(), f.competition); err != nil {
				t.Fatal(err)
			}
		}, series.ErrInvalidSeries},
		"other Competition without an Edition": {func(t *testing.T, f *editionTargetFixture) {
			if err := f.repository.Create(context.Background(), f.competition); err != nil {
				t.Fatal(err)
			}
			f.rename(t)
		}, series.ErrCommandConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEditionTargetFixture(t)
			test.prepare(t, f)
			if stored, created, err := f.ensure(); !errors.Is(err, test.want) || stored != nil || created {
				t.Errorf("outcome = %+v, %t, %v; want %v", stored, created, err, test.want)
			}
		})
	}
}

func TestSeriesReferenceOfAnotherCompetition(t *testing.T) {
	t.Parallel()
	f := newEditionTargetFixture(t)
	f.bind(t)
	plant(t, f.db, row(newSeriesEditionTargetEntry("stray"), persistedSeriesEditionTarget{
		SchemaVersion: referenceBootstrapSchemaVersion, CompetitionID: "stray",
		Reference: series.CompetitionSeriesReference{SeriesSpaceID: f.edition.SpaceID, EditionID: f.edition.Spec.ID},
	}))
	if reference, err := f.repository.GetCompetitionSeriesReference(context.Background(), "stray"); err != series.ErrInvalidSeries || reference != (series.CompetitionSeriesReference{}) {
		t.Errorf("reference = %+v, %v", reference, err)
	}
}

func TestCompetitionCreationNeedsItsReceipt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	competition, receipt := dalProtectedCompetitionNamed(t, "Cup", storeSuiteTime)
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := NewWithReferenceBootstrapClock(db, func() time.Time { return storeSuiteTime })
	ensure := func(step string) {
		if stored, created, err := repository.EnsureCompetitionCreation(ctx, competition, receipt); err != competios.ErrInvalidCompetition || stored != nil || created {
			t.Errorf("%s: outcome = %+v, %t, %v", step, stored, created, err)
		}
	}
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	ensure("no receipt")
	plant(t, db, row(newCompetitionCreationReceiptEntry(competition.ID), persistedCompetitionCreationReceipt{SchemaVersion: referenceBootstrapSchemaVersion, CompetitionID: competition.ID}))
	ensure("invalid receipt")
	competition.Name = ""
	ensure("invalid Competition")
}

func TestSeriesBootstrapRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := func() time.Time { return storeSuiteTime }
	slug := func(id series.SpaceID) record.Record {
		return row(newPersistedSeriesSlugEntry("series"), persistedSeriesSlug{SpaceID: id})
	}
	corruptSeries := row(newPersistedSeriesEntry("space"), persistedSeriesRecord{SchemaVersion: seriesFormat.schemaVersion})
	for name, test := range map[string]struct {
		planted record.Record
		revoked error
		want    error
	}{
		"revoked organiser":            {nil, errors.New("revoked"), series.ErrInvalidSeries},
		"slug of nothing":              {slug(""), nil, series.ErrInvalidSeries},
		"slug of another Series":       {slug("other"), nil, series.ErrSeriesSlugTaken},
		"slug of a missing Series":     {slug("space"), nil, series.ErrInvalidSeries},
		"corrupt aggregate":            {corruptSeries, nil, series.ErrInvalidSeries},
		"receipt without an aggregate": {row(newPersistedSeriesCatalogueBootstrapReceiptEntry("space"), persistedSeriesCatalogueBootstrapReceipt{}), nil, series.ErrInvalidSeries},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := sneatcoretesting.NewInMemoryTestDB()
			repository := NewWithReferenceBootstrapClock(db, now)
			if test.revoked != nil {
				repository.bootstrapValidator = &revocationFence{err: test.revoked}
			}
			if test.planted != nil {
				plant(t, db, test.planted)
			}
			service := newSeriesCatalogueBootstrapTestService(t, NewSeriesRepository(repository), storeSuiteTime)
			if err := service.EnsureBootstrapCatalogue(ctx, dalSeriesCatalogueBootstrapRequest("root", storeSuiteTime)); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
			if listed, err := repository.ListSeries(ctx); err != nil || len(listed) != 0 {
				t.Errorf("catalogue = %+v, %v", listed, err)
			}
		})
	}
}

func TestSeriesCatalogueRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("series")
	repository := New(db)
	refused := errors.New("refused")
	for name, test := range map[string]struct {
		update func(*series.Series) error
		want   error
	}{
		"refused by caller": {func(*series.Series) error { return refused }, refused},
		"invalid Series":    {func(value *series.Series) error { value.Name = ""; return nil }, series.ErrInvalidSeries},
	} {
		if updated, err := repository.UpdateSeries(ctx, "a", test.update); !errors.Is(err, test.want) || updated != nil {
			t.Errorf("%s: update = %+v, %v", name, updated, err)
		}
	}
	if page, more, err := repository.ListSeriesPage(ctx, -1); err != series.ErrInvalidSeries || page != nil || more {
		t.Errorf("negative page = %+v, %t, %v", page, more, err)
	}
	if page, more, err := repository.ListSeriesPage(ctx, 1); err != nil || page == nil || len(page) != 0 || more {
		t.Errorf("page after the end = %+v, %t, %v", page, more, err)
	}

	plant(t, db, row(newPersistedSeriesSlugEntry("alias"), persistedSeriesSlug{SpaceID: "a"}))
	if value, err := repository.GetSeriesBySlug(ctx, "alias"); err != series.ErrInvalidSeries || value != nil {
		t.Errorf("Series by a foreign slug = %+v, %v", value, err)
	}

	// The aggregate is lost, but the catalogue still lists the Series.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return errors.Join(tx.Delete(ctx, seriesKey("a")), tx.Delete(ctx, seriesSlugKey("slug-a")))
	}); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateSeries(ctx, persistenceSeriesFixture("a", "slug-a")); err != series.ErrSeriesAlreadyExists {
		t.Errorf("create of a catalogued Series error = %v", err)
	}
}

func TestSeriesCatalogueManifestAndPageValidation(t *testing.T) {
	t.Parallel()
	for name, manifest := range map[string]persistedSeriesCatalogueManifest{
		"negative pages": {PageCount: -1}, "too many pages": {PageCount: maxSeriesCataloguePages + 1},
		"negative entries": {EntryCount: -1}, "too many entries": {EntryCount: maxSeriesCataloguePages*seriesCataloguePageSize + 1},
		"missing page": {EntryCount: 1},
	} {
		if validSeriesCatalogueManifest(&manifest) {
			t.Errorf("accepted a manifest with %s", name)
		}
	}
	entry := series.SeriesCatalogueEntry{SpaceID: "a", Slug: "slug", Name: "Name"}
	page := func(id series.SpaceID, entry series.SeriesCatalogueEntry) bool {
		return validSeriesCataloguePage(&persistedSeriesCataloguePage{SpaceIDs: []series.SpaceID{id}, Entries: []series.SeriesCatalogueEntry{entry}}, 0, 1)
	}
	if !page("a", entry) {
		t.Fatal("rejected a valid page")
	}
	noName, noSlug := entry, entry
	noName.Name, noSlug.Slug = "", ""
	if page("b", entry) || page("a", noName) || page("a", noSlug) || page("", series.SeriesCatalogueEntry{Slug: "slug", Name: "Name"}) {
		t.Error("accepted a page whose entries do not match its identifiers")
	}
}

// fullCatalogue is a catalogue that has no room for another page.
type fullCatalogue struct{}

func (fullCatalogue) Get(_ context.Context, value record.Record) error {
	value.SetError(nil)
	switch data := value.Data().(type) {
	case *persistedSeriesCatalogueManifest:
		*data = persistedSeriesCatalogueManifest{PageCount: maxSeriesCataloguePages, EntryCount: maxSeriesCataloguePages * seriesCataloguePageSize}
	case *persistedSeriesCataloguePage:
		for index := range seriesCataloguePageSize {
			id := series.SpaceID(rune('a' + index))
			data.SpaceIDs = append(data.SpaceIDs, id)
			data.Entries = append(data.Entries, series.SeriesCatalogueEntry{SpaceID: id, Slug: "slug", Name: "Name"})
		}
	}
	return nil
}

func TestSeriesCatalogueIsBounded(t *testing.T) {
	t.Parallel()
	if _, err := planSeriesCatalogueAppend(context.Background(), fullCatalogue{}, "new", series.ErrSeriesAlreadyExists); err != series.ErrInvalidSeries {
		t.Errorf("error = %v", err)
	}
}
