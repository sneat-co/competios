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
	state := r.states[target]
	if state == nil {
		state = &competios.QualificationState{TargetCompetitionID: target, Receipts: map[string]competios.QualificationCommandReceipt{}}
	}
	candidate, err := competios.CloneQualificationState(state)
	if err != nil {
		return nil, err
	}
	if err = update(candidate); err != nil {
		return nil, err
	}
	if err = candidate.Validate(); err != nil {
		return nil, err
	}
	committed, err := competios.CloneQualificationState(candidate)
	if err != nil {
		return nil, err
	}
	r.states[target] = committed
	return competios.CloneQualificationState(committed)
}

func (r *AtomicQualificationRepository) LockQualifiedEventRoster(_ context.Context, command competios.EventRosterLockCommand, update func(*competios.QualificationState) error) (competios.EnrollOutcome, error) {
	if r == nil || r.competitions == nil || update == nil || command.Roster.TargetCompetitionID == "" {
		return competios.EnrollOutcome{}, competios.ErrPortNotConfigured
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions.mu.Lock()
	defer r.competitions.mu.Unlock()
	r.QualificationRepository.mu.Lock()
	defer r.QualificationRepository.mu.Unlock()
	competition, exists := r.competitions.state.competitions[command.Roster.TargetCompetitionID]
	if !exists {
		return competios.EnrollOutcome{}, competios.ErrCompetitionNotFound
	}
	competitionCandidate, err := competios.CloneCompetition(competition)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	state := r.states[command.Roster.TargetCompetitionID]
	if state == nil {
		state = &competios.QualificationState{TargetCompetitionID: command.Roster.TargetCompetitionID, Receipts: map[string]competios.QualificationCommandReceipt{}}
	}
	stateCandidate, err := competios.CloneQualificationState(state)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	if err := update(stateCandidate); err != nil {
		return competios.EnrollOutcome{}, err
	}
	outcome, err := competios.LockQualifiedEventRoster(competitionCandidate, &stateCandidate.EventRosters, command)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	if err := competitionCandidate.Validate(); err != nil {
		return competios.EnrollOutcome{}, err
	}
	if err := stateCandidate.Validate(); err != nil {
		return competios.EnrollOutcome{}, err
	}
	r.competitions.state.competitions[competitionCandidate.ID], err = competios.CloneCompetition(competitionCandidate)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	r.states[stateCandidate.TargetCompetitionID], err = competios.CloneQualificationState(stateCandidate)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	return outcome, nil
}

func (r *AtomicQualificationRepository) CorrectQualifiedEventRoster(_ context.Context, command competios.QualifiedEventRosterCorrectionCommand, now time.Time) (competios.QualifiedEventRosterCorrectionOutcome, error) {
	if r == nil || r.competitions == nil || command.Qualification.TargetCompetitionID == "" {
		return competios.QualifiedEventRosterCorrectionOutcome{}, competios.ErrPortNotConfigured
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions.mu.Lock()
	defer r.competitions.mu.Unlock()
	r.QualificationRepository.mu.Lock()
	defer r.QualificationRepository.mu.Unlock()
	storedCompetition, exists := r.competitions.state.competitions[command.Qualification.TargetCompetitionID]
	if !exists {
		return competios.QualifiedEventRosterCorrectionOutcome{}, competios.ErrCompetitionNotFound
	}
	competition, err := competios.CloneCompetition(storedCompetition)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	storedState := r.states[command.Qualification.TargetCompetitionID]
	if storedState == nil {
		storedState = &competios.QualificationState{TargetCompetitionID: command.Qualification.TargetCompetitionID, Receipts: map[string]competios.QualificationCommandReceipt{}}
	}
	state, err := competios.CloneQualificationState(storedState)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	outcome, err := competios.ApplyQualifiedEventRosterCorrection(competition, state, command, now)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	if err := competition.Validate(); err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	if err := state.Validate(); err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	committedCompetition, err := competios.CloneCompetition(competition)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	committedState, err := competios.CloneQualificationState(state)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	r.competitions.state.competitions[competition.ID] = committedCompetition
	r.states[state.TargetCompetitionID] = committedState
	return outcome, nil
}

var _ competios.QualificationRosterCorrector = (*AtomicQualificationRepository)(nil)
var _ competios.QualificationEntryLocker = (*AtomicQualificationRepository)(nil)
var _ competios.QualificationCompetitionVersionFence = (*AtomicQualificationRepository)(nil)
var _ competios.TargetContestState = (*AtomicQualificationRepository)(nil)
