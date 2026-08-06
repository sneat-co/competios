package integration4spaces

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

type accessAuthorityStub struct {
	verifiedSpace  coretypes.SpaceID
	verifiedModule string
	roleSpace      coretypes.SpaceID
	actorID        string
	roles          []string
	verifyErr      error
	roleErr        error
}

func (s *accessAuthorityStub) VerifyActiveOrdinarySpace(_ context.Context, spaceID coretypes.SpaceID, module string) error {
	s.verifiedSpace, s.verifiedModule = spaceID, module
	return s.verifyErr
}

func (s *accessAuthorityStub) AuthorizeCurrentRoles(_ context.Context, spaceID coretypes.SpaceID, actorID string, roles []string) error {
	s.roleSpace, s.actorID, s.roles = spaceID, actorID, append([]string(nil), roles...)
	return s.roleErr
}

var _ contract4spaceus.AccessAuthority = (*accessAuthorityStub)(nil)

func TestTournamentSeriesAuthority_BindsConfiguredModulePublicnessAndRoles(t *testing.T) {
	access := new(accessAuthorityStub)
	policy, err := NewTournamentSeriesAuthority(TournamentSeriesAuthorityConfig{
		Access:       access,
		ModuleID:     "competios",
		PublicSpaces: []series.SpaceID{"series-space"},
		CapabilityRoles: map[series.Capability][]string{
			series.CapabilityManageSeries:  {"owner", "admin"},
			series.CapabilityReview:        {"contributor", "admin"},
			series.CapabilityModerate:      {"admin"},
			series.CapabilityIngestMetrics: {"contributor"},
			series.CapabilityRedactPrivate: {"admin"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = policy.VerifyTournamentSeriesSpace(context.Background(), "series-space"); err != nil || access.verifiedSpace != "series-space" || access.verifiedModule != "competios" {
		t.Fatalf("space verification err=%v space=%q module=%q", err, access.verifiedSpace, access.verifiedModule)
	}
	if public, err := policy.IsPublicSpace(context.Background(), "series-space"); err != nil || !public {
		t.Fatalf("public=%v err=%v", public, err)
	}
	if err = policy.Authorize(context.Background(), "series-space", "organiser", series.CapabilityManageSeries); err != nil || access.actorID != "organiser" || len(access.roles) != 2 || access.roles[0] != "admin" || access.roles[1] != "owner" {
		t.Fatalf("authorise err=%v actor=%q roles=%v", err, access.actorID, access.roles)
	}
}

func TestTournamentSeriesAuthority_FailsClosedForMissingPolicyAndCoreRevocation(t *testing.T) {
	access := &accessAuthorityStub{verifyErr: errors.New("module disabled")}
	_, err := NewTournamentSeriesAuthority(TournamentSeriesAuthorityConfig{Access: access, ModuleID: "competios"})
	if err == nil {
		t.Fatal("incomplete policy accepted")
	}
	policy, err := NewTournamentSeriesAuthority(TournamentSeriesAuthorityConfig{
		Access: access, ModuleID: "competios", CapabilityRoles: map[series.Capability][]string{
			series.CapabilityManageSeries: {"owner"}, series.CapabilityReview: {"owner"}, series.CapabilityModerate: {"owner"},
			series.CapabilityIngestMetrics: {"owner"}, series.CapabilityRedactPrivate: {"owner"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = policy.VerifyTournamentSeriesSpace(context.Background(), "series-space"); !errors.Is(err, access.verifyErr) {
		t.Fatalf("revoked Space verification err=%v", err)
	}
	access.verifyErr = nil
	if err = policy.Authorize(context.Background(), "series-space", "organiser", "unknown"); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("unknown capability err=%v", err)
	}
}
