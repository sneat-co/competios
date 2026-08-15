package competiostest

import (
	"context"

	"github.com/sneat-co/competios/backend/competios"
)

// EventRepositoryDefect names one invariant a deliberately broken store
// violates. A conformance suite that passes a defective store proves nothing,
// so each defect is asserted to produce at least one reported violation.
type EventRepositoryDefect string

const (
	// EventDefectReplaysAsCreated reports every replay as a first commit, the
	// shape that turns one retried organiser click into two Events.
	EventDefectReplaysAsCreated EventRepositoryDefect = "replays-as-created"
	// EventDefectLeaksDraftsPublicly serves unpublished Events to the
	// anonymous projection.
	EventDefectLeaksDraftsPublicly EventRepositoryDefect = "leaks-drafts-publicly"
	// EventDefectForgetsCompetitionMapping loses the reverse mapping, so the
	// Competition a Tournament wraps can no longer be resolved.
	EventDefectForgetsCompetitionMapping EventRepositoryDefect = "forgets-competition-mapping"
)

// WithEventRepositoryDefect decorates a correct store with one defect. It lives
// beside the suite rather than in a repository package so both memory and
// Firestore assert the suite's teeth against the same fakes.
func WithEventRepositoryDefect(harness EventRepositoryHarness, defect EventRepositoryDefect) EventRepositoryHarness {
	return &defectiveEventRepository{EventRepositoryHarness: harness, defect: defect}
}

type defectiveEventRepository struct {
	EventRepositoryHarness
	defect EventRepositoryDefect
	seen   []competios.EventID
}

func (r *defectiveEventRepository) CreateEvent(
	ctx context.Context,
	creation competios.EventCreation,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	event, tournament, stored, created, err := r.EventRepositoryHarness.CreateEvent(ctx, creation, competition, receipt)
	if err == nil {
		r.seen = append(r.seen, event.Event.ID)
		if r.defect == EventDefectReplaysAsCreated {
			created = true
		}
	}
	return event, tournament, stored, created, err
}

func (r *defectiveEventRepository) ListPublishedEvents(ctx context.Context) ([]competios.EventRecord, error) {
	if r.defect != EventDefectLeaksDraftsPublicly {
		return r.EventRepositoryHarness.ListPublishedEvents(ctx)
	}
	result := make([]competios.EventRecord, 0, len(r.seen))
	for _, id := range r.seen {
		record, err := r.EventRepositoryHarness.GetEvent(ctx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}

func (r *defectiveEventRepository) GetTournamentByCompetition(ctx context.Context, id competios.CompetitionID) (competios.TournamentRecord, error) {
	if r.defect == EventDefectForgetsCompetitionMapping {
		return competios.TournamentRecord{}, competios.ErrTournamentNotFound
	}
	return r.EventRepositoryHarness.GetTournamentByCompetition(ctx, id)
}
