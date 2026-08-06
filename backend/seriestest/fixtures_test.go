package seriestest

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
)

func TestFixturesModelPortSuccessAndFailureSemantics(t *testing.T) {
	ctx := context.Background()
	sentinel := errors.New("denied")
	spaces := &Spaces{Public: map[series.SpaceID]bool{"public": true}}
	if err := spaces.VerifyTournamentSeriesSpace(ctx, ""); err == nil {
		t.Fatal("empty space unexpectedly verified")
	}
	if visible, err := spaces.IsPublicSpace(ctx, "public"); err != nil || !visible {
		t.Fatalf("public space = (%t, %v)", visible, err)
	}
	spaces.VerifyErr = sentinel
	if err := spaces.VerifyTournamentSeriesSpace(ctx, "public"); !errors.Is(err, sentinel) {
		t.Fatalf("verify error = %v", err)
	}
	if _, err := spaces.IsPublicSpace(ctx, "public"); !errors.Is(err, sentinel) {
		t.Fatalf("visibility error = %v", err)
	}

	authority := &Authority{Denied: map[string]map[series.Capability]error{"blocked": {series.CapabilityReview: sentinel}}}
	if err := authority.Authorize(ctx, "public", "allowed", series.CapabilityReview); err != nil {
		t.Fatal(err)
	}
	if err := authority.Authorize(ctx, "public", "blocked", series.CapabilityReview); !errors.Is(err, sentinel) {
		t.Fatalf("authority denial = %v", err)
	}
	if len(authority.Calls) != 2 || authority.Calls[0] != series.CapabilityReview {
		t.Fatalf("authority calls = %+v", authority.Calls)
	}

	editions := &Editions{Capacity: 3}
	if cap, err := editions.ConfirmedCapacity(ctx, "public", "edition"); err != nil || cap != 3 {
		t.Fatalf("edition capacity = (%d, %v)", cap, err)
	}
	editions.Denied = sentinel
	if err := editions.Eligibility(ctx, "public", "edition", "creator"); !errors.Is(err, sentinel) {
		t.Fatalf("edition eligibility = %v", err)
	}

	associations := &Associations{Official: map[series.SpaceID]bool{"public": true}}
	if association, err := associations.OfficialAssociation(ctx, "public"); err != nil || !association.Official {
		t.Fatalf("association = (%+v, %v)", association, err)
	}
	associations.Err = sentinel
	if _, err := associations.OfficialAssociation(ctx, "public"); !errors.Is(err, sentinel) {
		t.Fatalf("association error = %v", err)
	}
}

func TestFixturesCreateValidSeriesAndCreatorCommands(t *testing.T) {
	create := CreateCommand("space")
	if create.SpaceID != "space" || create.CommandID == "" || create.ConfirmedCapacity < 1 {
		t.Fatalf("create fixture = %+v", create)
	}
	command := CreatorCommand("command", 7, "creator")
	if command.CommandID != "command" || command.ExpectedVersion != 7 || command.CreatorID != "creator" || command.Profile.Primary.URL == "" || command.Private.Contact == "" {
		t.Fatalf("creator fixture = %+v", command)
	}
}
