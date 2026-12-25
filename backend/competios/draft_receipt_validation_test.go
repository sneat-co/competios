package competios

import (
	"errors"
	"reflect"
	"testing"
)

func TestDraftCreationReceiptsPinHistoricalAuthenticatedAndAdditionalDrafts(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	start := StartOrResumeDraftCommand{CommandID: "receipt-start", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID}
	receipt, err := NewDraftCreationReceipt(start, DraftCreationActionStartOrResume, draft, now)
	if err != nil {
		t.Fatal(err)
	}
	for name, validate := range map[string]func() error{
		"command":          func() error { return ValidateDraftStartReceipt(start, receipt.Receipt) },
		"stored":           func() error { return ValidateStoredDraftStartReceipt(principal, draft.GameID, receipt.Receipt) },
		"history":          func() error { return ValidateDraftStartReceiptAgainstDraft(start, receipt.Receipt, draft) },
		"envelope":         func() error { return ValidateStoredDraftCreationReceipt(principal, draft.GameID, receipt) },
		"envelope-history": func() error { return ValidateDraftCreationReceiptAgainstDraft(principal, draft.GameID, receipt, draft) },
	} {
		if err := validate(); err != nil {
			t.Fatalf("%s receipt validation: %v", name, err)
		}
	}

	beforeUpdate, err := DraftCreationSnapshot(principal, draft.GameID, receipt, draft)
	if err != nil {
		t.Fatalf("creation snapshot: %v", err)
	}
	title := "Updated after creation"
	if _, err := draft.Update(DraftUpdateCommand{CommandID: "receipt-later-update", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion, Patch: DraftPatch{Title: &title}}, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	afterUpdate, err := DraftCreationSnapshot(principal, draft.GameID, receipt, draft)
	if err != nil || !reflect.DeepEqual(beforeUpdate, afterUpdate) || afterUpdate.Content.Title == draft.Content.Title {
		t.Fatalf("creation snapshot changed with later draft state: before=%#v after=%#v draft=%#v err=%v", beforeUpdate, afterUpdate, draft.Content, err)
	}

	tampered := receipt
	tampered.Receipt.Fingerprint = "forged"
	if err := ValidateStoredDraftCreationReceipt(principal, draft.GameID, tampered); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("tampered creation receipt = %v, want invalid draft", err)
	}

	additionalDraft, err := NewChessRaidersDraft(NewDraftInput{ID: "receipt-additional-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: draft.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	additional := CreateAdditionalDraftCommand{CommandID: "receipt-additional", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: additionalDraft.ID}
	additionalReceipt, err := NewDraftCreationReceipt(StartOrResumeDraftCommand(additional), DraftCreationActionAdditional, additionalDraft, now)
	if err != nil {
		t.Fatal(err)
	}
	for name, validate := range map[string]func() error{
		"additional-command": func() error { return ValidateDraftAdditionalReceipt(additional, additionalReceipt.Receipt) },
		"additional-history": func() error {
			return ValidateDraftAdditionalReceiptAgainstDraft(additional, additionalReceipt.Receipt, additionalDraft)
		},
		"additional-envelope": func() error { return ValidateStoredDraftCreationReceipt(principal, draft.GameID, additionalReceipt) },
	} {
		if err := validate(); err != nil {
			t.Fatalf("%s receipt validation: %v", name, err)
		}
	}
	additionalSnapshot, err := DraftCreationSnapshot(principal, draft.GameID, additionalReceipt, additionalDraft)
	if err != nil || additionalSnapshot.DraftID != additionalDraft.ID {
		t.Fatalf("additional creation snapshot = %#v, %v", additionalSnapshot, err)
	}

	if _, err := draft.Clone(); err != nil {
		t.Fatalf("draft clone: %v", err)
	}
	if _, err := (*Draft)(nil).Clone(); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("nil draft clone = %v, want invalid draft", err)
	}
}

func TestProvisionalDraftReceiptValidationBindsOpaqueOwnerContext(t *testing.T) {
	t.Parallel()
	_, _, now := draftTestFixture(t)
	owner := DraftOwner{Kind: DraftOwnerProvisional, Subject: "telegram-owner-1", ContextRef: "telegram-chat-1"}
	draft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{ID: "provisional-receipt-draft", Owner: owner, RulesetVersion: "rules-v1", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	start := ProvisionalStartOrResumeDraftCommand{CommandID: "provisional-receipt-start", Principal: owner, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID}
	if err := ValidateProvisionalStartOrResumeDraftCommand(start); err != nil {
		t.Fatalf("valid provisional start command: %v", err)
	}
	payload, err := ProvisionalStartOrResumeDraftPayload(start)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := ProvisionalStartOrResumeDraftFingerprint(start, payload)
	if err != nil || fingerprint == "" {
		t.Fatalf("provisional fingerprint = %q, %v", fingerprint, err)
	}
	receipt, err := NewProvisionalDraftCreationReceipt(start, draft, now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(payload, receipt.Receipt.CanonicalPayload) || fingerprint != receipt.Receipt.Fingerprint {
		t.Fatalf("provisional receipt did not bind canonical payload/fingerprint: %#v", receipt)
	}
	for name, validate := range map[string]func() error{
		"provisional-command": func() error { return ValidateProvisionalDraftStartReceipt(start, receipt.Receipt) },
		"owner-stored":        func() error { return ValidateStoredDraftStartReceiptForOwner(owner, draft.GameID, receipt.Receipt) },
		"owner-envelope":      func() error { return ValidateStoredDraftCreationReceiptForOwner(owner, draft.GameID, receipt) },
		"owner-history": func() error {
			return ValidateDraftCreationReceiptAgainstDraftForOwner(owner, draft.GameID, receipt, draft)
		},
	} {
		if err := validate(); err != nil {
			t.Fatalf("%s receipt validation: %v", name, err)
		}
	}

	additionalDraft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{ID: "provisional-additional-draft", Owner: owner, RulesetVersion: draft.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	additional := ProvisionalCreateAdditionalDraftCommand{CommandID: "provisional-receipt-additional", Principal: owner, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: additionalDraft.ID}
	if err := ValidateProvisionalCreateAdditionalDraftCommand(additional); err != nil {
		t.Fatalf("valid provisional additional command: %v", err)
	}
	additionalReceipt, err := NewDraftOwnerAdditionalCreationReceipt(additional, additionalDraft, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStoredDraftCreationReceiptForOwner(owner, draft.GameID, additionalReceipt); err != nil {
		t.Fatalf("provisional additional receipt: %v", err)
	}

	wrongOwner := owner
	wrongOwner.ContextRef = "telegram-chat-2"
	if err := ValidateStoredDraftCreationReceiptForOwner(wrongOwner, draft.GameID, receipt); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("cross-context provisional receipt accepted: %v", err)
	}
	if _, err := NewProvisionalDraftCreationReceipt(ProvisionalStartOrResumeDraftCommand{CommandID: start.CommandID, Principal: AuthenticatedDraftOwner(DraftPrincipal{Subject: "account-1", SpaceID: "space-1"}), GameID: start.GameID, RulesetVersion: start.RulesetVersion, DraftID: start.DraftID}, draft, now); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Fatalf("authenticated identity accepted by provisional receipt: %v", err)
	}
}

func TestDraftPrimarySwitchAndMutationResultsArePinnedToBothHistories(t *testing.T) {
	t.Parallel()
	previous, principal, now := draftTestFixture(t)
	target, err := NewChessRaidersDraft(NewDraftInput{ID: "primary-target-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: previous.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	command := MakePrimaryDraftCommand{CommandID: "primary-switch-receipt", Principal: principal, Target: target.ID, ExpectedAggregateVersion: target.AggregateVersion}
	targetOutcome, err := target.RecordPrimarySwitch(command.CommandID, principal, command.ExpectedAggregateVersion, draftActionMakePrimary, previous.ID, now)
	if err != nil {
		t.Fatalf("record target primary switch: %v", err)
	}
	if _, err := previous.RecordPrimarySwitch(command.CommandID, principal, previous.AggregateVersion, draftActionRelinquishPrimary, target.ID, now); err != nil {
		t.Fatalf("record previous primary relinquish: %v", err)
	}
	receipt, err := NewDraftPrimarySwitchReceipt(command, previous.ID, targetOutcome, now)
	if err != nil {
		t.Fatal(err)
	}
	if previousID, err := DraftPrimarySwitchPreviousDraftID(receipt); err != nil || previousID != previous.ID {
		t.Fatalf("previous primary = %q, %v", previousID, err)
	}
	for name, validate := range map[string]func() error{
		"receipt":        func() error { return ValidateDraftPrimarySwitchReceipt(command, receipt) },
		"stored":         func() error { return ValidateStoredDraftPrimarySwitchReceipt(principal, receipt) },
		"target-history": func() error { return ValidateDraftPrimarySwitchReceiptAgainstDraft(command, receipt, target) },
		"both-histories": func() error {
			return ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, target, previous)
		},
	} {
		if err := validate(); err != nil {
			t.Fatalf("%s primary switch validation: %v", name, err)
		}
	}
	tampered := receipt
	tampered.CanonicalPayload = append(tampered.CanonicalPayload, ' ')
	if err := ValidateDraftPrimarySwitchReceipt(command, tampered); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("noncanonical primary receipt accepted: %v", err)
	}

	primaryResult, err := NewDraftMutationResult(target, command.CommandID)
	if err != nil || primaryResult.Action != draftActionMakePrimary || primaryResult.Snapshot == nil {
		t.Fatalf("primary mutation result = %#v, %v", primaryResult, err)
	}
	if err := ValidateDraftMutationResult(target, primaryResult); err != nil {
		t.Fatalf("validate primary mutation result: %v", err)
	}
	brokenResult := CloneDraftMutationResult(primaryResult)
	brokenResult.Snapshot.AggregateVersion++
	if err := ValidateDraftMutationResult(target, brokenResult); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("detached primary mutation snapshot accepted: %v", err)
	}

	title := "Primary switched title"
	update := DraftUpdateCommand{CommandID: "primary-target-update", Principal: principal, Target: target.ID, ExpectedAggregateVersion: target.AggregateVersion, Patch: DraftPatch{Title: &title}}
	if _, err := UpdateDraft(target, update, now.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("update target after switch: %v", err)
	}
	updateResult, err := NewDraftMutationResult(target, update.CommandID)
	if err != nil || updateResult.Action != draftActionUpdate || updateResult.CompetitionSnapshot != nil {
		t.Fatalf("update mutation result = %#v, %v", updateResult, err)
	}

	submissionDraft, err := NewChessRaidersDraft(NewDraftInput{ID: "submission-result-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: previous.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	submit := DraftSubmitCommand{CommandID: "submission-result", Principal: principal, Target: submissionDraft.ID, ExpectedAggregateVersion: submissionDraft.AggregateVersion}
	submission, err := SubmitDraft(submissionDraft, submit, now.AddDate(0, 0, 1))
	if err != nil || submission.Outcome.State != DraftStateSubmitted {
		t.Fatalf("submit draft = %#v, %v", submission, err)
	}
	competition, err := NewCompetitionFromDraftSubmission(submission.CompetitionInput, submit.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCompetitionMatchesSubmittedDraft(submissionDraft, competition); err != nil {
		t.Fatalf("submitted competition binding: %v", err)
	}
	submissionResult, err := NewDraftMutationResult(submissionDraft, submit.CommandID)
	if err != nil || submissionResult.CompetitionSnapshot == nil || submissionResult.CompetitionSnapshot.CompetitionID != competition.ID {
		t.Fatalf("submission mutation result = %#v, %v", submissionResult, err)
	}
	if err := ValidateDraftMutationResult(submissionDraft, submissionResult); err != nil {
		t.Fatalf("validate submission mutation result: %v", err)
	}

	abandoned, err := NewChessRaidersDraft(NewDraftInput{ID: "abandoned-wrapper-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: previous.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if outcome, err := AbandonDraft(abandoned, DraftAbandonCommand{CommandID: "abandoned-wrapper", Principal: principal, Target: abandoned.ID, ExpectedAggregateVersion: abandoned.AggregateVersion}, now); err != nil || outcome.State != DraftStateAbandoned {
		t.Fatalf("abandon wrapper = %#v, %v", outcome, err)
	}
}
