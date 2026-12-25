package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestClaimAndSubmitDraftPreservesProvisionalHistory(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, time.July, 29, 10, 0, 0, 0, time.UTC)
	source := DraftOwner{
		Kind:       DraftOwnerProvisional,
		Subject:    "telegram-owner-1",
		ContextRef: "telegram-context-1",
	}
	target := DraftOwner{Subject: "actor-1", SpaceID: "space-1"}
	draft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{
		ID:             "claim-domain-draft",
		Owner:          source,
		RulesetVersion: "v1",
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	title := "Claimed Telegram Cup"
	updated, err := draft.UpdateProvisional(ProvisionalDraftUpdateCommand{
		CommandID:                "claim-domain-update",
		Principal:                source,
		Target:                   draft.ID,
		ExpectedAggregateVersion: 1,
		Patch:                    DraftPatch{Title: &title},
	}, createdAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	command := DraftClaimAndSubmitCommand{
		CommandID:                "claim-domain-submit",
		Source:                   source,
		Target:                   target,
		DraftID:                  draft.ID,
		ExpectedAggregateVersion: updated.AggregateVersion,
	}
	submission, err := ClaimAndSubmitDraft(draft, command, createdAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if submission.Outcome.Replayed || submission.Outcome.State != DraftStateSubmitted ||
		submission.CompetitionInput.OwnerSpaceID != target.SpaceID ||
		!draft.SourcePrincipal().Equal(source) ||
		!draft.EffectivePrincipal().Equal(target) ||
		draft.Genesis.OwnerSubject != source.Subject ||
		draft.Genesis.OwnerContextRef != source.ContextRef {
		t.Fatalf("unexpected claimed draft: %#v / %#v", draft, submission)
	}
	if err := draft.Validate(); err != nil {
		t.Fatalf("claimed draft validation: %v", err)
	}
	beforeClaim, err := DraftOutcomeSnapshotAt(draft, updated.AggregateVersion)
	if err != nil {
		t.Fatal(err)
	}
	if beforeClaim.OwnerKind != DraftOwnerProvisional ||
		beforeClaim.OwnerContextRef != source.ContextRef ||
		beforeClaim.OwnerSpaceID != "" {
		t.Fatalf("pre-claim snapshot leaked or lost owner context: %#v", beforeClaim)
	}
	claimed, err := DraftOutcomeSnapshotAt(draft, submission.Outcome.AggregateVersion)
	if err != nil {
		t.Fatal(err)
	}
	if normalizedDraftOwnerKind(claimed.OwnerKind) != DraftOwnerAuthenticated ||
		claimed.OwnerSpaceID != target.SpaceID || claimed.OwnerContextRef != "" {
		t.Fatalf("claim snapshot owner = %#v", claimed)
	}
	competition, err := NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		t.Fatalf("competition binding: %v", err)
	}
	for _, test := range []struct {
		name   string
		tamper func(*DraftOwnershipClaim)
	}{
		{
			name: "fingerprint",
			tamper: func(claim *DraftOwnershipClaim) {
				claim.Fingerprint = "tampered"
			},
		},
		{
			name: "canonical-payload",
			tamper: func(claim *DraftOwnershipClaim) {
				claim.CanonicalPayload = []byte(`{}`)
			},
		},
		{
			name: "outcome",
			tamper: func(claim *DraftOwnershipClaim) {
				claim.Outcome.AggregateVersion++
			},
		},
		{
			name: "claim-time",
			tamper: func(claim *DraftOwnershipClaim) {
				claim.ClaimedAt = createdAt
			},
		},
	} {
		t.Run("rejects-tampered-"+test.name+"-on-replay", func(t *testing.T) {
			tampered, err := CloneDraft(draft)
			if err != nil {
				t.Fatal(err)
			}
			test.tamper(tampered.OwnershipClaim)
			if _, err := ClaimAndSubmitDraft(tampered, command, createdAt.Add(3*time.Minute)); !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("tampered replay = %v", err)
			}
		})
	}

	replayed, err := ClaimAndSubmitDraft(draft, command, createdAt.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !replayed.Outcome.Replayed ||
		replayed.Outcome.AggregateVersion != submission.Outcome.AggregateVersion {
		t.Fatalf("replay = %#v", replayed)
	}
}

func TestClaimAndSubmitDraftFailuresDoNotPartiallyBind(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, time.July, 29, 11, 0, 0, 0, time.UTC)
	source := DraftOwner{
		Kind:    DraftOwnerProvisional,
		Subject: "telegram-owner-2",
		SpaceID: "intended-space",
	}
	target := DraftOwner{Subject: "actor-2", SpaceID: "target-space"}
	newDraft := func() *Draft {
		draft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{
			ID:             "claim-domain-failure",
			Owner:          source,
			RulesetVersion: "v1",
			CreatedAt:      createdAt,
		})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	tests := []struct {
		name    string
		command DraftClaimAndSubmitCommand
		now     time.Time
		want    error
	}{
		{
			name: "wrong-source",
			command: DraftClaimAndSubmitCommand{
				CommandID: "claim-wrong-source",
				Source:    DraftOwner{Kind: DraftOwnerProvisional, Subject: "other-owner", SpaceID: source.SpaceID},
				Target:    target, DraftID: "claim-domain-failure", ExpectedAggregateVersion: 1,
			},
			now:  createdAt.Add(time.Minute),
			want: ErrDraftNotFound,
		},
		{
			name: "stale",
			command: DraftClaimAndSubmitCommand{
				CommandID: "claim-stale", Source: source, Target: target,
				DraftID: "claim-domain-failure", ExpectedAggregateVersion: 2,
			},
			now:  createdAt.Add(time.Minute),
			want: ErrDraftStaleVersion,
		},
		{
			name: "expired",
			command: DraftClaimAndSubmitCommand{
				CommandID: "claim-expired", Source: source, Target: target,
				DraftID: "claim-domain-failure", ExpectedAggregateVersion: 1,
			},
			now:  createdAt.Add(draftExpiry),
			want: ErrDraftExpired,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			draft := newDraft()
			before := *draft
			_, err := ClaimAndSubmitDraft(draft, test.command, test.now)
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			if errors.Is(test.want, ErrDraftExpired) {
				if draft.State != DraftStateExpired || draft.OwnershipClaim != nil {
					t.Fatalf("expiry should be the only committed domain mutation: %#v", draft)
				}
				return
			}
			if !reflect.DeepEqual(draft, &before) {
				t.Fatalf("failed claim mutated draft\n got: %#v\nwant: %#v", draft, &before)
			}
		})
	}
}

func TestProvisionalDraftRejectsLegacyDirectSubmitBeforeExpiryMutation(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, time.July, 29, 11, 30, 0, 0, time.UTC)
	source := DraftOwner{
		Kind:    DraftOwnerProvisional,
		Subject: "telegram-space-owner",
		SpaceID: "intended-space",
	}
	draft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{
		ID:             "provisional-direct-submit-domain",
		Owner:          source,
		RulesetVersion: "v1",
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeState := draft.State
	beforeAggregateVersion := draft.AggregateVersion
	beforeContentRevision := draft.ContentRevision
	beforeLastMutation := draft.LastMutation
	beforeExpiresAt := draft.ExpiresAt
	beforeExpiredAt := draft.ExpiredAt
	beforeReceiptCount := len(draft.CommandReceipts)
	_, err = draft.Submit(DraftSubmitCommand{
		CommandID: "provisional-direct-submit-domain",
		Principal: DraftPrincipal{
			Subject: source.Subject,
			SpaceID: source.SpaceID,
		},
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
	}, draft.ExpiresAt)
	if !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("direct submit at expiry = %v, want ErrDraftNotFound", err)
	}
	if draft.State != beforeState ||
		draft.AggregateVersion != beforeAggregateVersion ||
		draft.ContentRevision != beforeContentRevision ||
		!draft.LastMutation.Equal(beforeLastMutation) ||
		!draft.ExpiresAt.Equal(beforeExpiresAt) ||
		!draft.ExpiredAt.Equal(beforeExpiredAt) ||
		len(draft.CommandReceipts) != beforeReceiptCount ||
		draft.OwnershipClaim != nil {
		t.Fatalf("direct submit at expiry mutated provisional draft: %#v", draft)
	}
}
