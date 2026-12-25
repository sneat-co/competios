package competios

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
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
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	if draft.State != DraftStateActive || draft.GameID != chessRaidersGameID ||
		draft.OwnerSubject != principal.Subject || draft.OwnerSpaceID != principal.SpaceID {
		t.Fatalf("identity/state = %+v", draft)
	}
	if draft.Content.Title != defaultChessRaidersTitle ||
		draft.Content.ParticipantKind != ParticipantKindTeam ||
		draft.Content.Format != (Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2}) ||
		draft.Content.RosterPolicy != (RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}) ||
		draft.Content.Visibility != VisibilityPublic ||
		draft.Content.EnrollmentPolicy != EnrollmentPolicyApprovalRequired ||
		draft.Content.EconomicMode != EconomicModeFree {
		t.Fatalf("defaults = %+v", draft.Content)
	}
	if !draft.CreatedAt.Equal(now) || !draft.LastMutation.Equal(now) ||
		!draft.ExpiresAt.Equal(now.Add(draftExpiry)) ||
		draft.AggregateVersion != 1 || draft.ContentRevision != 1 {
		t.Fatalf("versions/expiry = %d/%d %s", draft.AggregateVersion, draft.ContentRevision, draft.ExpiresAt)
	}
}

func TestDraftCreationAndIDsFailClosed(t *testing.T) {
	t.Parallel()
	_, principal, now := draftTestFixture(t)
	for _, gameID := range []string{"", "preferans", "chess_raiders"} {
		t.Run("game-"+gameID, func(t *testing.T) {
			_, err := NewDraft(NewDraftInput{
				ID:             "safe-draft",
				OwnerSubject:   principal.Subject,
				OwnerSpaceID:   principal.SpaceID,
				GameID:         gameID,
				RulesetVersion: "rules-v1",
				CreatedAt:      now,
			})
			if !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("NewDraft game %q error = %v", gameID, err)
			}
		})
	}
	if _, err := NewChessRaidersDraft(NewDraftInput{
		ID:             "wrong-game",
		OwnerSubject:   principal.Subject,
		OwnerSpaceID:   principal.SpaceID,
		GameID:         "preferans",
		RulesetVersion: "rules-v1",
		CreatedAt:      now,
	}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("NewChessRaidersDraft explicit wrong game error = %v", err)
	}
	for _, id := range []DraftID{"bad/id", "has space", DraftID(strings.Repeat("a", maxDraftIDLength+1))} {
		t.Run("id-"+string(id[:min(len(id), 12)]), func(t *testing.T) {
			_, err := NewChessRaidersDraft(NewDraftInput{
				ID:             id,
				OwnerSubject:   principal.Subject,
				OwnerSpaceID:   principal.SpaceID,
				RulesetVersion: "rules-v1",
				CreatedAt:      now,
			})
			if !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("NewChessRaidersDraft ID %q error = %v", id, err)
			}
		})
	}

	draft, principal, _ := draftTestFixture(t)
	for _, commandID := range []string{"bad/command", strings.Repeat("c", maxDraftCommandIDLength+1)} {
		command := updateTitleCommand(principal, draft, commandID, "blocked")
		if _, err := draft.Update(command, now.Add(time.Hour)); !errors.Is(err, ErrInvalidDraftCommand) {
			t.Fatalf("unsafe command ID %q error = %v", commandID, err)
		}
	}
	if draft.AggregateVersion != 1 || len(draft.CommandReceipts) != 0 {
		t.Fatal("unsafe command ID mutated draft")
	}
}

func TestDraftGenesisRejectsIndependentImmutableFieldRewrites(t *testing.T) {
	t.Parallel()
	draft, _, _ := draftTestFixture(t)
	tests := []struct {
		name   string
		mutate func(*Draft)
	}{
		{"id", func(d *Draft) { d.ID = "other-draft" }},
		{"owner-subject", func(d *Draft) { d.OwnerSubject = "other-owner" }},
		{"owner-space", func(d *Draft) { d.OwnerSpaceID = "other-space" }},
		{"owner-kind", func(d *Draft) { d.OwnerKind = DraftOwnerProvisional }},
		{"owner-context", func(d *Draft) { d.OwnerContextRef = "other-context" }},
		{"game", func(d *Draft) { d.GameID = "other-game" }},
		{"ruleset", func(d *Draft) { d.RulesetVersion = "other-rules" }},
		{"created-at", func(d *Draft) { d.CreatedAt = d.CreatedAt.Add(time.Second) }},
		{"default-content", func(d *Draft) { d.Genesis.DefaultContent.Title = "rewritten default" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate, err := CloneDraft(draft)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("immutable rewrite validation error = %v, want ErrInvalidDraft", err)
			}
		})
	}
}

func TestDraftCommandsRejectClockBeforeCreationOrLastMutation(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	beforeCreation := updateTitleCommand(principal, draft, "before-creation", "blocked")
	if _, err := draft.Update(beforeCreation, now.Add(-time.Nanosecond)); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Fatalf("before creation command error = %v", err)
	}
	if draft.AggregateVersion != 1 || draft.Content.Title == "blocked" {
		t.Fatal("before creation command mutated draft")
	}
	first := updateTitleCommand(principal, draft, "first", "first")
	if _, err := draft.Update(first, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	beforeLastMutation := updateTitleCommand(principal, draft, "before-last", "blocked again")
	beforeLastMutation.ExpectedAggregateVersion = draft.AggregateVersion
	if _, err := draft.Update(beforeLastMutation, draft.LastMutation.Add(-time.Nanosecond)); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Fatalf("before last mutation command error = %v", err)
	}
	if draft.AggregateVersion != 2 || draft.Content.Title != "first" {
		t.Fatal("before last mutation command mutated draft")
	}
}

func TestDraftUpdateReplayAndExpiryVersions(t *testing.T) {
	t.Parallel()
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
	replay, err := draft.Update(command, now.Add(30*24*time.Hour))
	if err != nil || !replay.Replayed || replay.AggregateVersion != version || replay.ContentRevision != revision ||
		!draft.ExpiresAt.Equal(expiry) || draft.AggregateVersion != version {
		t.Fatalf("replay = %+v err=%v draft=%+v", replay, err, draft)
	}
	if oldExpiry.Equal(draft.ExpiresAt) {
		t.Fatal("successful mutation did not advance expiry")
	}
	if _, err := draft.Update(command, expiry.In(time.FixedZone("UTC-7", -7*3600))); !errors.Is(err, ErrDraftExpired) {
		t.Fatalf("replay at expiry error = %v, want ErrDraftExpired", err)
	}
	if draft.State != DraftStateExpired || draft.AggregateVersion != version+1 ||
		draft.ContentRevision != revision+1 || !draft.ExpiresAt.Equal(expiry) ||
		!draft.ExpiredAt.Equal(expiry) {
		t.Fatalf("expiry before replay = %+v", draft)
	}
	if err := draft.Validate(); err != nil {
		t.Fatalf("expired draft validation: %v", err)
	}
}

func TestDraftReadDoesNotExtendExpiryAcrossEquivalentTimezones(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestDraftValidateReconstructsReceiptsAndRejectsTampering(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	if _, err := draft.Update(updateTitleCommand(principal, draft, "receipt-a", "First"), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	visibility := VisibilityUnlisted
	if _, err := draft.Update(DraftUpdateCommand{
		CommandID:                "receipt-b",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    DraftPatch{Visibility: &visibility},
	}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := draft.Validate(); err != nil {
		t.Fatalf("valid receipt history rejected: %v", err)
	}

	tampering := []struct {
		name   string
		mutate func(*Draft)
	}{
		{"fingerprint", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Fingerprint = strings.Repeat("0", 64)
			})
		}},
		{"payload", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.CanonicalPayload = []byte(`{"title":"tampered"}`)
			})
		}},
		{"action", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Action = draftActionSubmit
			})
		}},
		{"target", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Target = "other-draft"
			})
		}},
		{"expected-version", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.ExpectedAggregateVersion++
			})
		}},
		{"outcome-aggregate-version", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.AggregateVersion++
			})
		}},
		{"outcome-content-revision", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.ContentRevision++
			})
		}},
		{"outcome-state", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.State = DraftStateAbandoned
			})
		}},
		{"outcome-competition", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.CompetitionID = "forged-competition"
			})
		}},
		{"outcome-expiry", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.ExpiresAt = receipt.Outcome.ExpiresAt.Add(time.Second)
			})
		}},
		{"processed-at", func(d *Draft) {
			mutateDraftReceipt(d, "receipt-a", func(receipt *DraftCommandReceipt) {
				receipt.ProcessedAt = d.CreatedAt.Add(-time.Second)
			})
		}},
		{"duplicate-version-occupancy", func(d *Draft) {
			first := d.CommandReceipts["receipt-a"]
			mutateDraftReceipt(d, "receipt-b", func(receipt *DraftCommandReceipt) {
				receipt.Outcome.AggregateVersion = first.Outcome.AggregateVersion
			})
		}},
		{"current-version", func(d *Draft) {
			d.AggregateVersion++
		}},
		{"current-state", func(d *Draft) {
			d.State = DraftStateSubmitted
			d.CompetitionID = DraftCompetitionID(d.ID)
		}},
	}
	for _, test := range tampering {
		t.Run(test.name, func(t *testing.T) {
			tampered, err := CloneDraft(draft)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(tampered)
			if err := tampered.Validate(); !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("Validate() error = %v, want ErrInvalidDraft", err)
			}
		})
	}
}

func TestDraftValidateComparesTimestampInstantsAcrossTimezones(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	if _, err := draft.Update(updateTitleCommand(principal, draft, "timezone", "Timezone Cup"), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	otherZone := time.FixedZone("UTC-8", -8*3600)
	draft.CreatedAt = draft.CreatedAt.In(otherZone)
	draft.LastMutation = draft.LastMutation.In(otherZone)
	draft.ExpiresAt = draft.ExpiresAt.In(otherZone)
	mutateDraftReceipt(draft, "timezone", func(receipt *DraftCommandReceipt) {
		receipt.ProcessedAt = receipt.ProcessedAt.In(otherZone)
		receipt.Outcome.ExpiresAt = receipt.Outcome.ExpiresAt.In(otherZone)
	})
	if err := draft.Validate(); err != nil {
		t.Fatalf("equal timestamp instants rejected: %v", err)
	}
}

func mutateDraftReceipt(draft *Draft, commandID string, mutate func(*DraftCommandReceipt)) {
	receipt := draft.CommandReceipts[commandID]
	mutate(&receipt)
	draft.CommandReceipts[commandID] = receipt
}

func TestDraftCommandConflictStaleAndAuthorityAreFailClosed(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	if !draft.ExpiredAt.Equal(deadline) {
		t.Fatalf("ExpiredAt = %s, want boundary %s", draft.ExpiredAt, deadline)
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

	unauthorisedDraft, _, _ := draftTestFixture(t)
	unauthorised := updateTitleCommand(
		DraftPrincipal{Subject: "other", SpaceID: principal.SpaceID},
		unauthorisedDraft,
		"unauthorised-at-expiry",
		"blocked",
	)
	if _, err := unauthorisedDraft.Update(unauthorised, unauthorisedDraft.ExpiresAt); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("unauthorised expiry error = %v, want concealed not-found", err)
	}
	if unauthorisedDraft.State != DraftStateActive || unauthorisedDraft.AggregateVersion != 1 ||
		unauthorisedDraft.ContentRevision != 1 || !unauthorisedDraft.ExpiredAt.IsZero() {
		t.Fatalf("unauthorised access mutated draft lifecycle: %+v", unauthorisedDraft)
	}
}

func TestDraftExpiredAtAuditValidation(t *testing.T) {
	t.Parallel()
	t.Run("exact boundary in equivalent timezone", func(t *testing.T) {
		draft, _, _ := draftTestFixture(t)
		deadline := draft.ExpiresAt
		equivalentBoundary := deadline.In(time.FixedZone("UTC-9", -9*3600))
		if !draft.ExpireIfDue(equivalentBoundary) {
			t.Fatal("exact-boundary expiry did not apply")
		}
		draft.ExpiredAt = equivalentBoundary
		if !draft.ExpiredAt.Equal(deadline) {
			t.Fatalf("timestamps are not equal instants: %s/%s", draft.ExpiredAt, deadline)
		}
		if err := draft.Validate(); err != nil {
			t.Fatalf("exact-boundary ExpiredAt rejected: %v", err)
		}
	})

	t.Run("late first access", func(t *testing.T) {
		draft, _, _ := draftTestFixture(t)
		late := draft.ExpiresAt.Add(7 * 24 * time.Hour)
		if !draft.ExpireIfDue(late) {
			t.Fatal("late expiry did not apply")
		}
		if !draft.ExpiredAt.Equal(late) {
			t.Fatalf("ExpiredAt = %s, want %s", draft.ExpiredAt, late)
		}
		if err := draft.Validate(); err != nil {
			t.Fatalf("late ExpiredAt rejected: %v", err)
		}
	})

	t.Run("missing", func(t *testing.T) {
		draft, _, _ := draftTestFixture(t)
		draft.ExpireIfDue(draft.ExpiresAt)
		draft.ExpiredAt = time.Time{}
		if err := draft.Validate(); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("missing ExpiredAt error = %v", err)
		}
	})

	t.Run("before deadline", func(t *testing.T) {
		draft, _, _ := draftTestFixture(t)
		deadline := draft.ExpiresAt
		draft.ExpireIfDue(deadline)
		draft.ExpiredAt = deadline.Add(-time.Nanosecond)
		if err := draft.Validate(); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("early ExpiredAt error = %v", err)
		}
	})

	t.Run("present on active draft", func(t *testing.T) {
		draft, _, _ := draftTestFixture(t)
		draft.ExpiredAt = draft.ExpiresAt
		if err := draft.Validate(); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("active ExpiredAt error = %v", err)
		}
	})
}

func TestDraftAbandonAndSubmittedDraftsAreImmutable(t *testing.T) {
	t.Parallel()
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
	if err := draft.Validate(); err != nil {
		t.Fatalf("abandoned draft validation: %v", err)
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
	if err := submitted.Validate(); err != nil {
		t.Fatalf("submitted draft validation: %v", err)
	}
}

func TestDraftPreparationMapsTermsAndStableID(t *testing.T) {
	t.Parallel()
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

func TestValidateCompetitionMatchesSubmittedDraftRejectsIndependentTampering(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	submission, err := draft.Submit(DraftSubmitCommand{
		CommandID:                "submit-for-competition-link",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
	}, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	competition, err := NewCompetitionFromDraftSubmission(submission.CompetitionInput, "submit-for-competition-link")
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		t.Fatalf("canonical submitted competition: %v", err)
	}

	withCanonicalCreateReceipt := func(t *testing.T, competition *Competition) {
		t.Helper()
		input := NewCompetitionInput{
			ID: competition.ID, Name: competition.Name, OwnerSpaceID: competition.OwnerSpaceID,
			LeagueSpaceID: competition.LeagueSpaceID, GameID: competition.GameID,
			RulesetVersion: competition.RulesetVersion, ParticipantKind: competition.ParticipantKind,
			Visibility: competition.Visibility, EnrollmentPolicy: competition.EnrollmentPolicy,
			Format: competition.Format, RosterPolicy: competition.RosterPolicy,
			PostLockWithdrawalPolicy: competition.PostLockWithdrawalPolicy, CreatedAt: competition.CreatedAt,
		}
		receipt := competition.ProcessedCommands["submit-for-competition-link"]
		hash := commandPayloadHash("create-competition", input)
		receipt.PayloadHash = hash
		competition.ProcessedCommands["submit-for-competition-link"] = receipt
	}

	validMismatches := []struct {
		name   string
		mutate func(*Competition)
	}{
		{"title", func(c *Competition) { c.Name = "Other Raiders" }},
		{"space", func(c *Competition) { c.OwnerSpaceID = "other-space" }},
		{"game", func(c *Competition) { c.GameID = "other-game" }},
		{"ruleset", func(c *Competition) { c.RulesetVersion = "other-ruleset" }},
		{"format", func(c *Competition) { c.Format = Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 3} }},
		{"policy", func(c *Competition) { c.EnrollmentPolicy = EnrollmentPolicyOpen }},
	}
	for _, test := range validMismatches {
		t.Run(test.name, func(t *testing.T) {
			tampered, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(tampered)
			withCanonicalCreateReceipt(t, tampered)
			if err := tampered.Validate(); err != nil {
				t.Fatalf("tampered competition must remain independently valid: %v", err)
			}
			if err := ValidateCompetitionMatchesSubmittedDraft(draft, tampered); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("ValidateCompetitionMatchesSubmittedDraft() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}

	for _, test := range []struct {
		name   string
		mutate func(*Competition)
	}{
		{"receipt-hash", func(c *Competition) {
			receipt := c.ProcessedCommands["submit-for-competition-link"]
			receipt.PayloadHash = strings.Repeat("0", 64)
			c.ProcessedCommands["submit-for-competition-link"] = receipt
		}},
		{"receipt-action", func(c *Competition) {
			receipt := c.ProcessedCommands["submit-for-competition-link"]
			receipt.Action = "enroll"
			c.ProcessedCommands["submit-for-competition-link"] = receipt
		}},
		{"receipt-time", func(c *Competition) {
			receipt := c.ProcessedCommands["submit-for-competition-link"]
			receipt.ProcessedAt = receipt.ProcessedAt.Add(time.Second)
			c.ProcessedCommands["submit-for-competition-link"] = receipt
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tampered, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(tampered)
			if err := ValidateCompetitionMatchesSubmittedDraft(draft, tampered); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("ValidateCompetitionMatchesSubmittedDraft() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestCoreDraftPatchAllowsOnlyTitleVisibilityAndEnrollment(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	participantKind := ParticipantKindPerson
	format := Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 3}
	roster := RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 8}
	seeding := DraftSeedingPolicy("manual")
	scheduling := DraftSchedulingPolicy("manual")
	free := EconomicModeFree
	forbidden := []struct {
		name  string
		patch DraftPatch
	}{
		{"empty", DraftPatch{}},
		{"participant", DraftPatch{ParticipantKind: &participantKind}},
		{"format", DraftPatch{Format: &format}},
		{"roster", DraftPatch{RosterPolicy: &roster}},
		{"seeding", DraftPatch{SeedingPolicy: &seeding}},
		{"scheduling", DraftPatch{SchedulingPolicy: &scheduling}},
		{"free-economic", DraftPatch{EconomicMode: &free}},
	}
	for i, test := range forbidden {
		t.Run(test.name, func(t *testing.T) {
			command := DraftUpdateCommand{
				CommandID:                "forbidden-" + string(rune('a'+i)),
				Principal:                principal,
				Target:                   draft.ID,
				ExpectedAggregateVersion: draft.AggregateVersion,
				Patch:                    test.patch,
			}
			if _, err := draft.Update(command, now.Add(time.Hour)); !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("error = %v, want ErrInvalidDraft", err)
			}
			if draft.AggregateVersion != 1 || draft.ContentRevision != 1 || len(draft.CommandReceipts) != 0 {
				t.Fatal("forbidden core draft patch mutated draft")
			}
		})
	}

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

	title := "Open Raiders"
	visibility := VisibilityUnlisted
	policy := EnrollmentPolicyOpen
	command.CommandID = "allowed-fields"
	command.Patch = DraftPatch{Title: &title, Visibility: &visibility, EnrollmentPolicy: &policy}
	if _, err := draft.Update(command, now.Add(time.Hour)); err != nil {
		t.Fatalf("allowed core draft patch error = %v", err)
	}
	if draft.Content.Title != title || draft.Content.Visibility != visibility ||
		draft.Content.EnrollmentPolicy != policy {
		t.Fatalf("allowed core draft patch content = %+v", draft.Content)
	}
}

func TestByeCapableKnockoutProjectsItsPublishedFormatTemplate(t *testing.T) {
	t.Parallel()
	got := formatToContract(Format{
		Kind:           FormatKindByeCapableKnockoutV1,
		KnockoutRounds: 4,
	})
	want := contract4competios.FormatSelection{
		TemplateID: contract4competios.FormatTemplateByeCapableKnockoutV1,
		Parameters: contract4competios.FormatParameters{Rounds: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bye-capable format projection = %#v, want %#v", got, want)
	}
}
