package seriestest

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

type nonConformingEditionRepository struct{}

func (nonConformingEditionRepository) EnsureEdition(_ context.Context, edition series.Edition, _ time.Time) (series.Edition, bool, error) {
	return edition, true, nil
}

func (nonConformingEditionRepository) EnsureEditionTargetCompetition(_ context.Context, _ series.SpaceID, _ series.EditionID, _ series.EditionCompetitionBinding, competition *competios.Competition, _ competios.CompetitionCreationReceipt) (*competios.Competition, bool, error) {
	return competition, true, nil
}

func (nonConformingEditionRepository) GetEdition(context.Context, series.SpaceID, series.EditionID) (series.Edition, error) {
	return series.Edition{}, nil
}

func (nonConformingEditionRepository) GetEditionBySlug(context.Context, series.SpaceID, string) (series.EditionSummary, error) {
	return series.EditionSummary{}, nil
}

func (nonConformingEditionRepository) ListEditionSummaries(context.Context, series.SpaceID, string, int) (series.EditionSummaryPage, error) {
	return series.EditionSummaryPage{}, nil
}

func (nonConformingEditionRepository) GetCompetitionSeriesReference(context.Context, competios.CompetitionID) (series.CompetitionSeriesReference, error) {
	return series.CompetitionSeriesReference{SeriesSpaceID: "series-space", EditionID: "edition-a"}, nil
}

func TestEditionRepositoryConformanceRejectsNonConformingAdapter(t *testing.T) {
	violations := CheckEditionRepository(func(func() time.Time) EditionStorage {
		return nonConformingEditionRepository{}
	})
	if len(violations) == 0 {
		t.Fatal("non-conforming Edition repository passed conformance")
	}
}
