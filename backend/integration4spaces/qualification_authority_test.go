package integration4spaces

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestNewQualificationAuthority_FailsClosedOnConstruction(t *testing.T) {
	stub := &authorityStub{}
	now := func() time.Time { return time.Now() }
	if _, err := NewQualificationAuthority(QualificationAuthorityConfig{SpaceID: "crcc", RequiredRole: "owner", Now: now}); err == nil {
		t.Fatal("missing Core authority accepted")
	}
	if _, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, RequiredRole: "owner", Now: now}); err == nil {
		t.Fatal("missing fixed Series Space accepted")
	}
	if _, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, SpaceID: "crcc", Now: now}); err == nil {
		t.Fatal("missing required role accepted")
	}
	if _, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, SpaceID: "crcc", RequiredRole: "owner"}); err == nil {
		t.Fatal("missing clock accepted")
	}
	if _, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, SpaceID: "crcc", RequiredRole: "not-a-standard-role", Now: now}); err == nil {
		t.Fatal("non-standard required role accepted")
	}
}

func TestQualificationAuthority_BindsEveryCoreReservationFieldAndAction(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	stub := &authorityStub{reservation: contract4spaceus.Reservation{
		ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "crcc", ActorID: "organiser",
		Capability: CapabilityNamespace(), Purpose: "assign-qualified-champion", Stage: stageQualificationAuthority,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute), TTL: time.Minute, SpaceRevision: 3,
	}}
	authority, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now.Add(time.Second) }})
	if err != nil {
		t.Fatal(err)
	}
	command := competios.QualificationCommand{CommandID: "cmd-1", TargetCompetitionID: "crcc-season-1", ActorUserID: "organiser"}
	reservation, err := authority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "assign-qualified-champion", Command: command})
	if err != nil {
		t.Fatal(err)
	}
	if stub.request.CommandID != coreCommandID(command.CommandID) || len(stub.request.CommandID) != 64 ||
		stub.request.SpaceID != "crcc" || stub.request.Capability != CapabilityNamespace() || stub.request.Purpose != "assign-qualified-champion" ||
		stub.request.Stage != stageQualificationAuthority || len(stub.request.RequiredRoles) != 1 || stub.request.RequiredRoles[0] != "owner" {
		t.Fatalf("unexpected Core binding request=%+v", stub.request)
	}
	if reservation.ID != "reservation" || reservation.CommandID != command.CommandID ||
		reservation.TargetCompetitionID != command.TargetCompetitionID || reservation.ActorUserID != command.ActorUserID {
		t.Fatalf("reservation does not bind command: %+v", reservation)
	}
	// A different action (e.g. a roster correction) reserves a distinct Core Purpose.
	stub2 := &authorityStub{reservation: stub.reservation}
	stub2.reservation.Purpose = "correct-qualified-event-roster"
	authority2, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub2, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now.Add(time.Second) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = authority2.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "correct-qualified-event-roster", Command: command}); err != nil {
		t.Fatal(err)
	}
	if stub2.request.Purpose != "correct-qualified-event-roster" {
		t.Fatalf("distinct action Purpose = %q", stub2.request.Purpose)
	}
}

func TestQualificationAuthority_FailsClosedOnInvalidInputWrongSpaceWrongRoleAndUnboundReservation(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	baseReservation := contract4spaceus.Reservation{
		ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "crcc", ActorID: "organiser",
		Capability: CapabilityNamespace(), Purpose: "assign-qualified-champion", Stage: stageQualificationAuthority,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute), TTL: time.Minute,
	}
	command := competios.QualificationCommand{CommandID: "cmd-1", TargetCompetitionID: "crcc-season-1", ActorUserID: "organiser"}

	// Missing action/command fields never reach Core.
	stub := &authorityStub{reservation: baseReservation}
	authority, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: stub, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = authority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Command: command}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("missing action = %v", err)
	}
	if stub.request.CommandID != "" {
		t.Fatal("Core was reached before validating the local command")
	}

	// Core revocation surfaces as an error.
	revoked := &authorityStub{reservation: baseReservation, validate: errors.New("Core role revoked")}
	revokedAuthority, _ := NewQualificationAuthority(QualificationAuthorityConfig{Authority: revoked, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now }})
	if _, err = revokedAuthority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "assign-qualified-champion", Command: command}); !errors.Is(err, revoked.validate) {
		t.Fatalf("revoked reservation = %v", err)
	}

	// Core returning a reservation for the WRONG Space is rejected outright
	// (the fixed Series Space is this adapter's own configuration; Core must
	// echo it back exactly).
	wrongSpace := baseReservation
	wrongSpace.SpaceID = "another-space"
	wrongSpaceStub := &authorityStub{reservation: wrongSpace}
	wrongSpaceAuthority, _ := NewQualificationAuthority(QualificationAuthorityConfig{Authority: wrongSpaceStub, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now }})
	if _, err = wrongSpaceAuthority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "assign-qualified-champion", Command: command}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("wrong Space reservation accepted: %v", err)
	}

	// An unbound reservation (wrong actor echoed back by Core) is rejected.
	wrongActor := baseReservation
	wrongActor.ActorID = "someone-else"
	wrongActorStub := &authorityStub{reservation: wrongActor}
	wrongActorAuthority, _ := NewQualificationAuthority(QualificationAuthorityConfig{Authority: wrongActorStub, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now }})
	if _, err = wrongActorAuthority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "assign-qualified-champion", Command: command}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unbound reservation (wrong actor) accepted: %v", err)
	}

	// An expired-window reservation (Now() at/after ExpiresAt) is rejected.
	expiredNow := &authorityStub{reservation: baseReservation}
	expiredAuthority, _ := NewQualificationAuthority(QualificationAuthorityConfig{Authority: expiredNow, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return baseReservation.ExpiresAt }})
	if _, err = expiredAuthority.ReserveQualificationAuthority(context.Background(), competios.QualificationAuthorization{Action: "assign-qualified-champion", Command: command}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("expired reservation accepted: %v", err)
	}
}
