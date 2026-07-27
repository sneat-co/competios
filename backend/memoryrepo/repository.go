package memoryrepo

import (
	"context"
	"sync"

	"github.com/sneat-co/matchups/backend/matchups"
)

type Repository struct {
	mu           sync.RWMutex
	competitions map[matchups.CompetitionID]*matchups.Competition
}

func New() *Repository {
	return &Repository{
		competitions: make(map[matchups.CompetitionID]*matchups.Competition),
	}
}

func (r *Repository) Create(_ context.Context, competition *matchups.Competition) error {
	if competition == nil || competition.ID == "" {
		return matchups.ErrInvalidCompetition
	}
	clone, err := matchups.CloneCompetition(competition)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.competitions[competition.ID]; exists {
		return matchups.ErrCompetitionAlreadyExists
	}
	r.competitions[competition.ID] = clone
	return nil
}

func (r *Repository) Get(
	_ context.Context,
	competitionID matchups.CompetitionID,
) (*matchups.Competition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	competition, exists := r.competitions[competitionID]
	if !exists {
		return nil, matchups.ErrCompetitionNotFound
	}
	return matchups.CloneCompetition(competition)
}

func (r *Repository) Update(
	_ context.Context,
	competitionID matchups.CompetitionID,
	update func(competition *matchups.Competition) error,
) (*matchups.Competition, error) {
	if update == nil {
		return nil, matchups.ErrInvalidCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.competitions[competitionID]
	if !exists {
		return nil, matchups.ErrCompetitionNotFound
	}
	candidate, err := matchups.CloneCompetition(stored)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	committed, err := matchups.CloneCompetition(candidate)
	if err != nil {
		return nil, err
	}
	r.competitions[competitionID] = committed
	return matchups.CloneCompetition(committed)
}

var _ matchups.Repository = (*Repository)(nil)
