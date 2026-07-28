package matchups

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func draftTestFixture(t *testing.T) (*Draft, DraftPrincipal, time.Time) {
	t.Helper()
	now := time.Date(2026, time.January, 10, 12, 0, 0, 0, time.FixedZone("UTC+1", 3600))
	principal := DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}
	draft, err := NewChessRaidersDraft(NewDraftInput{
		ID:             DraftID("draft-1"),
		OwnerSubject:   principal.Subject,
		OwnerSpaceID:   principal.SpaceID,
		RulesetVersion: "2026-01",
		CreatedAt:      now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return draft, principal, now
}

func updateTitleCommand(principal DraftPrincipal, draft *Draft, id, title string) DraftUpdateCommand {
	return DraftUpdateCommand{
		CommandID:                id,
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    DraftPatch{Title: &title},
	}
}

func TestNewChessRaidersDraftHasEditableFreeDefaults(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	if draft.State != DraftStateActive || draft.GameID != chessRaidersGameID ||
		draft.OwnerSubject != principal.Subject || draft.OwnerSpaceID != principal.SpaceID {
		t.Fatalf("identity/state = %+v", draft)
	}
	if draft.Content.Title != defaultChessRaidersTitle ||
		draft.Content.ParticipantKind != ParticipantKindTeam ||
		draft.Content.Format != (Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2}) ||
		draft.Content.Visibility != VisibilityPublic ||
		draft.Content.EnrollmentPolicy != EnrollmentPolicyApprovalRequired ||
		draft.Content.EconomicMode != EconomicModeFree {
		t.Fatalf("defaults = %+v", draft.Content)
	}
	if !draft.ExpiresAt.Equal(now.UTC().Add(draftExpiry)) || draft.AggregateVersion != 1 || draft.ContentRevision != 1 {
		t.Fatalf("versions/expiry = %d/%d %s", draft.AggregateVersion, draft.ContentRevision, draft.ExpiresAt)
	}
}

func TestDraftUpdateVersionsExpiryAndReplay(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	oldExpiry := draft.ExpiresAt
	title := "Raiders Friday"
	command := updateTitleCommand(principal, draft, "update-1", title)
	outcome, err := draft.Update(command, now.Add(29*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Replayed || draft.AggregateVersion != 2 || draft.ContentRevision != 2 ||
		draft.Content.Title != title || !draft.ExpiresAt.Equal(now.UTC().Add(59*24*time.Hour)) {
		t.Fatalf("mutation = %+v draft=%+v", outcome, draft)
	}
	version, revision, expiry := draft.AggregateVersion, draft.ContentRevision, draft.ExpiresAt
	replay, err := draft.Update(command, now.Add(90*24*time.Hour))
	if err != nil || !replay.Replayed || replay.AggregateVersion != version || replay.ContentRevision != revision ||
		!draft.ExpiresAt.Equal(expiry) || draft.AggregateVersion != version {
		t.Fatalf("replay = %+v err=%v draft=%+v", replay, err, draft)
	}
	if oldExpiry.Equal(draft.ExpiresAt) {
		t.Fatal("successful mutation did not advance expiry")
	}
}

func TestDraftReadDoesNotExtendExpiryAcrossEquivalentTimezones(t *testing.T) {
	draft, _, createdAt := draftTestFixture(t)
	deadline := draft.ExpiresAt
	deadlineInOtherZone := deadline.In(time.FixedZone("UTC-5", -5*3600))
	if !deadlineInOtherZone.Equal(createdAt.Add(30 * 24 * time.Hour)) {
		t.Fatalf("test timestamps are not equal instants: %s/%s", deadlineInOtherZone, createdAt.Add(30*24*time.Hour))
	}
	if _, err := draft.ReadAt(deadlineInOtherZone.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if draft.State != DraftStateActive || !draft.ExpiresAt.Equal(deadline) || draft.AggregateVersion != 1 || draft.ContentRevision != 1 {
		t.Fatalf("read changed active expiry state = %+v", draft)
	}
}

func TestDraftFingerprintBindsEveryCommandDimension(t *testing.T) {
	principal := DraftPrincipal{Subject: "actor", SpaceID: "space"}
	base, err := DraftCommandFingerprint(principal, draftActionUpdate, DraftID("draft"), 3, DraftPatch{})
	if err != nil {
		t.Fatal(err)
	}
	variants := []struct {
		name string
		got  string
	}{
		{"subject", mustDraftFingerprint(t, DraftPrincipal{Subject: "other", SpaceID: "space"}, draftActionUpdate, "draft", 3, DraftPatch{})},
		{"space", mustDraftFingerprint(t, DraftPrincipal{Subject: "actor", SpaceID: "other"}, draftActionUpdate, "draft", 3, DraftPatch{})},
		{"action", mustDraftFingerprint(t, principal, draftActionSubmit, "draft", 3, struct{}{})},
		{"target", mustDraftFingerprint(t, principal, draftActionUpdate, "other", 3, DraftPatch{})},
		{"version", mustDraftFingerprint(t, principal, draftActionUpdate, "draft", 4, DraftPatch{})},
		{"payload", mustDraftFingerprint(t, principal, draftActionUpdate, "draft", 3, DraftPatch{Title: stringPointer("changed")})},
	}
	for _, variant := range variants {
		if variant.got == base {
			t.Errorf("%s did not change fingerprint", variant.name)
		}
	}
}

func mustDraftFingerprint(t *testing.T, principal DraftPrincipal, action, target string, version int64, payload any) string {
	t.Helper()
	fingerprint, err := DraftCommandFingerprint(principal, action, DraftID(target), version, payload)
	if err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func stringPointer(value string) *string { return &value }

func TestDraftCommandConflictStaleAndAuthorityAreFailClosed(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	command := updateTitleCommand(principal, draft, "same-id", "first")
	if _, err := draft.Update(command, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	conflicting := updateTitleCommand(principal, draft, "same-id", "tampered")
	conflicting.ExpectedAggregateVersion = 1
	if _, err := draft.Update(conflicting, now.Add(2*time.Hour)); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	stale := updateTitleCommand(principal, draft, "stale", "stale")
	stale.ExpectedAggregateVersion = 1
	before := *draft
	_, err := draft.Update(stale, now.Add(2*time.Hour))
	var versionErr *DraftStaleVersionError
	if !errors.As(err, &versionErr) || versionErr.CurrentAggregateVersion != 2 {
		t.Fatalf("stale err = %v", err)
	}
	if draft.Content.Title != before.Content.Title || draft.ContentRevision != before.ContentRevision {
		t.Fatal("stale command partially mutated draft")
	}
	unauthorised := command
	unauthorised.CommandID = "old-replay"
	unauthorised.Principal = DraftPrincipal{Subject: "lost", SpaceID: principal.SpaceID}
	if _, err := draft.Update(unauthorised, now.Add(3*time.Hour)); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("unauthorised err = %v", err)
	}
}

func TestDraftExpiryIsAtomicBoundaryMutationAndCannotRevive(t *testing.T) {
	draft, principal, _ := draftTestFixture(t)
	deadline := draft.ExpiresAt
	if draft.ExpireIfDue(deadline.Add(-time.Nanosecond)) {
		t.Fatal("expiry occurred before the exact deadline")
	}
	if draft.State != DraftStateActive || draft.AggregateVersion != 1 || draft.ContentRevision != 1 {
		t.Fatalf("early expiry = %+v", draft)
	}
	read, err := draft.ReadAt(deadline)
	if err != nil || read.State != DraftStateExpired || draft.State != DraftStateExpired {
		t.Fatalf("boundary read = %+v err=%v", read, err)
	}
	if draft.AggregateVersion != 2 || draft.ContentRevision != 2 || !draft.ExpiresAt.Equal(deadline) {
		t.Fatalf("expiry versions/deadline = %d/%d/%s", draft.AggregateVersion, draft.ContentRevision, draft.ExpiresAt)
	}
	version, revision := draft.AggregateVersion, draft.ContentRevision
	command := DraftUpdateCommand{
		CommandID:                "race-after-expiry",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: 1,
		Patch:                    DraftPatch{Title: stringPointer("revived")},
	}
	if _, err := draft.Update(command, deadline.Add(time.Second)); !errors.Is(err, ErrDraftExpired) {
		t.Fatalf("revival err = %v", err)
	}
	if draft.State != DraftStateExpired || draft.AggregateVersion != version || draft.ContentRevision != revision || draft.Content.Title == "revived" {
		t.Fatal("expired draft was revived")
	}
}

func TestDraftAbandonAndSubmittedDraftsAreImmutable(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	abandon := DraftAbandonCommand{CommandID: "abandon", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion}
	outcome, err := draft.Abandon(abandon, now.Add(time.Hour))
	if err != nil || outcome.State != DraftStateAbandoned || draft.State != DraftStateAbandoned {
		t.Fatalf("abandon = %+v err=%v", outcome, err)
	}
	version, revision := draft.AggregateVersion, draft.ContentRevision
	if _, err := draft.Update(updateTitleCommand(principal, draft, "after-abandon", "nope"), now.Add(2*time.Hour)); !errors.Is(err, ErrDraftClosed) {
		t.Fatalf("closed update err = %v", err)
	}
	if draft.AggregateVersion != version || draft.ContentRevision != revision {
		t.Fatal("abandoned draft mutated")
	}

	submitted, principal, now := draftTestFixture(t)
	submit := DraftSubmitCommand{CommandID: "submit", Principal: principal, Target: submitted.ID, ExpectedAggregateVersion: submitted.AggregateVersion}
	prepared, err := submitted.Submit(submit, now.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if prepared.CompetitionInput.ID != DraftCompetitionID(submitted.ID) || submitted.State != DraftStateSubmitted {
		t.Fatalf("submission = %+v draft=%+v", prepared, submitted)
	}
	version, revision = submitted.AggregateVersion, submitted.ContentRevision
	replay, err := submitted.Submit(submit, now.Add(40*24*time.Hour))
	if err != nil || !replay.Outcome.Replayed || replay.Outcome.CompetitionID != prepared.Outcome.CompetitionID || submitted.AggregateVersion != version || submitted.ContentRevision != revision {
		t.Fatalf("submit replay = %+v err=%v", replay, err)
	}
	closedUpdate := updateTitleCommand(principal, submitted, "after-submit", "nope")
	closedUpdate.ExpectedAggregateVersion = submitted.AggregateVersion
	if _, err := submitted.Update(closedUpdate, now.Add(3*time.Hour)); !errors.Is(err, ErrDraftClosed) {
		t.Fatalf("submitted update err = %v", err)
	}
}

func TestDraftPreparationMapsTermsAndStableID(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	visibility := VisibilityUnlisted
	title := "Private Raiders"
	command := DraftUpdateCommand{
		CommandID:                "terms",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    DraftPatch{Title: &title, Visibility: &visibility},
	}
	if _, err := draft.Update(command, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	first, err := draft.PrepareSubmission(now.Add(2 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	second, err := draft.PrepareSubmission(now.Add(3 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.Name != title || first.Visibility != visibility ||
		first.OwnerSpaceID != principal.SpaceID || first.GameID != chessRaidersGameID ||
		first.RulesetVersion != "2026-01" || !reflect.DeepEqual(first.Format, draft.Content.Format) {
		t.Fatalf("mapped inputs = %+v / %+v", first, second)
	}
	if first.ID == "" || ValidateCompetitionID(first.ID) != nil {
		t.Fatalf("invalid stable competition ID %q", first.ID)
	}
}

func TestDraftRejectsUnavailableEconomicModesAndInvalidPolicies(t *testing.T) {
	draft, principal, now := draftTestFixture(t)
	gold := EconomicMode("gold")
	command := DraftUpdateCommand{
		CommandID:                "gold",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    DraftPatch{EconomicMode: &gold},
	}
	if _, err := draft.Update(command, now); !errors.Is(err, ErrEconomicModeUnavailable) {
		t.Fatalf("economic mode err = %v", err)
	}
	if draft.AggregateVersion != 1 || draft.Content.EconomicMode != EconomicModeFree {
		t.Fatal("unavailable economic mode mutated draft")
	}
	badPolicy := EnrollmentPolicy("crafted-policy")
	command.CommandID = "bad-policy"
	command.ExpectedAggregateVersion = draft.AggregateVersion
	command.Patch = DraftPatch{EnrollmentPolicy: &badPolicy}
	if _, err := draft.Update(command, now); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("policy err = %v", err)
	}
}
