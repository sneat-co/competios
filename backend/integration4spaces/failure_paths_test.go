package integration4spaces

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/linkage/dto4linkage"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/facade"
)

var authorityNow = time.Date(2026, 8, 6, 16, 0, 0, 0, time.UTC)

func authorityClock() time.Time { return authorityNow }

// echoAuthority issues the reservation Core would for any request, after tamper.
type echoAuthority struct {
	authorityStub
	tamper func(*contract4spaceus.Reservation)
}

func (s *echoAuthority) ReserveRoleCapability(ctx facade.ContextWithUser, request contract4spaceus.ReserveRoleCapabilityRequest) (contract4spaceus.Reservation, error) {
	value := contract4spaceus.Reservation{
		ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: request.SpaceID, ActorID: ctx.User().GetUserID(),
		Capability: request.Capability, Purpose: request.Purpose, Stage: request.Stage,
		IssuedAt: authorityNow, ExpiresAt: authorityNow.Add(time.Minute), TTL: time.Minute, SpaceRevision: 7,
	}
	if s.tamper != nil {
		s.tamper(&value)
	}
	return value, s.reserveErr
}

// reservePort is one adapter's reservation call with otherwise valid input.
type reservePort struct {
	refusal error
	reserve func(contract4spaceus.RoleCapabilityAuthority) (string, error)
}

func reservePorts(t *testing.T) map[string]reservePort {
	return map[string]reservePort{
		"competition creation": {contract4competios.ErrNotFound, func(core contract4spaceus.RoleCapabilityAuthority) (string, error) {
			authority, err := NewCompetitionCreationAuthority(CompetitionCreationAuthorityConfig{Authority: core, RequiredRole: "owner", Now: authorityClock})
			if err != nil {
				t.Fatal(err)
			}
			value, err := authority.ReserveCompetitionCreation(t.Context(), contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("owner")},
				competios.CompetitionCreationAuthorityRequest{CommandID: "command", CompetitionID: "competition", OwnerSpaceID: "space", ActorID: "owner"})
			return value.Reservation.ReservationID, err
		}},
		"qualification": {contract4competios.ErrNotFound, func(core contract4spaceus.RoleCapabilityAuthority) (string, error) {
			authority, err := NewQualificationAuthority(QualificationAuthorityConfig{Authority: core, SpaceID: "space", RequiredRole: "owner", Now: authorityClock})
			if err != nil {
				t.Fatal(err)
			}
			value, err := authority.ReserveQualificationAuthority(t.Context(), competios.QualificationAuthorization{Action: "assign",
				Command: competios.QualificationCommand{CommandID: "command", TargetCompetitionID: "competition", ActorUserID: "owner"}})
			return value.ID, err
		}},
		"reference bootstrap": {series.ErrReferenceBootstrapAuthority, func(core contract4spaceus.RoleCapabilityAuthority) (string, error) {
			value, err := newBootstrapAuthorizer(t, core).ReserveReferenceBootstrapAuthority(t.Context(),
				series.BootstrapProvenance{RootCommandID: "root", StageCommandID: "stage", ActorID: "owner", Stage: series.BootstrapStageSeries}, "space")
			return value.ReservationID, err
		}},
	}
}

func newBootstrapAuthorizer(t *testing.T, core contract4spaceus.RoleCapabilityAuthority) *ReferenceBootstrapAuthorizer {
	t.Helper()
	authorizer, err := NewReferenceBootstrapAuthorizer(core, []string{"owner"}, authorityClock)
	if err != nil {
		t.Fatal(err)
	}
	return authorizer
}

func TestEveryReservationMustBindItsRequest(t *testing.T) {
	t.Parallel()
	coreErr := errors.New("Core refused")
	for portName, port := range reservePorts(t) {
		if id, err := port.reserve(&echoAuthority{}); err != nil || id != "reservation" {
			t.Fatalf("%s: valid reservation = %q, %v", portName, id, err)
		}
		for name, core := range map[string]*echoAuthority{
			"reserve failure":  {authorityStub: authorityStub{reserveErr: coreErr}},
			"validate failure": {authorityStub: authorityStub{validate: coreErr}},
		} {
			if id, err := port.reserve(core); !errors.Is(err, coreErr) || id != "" {
				t.Errorf("%s: %s = %q, %v", portName, name, id, err)
			}
		}
		for name, tamper := range map[string]func(*contract4spaceus.Reservation){
			"space":          func(r *contract4spaceus.Reservation) { r.SpaceID = "other" },
			"actor":          func(r *contract4spaceus.Reservation) { r.ActorID = "other" },
			"capability":     func(r *contract4spaceus.Reservation) { r.Capability = "other" },
			"purpose":        func(r *contract4spaceus.Reservation) { r.Purpose = "other" },
			"stage":          func(r *contract4spaceus.Reservation) { r.Stage = "other" },
			"no ID":          func(r *contract4spaceus.Reservation) { r.ID = "" },
			"no evidence":    func(r *contract4spaceus.Reservation) { r.EvidenceID = "" },
			"no digest":      func(r *contract4spaceus.Reservation) { r.CommandDigest = "" },
			"never issued":   func(r *contract4spaceus.Reservation) { r.IssuedAt = time.Time{} },
			"no expiry":      func(r *contract4spaceus.Reservation) { r.ExpiresAt = time.Time{} },
			"not yet issued": func(r *contract4spaceus.Reservation) { r.IssuedAt = authorityNow.Add(time.Second) },
			"expired": func(r *contract4spaceus.Reservation) {
				r.IssuedAt, r.ExpiresAt = authorityNow.Add(-time.Minute), authorityNow
			},
			"too long": func(r *contract4spaceus.Reservation) { r.ExpiresAt = authorityNow.Add(24 * time.Hour) },
		} {
			if id, err := port.reserve(&echoAuthority{tamper: tamper}); err != port.refusal || id != "" {
				t.Errorf("%s: %s = %q, %v; want %v", portName, name, id, err, port.refusal)
			}
		}
	}
	noTTL := &echoAuthority{tamper: func(r *contract4spaceus.Reservation) { r.TTL = 0 }}
	if _, err := reservePorts(t)["reference bootstrap"].reserve(noTTL); err != series.ErrReferenceBootstrapAuthority {
		t.Errorf("bootstrap reservation without a TTL = %v", err)
	}
}

func TestReserveRefusesUnidentifiedCommandsBeforeCore(t *testing.T) {
	t.Parallel()
	core := &authorityStub{reserveErr: errors.New("Core must not be asked")}
	creation, err := NewCompetitionCreationAuthority(CompetitionCreationAuthorityConfig{Authority: core, RequiredRole: "owner", Now: authorityClock})
	if err != nil {
		t.Fatal(err)
	}
	caller := contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("owner")}
	if _, err = creation.ReserveCompetitionCreation(t.Context(), caller, competios.CompetitionCreationAuthorityRequest{CommandID: "command", CompetitionID: "competition", OwnerSpaceID: "space", ActorID: "somebody-else"}); err != contract4competios.ErrNotFound {
		t.Fatalf("creation for another actor = %v", err)
	}
	if _, err = newBootstrapAuthorizer(t, core).ReserveReferenceBootstrapAuthority(t.Context(), series.BootstrapProvenance{}, "space"); err != series.ErrReferenceBootstrapAuthority {
		t.Fatalf("anonymous bootstrap = %v", err)
	}
	if core.request.Capability != "" {
		t.Fatalf("Core was asked for %+v", core.request)
	}
}

func TestAdaptersRefuseIncompleteConfiguration(t *testing.T) {
	t.Parallel()
	core, access, reader := &authorityStub{}, new(accessAuthorityStub), &linkReaderStub{}
	bootstrap := newBootstrapAuthorizer(t, core)
	association := OfficialAssociationConfig{ID: "association", SourceSpaceID: "source", TargetSpaceID: "target",
		Roles: dto4linkage.SpaceLinkRolePair{Source: "official-association", Target: "competition-series"}}
	otherTarget := association
	otherTarget.TargetSpaceID = "other-target"
	seriesAuthority := func(access contract4spaceus.AccessAuthority, module string, public ...series.SpaceID) func() error {
		return func() error {
			_, err := NewTournamentSeriesAuthority(TournamentSeriesAuthorityConfig{Access: access, ModuleID: module, PublicSpaces: public})
			return err
		}
	}
	associations := func(values ...OfficialAssociationConfig) func() error {
		return func() error { _, err := NewOfficialAssociationAuthority(reader, values); return err }
	}
	for want, construct := range map[string]func() error{
		"one Core role-capability authority, standard role, and clock are required for competition creation": func() error {
			_, err := NewCompetitionCreationAuthority(CompetitionCreationAuthorityConfig{Authority: core, RequiredRole: "guest", Now: authorityClock})
			return err
		},
		"role capability authority, standard roles, and clock are required": func() error {
			_, err := NewReferenceBootstrapAuthorizer(core, []string{"owner", "guest"}, authorityClock)
			return err
		},
		"Core Linkage reader is required":                  func() error { _, err := NewOfficialAssociationAuthority(nil, nil); return err },
		"invalid official association configuration":       associations(OfficialAssociationConfig{ID: "association"}),
		"duplicate official association target":            associations(association, association),
		"duplicate official association ID":                associations(association, otherTarget),
		"Core access authority and module ID are required": seriesAuthority(access, "Competios!"),
		"public Series Space ID is required":               seriesAuthority(access, "competios", ""),
		"duplicate public Series Space":                    seriesAuthority(access, "competios", "space", "space"),
		"role bootstrap authority and normal Competios module are required": func() error {
			_, err := NewTournamentSeriesSpaceBootstrap(bootstrap, access, "another-module")
			return err
		},
	} {
		if err := construct(); err == nil || err.Error() != "integration4spaces: "+want {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestTournamentSeriesAuthorityRefusesUnnamedAndInactiveSpaces(t *testing.T) {
	t.Parallel()
	roles := map[series.Capability][]string{}
	for _, capability := range seriesCapabilities {
		roles[capability] = []string{"owner"}
	}
	access := new(accessAuthorityStub)
	authority, err := NewTournamentSeriesAuthority(TournamentSeriesAuthorityConfig{Access: access, ModuleID: "competios", PublicSpaces: []series.SpaceID{"space"}, CapabilityRoles: roles})
	if err != nil {
		t.Fatal(err)
	}
	if err = authority.VerifyTournamentSeriesSpace(t.Context(), ""); err != series.ErrUnauthorized {
		t.Fatalf("unnamed Space = %v", err)
	}
	if err = authority.Authorize(t.Context(), "space", "  ", series.CapabilityReview); err != series.ErrUnauthorized {
		t.Fatalf("blank actor = %v", err)
	}
	access.verifyErr = errors.New("module disabled")
	if public, err := authority.IsPublicSpace(t.Context(), "space"); public || err != access.verifyErr {
		t.Fatalf("inactive Space public = %t, %v", public, err)
	}
	if err = authority.Authorize(t.Context(), "space", "owner", series.CapabilityReview); err != access.verifyErr || access.actorID != "" {
		t.Fatalf("inactive Space authorised roles for %q: %v", access.actorID, err)
	}
}

func TestOfficialAssociationBootstrapRequiresTheLiveLink(t *testing.T) {
	t.Parallel()
	reader := &linkReaderStub{found: true}
	authority, err := NewOfficialAssociationAuthority(reader, []OfficialAssociationConfig{{ID: "association", SourceSpaceID: "source", TargetSpaceID: "target",
		Roles: dto4linkage.SpaceLinkRolePair{Source: "official-association", Target: "competition-series"}}})
	if err != nil {
		t.Fatal(err)
	}
	request := series.EnsureOfficialAssociationRequest{
		SpaceID: "target", Spec: series.OfficialAssociationSpec{ID: "association"},
		Provenance:           series.BootstrapProvenance{ActorID: "owner", Stage: series.BootstrapStageAssociation},
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{ActorID: "owner", SpaceID: "target", Stage: series.BootstrapStageAssociation},
	}
	if err = authority.EnsureTrustedOfficialAssociation(t.Context(), request); err != nil {
		t.Fatalf("live link = %v", err)
	}
	anonymous := request
	anonymous.Provenance.ActorID = ""
	if err = authority.EnsureTrustedOfficialAssociation(t.Context(), anonymous); err != series.ErrReferenceBootstrapAuthority {
		t.Fatalf("anonymous bootstrap = %v", err)
	}
	reader.err = errors.New("linkage unavailable")
	if err = authority.EnsureTrustedOfficialAssociation(t.Context(), request); err != reader.err {
		t.Fatalf("unreadable link = %v", err)
	}
	if _, err = authority.OfficialAssociation(t.Context(), ""); err != series.ErrUnauthorized {
		t.Fatalf("unnamed Space = %v", err)
	}
}

func TestStoredProofsAreRefusedUnlessExact(t *testing.T) {
	t.Parallel()
	core, access := &authorityStub{}, new(accessAuthorityStub)
	authorizer := newBootstrapAuthorizer(t, core)
	spaces, err := NewTournamentSeriesSpaceBootstrap(authorizer, access, CapabilityNamespace())
	if err != nil {
		t.Fatal(err)
	}
	proof := series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "core-spaces-capability-v1", ReservationID: "reservation", CommandDigest: "digest", EvidenceID: "evidence",
		ActorID: "owner", SpaceID: "space", Stage: series.BootstrapStageSpace, Revision: "1",
		ReservedAt: authorityNow, ExpiresAt: authorityNow.Add(time.Minute),
	}
	var tx dal.ReadwriteTransaction = struct{ dal.ReadwriteTransaction }{}
	otherProvider, badRevision, reversed := proof, proof, proof
	otherProvider.ProviderID, badRevision.Revision, reversed.ExpiresAt = "other", "-1", authorityNow
	for name, value := range map[string]series.ReferenceBootstrapAuthorityReservation{"provider": otherProvider, "revision": badRevision} {
		if err = authorizer.ValidateReferenceBootstrapAuthority(t.Context(), value); err != series.ErrReferenceBootstrapAuthority {
			t.Errorf("%s = %v", name, err)
		}
	}
	if err = authorizer.ValidateReferenceBootstrapAuthorityInTransaction(t.Context(), tx, reversed, authorityNow); err != series.ErrReferenceBootstrapAuthority {
		t.Errorf("reversed window = %v", err)
	}
	request := series.EnsureTournamentSeriesSpaceRequest{Spec: series.TournamentSeriesSpaceSpec{ID: "space"},
		Provenance: series.BootstrapProvenance{ActorID: "owner", Stage: series.BootstrapStageSpace}, AuthorityReservation: proof}
	core.validate = errors.New("revoked")
	if err = spaces.EnsureTournamentSeriesSpace(t.Context(), request); !errors.Is(err, core.validate) || !errors.Is(err, series.ErrReferenceBootstrapAuthority) {
		t.Errorf("revoked proof = %v", err)
	}
	request.Spec.ID = "other"
	if err = spaces.EnsureTournamentSeriesSpace(t.Context(), request); err != series.ErrReferenceBootstrapAuthority {
		t.Errorf("proof for another Space = %v", err)
	}
	if access.verifiedSpace != "" {
		t.Errorf("refused proofs reached Space verification for %q", access.verifiedSpace)
	}
}

func TestCompetitionCreationReceiptIsRefusedUnlessExact(t *testing.T) {
	t.Parallel()
	authority, err := NewCompetitionCreationAuthority(CompetitionCreationAuthorityConfig{Authority: &echoAuthority{}, RequiredRole: "owner", Now: authorityClock})
	if err != nil {
		t.Fatal(err)
	}
	request := competios.CompetitionCreationAuthorityRequest{CommandID: "command", CompetitionID: "competition", OwnerSpaceID: "space", ActorID: "owner"}
	reserved, err := authority.ReserveCompetitionCreation(context.Background(), contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("owner")}, request)
	if err != nil {
		t.Fatal(err)
	}
	receipt := competios.CompetitionCreationReceipt{Request: request, Authority: reserved.Reservation}
	var tx dal.ReadwriteTransaction = struct{ dal.ReadwriteTransaction }{}
	if err = authority.ValidateCompetitionCreationAuthorityInTransaction(t.Context(), tx, receipt, authorityNow); err != nil {
		t.Fatalf("exact receipt = %v", err)
	}
	if err = authority.ValidateCompetitionCreationAuthorityInTransaction(t.Context(), tx, receipt, time.Time{}); err != competios.ErrInvalidCompetition {
		t.Fatalf("unobserved receipt = %v", err)
	}
	receipt.Authority.Revision = "seven"
	if err = authority.ValidateCompetitionCreationAuthorityInTransaction(t.Context(), tx, receipt, authorityNow); err != competios.ErrInvalidCompetition {
		t.Fatalf("non-numeric Space revision = %v", err)
	}
}
