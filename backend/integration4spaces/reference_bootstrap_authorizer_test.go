package integration4spaces

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type authorityStub struct {
	request                    contract4spaceus.ReserveRoleCapabilityRequest
	reservation                contract4spaceus.Reservation
	transactionalReservation   contract4spaceus.Reservation
	transactionalObservationAt time.Time
	reserveErr                 error
	validate                   error
}

func (s *authorityStub) Reserve(_ facade.ContextWithUser, _ contract4spaceus.ReserveCapabilityRequest) (contract4spaceus.Reservation, error) {
	return s.reservation, nil
}
func (s *authorityStub) ReserveRoleCapability(_ facade.ContextWithUser, request contract4spaceus.ReserveRoleCapabilityRequest) (contract4spaceus.Reservation, error) {
	s.request = request
	return s.reservation, s.reserveErr
}
func (s *authorityStub) ValidateReservation(context.Context, contract4spaceus.Reservation) error {
	return s.validate
}

func (s *authorityStub) ValidateReservationInTransaction(_ context.Context, _ dal.ReadwriteTransaction, reservation contract4spaceus.Reservation, observedAt time.Time) error {
	s.transactionalReservation = reservation
	s.transactionalObservationAt = observedAt
	return s.validate
}

func TestReferenceBootstrapAuthorizerBindsEveryCoreReservationField(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "space", ActorID: "organiser", Capability: CapabilityNamespace(), Purpose: purposeReferenceBootstrap, Stage: string(series.BootstrapStageSeries), TTL: time.Minute, IssuedAt: now, ExpiresAt: now.Add(time.Minute), SpaceRevision: 7}}
	authorizer, err := NewReferenceBootstrapAuthorizer(stub, []string{"owner"}, func() time.Time { return now.Add(time.Second) })
	if err != nil {
		t.Fatal(err)
	}
	provenance := series.BootstrapProvenance{RootCommandID: "root", StageCommandID: series.BootstrapStageCommandID("root", series.BootstrapStageSeries), ActorID: "organiser", Stage: series.BootstrapStageSeries}
	value, err := authorizer.ReserveReferenceBootstrapAuthority(context.Background(), provenance, "space")
	if err != nil {
		t.Fatal(err)
	}
	if stub.request.CommandID != coreCommandID(provenance.StageCommandID) || len(stub.request.CommandID) != 64 || stub.request.Capability != CapabilityNamespace() || len(stub.request.RequiredRoles) != 1 || stub.request.RequiredRoles[0] != "owner" || value.EvidenceID != "evidence" || value.Revision != "7" || value.Stage != provenance.Stage {
		t.Fatalf("unexpected binding: request=%+v reservation=%+v", stub.request, value)
	}
}

func TestReferenceBootstrapAuthorizerFailsWhenCoreValidationSeesRevocation(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "space", ActorID: "organiser", Capability: CapabilityNamespace(), Purpose: purposeReferenceBootstrap, Stage: string(series.BootstrapStageSeries), TTL: time.Minute, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}, validate: errors.New("revoked")}
	authorizer, _ := NewReferenceBootstrapAuthorizer(stub, []string{"owner"}, func() time.Time { return now })
	_, err := authorizer.ReserveReferenceBootstrapAuthority(context.Background(), series.BootstrapProvenance{RootCommandID: "root", StageCommandID: series.BootstrapStageCommandID("root", series.BootstrapStageSeries), ActorID: "organiser", Stage: series.BootstrapStageSeries}, "space")
	if err == nil {
		t.Fatal("revoked Core reservation was accepted")
	}
}

func TestCoreCommandIDIsStableSafeAndSeparatesStageCommands(t *testing.T) {
	first := coreCommandID("a deliberately long Competios stage command that Core cannot accept verbatim because it has an authority-label budget")
	second := coreCommandID("a different Competios stage command")
	if first != coreCommandID("a deliberately long Competios stage command that Core cannot accept verbatim because it has an authority-label budget") || first == second || len(first) != 64 {
		t.Fatalf("unsafe Core command mapping: %q %q", first, second)
	}
	for _, char := range first {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '.' {
			t.Fatalf("Core command mapping contains invalid label character %q", char)
		}
	}
}

func TestReferenceBootstrapAuthorizerValidatesTheExactReservationInTheWriteTransaction(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{}
	authorizer, err := NewReferenceBootstrapAuthorizer(stub, []string{"owner"}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	value := series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "core-spaces-capability-v1", ReservationID: "reservation", CommandDigest: "digest",
		RootCommandID: "root", StageCommandID: "stage-command", ActorID: "organiser", SpaceID: "space",
		Stage: series.BootstrapStageSeries, Revision: "7", EvidenceID: "evidence",
		ReservedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	observedAt := now.Add(30 * time.Second)
	db := sneatcoretesting.NewInMemoryTestDB()
	if err = db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return authorizer.ValidateReferenceBootstrapAuthorityInTransaction(ctx, tx, value, observedAt)
	}); err != nil {
		t.Fatal(err)
	}
	got := stub.transactionalReservation
	if got.ID != value.ReservationID || got.EvidenceID != value.EvidenceID || got.CommandDigest != value.CommandDigest ||
		string(got.SpaceID) != string(value.SpaceID) || got.ActorID != value.ActorID || got.Capability != CapabilityNamespace() ||
		got.Purpose != purposeReferenceBootstrap || got.Stage != string(value.Stage) || got.SpaceRevision != 7 ||
		!got.IssuedAt.Equal(value.ReservedAt) || !got.ExpiresAt.Equal(value.ExpiresAt) || got.TTL != value.ExpiresAt.Sub(value.ReservedAt) ||
		!stub.transactionalObservationAt.Equal(observedAt) {
		t.Fatalf("transaction reservation = %+v, observedAt=%s", got, stub.transactionalObservationAt)
	}

	invalidRevision := value
	invalidRevision.Revision = "not-a-number"
	if err = db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return authorizer.ValidateReferenceBootstrapAuthorityInTransaction(ctx, tx, invalidRevision, observedAt)
	}); !errors.Is(err, series.ErrReferenceBootstrapAuthority) {
		t.Fatalf("invalid revision error = %v", err)
	}

	stub.validate = errors.New("revoked in transaction")
	if err = db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return authorizer.ValidateReferenceBootstrapAuthorityInTransaction(ctx, tx, value, observedAt)
	}); !errors.Is(err, stub.validate) {
		t.Fatalf("transaction revocation error = %v", err)
	}
}

func TestCompetitionCreationAuthorityBindsAndRechecksExactCoreReservation(t *testing.T) {
	now := time.Date(2026, 8, 6, 16, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{
		ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "series-space", ActorID: "owner",
		Capability: CapabilityNamespace(), Purpose: purposeCompetitionCreation, Stage: stageCompetitionCreation,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute), TTL: time.Minute, SpaceRevision: 7,
	}}
	authority, err := NewCompetitionCreationAuthority(CompetitionCreationAuthorityConfig{Authority: stub, RequiredRole: "owner", Now: func() time.Time { return now.Add(time.Second) }})
	if err != nil {
		t.Fatal(err)
	}
	request := competios.CompetitionCreationAuthorityRequest{CommandID: "series-root/competition", CompetitionID: "competition", OwnerSpaceID: "series-space", ActorID: "owner"}
	caller := contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("owner")}
	reserved, err := authority.ReserveCompetitionCreation(context.Background(), caller, request)
	if err != nil {
		t.Fatal(err)
	}
	if stub.request.CommandID != coreCommandID(request.CommandID) || stub.request.Capability != CapabilityNamespace() || stub.request.Purpose != purposeCompetitionCreation || stub.request.Stage != stageCompetitionCreation ||
		len(stub.request.RequiredRoles) != 1 || stub.request.RequiredRoles[0] != "owner" || reserved.Reservation.ProviderID != competitionCreationAuthorityProvider ||
		reserved.Reservation.CommandDigest != "digest" || reserved.Reservation.ActorRole != "owner" || reserved.Reservation.ScopeID != "series-space" {
		t.Fatalf("unexpected Core binding request=%+v reservation=%+v", stub.request, reserved.Reservation)
	}
	receipt := competios.CompetitionCreationReceipt{Request: request, Authority: reserved.Reservation}
	observedAt := now.Add(30 * time.Second)
	db := sneatcoretesting.NewInMemoryTestDB()
	if err = db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return authority.ValidateCompetitionCreationAuthorityInTransaction(ctx, tx, receipt, observedAt)
	}); err != nil {
		t.Fatal(err)
	}
	got := stub.transactionalReservation
	if got.ID != "reservation" || got.EvidenceID != "evidence" || got.CommandDigest != "digest" || got.SpaceID != "series-space" || got.ActorID != "owner" ||
		got.Capability != CapabilityNamespace() || got.Purpose != purposeCompetitionCreation || got.Stage != stageCompetitionCreation || got.SpaceRevision != 7 ||
		!got.IssuedAt.Equal(now) || !got.ExpiresAt.Equal(now.Add(time.Minute)) || !stub.transactionalObservationAt.Equal(observedAt) {
		t.Fatalf("transaction validation binding=%+v observedAt=%s", got, stub.transactionalObservationAt)
	}
	stub.validate = errors.New("Core role revoked")
	if err = db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return authority.ValidateCompetitionCreationAuthorityInTransaction(ctx, tx, receipt, observedAt)
	}); !errors.Is(err, stub.validate) || !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("revoked competition-creation reservation = %v", err)
	}
}
