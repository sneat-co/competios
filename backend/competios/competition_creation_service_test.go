package competios_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type competitionCreationAuthority struct {
	mu               sync.Mutex
	denied           bool
	barrierEntered   chan struct{}
	barrierRelease   chan struct{}
	revokeAfterIssue bool
	now              time.Time
	calls            int
}

func (a *competitionCreationAuthority) ReserveCompetitionCreation(
	_ context.Context,
	caller contract4competios.CallerContext,
	request competios.CompetitionCreationAuthorityRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	a.calls++
	entered, release := a.barrierEntered, a.barrierRelease
	a.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
		<-release
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.denied || caller.Principal.ActorID != "organiser" {
		return competios.ReservedCompetitionOrganiserIdentity{}, errors.New("authority revoked")
	}
	reservedAt := a.now.Add(-time.Second)
	reserved := competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: competios.CompetitionOrganiserIdentity{UserID: "organiser-user", SpaceID: request.OwnerSpaceID, Role: "organiser", EvidenceID: "authority-evidence"},
		Reservation: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "create-" + request.CommandID, CommandID: request.CommandID,
			SubjectUserID: "organiser-user", ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "space-revision", EvidenceID: "authority-evidence",
			ReservedAt: reservedAt, ExpiresAt: reservedAt.Add(time.Minute),
		},
	}
	if a.revokeAfterIssue {
		a.denied = true
	}
	return reserved, nil
}

func TestProtectedCompetitionCreationPersistsAuthorityAndConvergesAcrossCommands(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	authority := &competitionCreationAuthority{now: now}
	service := newProtectedCompetitionCreationService(t, repository, authority, now)
	caller := competitionCreationCaller()
	input := protectedCompetitionInput()
	created, competition, err := service.EnsureCompetition(context.Background(), caller, "root-a", input)
	receipt, receiptExists := repository.CompetitionCreationReceipt(input.ID)
	if err != nil || created.Replayed || !receiptExists || receipt.Authority.CommandID != "root-a" {
		t.Fatalf("protected create = (%+v, %+v, %v)", created, competition, err)
	}
	replayed, existing, err := service.EnsureCompetition(context.Background(), caller, "root-b", input)
	if err != nil || !replayed.Replayed || existing.ID != input.ID || existing.Version != competition.Version {
		t.Fatalf("equal different-command ensure = (%+v, %+v, %v)", replayed, existing, err)
	}
	conflict := input
	conflict.Name = "Different immutable payload"
	if _, _, err = service.EnsureCompetition(context.Background(), caller, "root-c", conflict); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("stable-ID payload conflict = %v", err)
	}
}

func TestProtectedCompetitionCreationRevocationWinsBeforeReservation(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	authority := &competitionCreationAuthority{now: now, barrierEntered: make(chan struct{}, 1), barrierRelease: make(chan struct{})}
	service := newProtectedCompetitionCreationService(t, repository, authority, now)
	errs := make(chan error, 1)
	go func() {
		_, _, err := service.EnsureCompetition(context.Background(), competitionCreationCaller(), "raced-command", protectedCompetitionInput())
		errs <- err
	}()
	<-authority.barrierEntered
	authority.mu.Lock()
	authority.denied = true
	authority.mu.Unlock()
	close(authority.barrierRelease)
	if err := <-errs; !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("revocation race = %v", err)
	}
	if _, err := repository.Get(context.Background(), protectedCompetitionInput().ID); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("revoked create persisted = %v", err)
	}
}

func TestProtectedCompetitionCreationReservationBindsCommitButReplayRechecksCurrentAuthority(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	authority := &competitionCreationAuthority{now: now, revokeAfterIssue: true}
	service := newProtectedCompetitionCreationService(t, repository, authority, now)
	input := protectedCompetitionInput()
	if _, _, err := service.EnsureCompetition(context.Background(), competitionCreationCaller(), "bound-command", input); err != nil {
		t.Fatalf("commit with issued reservation = %v", err)
	}
	if _, _, err := service.EnsureCompetition(context.Background(), competitionCreationCaller(), "replay-after-revoke", input); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("replay after revocation = %v", err)
	}
}

func TestProtectedCompetitionCreationConcurrentCommandsConverge(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	authority := &competitionCreationAuthority{now: now}
	service := newProtectedCompetitionCreationService(t, repository, authority, now)
	const count = 24
	errs := make(chan error, count)
	var wait sync.WaitGroup
	for i := range count {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			_, _, err := service.EnsureCompetition(context.Background(), competitionCreationCaller(), fmt.Sprintf("command-%d", index), protectedCompetitionInput())
			errs <- err
		}(i)
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ensure = %v", err)
		}
	}
	stored, err := repository.Get(context.Background(), protectedCompetitionInput().ID)
	if err != nil || stored.Version != 1 || len(stored.ProcessedCommands) != 1 {
		t.Fatalf("concurrent stored aggregate = (%+v, %v)", stored, err)
	}
}

func TestProtectedCompetitionCreationValidatesDelegationExpiryAtRepositoryCommit(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	commitNow := now.Add(45 * time.Second)
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return commitNow })
	authority := &competitionCreationAuthority{now: now}
	service := newProtectedCompetitionCreationService(t, repository, authority, now)
	delegation := competios.CompetitionCreationDelegation{
		ProviderID: "bootstrap-authority", ReservationID: "bootstrap-reservation", RootCommandID: "root",
		CommandID: "delegated-command", ActorID: "organiser", SpaceID: "owner-space",
		Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: "bootstrap-revision", EvidenceID: "bootstrap-evidence",
		ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(30 * time.Second),
	}
	if _, _, err := service.EnsureCompetitionWithDelegation(context.Background(), competitionCreationCaller(), "delegated-command", protectedCompetitionInput(), delegation); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("expired-at-commit delegation = %v", err)
	}
	if _, err := repository.Get(context.Background(), protectedCompetitionInput().ID); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("expired delegation persisted = %v", err)
	}
}

type failingEditionTargetCompetitionRepository struct{ err error }

func (r failingEditionTargetCompetitionRepository) EnsureEditionTargetCompetition(
	context.Context,
	series.SpaceID,
	series.EditionID,
	series.EditionCompetitionBinding,
	*competios.Competition,
	competios.CompetitionCreationReceipt,
) (*competios.Competition, bool, error) {
	return nil, false, r.err
}

func TestTargetBootstrapPortNeverBindsBeforeAtomicCompetitionCommit(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	competitionRepository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	creationService := newProtectedCompetitionCreationService(t, competitionRepository, &competitionCreationAuthority{now: now}, now)
	editionRepository := seriesmemory.NewEditionRepository(func() time.Time { return now })
	editionService, _ := series.NewEditionService(editionRepository, func() time.Time { return now })
	editionProvenance := series.BootstrapProvenance{
		RootCommandID: "edition-root", StageCommandID: series.BootstrapStageCommandID("edition-root", series.BootstrapStageEdition),
		ActorID: "organiser", Stage: series.BootstrapStageEdition,
	}
	if err := editionService.EnsureEdition(context.Background(), series.EnsureEditionRequest{
		SpaceID: "owner-space", Spec: series.EditionSpec{ID: "edition", Slug: "season", Name: "Season"}, Provenance: editionProvenance,
		AuthorityReservation: targetBootstrapAuthority(editionProvenance, now),
	}); err != nil {
		t.Fatal(err)
	}
	targetProvenance := series.BootstrapProvenance{
		RootCommandID: "target-root", StageCommandID: series.BootstrapStageCommandID("target-root", series.BootstrapStageCompetition),
		ActorID: "organiser", Stage: series.BootstrapStageCompetition,
	}
	request := series.EnsureTargetCompetitionRequest{
		SpaceID: "owner-space", EditionID: "edition", Spec: series.TargetCompetitionSpec{Input: protectedCompetitionInput()},
		Provenance: targetProvenance, AuthorityReservation: targetBootstrapAuthority(targetProvenance, now),
	}
	commitErr := errors.New("atomic commit failed")
	failingPort, err := series.NewServiceTargetCompetitionBootstrapPort(
		creationService, failingEditionTargetCompetitionRepository{err: commitErr},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err = failingPort.EnsureTargetCompetition(context.Background(), request); !errors.Is(err, commitErr) {
		t.Fatalf("failed atomic target commit = %v", err)
	}
	edition, err := editionService.GetEdition(context.Background(), "owner-space", "edition")
	if err != nil || edition.Target != nil {
		t.Fatalf("failed commit left forward binding = (%+v, %v)", edition.Target, err)
	}
	if _, err = competitionRepository.Get(context.Background(), request.Spec.Input.ID); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("failed commit left Competition = %v", err)
	}

	port, err := series.NewServiceTargetCompetitionBootstrapPort(creationService, editionRepository)
	if err != nil {
		t.Fatal(err)
	}
	if err = port.EnsureTargetCompetition(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	reference, err := editionRepository.GetCompetitionSeriesReference(context.Background(), request.Spec.Input.ID)
	if err != nil || reference.SeriesSpaceID != request.SpaceID || reference.EditionID != request.EditionID {
		t.Fatalf("atomic target reference = (%+v, %v)", reference, err)
	}
}

func targetBootstrapAuthority(provenance series.BootstrapProvenance, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "spaces", ReservationID: "reservation-" + provenance.RootCommandID,
		RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID,
		SpaceID: "owner-space", Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence",
		ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
	}
}

func TestCompetitionCreationReceiptBoundsEveryPersistedIdentifier(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	valid := func() competios.CompetitionCreationReceipt {
		request := competios.CompetitionCreationAuthorityRequest{
			CommandID: "command", CompetitionID: "competition", OwnerSpaceID: "owner-space", ActorID: "organiser",
		}
		return competios.CompetitionCreationReceipt{
			Request: request,
			Authority: competios.EnrollmentAuthorityReservation{
				ProviderID: "spaces", ReservationID: "reservation", CommandID: request.CommandID, SubjectUserID: "user",
				ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID), Decision: competios.EnrollmentAuthorityCompetitionCreation,
				Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
			},
			Delegation: &competios.CompetitionCreationDelegation{
				ProviderID: "bootstrap", ReservationID: "bootstrap-reservation", RootCommandID: "root", CommandID: request.CommandID,
				ActorID: request.ActorID, SpaceID: request.OwnerSpaceID, Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap,
				Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
			},
		}
	}
	if receipt := valid(); !competios.ValidCompetitionCreationReceiptAt(receipt, now) {
		t.Fatal("valid creation receipt rejected")
	}
	if receipt := valid(); competios.ValidCompetitionCreationReceiptAt(receipt, now.Add(2*time.Minute)) {
		t.Fatal("expired creation receipt accepted")
	}
	receipt := valid()
	clone := competios.CloneCompetitionCreationReceipt(receipt)
	receipt.Delegation.EvidenceID = "mutated-original"
	if clone.Delegation.EvidenceID == receipt.Delegation.EvidenceID {
		t.Fatal("creation receipt clone aliases the original delegation")
	}
	for _, test := range []struct {
		name   string
		mutate func(*competios.CompetitionCreationReceipt)
	}{
		{name: "command", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.CommandID = strings.Repeat("x", 129)
			receipt.Authority.CommandID = receipt.Request.CommandID
			receipt.Delegation.CommandID = receipt.Request.CommandID
		}},
		{name: "actor", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Request.ActorID = strings.Repeat("x", 129)
			receipt.Delegation.ActorID = receipt.Request.ActorID
		}},
		{name: "authority provider", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.ProviderID = strings.Repeat("x", 257)
		}},
		{name: "authority reservation", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.ReservationID = strings.Repeat("x", 257)
		}},
		{name: "authority subject", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.SubjectUserID = strings.Repeat("x", 257)
		}},
		{name: "authority role", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.ActorRole = strings.Repeat("x", 129)
		}},
		{name: "authority revision", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.Revision = strings.Repeat("x", 257)
		}},
		{name: "authority evidence", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Authority.EvidenceID = strings.Repeat("x", 257)
		}},
		{name: "delegation root", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.RootCommandID = strings.Repeat("x", 129)
		}},
		{name: "delegation provider", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.ProviderID = strings.Repeat("x", 257)
		}},
		{name: "delegation evidence", mutate: func(receipt *competios.CompetitionCreationReceipt) {
			receipt.Delegation.EvidenceID = strings.Repeat("x", 257)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			receipt := valid()
			test.mutate(&receipt)
			if competios.ValidCompetitionCreationReceipt(receipt) {
				t.Fatal("oversized creation receipt accepted")
			}
		})
	}
}

func newProtectedCompetitionCreationService(t *testing.T, repository *memoryrepo.Repository, authority competios.CompetitionCreationAuthority, now time.Time) *competios.CompetitionCreationService {
	t.Helper()
	base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewCompetitionCreationService(base, authority, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func competitionCreationCaller() contract4competios.CallerContext {
	return contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("organiser"), SpaceID: "owner-space"}
}

func protectedCompetitionInput() competios.NewCompetitionInput {
	return competios.NewCompetitionInput{
		ID: "protected-competition", Name: "Protected Competition", OwnerSpaceID: "owner-space", GameID: "generic-game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: serviceTestNow,
	}
}
