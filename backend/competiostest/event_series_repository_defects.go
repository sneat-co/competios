package competiostest

import (
	"context"

	"github.com/sneat-co/competios/backend/competios"
)

// EventSeriesRepositoryDefect names one invariant a deliberately broken store
// violates. A conformance suite that passes a defective store proves nothing,
// so each defect is asserted to produce at least one reported violation.
type EventSeriesRepositoryDefect string

const (
	// SeriesDefectReplaysAsCreated reports every replay as a first commit, the
	// shape that turns one retried organiser click into a Series whose totals
	// counted the same Event twice.
	SeriesDefectReplaysAsCreated EventSeriesRepositoryDefect = "replays-as-created"
	// SeriesDefectMovesTotalsOnHistoricalAdd applies an excluded historical
	// edition's delta anyway, which is the retroactive rewrite of a standing
	// leaderboard the non-retroactive rule exists to prevent.
	SeriesDefectMovesTotalsOnHistoricalAdd EventSeriesRepositoryDefect = "moves-totals-on-historical-add"
	// SeriesDefectForgetsAttachmentIndex loses the durable (Event → attachment)
	// answer, so reattachment stops being a decision and becomes a race.
	SeriesDefectForgetsAttachmentIndex EventSeriesRepositoryDefect = "forgets-attachment-index"
)

// WithEventSeriesRepositoryDefect decorates a correct store with one defect. It
// lives beside the suite rather than in a repository package so both memory and
// Firestore assert the suite's teeth against the same fakes.
func WithEventSeriesRepositoryDefect(harness EventSeriesRepositoryHarness, defect EventSeriesRepositoryDefect) EventSeriesRepositoryHarness {
	return &defectiveEventSeriesRepository{EventSeriesRepositoryHarness: harness, defect: defect}
}

type defectiveEventSeriesRepository struct {
	EventSeriesRepositoryHarness
	defect EventSeriesRepositoryDefect
}

func (r *defectiveEventSeriesRepository) CreateSeriesFromEvent(
	ctx context.Context,
	creation competios.SeriesCreationFromEvent,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	series, event, attachment, created, err := r.EventSeriesRepositoryHarness.CreateSeriesFromEvent(ctx, creation)
	if err == nil && r.defect == SeriesDefectReplaysAsCreated {
		created = true
	}
	return series, event, attachment, created, err
}

func (r *defectiveEventSeriesRepository) AttachEventToSeries(
	ctx context.Context,
	addition competios.SeriesEditionAddition,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	series, event, attachment, created, err := r.EventSeriesRepositoryHarness.AttachEventToSeries(ctx, addition)
	if err != nil {
		return series, event, attachment, created, err
	}
	switch r.defect {
	case SeriesDefectReplaysAsCreated:
		created = true
	case SeriesDefectMovesTotalsOnHistoricalAdd:
		if series.Series != nil {
			applied := attachment.Contribution
			applied.Disposition = competios.SeriesTotalsSeededFirstEdition
			if totals, applyErr := competios.ApplySeriesContribution(series.Series.Totals, applied); applyErr == nil {
				series.Series.Totals = totals
			}
		}
	}
	return series, event, attachment, created, err
}

func (r *defectiveEventSeriesRepository) GetEventSeriesAttachment(ctx context.Context, id competios.EventID) (competios.SeriesEditionAttachment, error) {
	if r.defect == SeriesDefectForgetsAttachmentIndex {
		return competios.SeriesEditionAttachment{}, competios.ErrSeriesNotFound
	}
	return r.EventSeriesRepositoryHarness.GetEventSeriesAttachment(ctx, id)
}
