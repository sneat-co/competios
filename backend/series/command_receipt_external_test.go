package series_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestValidateCommandReceiptBindsExpectedVersionCreatorAndEdition(t *testing.T) {
	ctx, service, repository := testService(t, "receipt-space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("receipt-space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("receipt-creator")
	prepareApproved(t, ctx, service, repository, "receipt-space", creator)
	invite := creatorCommand(repository, "receipt-space", "receipt-invite", creator)
	invite.EditionID, invite.TermsVersion = "season-1", "terms-v1"
	if _, err := service.Invite(ctx, series.CallerContext{SubjectID: "organiser"}, "receipt-space", invite); err != nil {
		t.Fatal(err)
	}
	accept := creatorCommand(repository, "receipt-space", "receipt-accept", creator)
	accept.EditionID = "season-1"
	if _, err := service.Accept(ctx, series.CallerContext{SubjectID: string(creator)}, "receipt-space", accept); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(ctx, "receipt-space")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := series.ValidateCommandReceipt(stored, "accept-invitation", accept); err != nil {
		t.Fatalf("exact receipt: %v", err)
	}
	wrongEdition := accept
	wrongEdition.EditionID = "season-2"
	if _, err := series.ValidateCommandReceipt(stored, "accept-invitation", wrongEdition); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("wrong edition: %v", err)
	}
	wrongVersion := accept
	wrongVersion.ExpectedVersion++
	if _, err := series.ValidateCommandReceipt(stored, "accept-invitation", wrongVersion); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("wrong expected version: %v", err)
	}
}

func TestNonModerationReceiptsRetainPreVisibilityFingerprint(t *testing.T) {
	ctx, service, _ := testService(t, "legacy-fingerprint-space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("legacy-fingerprint-space")); err != nil {
		t.Fatal(err)
	}
	command := seriestest.CreatorCommand("legacy-draft", 1, "legacy-creator")
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "publicListingHidden") {
		t.Fatalf("ordinary command changed legacy fingerprint input: %s", encoded)
	}
	first, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: "legacy-creator"}, "legacy-fingerprint-space", command)
	if err != nil || first.Replayed {
		t.Fatalf("first draft = %+v, %v", first, err)
	}
	replay, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: "legacy-creator"}, "legacy-fingerprint-space", command)
	if err != nil || !replay.Replayed || replay.SeriesVersion != first.SeriesVersion {
		t.Fatalf("legacy-compatible replay = %+v, %v", replay, err)
	}
}
