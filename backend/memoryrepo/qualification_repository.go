package memoryrepo

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// QualificationRepository is a race-safe, serializable conformance adapter
// for the qualification ledger. It intentionally does not share mutable state
// with competition persistence, so callers must wire a production transaction
// spanning the same target competition boundary.
type QualificationRepository struct {
	mu     sync.RWMutex
	states map[competios.CompetitionID]*competios.QualificationState
}

func NewQualificationRepository() *QualificationRepository {
	return &QualificationRepository{states: make(map[competios.CompetitionID]*competios.QualificationState)}
}

func (r *QualificationRepository) GetQualificationState(
	_ context.Context,
	target competios.CompetitionID,
) (*competios.QualificationState, error) {
	if target == "" {
		return nil, competios.ErrInvalidQualification
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return competios.CloneQualificationState(r.stateLocked(target))
}

func (r *QualificationRepository) UpdateQualificationState(
	_ context.Context,
	target competios.CompetitionID,
	update func(*competios.QualificationState) error,
) (*competios.QualificationState, error) {
	if target == "" || update == nil {
		return nil, competios.ErrInvalidQualification
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reviseLocked(target, update)
}

func (r *QualificationRepository) reviseLocked(target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	committed, err := revise(r.stateLocked(target), competios.CloneQualificationState, (*competios.QualificationState).Validate, update)
	if err != nil {
		return nil, err
	}
	r.states[target] = committed
	return competios.CloneQualificationState(committed)
}

// stateLocked returns the stored ledger of a Competition, or an empty one.
func (r *QualificationRepository) stateLocked(target competios.CompetitionID) *competios.QualificationState {
	if state := r.states[target]; state != nil {
		return state
	}
	return &competios.QualificationState{TargetCompetitionID: target, Receipts: make(map[string]competios.QualificationCommandReceipt)}
}

func (r *QualificationRepository) ListPendingQualificationOutboxTargets(_ context.Context, limit int) ([]competios.QualificationOutboxTarget, error) {
	if limit < 1 || limit > competios.MaxQualificationOutboxRepairTargets {
		return nil, competios.ErrInvalidQualification
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.states))
	for target := range r.states {
		keys = append(keys, string(target))
	}
	sort.Strings(keys)
	targets := make([]competios.QualificationOutboxTarget, 0, limit)
	for _, key := range keys {
		state := r.states[competios.CompetitionID(key)]
		if err := state.Validate(); err != nil {
			return nil, err
		}
		pending := 0
		for _, item := range state.Outbox {
			if item.DeliveredAt.IsZero() {
				pending++
			}
		}
		if pending > 0 {
			targets = append(targets, competios.QualificationOutboxTarget{CompetitionID: state.TargetCompetitionID, PendingCount: pending})
			if len(targets) == limit {
				break
			}
		}
	}
	return targets, nil
}

func (r *QualificationRepository) MarkQualificationOutboxDelivered(ctx context.Context, target competios.CompetitionID, relationID competios.QualificationRelationID, deliveredAt time.Time) error {
	if relationID == "" || deliveredAt.IsZero() {
		return competios.ErrInvalidQualification
	}
	_, err := r.UpdateQualificationState(ctx, target, func(state *competios.QualificationState) error {
		for i := range state.Outbox {
			if state.Outbox[i].Relation.ID == relationID {
				if deliveredAt.Before(state.Outbox[i].Relation.CreatedAt) {
					return competios.ErrInvalidQualification
				}
				if state.Outbox[i].DeliveredAt.IsZero() {
					state.Outbox[i].DeliveredAt = deliveredAt.UTC()
				}
				return nil
			}
		}
		return competios.ErrInvalidQualification
	})
	return err
}

func (*QualificationRepository) BackfillLegacyQualificationOutboxIndexes(context.Context, int) error {
	return nil
}

// The in-memory adapter has no target competition aggregate. It preserves the
// callback/receipt contract for domain tests; production uses the DAL adapter's
// transaction-bound fence to prove the adjudication ID.
func (r *QualificationRepository) UpdateQualificationStateWithCorrectionFence(ctx context.Context, command competios.QualificationCommand, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	if command.AdjudicationID == "" {
		return nil, competios.ErrInvalidQualification
	}
	return r.UpdateQualificationState(ctx, command.TargetCompetitionID, update)
}

var _ competios.QualificationOutboxRepairRepository = (*QualificationRepository)(nil)
