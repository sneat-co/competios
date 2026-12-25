package seriesmemory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

func TestGetCompetitionSeriesReferenceRejectsEveryBrokenEdge(t *testing.T) {
	for _, test := range []struct {
		name    string
		corrupt func(*EditionRepository, competios.CompetitionID)
	}{
		{name: "missing forward edge", corrupt: func(repository *EditionRepository, _ competios.CompetitionID) {
			edition := repository.editions[editionKey("series-space", "edition")]
			edition.Target = nil
			repository.editions[editionKey("series-space", "edition")] = edition
		}},
		{name: "wrong inverse edge", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			repository.targets[competitionID] = series.CompetitionSeriesReference{SeriesSpaceID: "series-space", EditionID: "other-edition"}
		}},
		{name: "missing Competition", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			delete(repository.competitions, competitionID)
		}},
		{name: "missing creation receipt", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			delete(repository.receipts, competitionID)
		}},
		{name: "missing public slug edge", corrupt: func(repository *EditionRepository, _ competios.CompetitionID) {
			delete(repository.slugs, editionSlugKey("series-space", "season"))
		}},
		{name: "wrong public slug edge", corrupt: func(repository *EditionRepository, _ competios.CompetitionID) {
			summary := repository.slugs[editionSlugKey("series-space", "season")]
			summary.Name = "other-name"
			repository.slugs[editionSlugKey("series-space", "season")] = summary
		}},
		{name: "receipt delegation differs from Edition audit", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			receipt := repository.receipts[competitionID]
			receipt.Delegation.EvidenceID = "different-evidence"
			repository.receipts[competitionID] = receipt
		}},
		{name: "receipt owner differs from loaded Competition", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			receipt := repository.receipts[competitionID]
			receipt.Request.OwnerSpaceID = "other-space"
			receipt.Authority.ScopeID = "other-space"
			receipt.Delegation.SpaceID = "other-space"
			repository.receipts[competitionID] = receipt
		}},
		{name: "loaded Competition creation command is corrupt", corrupt: func(repository *EditionRepository, competitionID competios.CompetitionID) {
			competition := repository.competitions[competitionID]
			command := repository.receipts[competitionID].Request.CommandID
			processed := competition.ProcessedCommands[command]
			processed.Action = "different-action"
			competition.ProcessedCommands[command] = processed
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository, competitionID := seededEditionRepository(t)
			repository.mu.Lock()
			test.corrupt(repository, competitionID)
			repository.mu.Unlock()
			if _, err := repository.GetCompetitionSeriesReference(context.Background(), competitionID); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("broken reference = %v", err)
			}
			if test.name != "missing public slug edge" {
				if _, err := repository.GetEditionBySlug(context.Background(), "series-space", "season"); !errors.Is(err, series.ErrInvalidSeries) {
					t.Fatalf("broken public slug reference = %v", err)
				}
				if _, err := repository.ListEditionSummaries(context.Background(), "series-space", "", 10); !errors.Is(err, series.ErrInvalidSeries) {
					t.Fatalf("broken public Edition list = %v", err)
				}
			}
		})
	}
}

func seededEditionRepository(t *testing.T) (*EditionRepository, competios.CompetitionID) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewEditionRepository(func() time.Time { return now })
	editionProvenance := integrityProvenance("edition-root", series.BootstrapStageEdition)
	edition := series.Edition{
		SpaceID: "series-space", ID: "edition", Slug: "season", Name: "Season",
		Created: series.EditionCreationAudit{
			Provenance: editionProvenance,
			Authority:  integrityAuthority(editionProvenance, now),
		},
	}
	if _, _, err := repository.EnsureEdition(context.Background(), edition, now); err != nil {
		t.Fatal(err)
	}
	targetProvenance := integrityProvenance("target-root", series.BootstrapStageCompetition)
	binding := series.EditionCompetitionBinding{
		CompetitionID: "competition", Provenance: targetProvenance, Authority: integrityAuthority(targetProvenance, now),
	}
	competition := integrityCompetition(t, "Competition", binding, now)
	request := competios.CompetitionCreationAuthorityRequest{
		CommandID: targetProvenance.StageCommandID, CompetitionID: competition.ID, OwnerSpaceID: competition.OwnerSpaceID, ActorID: targetProvenance.ActorID,
	}
	receipt := competios.CompetitionCreationReceipt{
		Request: request,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "creation", CommandID: request.CommandID, SubjectUserID: "user",
			ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID), Decision: competios.EnrollmentAuthorityCompetitionCreation,
			Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
		Delegation: &competios.CompetitionCreationDelegation{
			ProviderID: binding.Authority.ProviderID, ReservationID: binding.Authority.ReservationID, RootCommandID: targetProvenance.RootCommandID,
			CommandID: request.CommandID, ActorID: request.ActorID, SpaceID: request.OwnerSpaceID,
			Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: binding.Authority.Revision,
			EvidenceID: binding.Authority.EvidenceID, ReservedAt: binding.Authority.ReservedAt, ExpiresAt: binding.Authority.ExpiresAt,
		},
	}
	if _, _, err := repository.EnsureEditionTargetCompetition(context.Background(), edition.SpaceID, edition.ID, binding, competition, receipt); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.GetEdition(context.Background(), edition.SpaceID, edition.ID)
	if err != nil || stored.Target == nil || stored.Target.CompetitionID != competition.ID {
		t.Fatalf("stored Edition = (%+v, %v)", stored, err)
	}
	return repository, competition.ID
}

func integrityCompetition(t *testing.T, name string, binding series.EditionCompetitionBinding, now time.Time) *competios.Competition {
	t.Helper()
	competition, err := competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{
		ID: binding.CompetitionID, Name: name, OwnerSpaceID: "series-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	}, string(binding.Provenance.StageCommandID))
	if err != nil {
		t.Fatal(err)
	}
	return competition
}

func integrityProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{
		RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, stage), ActorID: "organiser", Stage: stage,
	}
}

func integrityAuthority(provenance series.BootstrapProvenance, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "spaces", ReservationID: "reservation-" + provenance.RootCommandID,
		RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID,
		ActorID: provenance.ActorID, SpaceID: "series-space", Stage: provenance.Stage,
		Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
	}
}
