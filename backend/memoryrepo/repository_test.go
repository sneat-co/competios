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

func TestSubmittedCompetitionSourceAssociationFailsClosed(t *testing.T) {
	ctx := context.Background()
	principal := matchups.DraftPrincipal{Subject: "source-owner", SpaceID: "source-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)

	for _, test := range []struct {
		name    string
		corrupt func(*Repository, matchups.CompetitionID)
	}{
		{
			name: "source draft deleted",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				delete(repository.state.drafts, repository.state.competitionSourceDrafts[competitionID])
			},
		},
		{
			name: "source draft terms changed",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				draft := repository.state.drafts[repository.state.competitionSourceDrafts[competitionID]]
				draft.Content.Title = "tampered source terms"
			},
		},
		{
			name: "association deleted",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				delete(repository.state.competitionSourceDrafts, competitionID)
			},
		},
		{
			name: "association points to non submitted draft",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				active, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
					ID: "active-source", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID,
					RulesetVersion: "v1", CreatedAt: now,
				})
				if err != nil {
					panic(err)
				}
				repository.state.drafts[active.ID] = active
				repository.state.competitionSourceDrafts[competitionID] = "active-source"
			},
		},
		{
			name: "association pointer damaged",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				repository.state.competitionSourceDrafts[competitionID] = "bad/source"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := New()
			start := matchups.StartOrResumeDraftCommand{CommandID: "source-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "source-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			submitted, err := repository.SubmitDraft(ctx, matchups.DraftSubmitCommand{CommandID: "source-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}

			repository.mu.Lock()
			test.corrupt(repository, submitted.CompetitionID)
			repository.mu.Unlock()

			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.Update(ctx, submitted.CompetitionID, func(*matchups.Competition) error { return nil }); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestLegacySourceLessDraftCompetitionFailsClosed(t *testing.T) {
	ctx := context.Background()
	repository := New()
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               matchups.DraftCompetitionID("legacy-source-less"),
		Name:             "Legacy source-less cup",
		OwnerSpaceID:     "legacy-space",
		GameID:           "legacy-game",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindIndividual,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	repository.mu.Lock()
	repository.state.competitions[competition.ID] = competition
	repository.mu.Unlock()

	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestCloneStatePreservesCompetitionSourceAssociation(t *testing.T) {
	state := repositoryState{
		competitions:            map[matchups.CompetitionID]*matchups.Competition{},
		drafts:                  map[matchups.DraftID]*matchups.Draft{},
		competitionSourceDrafts: map[matchups.CompetitionID]matchups.DraftID{"competition-draft-source": "source"},
		primaryDrafts:           map[draftSlotKey]matchups.DraftID{},
		startReceipts:           map[draftReceiptKey]matchups.DraftStartReceipt{},
	}
	clone, err := cloneState(state)
	if err != nil {
		t.Fatal(err)
	}
	clone.competitionSourceDrafts["competition-draft-source"] = "changed"
	if state.competitionSourceDrafts["competition-draft-source"] != "source" {
		t.Fatal("cloneState leaked competition source association storage")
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
