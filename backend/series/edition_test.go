package series_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestMemoryEditionRepositoryConformance(t *testing.T) {
	violations := seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
		return seriesmemory.NewEditionRepository(clock)
	})
	if len(violations) != 0 {
		t.Fatalf("memory Edition repository conformance: %v", violations)
	}
}

func TestEditionServiceConvergesAndBindsTargetOnce(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := seriesmemory.NewEditionRepository(func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first := editionRequest("edition-root-a", now)
	if err := service.EnsureEdition(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	storedEdition, err := service.GetEdition(context.Background(), first.SpaceID, first.Spec.ID)
	if err != nil || storedEdition.Slug != first.Spec.Slug || storedEdition.Name != first.Spec.Name {
		t.Fatalf("stored Edition = (%+v, %v)", storedEdition, err)
	}
	second := editionRequest("edition-root-b", now)
	if err := service.EnsureEdition(context.Background(), second); err != nil {
		t.Fatalf("equal different-root edition = %v", err)
	}
	second.Spec.Name = "Conflicting edition"
	if err := service.EnsureEdition(context.Background(), second); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("edition payload conflict = %v", err)
	}
	binding, competition, receipt := editionTargetCreation("target-root-a", "competition-a", now)
	if _, created, err := repository.EnsureEditionTargetCompetition(context.Background(), "series-space", "edition-2026", binding, competition, receipt); err != nil || !created {
		t.Fatal(err)
	}
	receipt.Delegation.EvidenceID = "caller-mutated-after-commit"
	if _, err := repository.GetCompetitionSeriesReference(context.Background(), "competition-a"); err != nil {
		t.Fatalf("caller mutation changed persisted receipt: %v", err)
	}
	boundCompetition := competition
	binding, competition, receipt = editionTargetCreation("target-root-b", "competition-a", now)
	if _, created, err := repository.EnsureEditionTargetCompetition(context.Background(), "series-space", "edition-2026", binding, competition, receipt); err != nil || created {
		t.Fatalf("equal target replay = %v", err)
	}
	binding, competition, receipt = editionTargetCreation("target-root-c", "competition-b", now)
	if _, _, err := repository.EnsureEditionTargetCompetition(context.Background(), "series-space", "edition-2026", binding, competition, receipt); !errors.Is(err, series.ErrEditionTargetConflict) {
		t.Fatalf("second edition target = %v", err)
	}
	reference, err := service.GetCompetitionSeriesReference(context.Background(), "competition-a")
	if err != nil || reference.SeriesSpaceID != "series-space" || reference.EditionID != "edition-2026" {
		t.Fatalf("competition sidecar reference = (%+v, %v)", reference, err)
	}
	projection, err := service.ProjectCompetition(context.Background(), boundCompetition)
	if err != nil || projection.Series == nil || projection.Series.EditionID != "edition-2026" || projection.Competition == boundCompetition {
		t.Fatalf("bound Competition projection = (%+v, %v)", projection, err)
	}
	unbound, _ := competios.NewCompetition(competios.NewCompetitionInput{
		ID: "unbound", Name: "Unbound", OwnerSpaceID: "series-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindIndividual, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	})
	projection, err = service.ProjectCompetition(context.Background(), unbound)
	if err != nil || projection.Series != nil || projection.Competition == unbound {
		t.Fatalf("optional unbound Competition projection = (%+v, %v)", projection, err)
	}
	if _, err = service.ProjectCompetition(context.Background(), nil); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("nil Competition projection = %v", err)
	}
}

func TestEditionServiceConstructionFailsClosed(t *testing.T) {
	if _, err := series.NewEditionService(nil, nil); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("nil Edition repository = %v", err)
	}
	if _, err := series.NewEditionService(seriesmemory.NewEditionRepository(nil), nil); err != nil {
		t.Fatalf("default Edition clock = %v", err)
	}
}

func TestEditionDiscoveryResolvesPublicSeriesSlugInternally(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	seriesRepository := seriesmemory.NewRepository()
	if err := seriesRepository.Create(ctx, &series.Series{
		SpaceID: "series-space", Slug: "public-series", Name: "Public Series", Visibility: series.VisibilityPublic,
		ConfirmedCapacity: 16, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{},
	}); err != nil {
		t.Fatal(err)
	}
	editionRepository := seriesmemory.NewEditionRepository(func() time.Time { return now })
	editionService, _ := series.NewEditionService(editionRepository, func() time.Time { return now })
	request := editionRequest("edition-root", now)
	if err := editionService.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	discovery, err := series.NewEditionDiscoveryService(seriesRepository, editionRepository)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := discovery.GetEditionBySlug(ctx, "public-series", request.Spec.Slug)
	if err != nil || summary.Slug != request.Spec.Slug || summary.Name != request.Spec.Name {
		t.Fatalf("public Edition lookup = (%+v, %v)", summary, err)
	}
	page, err := discovery.ListEditionSummaries(ctx, "public-series", "", 10)
	if err != nil || len(page.Editions) != 1 || page.Editions[0] != summary {
		t.Fatalf("public Edition history = (%+v, %v)", page, err)
	}
	if _, err = discovery.GetEditionBySlug(ctx, "missing-series", request.Spec.Slug); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Fatalf("missing public Series = %v", err)
	}
	if _, err = discovery.ListEditionSummaries(ctx, "Not-A-Slug", "", 10); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("invalid public Series slug = %v", err)
	}
}

func TestEditionDiscoveryRejectsMissingAndCorruptResolvers(t *testing.T) {
	editions := seriesmemory.NewEditionRepository(nil)
	if _, err := series.NewEditionDiscoveryService(nil, editions); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("nil Series resolver = %v", err)
	}
	if _, err := series.NewEditionDiscoveryService(staticSeriesSlugResolver{}, nil); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("nil Edition repository = %v", err)
	}
	for _, catalogue := range []*series.Series{
		nil,
		{SpaceID: "series-space", Slug: "other-series", Visibility: series.VisibilityPublic},
		{SpaceID: "", Slug: "public-series", Visibility: series.VisibilityPublic},
		{SpaceID: "series-space", Slug: "public-series", Visibility: series.Visibility("private")},
	} {
		discovery, err := series.NewEditionDiscoveryService(staticSeriesSlugResolver{catalogue: catalogue}, editions)
		if err != nil {
			t.Fatal(err)
		}
		want := series.ErrInvalidSeries
		if catalogue == nil || (catalogue != nil && catalogue.Visibility != series.VisibilityPublic) {
			want = series.ErrSeriesNotFound
		}
		if _, err = discovery.GetEditionBySlug(context.Background(), "public-series", "edition"); !errors.Is(err, want) {
			t.Fatalf("corrupt Series resolver %+v = %v", catalogue, err)
		}
	}
}

type staticSeriesSlugResolver struct {
	catalogue *series.Series
}

func (r staticSeriesSlugResolver) GetBySlug(context.Context, string) (*series.Series, error) {
	return r.catalogue, nil
}

func TestEditionTargetIsUniqueAcrossEditionsUnderConcurrency(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := seriesmemory.NewEditionRepository(func() time.Time { return now })
	service, _ := series.NewEditionService(repository, func() time.Time { return now })
	for i := range 2 {
		request := editionRequest(fmt.Sprintf("edition-%d", i), now)
		request.Spec.ID = series.EditionID(fmt.Sprintf("edition-%d", i))
		request.Spec.Slug = fmt.Sprintf("edition-%d", i)
		if err := service.EnsureEdition(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	errs := make(chan error, 2)
	var wait sync.WaitGroup
	for i := range 2 {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			binding, competition, receipt := editionTargetCreation(fmt.Sprintf("target-%d", index), "shared-competition", now)
			_, _, err := repository.EnsureEditionTargetCompetition(
				context.Background(), "series-space", series.EditionID(fmt.Sprintf("edition-%d", index)), binding, competition, receipt,
			)
			errs <- err
		}(i)
	}
	wait.Wait()
	close(errs)
	succeeded, conflicted := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, series.ErrEditionTargetConflict):
			conflicted++
		default:
			t.Fatalf("concurrent binding = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("binding race success=%d conflict=%d", succeeded, conflicted)
	}
}

func TestEditionRepositoryRejectsAuthorityExpiredAtCommit(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	commitNow := now.Add(2 * time.Minute)
	repository := seriesmemory.NewEditionRepository(func() time.Time { return commitNow })
	service, _ := series.NewEditionService(repository, func() time.Time { return now })
	if err := service.EnsureEdition(context.Background(), editionRequest("expired-edition", now)); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("edition expiry at commit = %v", err)
	}
}

func TestEditionCompetitionReceiptExactlyBindsTargetAudit(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	binding, _, valid := editionTargetCreation("target-root", "competition", now)
	if !series.ValidEditionCompetitionCreationReceipt(valid, binding, "series-space") {
		t.Fatal("valid Edition Competition receipt rejected")
	}
	for _, test := range []struct {
		name   string
		mutate func(*competios.CompetitionCreationReceipt)
	}{
		{name: "Competition", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.CompetitionID = "other-competition"
		}},
		{name: "owner", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.OwnerSpaceID = "other-space"
			receipt.Authority.ScopeID = "other-space"
			receipt.Delegation.SpaceID = "other-space"
		}},
		{name: "actor", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.ActorID = "other-actor"
			receipt.Delegation.ActorID = "other-actor"
		}},
		{name: "root command", mutate: func(receipt *competios.CompetitionCreationReceipt) { receipt.Delegation.RootCommandID = "other-root" }},
		{name: "stage command", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.CommandID = "other-command"
			receipt.Authority.CommandID = "other-command"
			receipt.Delegation.CommandID = "other-command"
		}},
		{name: "provider", mutate: func(receipt *competios.CompetitionCreationReceipt) { receipt.Delegation.ProviderID = "other-provider" }},
		{name: "reservation", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.ReservationID = "other-reservation"
		}},
		{name: "revision", mutate: func(receipt *competios.CompetitionCreationReceipt) { receipt.Delegation.Revision = "other-revision" }},
		{name: "evidence", mutate: func(receipt *competios.CompetitionCreationReceipt) { receipt.Delegation.EvidenceID = "other-evidence" }},
		{name: "reserved time", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.ReservedAt = receipt.Delegation.ReservedAt.Add(time.Millisecond)
		}},
		{name: "expiry time", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.ExpiresAt = receipt.Delegation.ExpiresAt.Add(time.Millisecond)
		}},
		{name: "missing delegation", mutate: func(receipt *competios.CompetitionCreationReceipt) { receipt.Delegation = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			receipt := competios.CloneCompetitionCreationReceipt(valid)
			test.mutate(&receipt)
			if series.ValidEditionCompetitionCreationReceipt(receipt, binding, "series-space") {
				t.Fatal("mismatched Edition Competition receipt accepted")
			}
		})
	}
}

func TestEditionAuditRequiresKnownStageAndDeterministicStageCommand(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	request := editionRequest("edition-root", now)
	if !series.ValidReferenceBootstrapAuthorityReservation(request.AuthorityReservation, request.Provenance, request.SpaceID, now) {
		t.Fatal("valid deterministic Edition authority rejected")
	}
	nonDeterministic := request.Provenance
	nonDeterministic.StageCommandID = "opaque-but-not-deterministic"
	nonDeterministicAuthority := request.AuthorityReservation
	nonDeterministicAuthority.StageCommandID = nonDeterministic.StageCommandID
	if series.ValidReferenceBootstrapAuthorityReservation(nonDeterministicAuthority, nonDeterministic, request.SpaceID, now) {
		t.Fatal("non-deterministic authority stage command accepted")
	}
	unknown := request.Provenance
	unknown.Stage = series.BootstrapStage("unknown-stage")
	unknown.StageCommandID = series.BootstrapStageCommandID(unknown.RootCommandID, unknown.Stage)
	unknownAuthority := request.AuthorityReservation
	unknownAuthority.Stage = unknown.Stage
	unknownAuthority.StageCommandID = unknown.StageCommandID
	if series.ValidReferenceBootstrapAuthorityReservation(unknownAuthority, unknown, request.SpaceID, now) {
		t.Fatal("unknown authority stage accepted")
	}
	edition := series.Edition{
		SpaceID: request.SpaceID,
		ID:      request.Spec.ID,
		Slug:    request.Spec.Slug,
		Name:    request.Spec.Name,
		Created: series.EditionCreationAudit{Provenance: request.Provenance, Authority: request.AuthorityReservation},
	}
	if err := series.ValidatePersistedEdition(edition); err != nil {
		t.Fatalf("valid Edition audit = %v", err)
	}
	edition.Created.Provenance.StageCommandID = "opaque-but-not-deterministic"
	edition.Created.Authority.StageCommandID = edition.Created.Provenance.StageCommandID
	if err := series.ValidatePersistedEdition(edition); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("non-deterministic stage command = %v", err)
	}
	wrongStage := editionProvenance("edition-root", series.BootstrapStageSeries)
	edition.Created = series.EditionCreationAudit{Provenance: wrongStage, Authority: editionAuthority(wrongStage, edition.SpaceID, now)}
	if err := series.ValidatePersistedEdition(edition); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("wrong creation stage = %v", err)
	}
}

func editionRequest(root string, now time.Time) series.EnsureEditionRequest {
	provenance := editionProvenance(root, series.BootstrapStageEdition)
	return series.EnsureEditionRequest{
		SpaceID: "series-space", Spec: series.EditionSpec{ID: "edition-2026", Slug: "edition-2026", Name: "Edition 2026"}, Provenance: provenance,
		AuthorityReservation: editionAuthority(provenance, "series-space", now),
	}
}

func editionTargetRequest(root string, competitionID competios.CompetitionID, now time.Time) series.EnsureTargetCompetitionRequest {
	provenance := editionProvenance(root, series.BootstrapStageCompetition)
	return series.EnsureTargetCompetitionRequest{
		SpaceID: "series-space", EditionID: "edition-2026", Spec: series.TargetCompetitionSpec{Input: competios.NewCompetitionInput{ID: competitionID}}, Provenance: provenance,
		AuthorityReservation: editionAuthority(provenance, "series-space", now),
	}
}

func editionTargetCreation(root string, competitionID competios.CompetitionID, now time.Time) (series.EditionCompetitionBinding, *competios.Competition, competios.CompetitionCreationReceipt) {
	request := editionTargetRequest(root, competitionID, now)
	binding := series.EditionCompetitionBinding{
		CompetitionID: competitionID, Provenance: request.Provenance, Authority: request.AuthorityReservation,
	}
	input := competios.NewCompetitionInput{
		ID: competitionID, Name: "Competition", OwnerSpaceID: "series-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindIndividual, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	}
	competition, _ := competios.NewCompetitionGenesisCandidate(input, string(request.Provenance.StageCommandID))
	creationRequest := competios.CompetitionCreationAuthorityRequest{
		CommandID: request.Provenance.StageCommandID, CompetitionID: competitionID, OwnerSpaceID: "series-space", ActorID: request.Provenance.ActorID,
	}
	receipt := competios.CompetitionCreationReceipt{
		Request: creationRequest,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "creation-" + root, CommandID: creationRequest.CommandID,
			SubjectUserID: "organiser-user", ActorRole: "organiser", ScopeID: string(creationRequest.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
		Delegation: &competios.CompetitionCreationDelegation{
			ProviderID: binding.Authority.ProviderID, ReservationID: binding.Authority.ReservationID, RootCommandID: root,
			CommandID: creationRequest.CommandID, ActorID: creationRequest.ActorID, SpaceID: creationRequest.OwnerSpaceID,
			Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: binding.Authority.Revision,
			EvidenceID: binding.Authority.EvidenceID, ReservedAt: binding.Authority.ReservedAt, ExpiresAt: binding.Authority.ExpiresAt,
		},
	}
	return binding, competition, receipt
}

func editionProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, stage), ActorID: "organiser", Stage: stage}
}

func editionAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "spaces", ReservationID: "reservation-" + provenance.StageCommandID, RootCommandID: provenance.RootCommandID,
		StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage,
		Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
	}
}
