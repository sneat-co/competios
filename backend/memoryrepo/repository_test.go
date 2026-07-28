package memoryrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New()
	}) {
		t.Error(violation)
	}
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "tamper-owner", SpaceID: "tamper-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "tamper-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "tamper-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := matchups.DraftSubmitCommand{CommandID: "tamper-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	repository.mu.Lock()
	draft := repository.state.drafts[start.DraftID]
	competition := repository.state.competitions[submitted.CompetitionID]
	input := matchups.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := matchups.NewCompetitionFromDraftSubmission(input, submit.CommandID)
	if err != nil {
		repository.mu.Unlock()
		t.Fatal(err)
	}
	if err := tampered.Validate(); err != nil {
		repository.mu.Unlock()
		t.Fatal(err)
	}
	repository.state.competitions[submitted.CompetitionID] = tampered
	if draft == nil {
		repository.mu.Unlock()
		t.Fatal("submitted draft was not persisted")
	}
	repository.mu.Unlock()

	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	}) {
		t.Error(violation)
	}
}
