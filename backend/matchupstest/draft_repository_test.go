package matchupstest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

// unsafeDraftRepository deliberately persists a submitted draft before its
// competition and gives every normal start a new draft. The shared suite must
// reject both partial-submit and duplicate-primary behaviour.
type unsafeDraftRepository struct {
	mu           sync.Mutex
	drafts       map[matchups.DraftID]*matchups.Draft
	competitions map[matchups.CompetitionID]*matchups.Competition
}

func (r *unsafeDraftRepository) StartOrResumeDraft(_ context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	draft, err := matchups.NewDraft(matchups.NewDraftInput{ID: command.DraftID, OwnerSubject: command.Principal.Subject, OwnerSpaceID: command.Principal.SpaceID, GameID: command.GameID, RulesetVersion: command.RulesetVersion, CreatedAt: now})
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	r.drafts[draft.ID] = draft
	return matchups.StartOrResumeDraftOutcome{DraftID: draft.ID, AggregateVersion: draft.AggregateVersion, ContentRevision: draft.ContentRevision, ExpiresAt: draft.ExpiresAt}, nil
}

func (r *unsafeDraftRepository) GetDraft(_ context.Context, _ matchups.DraftPrincipal, draftID matchups.DraftID, _ time.Time) (*matchups.Draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return matchups.CloneDraft(r.drafts[draftID])
}

func (r *unsafeDraftRepository) ListDrafts(_ context.Context, _ matchups.DraftPrincipal, _ time.Time) ([]*matchups.Draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]*matchups.Draft, 0, len(r.drafts))
	for _, draft := range r.drafts {
		clone, err := matchups.CloneDraft(draft)
		if err != nil {
			return nil, err
		}
		result = append(result, clone)
	}
	return result, nil
}

func (r *unsafeDraftRepository) UpdateDraft(_ context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drafts[command.Target].Update(command, now)
}

func (r *unsafeDraftRepository) AbandonDraft(_ context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drafts[command.Target].Abandon(command, now)
}

func (r *unsafeDraftRepository) SubmitDraft(_ context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	submission, err := r.drafts[command.Target].Submit(command, now)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return matchups.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: submission.Outcome.CompetitionID}, nil
}

func (r *unsafeDraftRepository) Create(_ context.Context, competition *matchups.Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.competitions[competition.ID] = competition
	return nil
}

func (r *unsafeDraftRepository) Get(_ context.Context, competitionID matchups.CompetitionID) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	competition := r.competitions[competitionID]
	if competition == nil {
		return nil, matchups.ErrCompetitionNotFound
	}
	return matchups.CloneCompetition(competition)
}

func (r *unsafeDraftRepository) Update(_ context.Context, competitionID matchups.CompetitionID, update func(*matchups.Competition) error) (*matchups.Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	competition := r.competitions[competitionID]
	if competition == nil {
		return nil, matchups.ErrCompetitionNotFound
	}
	return competition, update(competition)
}

func TestDraftRepositoryConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckDraftRepository(func(func(string) error) matchups.DraftRepository {
		return &unsafeDraftRepository{drafts: make(map[matchups.DraftID]*matchups.Draft), competitions: make(map[matchups.CompetitionID]*matchups.Competition)}
	})
	if len(violations) < 3 {
		t.Fatalf("unsafe draft repository produced %d violations, want at least 3: %v", len(violations), violations)
	}
}

func TestDraftRepositoryConformanceAcceptsMemoryImplementation(t *testing.T) {
	violations := CheckDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	})
	if len(violations) != 0 {
		t.Fatalf("memory draft repository violations = %v", violations)
	}
}
