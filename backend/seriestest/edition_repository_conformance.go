package seriestest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

type EditionStorage interface {
	series.EditionRepository
	series.EditionTargetCompetitionRepository
}

type EditionRepositoryFactory func(clock func() time.Time) EditionStorage

// CheckEditionRepository verifies immutable Series+slug identity, globally
// unique target binding, replay convergence, commit-time authority validation,
// and serialization under concurrent writes.
func CheckEditionRepository(factory EditionRepositoryFactory) []error {
	if factory == nil || factory(time.Now) == nil {
		return []error{errors.New("nil Edition repository")}
	}
	ctx := context.Background()
	now := time.Now().UTC()
	repository := factory(func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		return []error{fmt.Errorf("new Edition service: %w", err)}
	}
	first := conformanceEditionRequest("edition-root-a", "edition-a", "season", now)
	if err = service.EnsureEdition(ctx, first); err != nil {
		return []error{fmt.Errorf("first Edition: %w", err)}
	}
	replay := conformanceEditionRequest("edition-root-b", "edition-a", "season", now)
	if err = service.EnsureEdition(ctx, replay); err != nil {
		return []error{fmt.Errorf("equal new-root replay: %w", err)}
	}
	replay.Spec.Name = "changed"
	if err = service.EnsureEdition(ctx, replay); !errors.Is(err, series.ErrCommandConflict) {
		return []error{fmt.Errorf("changed stable field = %v", err)}
	}
	duplicateSlug := conformanceEditionRequest("edition-root-c", "edition-b", "season", now)
	if err = service.EnsureEdition(ctx, duplicateSlug); !errors.Is(err, series.ErrCommandConflict) {
		return []error{fmt.Errorf("duplicate Series+slug identity = %v", err)}
	}
	otherEdition := conformanceEditionRequest("edition-root-d", "edition-b", "other-season", now)
	if err = service.EnsureEdition(ctx, otherEdition); err != nil {
		return []error{fmt.Errorf("second unique Edition: %w", err)}
	}
	bySlug, err := repository.GetEditionBySlug(ctx, "series-space", "season")
	if err != nil || bySlug.Slug != "season" || bySlug.Name != "Season" {
		return []error{fmt.Errorf("edition public slug lookup = %+v, %v", bySlug, err)}
	}
	firstPage, err := repository.ListEditionSummaries(ctx, "series-space", "", 1)
	if err != nil || len(firstPage.Editions) != 1 || firstPage.Editions[0].Slug != "other-season" || firstPage.NextPageToken != "other-season" {
		return []error{fmt.Errorf("edition first summary page = %+v, %v", firstPage, err)}
	}
	secondPage, err := repository.ListEditionSummaries(ctx, "series-space", firstPage.NextPageToken, 1)
	if err != nil || len(secondPage.Editions) != 1 || secondPage.Editions[0].Slug != "season" || secondPage.NextPageToken != "" {
		return []error{fmt.Errorf("edition second summary page = %+v, %v", secondPage, err)}
	}
	if _, err = repository.GetEditionBySlug(ctx, "series-space", "missing"); !errors.Is(err, series.ErrEditionNotFound) {
		return []error{fmt.Errorf("missing Edition public slug = %v", err)}
	}
	if _, err = repository.ListEditionSummaries(ctx, "series-space", "", series.MaxEditionSummaryPageSize+1); !errors.Is(err, series.ErrInvalidSeries) {
		return []error{fmt.Errorf("unbounded Edition page = %v", err)}
	}

	firstBinding, competition, receipt := conformanceTargetCreation("target-root-a", "competition-a", now)
	if _, created, createErr := repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition-a", firstBinding, competition, receipt); createErr != nil || !created {
		err = createErr
		return []error{fmt.Errorf("first target binding: %w", err)}
	}
	bySlug, err = repository.GetEditionBySlug(ctx, "series-space", "season")
	if err != nil || bySlug.Slug != "season" || bySlug.Name != "Season" {
		return []error{fmt.Errorf("bound Edition public slug lookup = %+v, %v", bySlug, err)}
	}
	replayBinding, replayCompetition, replayReceipt := conformanceTargetCreation("target-root-b", "competition-a", now)
	if _, created, createErr := repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition-a", replayBinding, replayCompetition, replayReceipt); createErr != nil || created {
		err = createErr
		return []error{fmt.Errorf("equal target replay: %w", err)}
	}
	conflictingCompetition := *replayCompetition
	conflictingCompetition.Name = "Changed competition"
	if _, _, err = repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition-a", replayBinding, &conflictingCompetition, replayReceipt); !errors.Is(err, competios.ErrInvalidCompetition) {
		return []error{fmt.Errorf("changed Competition stable field = %v", err)}
	}
	changedBinding, changedCompetition, changedReceipt := conformanceTargetCreation("target-root-c", "competition-b", now)
	_, _, err = repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition-a", changedBinding, changedCompetition, changedReceipt)
	if !errors.Is(err, series.ErrEditionTargetConflict) {
		return []error{fmt.Errorf("changed target = %v", err)}
	}
	reference, err := repository.GetCompetitionSeriesReference(ctx, "competition-a")
	if err != nil || reference.SeriesSpaceID != "series-space" || reference.EditionID != "edition-a" {
		return []error{fmt.Errorf("target inverse = %+v, %v", reference, err)}
	}
	uniqueBinding, uniqueCompetition, uniqueReceipt := conformanceTargetCreation("target-root-d", "competition-a", now)
	if _, _, err = repository.EnsureEditionTargetCompetition(ctx, "series-space", "edition-b", uniqueBinding, uniqueCompetition, uniqueReceipt); !errors.Is(err, series.ErrEditionTargetConflict) {
		return []error{fmt.Errorf("target reused by another Edition = %v", err)}
	}

	expiredRepository := factory(func() time.Time { return now.Add(2 * time.Minute) })
	expiredService, err := series.NewEditionService(expiredRepository, func() time.Time { return now })
	if err != nil {
		return []error{fmt.Errorf("new expired Edition service: %w", err)}
	}
	expired := conformanceEditionRequest("expired-root", "expired-edition", "expired", now)
	if err = expiredService.EnsureEdition(ctx, expired); err == nil {
		return []error{errors.New("expired commit authority accepted")}
	}

	concurrentRepository := factory(func() time.Time { return now })
	concurrentService, err := series.NewEditionService(concurrentRepository, func() time.Time { return now })
	if err != nil {
		return []error{fmt.Errorf("new concurrent Edition service: %w", err)}
	}
	const writers = 12
	var wait sync.WaitGroup
	errs := make(chan error, writers)
	for index := range writers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			request := conformanceEditionRequest(fmt.Sprintf("concurrent-root-%d", index), "concurrent-edition", "concurrent", now)
			errs <- concurrentService.EnsureEdition(ctx, request)
		}()
	}
	wait.Wait()
	close(errs)
	for err = range errs {
		if err != nil {
			return []error{fmt.Errorf("concurrent equal Edition: %w", err)}
		}
	}
	return nil
}

func conformanceEditionRequest(root string, editionID series.EditionID, slug string, now time.Time) series.EnsureEditionRequest {
	provenance := conformanceBootstrapProvenance(root, series.BootstrapStageEdition)
	return series.EnsureEditionRequest{
		SpaceID: "series-space",
		Spec: series.EditionSpec{
			ID: editionID, Slug: slug, Name: "Season",
		},
		Provenance: provenance,
		AuthorityReservation: conformanceBootstrapAuthority(
			provenance, "series-space", now,
		),
	}
}

func conformanceTargetCreation(root string, competitionID competios.CompetitionID, now time.Time) (series.EditionCompetitionBinding, *competios.Competition, competios.CompetitionCreationReceipt) {
	provenance := conformanceBootstrapProvenance(root, series.BootstrapStageCompetition)
	binding := series.EditionCompetitionBinding{
		CompetitionID: competitionID,
		Provenance:    provenance,
		Authority:     conformanceBootstrapAuthority(provenance, "series-space", now),
	}
	competition, _ := competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{
		ID: competitionID, Name: "Competition", OwnerSpaceID: "series-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindIndividual, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2},
		CreatedAt: now,
	}, string(provenance.StageCommandID))
	request := competios.CompetitionCreationAuthorityRequest{
		CommandID: provenance.StageCommandID, CompetitionID: competitionID, OwnerSpaceID: "series-space", ActorID: provenance.ActorID,
	}
	receipt := competios.CompetitionCreationReceipt{
		Request: request,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "creation-" + provenance.StageCommandID, CommandID: request.CommandID,
			SubjectUserID: "organiser-user", ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
		Delegation: &competios.CompetitionCreationDelegation{
			ProviderID: binding.Authority.ProviderID, ReservationID: binding.Authority.ReservationID, RootCommandID: provenance.RootCommandID,
			CommandID: request.CommandID, ActorID: request.ActorID, SpaceID: request.OwnerSpaceID,
			Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: binding.Authority.Revision,
			EvidenceID: binding.Authority.EvidenceID, ReservedAt: binding.Authority.ReservedAt, ExpiresAt: binding.Authority.ExpiresAt,
		},
	}
	return binding, competition, receipt
}

func conformanceBootstrapProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{
		RootCommandID:  root,
		StageCommandID: series.BootstrapStageCommandID(root, stage),
		ActorID:        "organiser",
		Stage:          stage,
	}
}

func conformanceBootstrapAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID:     "spaces",
		ReservationID:  "reservation-" + provenance.StageCommandID,
		RootCommandID:  provenance.RootCommandID,
		StageCommandID: provenance.StageCommandID,
		ActorID:        provenance.ActorID,
		SpaceID:        spaceID,
		Stage:          provenance.Stage,
		Revision:       "revision",
		EvidenceID:     "evidence",
		ReservedAt:     now.Add(-time.Second),
		ExpiresAt:      now.Add(time.Minute),
	}
}
