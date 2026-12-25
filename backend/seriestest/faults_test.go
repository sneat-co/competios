package seriestest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

type faultyLedger struct {
	series.ReferenceBootstrapLedger
	script *faulttest.Script
}

func (l faultyLedger) ClaimReferenceBootstrap(ctx context.Context, claim series.ReferenceBootstrapClaim, authority series.ReferenceBootstrapAuthorityReservation) error {
	return l.script.Result("ClaimReferenceBootstrap", l.ReferenceBootstrapLedger.ClaimReferenceBootstrap(ctx, claim, authority))
}

type faultyEditions struct {
	seriestest.EditionStorage
	script *faulttest.Script
}

func (r faultyEditions) EnsureEdition(ctx context.Context, edition series.Edition, at time.Time) (series.Edition, bool, error) {
	value, created, refusal := r.EditionStorage.EnsureEdition(ctx, edition, at)
	err := r.script.Result("EnsureEdition", refusal)
	if refusal != nil && err == nil {
		return edition, true, nil // a convincing wrong answer, not an empty one
	}
	return value, created, err
}
func (r faultyEditions) EnsureEditionTargetCompetition(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID, binding series.EditionCompetitionBinding, competition *competios.Competition, receipt competios.CompetitionCreationReceipt) (*competios.Competition, bool, error) {
	value, created, err := r.EditionStorage.EnsureEditionTargetCompetition(ctx, spaceID, editionID, binding, competition, receipt)
	return value, created, r.script.Result("EnsureEditionTargetCompetition", err)
}
func (r faultyEditions) GetEditionBySlug(ctx context.Context, spaceID series.SpaceID, slug string) (series.EditionSummary, error) {
	value, err := r.EditionStorage.GetEditionBySlug(ctx, spaceID, slug)
	return value, r.script.Result("GetEditionBySlug", err)
}
func (r faultyEditions) ListEditionSummaries(ctx context.Context, spaceID series.SpaceID, token string, limit int) (series.EditionSummaryPage, error) {
	value, err := r.EditionStorage.ListEditionSummaries(ctx, spaceID, token, limit)
	return value, r.script.Result("ListEditionSummaries", err)
}
func (r faultyEditions) GetCompetitionSeriesReference(ctx context.Context, id competios.CompetitionID) (series.CompetitionSeriesReference, error) {
	value, err := r.EditionStorage.GetCompetitionSeriesReference(ctx, id)
	return value, r.script.Result("GetCompetitionSeriesReference", err)
}

type faultyCatalogue struct {
	series.Repository
	script *faulttest.Script
}

func (r faultyCatalogue) Create(ctx context.Context, value *series.Series) error {
	return r.script.Result("Create", r.Repository.Create(ctx, value))
}
func (r faultyCatalogue) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	value, err := r.Repository.ListSeriesCataloguePage(ctx, cursor, limit)
	return value, r.script.Result("ListSeriesCataloguePage", err)
}
func (r faultyCatalogue) ScanPrivateDataRedactionDue(ctx context.Context, before time.Time, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionScan, error) {
	value, err := r.Repository.ScanPrivateDataRedactionDue(ctx, before, cursor, limit)
	return value, r.script.Result("ScanPrivateDataRedactionDue", err)
}

var catalogueNow = time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

func TestSeriesConformanceSuitesNoticeEveryWrongAnswer(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]func(*faulttest.Script) error{
		"ledger": func(script *faulttest.Script) error {
			return errors.Join(seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
				if script.Result("factory", nil) != nil {
					return nil
				}
				return faultyLedger{seriesmemory.NewReferenceBootstrapLedger(), script}
			})...)
		},
		"editions": func(script *faulttest.Script) error {
			return errors.Join(seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
				if script.Result("factory", nil) != nil {
					return nil
				}
				return faultyEditions{seriesmemory.NewEditionRepository(clock), script}
			})...)
		},
		"catalogue": func(script *faulttest.Script) error {
			return seriestest.CheckSeriesCatalogueRepository(context.Background(), faultyCatalogue{seriesmemory.NewRepository(), script}, catalogueNow)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			faulttest.EveryCall(t, faulttest.Invert, check)
		})
	}
	if len(seriestest.CheckReferenceBootstrapLedger(nil)) == 0 || len(seriestest.CheckEditionRepository(nil)) == 0 || seriestest.CheckSeriesCatalogueRepository(context.Background(), nil, catalogueNow) == nil {
		t.Error("a suite ran without an implementation")
	}
}

// blankCatalogue lists entries without the fields a catalogue must show, or
// drops the last entry of each page.
type blankCatalogue struct {
	series.Repository
	drop bool
}

func (r blankCatalogue) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	page, err := r.Repository.ListSeriesCataloguePage(ctx, cursor, limit)
	if len(page.Entries) > 0 {
		if r.drop {
			page.Entries = page.Entries[1:]
		} else {
			page.Entries[0].Name = ""
		}
	}
	return page, err
}

func TestSeriesCatalogueConformanceChecksEntries(t *testing.T) {
	t.Parallel()
	for _, drop := range []bool{false, true} {
		if err := seriestest.CheckSeriesCatalogueRepository(context.Background(), blankCatalogue{seriesmemory.NewRepository(), drop}, catalogueNow); err == nil {
			t.Errorf("accepted a defective page, drop=%v", drop)
		}
	}
}

func TestEditionsFixtureServesOnlyItsConfiguredDocuments(t *testing.T) {
	t.Parallel()
	ctx, denied := context.Background(), errors.New("denied")
	current, err := (&seriestest.Editions{}).CurrentApplicationPrivacyNotice(ctx, "space")
	if err != nil || current.Version != "application-privacy-v1" || len(current.Blocks) == 0 {
		t.Fatalf("notice=%+v err=%v", current, err)
	}
	custom := &seriestest.Editions{NoticeVersion: "v2", TermsVersion: "shared", TermsVersions: map[series.EditionID]string{"edition": "own"}}
	if _, err := custom.ApplicationPrivacyNotice(ctx, "space", "application-privacy-v1"); !errors.Is(err, series.ErrInvalidCommand) {
		t.Errorf("superseded notice err=%v", err)
	}
	if document, err := custom.ParticipationRequirements(ctx, "space", "edition", "own"); err != nil || document.Version != "own" {
		t.Errorf("terms=%+v err=%v", document, err)
	}
	if _, err := custom.ParticipationRequirements(ctx, "space", "other", "shared"); !errors.Is(err, series.ErrInvalidCommand) {
		t.Errorf("terms of an unlisted edition err=%v", err)
	}
	if _, err := (&seriestest.Editions{NoticeErr: denied}).ApplicationPrivacyNotice(ctx, "space", "v"); !errors.Is(err, denied) {
		t.Errorf("notice failure err=%v", err)
	}
	if _, err := (&seriestest.Editions{TermsErr: denied}).ParticipationRequirements(ctx, "space", "edition", "v"); !errors.Is(err, denied) {
		t.Errorf("terms failure err=%v", err)
	}
	spaces := &seriestest.Spaces{}
	if err := spaces.VerifyTournamentSeriesSpace(ctx, "space"); err != nil {
		t.Errorf("space err=%v", err)
	}
}
