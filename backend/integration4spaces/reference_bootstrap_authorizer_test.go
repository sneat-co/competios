package integration4spaces

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/facade"
)

type authorityStub struct {
	request     contract4spaceus.ReserveCapabilityRequest
	reservation contract4spaceus.Reservation
	validate    error
}

func (s *authorityStub) Reserve(_ facade.ContextWithUser, request contract4spaceus.ReserveCapabilityRequest) (contract4spaceus.Reservation, error) {
	s.request = request
	return s.reservation, nil
}
func (s *authorityStub) ValidateReservation(context.Context, contract4spaceus.Reservation) error {
	return s.validate
}
func (s *authorityStub) ValidateReservationInTransaction(context.Context, dal.ReadwriteTransaction, contract4spaceus.Reservation, time.Time) error {
	return s.validate
}

func TestReferenceBootstrapAuthorizerBindsEveryCoreReservationField(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "space", ActorID: "organiser", Capability: CapabilityNamespace(), Purpose: purposeReferenceBootstrap, Stage: string(series.BootstrapStageSeries), TTL: time.Minute, IssuedAt: now, ExpiresAt: now.Add(time.Minute), SpaceRevision: 7}}
	authorizer, err := NewReferenceBootstrapAuthorizer(stub, func() time.Time { return now.Add(time.Second) })
	if err != nil {
		t.Fatal(err)
	}
	provenance := series.BootstrapProvenance{RootCommandID: "root", StageCommandID: series.BootstrapStageCommandID("root", series.BootstrapStageSeries), ActorID: "organiser", Stage: series.BootstrapStageSeries}
	value, err := authorizer.ReserveReferenceBootstrapAuthority(context.Background(), provenance, "space")
	if err != nil {
		t.Fatal(err)
	}
	if stub.request.CommandID != coreCommandID(provenance.StageCommandID) || len(stub.request.CommandID) != 64 || stub.request.Capability != CapabilityNamespace() || value.EvidenceID != "evidence" || value.Revision != "7" || value.Stage != provenance.Stage {
		t.Fatalf("unexpected binding: request=%+v reservation=%+v", stub.request, value)
	}
}

func TestReferenceBootstrapAuthorizerFailsWhenCoreValidationSeesRevocation(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "space", ActorID: "organiser", Capability: CapabilityNamespace(), Purpose: purposeReferenceBootstrap, Stage: string(series.BootstrapStageSeries), TTL: time.Minute, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}, validate: errors.New("revoked")}
	authorizer, _ := NewReferenceBootstrapAuthorizer(stub, func() time.Time { return now })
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
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '.') {
			t.Fatalf("Core command mapping contains invalid label character %q", char)
		}
	}
}
