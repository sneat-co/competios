package integration4spaces

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

func TestCompetitionAuthority_FailsClosedOnConstruction(t *testing.T) {
	access := new(accessAuthorityStub)
	if _, err := NewCompetitionAuthority(CompetitionAuthorityConfig{ModuleID: "competios", EnrollmentRoles: []string{"owner"}, AdjudicationRoles: []string{"owner"}}); err == nil {
		t.Fatal("missing Core access authority accepted")
	}
	if _, err := NewCompetitionAuthority(CompetitionAuthorityConfig{Access: access, EnrollmentRoles: []string{"owner"}, AdjudicationRoles: []string{"owner"}}); err == nil {
		t.Fatal("missing module ID accepted")
	}
	if _, err := NewCompetitionAuthority(CompetitionAuthorityConfig{Access: access, ModuleID: "competios", AdjudicationRoles: []string{"owner"}}); err == nil {
		t.Fatal("missing enrolment roles accepted")
	}
	if _, err := NewCompetitionAuthority(CompetitionAuthorityConfig{Access: access, ModuleID: "competios", EnrollmentRoles: []string{"owner"}}); err == nil {
		t.Fatal("missing adjudication roles accepted")
	}
	if _, err := NewCompetitionAuthority(CompetitionAuthorityConfig{Access: access, ModuleID: "competios", EnrollmentRoles: []string{"unknown-role"}, AdjudicationRoles: []string{"owner"}}); err == nil {
		t.Fatal("non-standard enrolment role accepted")
	}
}

func TestCompetitionAuthority_AuthorizesEnrollmentAgainstCurrentOrganiserRoles(t *testing.T) {
	access := new(accessAuthorityStub)
	authority, err := NewCompetitionAuthority(CompetitionAuthorityConfig{
		Access: access, ModuleID: "competios",
		EnrollmentRoles:   []string{"owner", "admin", "contributor"},
		AdjudicationRoles: []string{"owner", "admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	competition := competios.Competition{OwnerSpaceID: "series-space"}
	entry := competios.Entry{Acceptance: competios.EntryAcceptance{ActorUserID: "organiser"}}
	if err = authority.AuthorizeEnrollment(context.Background(), competition, entry); err != nil ||
		access.verifiedSpace != "series-space" || access.verifiedModule != "competios" || access.actorID != "organiser" ||
		len(access.roles) != 3 {
		t.Fatalf("enrolment authorisation err=%v space=%q module=%q actor=%q roles=%v", err, access.verifiedSpace, access.verifiedModule, access.actorID, access.roles)
	}
}

func TestCompetitionAuthority_AuthorizesAdjudicationAgainstCurrentOrganiserRoles(t *testing.T) {
	access := new(accessAuthorityStub)
	authority, err := NewCompetitionAuthority(CompetitionAuthorityConfig{
		Access: access, ModuleID: "competios",
		EnrollmentRoles:   []string{"owner", "admin", "contributor"},
		AdjudicationRoles: []string{"owner", "admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	competition := competios.Competition{OwnerSpaceID: "series-space"}
	input := competios.AdjudicationInput{ActorUserID: "organiser"}
	if err = authority.AuthorizeAdjudication(context.Background(), competition, competios.Contest{}, input); err != nil ||
		access.actorID != "organiser" || len(access.roles) != 2 {
		t.Fatalf("adjudication authorisation err=%v actor=%q roles=%v", err, access.actorID, access.roles)
	}
}

func TestCompetitionAuthority_FailsClosedForWrongRoleWrongSpaceAndRevocation(t *testing.T) {
	access := new(accessAuthorityStub)
	authority, err := NewCompetitionAuthority(CompetitionAuthorityConfig{
		Access: access, ModuleID: "competios",
		EnrollmentRoles:   []string{"owner", "admin", "contributor"},
		AdjudicationRoles: []string{"owner", "admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Empty Space or actor never reaches Core.
	if err = authority.AuthorizeEnrollment(context.Background(), competios.Competition{}, competios.Entry{Acceptance: competios.EntryAcceptance{ActorUserID: "organiser"}}); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("empty owner Space = %v", err)
	}
	if err = authority.AuthorizeAdjudication(context.Background(), competios.Competition{OwnerSpaceID: "series-space"}, competios.Contest{}, competios.AdjudicationInput{}); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("empty actor = %v", err)
	}
	// A revoked/inactive Space is rejected before any role is even checked.
	access.verifyErr = errors.New("module disabled")
	if err = authority.AuthorizeEnrollment(context.Background(), competios.Competition{OwnerSpaceID: "series-space"}, competios.Entry{Acceptance: competios.EntryAcceptance{ActorUserID: "organiser"}}); !errors.Is(err, access.verifyErr) {
		t.Fatalf("revoked Space = %v", err)
	}
	// A current member without any configured role is refused by Core itself.
	access.verifyErr = nil
	access.roleErr = errors.New("role not held")
	if err = authority.AuthorizeAdjudication(context.Background(), competios.Competition{OwnerSpaceID: "series-space"}, competios.Contest{}, competios.AdjudicationInput{ActorUserID: "contributor-only"}); !errors.Is(err, access.roleErr) {
		t.Fatalf("wrong role = %v", err)
	}
}
