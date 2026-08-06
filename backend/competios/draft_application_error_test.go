package competios_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competioscontract"
)

func TestDraftApplicationRejectsTamperedCommandsBeforeMutation(t *testing.T) {
	service, _, _, _, _, _ := newDraftApplication(t)
	caller := authenticatedCaller()
	started := startDraft(t, service, "start-error")
	before := started.Draft
	for _, command := range []competioscontract.UpdateDraftCommand{
		{Caller: caller, DraftID: before.DraftID, Metadata: competioscontract.CommandMetadata{CommandID: "bad-version", ExpectedAggregateVersion: "1"}, Patch: competioscontract.DraftPatch{Title: stringPtr("blocked")}},
		{Caller: caller, DraftID: before.DraftID, Metadata: competioscontract.CommandMetadata{CommandID: "bad-game", ExpectedAggregateVersion: before.AggregateVersion}, Patch: competioscontract.DraftPatch{GameID: gameIDPointer("preferans")}},
		{Caller: caller, DraftID: before.DraftID, Metadata: competioscontract.CommandMetadata{CommandID: "bad-visibility", ExpectedAggregateVersion: before.AggregateVersion}, Patch: competioscontract.DraftPatch{Visibility: visibilityPointer("private")}},
	} {
		if _, err := service.UpdateDraft(context.Background(), command); !errors.Is(err, competioscontract.ErrInvalidTransition) && !errors.Is(err, competios.ErrInvalidDraftCommand) {
			t.Fatalf("tampered update error = %v", err)
		}
	}
	after, err := service.GetDraft(context.Background(), competioscontract.GetDraftRequest{Caller: caller, DraftID: before.DraftID})
	if err != nil || after.AggregateVersion != before.AggregateVersion || after.Content.Title != before.Content.Title {
		t.Fatalf("tampered updates mutated draft = %#v, %v", after, err)
	}
}

func TestDraftApplicationCapabilityErrorsFailClosed(t *testing.T) {
	service, _, _, authority, rulesets, _ := newDraftApplication(t)
	caller := authenticatedCaller()
	if _, err := service.GetCapabilities(context.Background(), competioscontract.CapabilitiesRequest{Caller: caller, GameID: "preferans"}); !errors.Is(err, competioscontract.ErrNotFound) {
		t.Fatalf("unsupported game error = %v", err)
	}
	rulesets.version = " "
	if _, err := service.GetCapabilities(context.Background(), competioscontract.CapabilitiesRequest{Caller: caller}); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("blank provider version error = %v", err)
	}
	rulesets.err = errors.New("ruleset provider unavailable")
	if _, err := service.GetCapabilities(context.Background(), competioscontract.CapabilitiesRequest{Caller: caller}); !errors.Is(err, rulesets.err) {
		t.Fatalf("provider error = %v", err)
	}
	authority.err = errors.New("access revoked")
	if _, err := service.GetCapabilities(context.Background(), competioscontract.CapabilitiesRequest{Caller: caller}); !errors.Is(err, competioscontract.ErrNotFound) {
		t.Fatalf("authority error = %v", err)
	}
}

func TestDraftApplicationEditsAllowedFieldsAndAbandons(t *testing.T) {
	service, _, _, _, _, now := newDraftApplication(t)
	caller := authenticatedCaller()
	started := startDraft(t, service, "start-abandon")
	title := "Unlisted Raiders"
	visibility := competioscontract.VisibilityUnlisted
	policy := competioscontract.EnrolmentOpen
	updated, err := service.UpdateDraft(context.Background(), competioscontract.UpdateDraftCommand{
		Caller: caller,
		Metadata: competioscontract.CommandMetadata{
			CommandID:                "update-allowed-fields",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
		Patch:   competioscontract.DraftPatch{Title: &title, Visibility: &visibility, EnrolmentPolicy: &policy},
	})
	if err != nil || updated.Draft.Content.Title != title || updated.Draft.Content.Visibility != visibility || updated.Draft.Content.EnrolmentPolicy != policy {
		t.Fatalf("allowed update = %#v, %v", updated, err)
	}
	abandoned, err := service.AbandonDraft(context.Background(), competioscontract.AbandonDraftCommand{
		Caller: caller,
		Metadata: competioscontract.CommandMetadata{
			CommandID:                "abandon-after-edit",
			ExpectedAggregateVersion: updated.Draft.AggregateVersion,
		},
		DraftID: updated.Draft.DraftID,
	})
	if err != nil || abandoned.Draft.State != competioscontract.DraftAbandoned || abandoned.Draft.UpdatedAt.Before(*now) || len(abandoned.Draft.AvailableActions) != 0 {
		t.Fatalf("abandon = %#v, %v", abandoned, err)
	}
}

func gameIDPointer(value competioscontract.GameID) *competioscontract.GameID { return &value }
func visibilityPointer(value competioscontract.Visibility) *competioscontract.Visibility {
	return &value
}
