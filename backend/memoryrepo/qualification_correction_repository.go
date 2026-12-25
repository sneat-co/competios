package memoryrepo

import (
	"context"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// AtomicQualificationRepository composes the memory competition and
// qualification stores into the same critical section. It exists so the
// in-memory adapter exercises the exact protected correction contract rather
// than making a detached ledger update look valid in tests.
type AtomicQualificationRepository struct {
	*QualificationRepository
	competitions *Repository
	mu           sync.Mutex
}

func NewAtomicQualificationRepository(competitions *Repository) *AtomicQualificationRepository {
	return &AtomicQualificationRepository{QualificationRepository: NewQualificationRepository(), competitions: competitions}
}

func (r *AtomicQualificationRepository) HasStartedContest(ctx context.Context, target competios.CompetitionID) (bool, error) {
	if r == nil || r.competitions == nil {
		return false, competios.ErrPortNotConfigured
	}
	competition, err := r.competitions.Get(ctx, target)
	if err != nil {
		return false, err
	}
	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			if !contest.StartedAt.IsZero() || contest.Status == competios.ContestStatusStarted {
				return true, nil
			}
		}
	}
	return false, nil
}

// UpdateQualificationStateWithCompetitionVersionFence keeps the qualification
// append and the organiser's observed Competition revision under one memory
// critical section. It is the conformance counterpart of the Firestore
// serializable transaction, not an optimistic preflight.
func (r *AtomicQualificationRepository) UpdateQualificationStateWithCompetitionVersionFence(_ context.Context, target competios.CompetitionID, expected int64, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	if r == nil || r.competitions == nil || expected < 1 || update == nil || target == "" {
		return nil, competios.ErrInvalidQualification
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions.mu.Lock()
	defer r.competitions.mu.Unlock()
	r.QualificationRepository.mu.Lock()
	defer r.QualificationRepository.mu.Unlock()
	competition := r.competitions.state.competitions[target]
	if competition == nil {
		return nil, competios.ErrCompetitionNotFound
	}
	if competition.Version != expected {
		return nil, competios.ErrCompetitionStaleVersion
	}
	return r.reviseLocked(target, update)
}

func (r *AtomicQualificationRepository) LockQualifiedEventRoster(_ context.Context, command competios.EventRosterLockCommand, update func(*competios.QualificationState) error) (competios.EnrollOutcome, error) {
	if r == nil || r.competitions == nil || update == nil || command.Roster.TargetCompetitionID == "" {
		return competios.EnrollOutcome{}, competios.ErrPortNotConfigured
	}
	return reviseTarget(r, command.Roster.TargetCompetitionID, func(competition *competios.Competition, state *competios.QualificationState) (competios.EnrollOutcome, error) {
		if err := update(state); err != nil {
			return competios.EnrollOutcome{}, err
		}
		return competios.LockQualifiedEventRoster(competition, &state.EventRosters, command)
	})
}

func (r *AtomicQualificationRepository) CorrectQualifiedEventRoster(_ context.Context, command competios.QualifiedEventRosterCorrectionCommand, now time.Time) (competios.QualifiedEventRosterCorrectionOutcome, error) {
	if r == nil || r.competitions == nil || command.Qualification.TargetCompetitionID == "" {
		return competios.QualifiedEventRosterCorrectionOutcome{}, competios.ErrPortNotConfigured
	}
	return reviseTarget(r, command.Qualification.TargetCompetitionID, func(competition *competios.Competition, state *competios.QualificationState) (competios.QualifiedEventRosterCorrectionOutcome, error) {
		return competios.ApplyQualifiedEventRosterCorrection(competition, state, command, now)
	})
}

// reviseTarget commits the next revisions of a Competition and of its
// qualification ledger together, or neither.
func reviseTarget[Outcome any](
	r *AtomicQualificationRepository,
	target competios.CompetitionID,
	update func(*competios.Competition, *competios.QualificationState) (Outcome, error),
) (outcome Outcome, err error) {
	var none Outcome
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions.mu.Lock()
	defer r.competitions.mu.Unlock()
	r.QualificationRepository.mu.Lock()
	defer r.QualificationRepository.mu.Unlock()
	stored, exists := r.competitions.state.competitions[target]
	if !exists {
		return none, competios.ErrCompetitionNotFound
	}
	var state *competios.QualificationState
	competition, err := revise(stored, competios.CloneCompetition, (*competios.Competition).Validate, func(candidate *competios.Competition) error {
		var err error
		state, err = revise(r.stateLocked(target), competios.CloneQualificationState, (*competios.QualificationState).Validate,
			func(ledger *competios.QualificationState) (err error) {
				outcome, err = update(candidate, ledger)
				return err
			})
		return err
	})
	if err != nil {
		return none, err
	}
	r.competitions.state.competitions[target], r.states[target] = competition, state
	return outcome, nil
}

var _ competios.QualificationRosterCorrector = (*AtomicQualificationRepository)(nil)
var _ competios.QualificationEntryLocker = (*AtomicQualificationRepository)(nil)
var _ competios.QualificationCompetitionVersionFence = (*AtomicQualificationRepository)(nil)
var _ competios.TargetContestState = (*AtomicQualificationRepository)(nil)
