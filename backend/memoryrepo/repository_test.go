package memoryrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New()
	}) {
		t.Error(violation)
	}
}

func TestIndividualEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckIndividualEnrollmentApplication(
		func() matchups.Repository {
			return New()
		},
	) {
		t.Error(violation)
	}
}

func TestManagedEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckManagedEnrollmentApplication(
		func() matchups.Repository {
			return New()
		},
	) {
		t.Error(violation)
	}
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "tamper-owner", SpaceID: "tamper-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "tamper-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "tamper-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := matchups.DraftSubmitCommand{CommandID: "tamper-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	repository.mu.Lock()
	draft := repository.state.drafts[start.DraftID]
	competition := repository.state.competitions[submitted.CompetitionID]
	input := matchups.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := matchups.NewCompetitionFromDraftSubmission(input, submit.CommandID)
	if err != nil {
		repository.mu.Unlock()
		t.Fatal(err)
	}
	if err := tampered.Validate(); err != nil {
		repository.mu.Unlock()
		t.Fatal(err)
	}
	repository.state.competitions[submitted.CompetitionID] = tampered
	if draft == nil {
		repository.mu.Unlock()
		t.Fatal("submitted draft was not persisted")
	}
	repository.mu.Unlock()

	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestPersistedSubmitCompetitionSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "snapshot-owner", SpaceID: "snapshot-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "snapshot-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "snapshot-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := matchups.DraftSubmitCommand{CommandID: "snapshot-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	if _, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	repository.mu.Lock()
	key := draftMutationResultKey{draftID: start.DraftID, commandID: submit.CommandID}
	result, found := repository.state.mutationResults[key]
	if !found || result.CompetitionSnapshot == nil {
		repository.mu.Unlock()
		t.Fatal("submit result has no competition snapshot")
	}
	result.CompetitionSnapshot.Title = "Other valid competition title"
	repository.state.mutationResults[key] = result
	repository.mu.Unlock()
	if _, err := repository.GetDraftMutationResult(ctx, principal, start.DraftID, submit.CommandID); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted competition snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPersistedPrimarySwitchSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "switch-snapshot-owner", SpaceID: "switch-snapshot-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "switch-snapshot-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-snapshot-a"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := matchups.CreateAdditionalDraftCommand{CommandID: "switch-snapshot-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-snapshot-b"}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	switchCommand := matchups.MakePrimaryDraftCommand{CommandID: "switch-snapshot-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
	if _, err := repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	repository.mu.Lock()
	key := draftMutationResultKey{draftID: additional.DraftID, commandID: switchCommand.CommandID}
	result, found := repository.state.mutationResults[key]
	if !found || result.Snapshot == nil {
		repository.mu.Unlock()
		t.Fatal("switch result has no draft snapshot")
	}
	result.Snapshot.Content.Title = "Other valid draft title"
	repository.state.mutationResults[key] = result
	repository.mu.Unlock()
	if _, err := repository.GetDraftMutationResult(ctx, principal, additional.DraftID, switchCommand.CommandID); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted primary-switch snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPrimarySwitchReplayRequiresValidPriorPrimaryHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(*Repository, matchups.DraftID, matchups.DraftID, matchups.MakePrimaryDraftCommand) error
	}{
		{
			name: "prior aggregate deleted",
			corrupt: func(repository *Repository, priorID, _ matchups.DraftID, _ matchups.MakePrimaryDraftCommand) error {
				delete(repository.state.drafts, priorID)
				return nil
			},
		},
		{
			name: "prior receipt missing",
			corrupt: func(repository *Repository, priorID, _ matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				delete(repository.state.drafts[priorID].CommandReceipts, command.CommandID)
				return nil
			},
		},
		{
			name: "prior mutation result corrupted",
			corrupt: func(repository *Repository, priorID, _ matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				key := draftMutationResultKey{draftID: priorID, commandID: command.CommandID}
				result, found := repository.state.mutationResults[key]
				if !found || result.Snapshot == nil {
					return errors.New("prior switch result has no snapshot")
				}
				result.Snapshot.Content.Title = "Other valid prior title"
				repository.state.mutationResults[key] = result
				return nil
			},
		},
		{
			name: "prior aggregate unauthorized",
			corrupt: func(repository *Repository, priorID, _ matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				prior := repository.state.drafts[priorID]
				prior.OwnerSubject = "other-switch-owner"
				prior.Genesis.OwnerSubject = "other-switch-owner"
				receipt := prior.CommandReceipts[command.CommandID]
				otherPrincipal := matchups.DraftPrincipal{Subject: prior.OwnerSubject, SpaceID: prior.OwnerSpaceID}
				fingerprint, err := matchups.DraftCommandFingerprint(
					otherPrincipal,
					receipt.Action,
					prior.ID,
					receipt.ExpectedAggregateVersion,
					struct {
						OtherDraftID matchups.DraftID `json:"otherDraftID,omitempty"`
					}{OtherDraftID: command.Target},
				)
				if err != nil {
					return err
				}
				receipt.Fingerprint = fingerprint
				prior.CommandReceipts[command.CommandID] = receipt
				return prior.Validate()
			},
		},
		{
			name: "prior receipt cross-link corrupted",
			corrupt: func(repository *Repository, priorID, _ matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				prior := repository.state.drafts[priorID]
				receipt := prior.CommandReceipts[command.CommandID]
				payload := struct {
					OtherDraftID matchups.DraftID `json:"otherDraftID,omitempty"`
				}{OtherDraftID: "different-switch-target"}
				canonical, err := json.Marshal(payload)
				if err != nil {
					return err
				}
				fingerprint, err := matchups.DraftCommandFingerprint(
					command.Principal,
					"draft.relinquish-primary",
					prior.ID,
					receipt.ExpectedAggregateVersion,
					payload,
				)
				if err != nil {
					return err
				}
				receipt.CanonicalPayload = canonical
				receipt.Fingerprint = fingerprint
				prior.CommandReceipts[command.CommandID] = receipt
				return prior.Validate()
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			replaying := false
			var replayWrites []DraftFailurePoint
			repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
				if replaying {
					replayWrites = append(replayWrites, point)
				}
				return nil
			})
			principal := matchups.DraftPrincipal{Subject: "switch-history-owner", SpaceID: "switch-history-space"}
			start := matchups.StartOrResumeDraftCommand{CommandID: "switch-history-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-history-a"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			additional := matchups.CreateAdditionalDraftCommand{CommandID: "switch-history-add", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-history-b"}
			if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			command := matchups.MakePrimaryDraftCommand{CommandID: "switch-history-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
			if _, err := repository.MakePrimaryDraft(ctx, command, now.Add(2*time.Minute)); err != nil {
				t.Fatal(err)
			}

			key := draftReceiptKey{slot: draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders"), commandID: command.CommandID}
			repository.mu.Lock()
			if err := test.corrupt(repository, start.DraftID, additional.DraftID, command); err != nil {
				repository.mu.Unlock()
				t.Fatal(err)
			}
			target := repository.state.drafts[additional.DraftID]
			scopedReceipt := repository.state.primarySwitchReceipts[key]
			if err := matchups.ValidateDraftPrimarySwitchReceiptAgainstDraft(command, scopedReceipt, target); err != nil {
				repository.mu.Unlock()
				t.Fatalf("fixture damaged promoted target history: %v", err)
			}
			before, err := cloneState(repository.state)
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}

			replaying = true
			_, replayErr := repository.MakePrimaryDraft(ctx, command, now.Add(3*time.Minute))
			replaying = false
			if !errors.Is(replayErr, matchups.ErrInvalidDraft) {
				t.Fatalf("switch replay with invalid prior history = %v, want ErrInvalidDraft", replayErr)
			}
			if len(replayWrites) != 0 {
				t.Fatalf("failed switch replay attempted writes: %v", replayWrites)
			}
			repository.mu.RLock()
			after, cloneErr := cloneState(repository.state)
			repository.mu.RUnlock()
			if cloneErr != nil {
				t.Fatal(cloneErr)
			}
			if !reflect.DeepEqual(after, before) {
				t.Fatal("failed switch replay mutated memory repository state")
			}
		})
	}
}

func TestSubmitReplayRequiresCompetitionSourceAssociation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(*Repository, matchups.CompetitionID)
	}{
		{
			name: "association missing",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				delete(repository.state.competitionSourceDrafts, competitionID)
			},
		},
		{
			name: "association points elsewhere",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				repository.state.competitionSourceDrafts[competitionID] = "different-source-draft"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := New()
			principal := matchups.DraftPrincipal{Subject: "submit-source-owner", SpaceID: "submit-source-space"}
			start := matchups.StartOrResumeDraftCommand{CommandID: "submit-source-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "submit-source-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			command := matchups.DraftSubmitCommand{CommandID: "submit-source-final", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
			submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			repository.mu.Lock()
			test.corrupt(repository, submitted.CompetitionID)
			draft := repository.state.drafts[start.DraftID]
			competition := repository.state.competitions[submitted.CompetitionID]
			if draft.Validate() != nil || competition.Validate() != nil ||
				matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
				repository.mu.Unlock()
				t.Fatal("fixture damaged the draft or competition instead of only its source association")
			}
			before, err := cloneState(repository.state)
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("ordinary competition read error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("submit replay association error = %v, want ErrInvalidCompetition", err)
			}
			repository.mu.RLock()
			after, cloneErr := cloneState(repository.state)
			repository.mu.RUnlock()
			if cloneErr != nil {
				t.Fatal(cloneErr)
			}
			if !reflect.DeepEqual(after, before) {
				t.Fatal("failed submit replay mutated or backfilled memory repository state")
			}
		})
	}
}

func TestLegacyScopedCommandBoundaryMigratesUnsealedOverPageMemoryOwner(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "memory-limit-owner", SpaceID: "memory-limit-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "memory-limit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "memory-limit-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < matchups.MaxLegacyScopedCommandDrafts; index++ {
		command := matchups.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("memory-limit-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: matchups.DraftID(fmt.Sprintf("memory-limit-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Recreate the pre-M2 state that the migration must support: more than one
	// page of owner history exists, but neither the seal nor direct ledgers do.
	slot := draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	for key := range repository.state.scopedCommands {
		if key.slot == slot {
			delete(repository.state.scopedCommands, key)
		}
	}
	repository.mu.Unlock()

	command := matchups.DraftSubmitCommand{CommandID: "memory-limit-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Hour))
	if err != nil || submitted.CompetitionID != matchups.DraftCompetitionID(start.DraftID) {
		t.Fatalf("over-limit submit = %+v, %v", submitted, err)
	}
	repository.mu.RLock()
	namespace, sealed := repository.state.scopedCommandNamespaces[slot]
	_, ledgered := repository.state.scopedCommands[draftReceiptKey{slot: slot, commandID: command.CommandID}]
	repository.mu.RUnlock()
	if want := matchups.MaxLegacyScopedCommandDrafts + 1; !sealed || namespace.Validate() != nil || len(namespace.LegacyDraftIDs) != want {
		t.Fatalf("migrated owner namespace = %+v, sealed=%v; want %d frozen drafts", namespace, sealed, want)
	}
	if !ledgered {
		t.Fatal("over-limit submit did not write the direct scoped-command ledger")
	}
}

func TestSynchronousLegacyNamespaceMigrationLimitMemory(t *testing.T) {
	principal := matchups.DraftPrincipal{Subject: "memory-migration-cap-owner", SpaceID: "memory-migration-cap-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	state := New().state
	for index := 0; index <= matchups.MaxSynchronousLegacyScopedCommandDrafts; index++ {
		draft, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
			ID:             matchups.DraftID(fmt.Sprintf("memory-migration-cap-%04d", index)),
			OwnerSubject:   principal.Subject,
			OwnerSpaceID:   principal.SpaceID,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			CreatedAt:      now,
		})
		if err != nil {
			t.Fatal(err)
		}
		state.drafts[draft.ID] = draft
	}
	if _, err := prepareScopedCommandNamespace(state, matchups.AuthenticatedDraftOwner(principal), "chess-raiders"); !errors.Is(err, matchups.ErrDraftMigrationRequired) {
		t.Fatalf("oversized synchronous memory migration = %v, want ErrDraftMigrationRequired", err)
	}
}

func TestLegacyAggregateReceiptMigrationSealsMemoryNamespaceAndRejectsCollisions(t *testing.T) {
	ctx := context.Background()
	var writes []DraftFailurePoint
	repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
		writes = append(writes, point)
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "legacy-aggregate-owner", SpaceID: "legacy-aggregate-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-aggregate-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-aggregate-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := matchups.CreateAdditionalDraftCommand{CommandID: "legacy-aggregate-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-aggregate-secondary"}
	created, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	title := "legacy aggregate receipt"
	legacyUpdate := matchups.DraftUpdateCommand{
		CommandID:                "legacy-aggregate-update",
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: created.AggregateVersion,
		Patch:                    matchups.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, legacyUpdate, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Simulate an owner created before the direct ledger/seal migration: the
	// aggregate receipt remains the historical source of truth.
	slot := draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
	legacyKey := draftReceiptKey{slot: slot, commandID: legacyUpdate.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	delete(repository.state.scopedCommands, legacyKey)
	repository.mu.Unlock()

	writes = nil
	conflict := matchups.MakePrimaryDraftCommand{
		CommandID:                legacyUpdate.CommandID,
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: created.AggregateVersion + 1,
	}
	if _, err := repository.MakePrimaryDraft(ctx, conflict, now.Add(3*time.Minute)); !errors.Is(err, matchups.ErrCommandConflict) {
		t.Fatalf("unsealed legacy aggregate collision = %v, want ErrCommandConflict", err)
	}
	if len(writes) != 0 {
		t.Fatalf("rejected legacy collision reached write boundaries: %v", writes)
	}
	repository.mu.RLock()
	_, sealedAfterConflict := repository.state.scopedCommandNamespaces[slot]
	_, ledgeredAfterConflict := repository.state.scopedCommands[legacyKey]
	repository.mu.RUnlock()
	if sealedAfterConflict || ledgeredAfterConflict {
		t.Fatalf("rejected legacy collision sealed=%v ledgered=%v; want neither", sealedAfterConflict, ledgeredAfterConflict)
	}

	migrationTitle := "seal legacy namespace"
	migration := matchups.DraftUpdateCommand{
		CommandID:                "legacy-aggregate-migration",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: 1,
		Patch:                    matchups.DraftPatch{Title: &migrationTitle},
	}
	updated, err := repository.UpdateDraft(ctx, migration, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	repository.mu.RLock()
	namespace, sealed := repository.state.scopedCommandNamespaces[slot]
	repository.mu.RUnlock()
	if !sealed || namespace.Validate() != nil || !reflect.DeepEqual(namespace.LegacyDraftIDs, []matchups.DraftID{start.DraftID, additional.DraftID}) {
		t.Fatalf("sealed legacy namespace = %+v, sealed=%v; want frozen primary and additional", namespace, sealed)
	}

	before, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	writes = nil
	conflict.ExpectedAggregateVersion = updated.AggregateVersion
	if _, err := repository.MakePrimaryDraft(ctx, conflict, now.Add(5*time.Minute)); !errors.Is(err, matchups.ErrCommandConflict) {
		t.Fatalf("sealed legacy aggregate collision = %v, want ErrCommandConflict", err)
	}
	if len(writes) != 0 {
		t.Fatalf("sealed legacy collision reached write boundaries: %v", writes)
	}
	after, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(5*time.Minute))
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("sealed legacy collision mutated additional: before=%+v after=%+v err=%v", before, after, err)
	}
}

func TestSealedMemoryNamespaceUsesImmutableLegacyCommandSummaries(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "memory-summary-owner", SpaceID: "memory-summary-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{
		CommandID: "memory-summary-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "memory-summary-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := matchups.CreateAdditionalDraftCommand{
		CommandID: "memory-summary-additional", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "memory-summary-secondary",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	legacyTitle := "legacy summary"
	legacy := matchups.DraftUpdateCommand{
		CommandID: "memory-summary-legacy", Principal: principal, Target: additional.DraftID,
		ExpectedAggregateVersion: 1, Patch: matchups.DraftPatch{Title: &legacyTitle},
	}
	if _, err := repository.UpdateDraft(ctx, legacy, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	slot := draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	for key := range repository.state.scopedCommands {
		if key.slot == slot {
			delete(repository.state.scopedCommands, key)
		}
	}
	repository.mu.Unlock()

	migrationTitle := "seal summaries"
	migration := matchups.DraftUpdateCommand{
		CommandID: "memory-summary-migration", Principal: principal, Target: start.DraftID,
		ExpectedAggregateVersion: 1, Patch: matchups.DraftPatch{Title: &migrationTitle},
	}
	if _, err := repository.UpdateDraft(ctx, migration, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	legacyScope, err := matchups.DraftUpdateScope(legacy, "chess-raiders")
	if err != nil {
		t.Fatal(err)
	}
	legacyKey := draftReceiptKey{slot: slot, commandID: legacy.CommandID}
	repository.mu.RLock()
	summary, indexed := repository.state.legacyScopedCommands[legacyKey]
	repository.mu.RUnlock()
	if !indexed || summary.conflicting || !summary.scope.Matches(legacyScope) {
		t.Fatalf("sealed memory summary = %+v, indexed=%v", summary, indexed)
	}

	postTitle := "post-seal receipt"
	postSeal := matchups.DraftUpdateCommand{
		CommandID: "memory-summary-post-seal", Principal: principal, Target: additional.DraftID,
		ExpectedAggregateVersion: 2, Patch: matchups.DraftPatch{Title: &postTitle},
	}
	if _, err := repository.UpdateDraft(ctx, postSeal, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	postScope, err := matchups.DraftUpdateScope(postSeal, "chess-raiders")
	if err != nil {
		t.Fatal(err)
	}
	postKey := draftReceiptKey{slot: slot, commandID: postSeal.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommands, postKey)
	_, indexedPostSeal := repository.state.legacyScopedCommands[postKey]
	matched, checkErr := checkScopedCommand(repository.state, matchups.AuthenticatedDraftOwner(principal), postScope)
	repository.mu.Unlock()
	if checkErr != nil || matched || indexedPostSeal {
		t.Fatalf("post-seal live receipt became legacy: matched=%v indexed=%v err=%v", matched, indexedPostSeal, checkErr)
	}
}

func TestScopedCommandNamespaceCloneAndStateValidation(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "namespace-clone-owner", SpaceID: "namespace-clone-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "namespace-clone-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-clone-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	repository.mu.RLock()
	state, err := cloneState(repository.state)
	repository.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	slot := draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
	namespace, err := matchups.NewDraftScopedCommandNamespaceForOwner(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", []matchups.DraftID{start.DraftID})
	if err != nil {
		t.Fatal(err)
	}
	state.scopedCommandNamespaces[slot] = namespace
	if err := validateState(state); err != nil {
		t.Fatalf("valid sealed state: %v", err)
	}
	cloned, err := cloneState(state)
	if err != nil {
		t.Fatal(err)
	}
	clonedNamespace := cloned.scopedCommandNamespaces[slot]
	clonedNamespace.LegacyDraftIDs[0] = "namespace-clone-other"
	cloned.scopedCommandNamespaces[slot] = clonedNamespace
	if got := state.scopedCommandNamespaces[slot].LegacyDraftIDs[0]; got != start.DraftID {
		t.Fatalf("namespace clone aliased legacy IDs: source=%q want %q", got, start.DraftID)
	}
	if err := validateState(cloned); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("state with missing frozen legacy draft = %v, want ErrInvalidDraft", err)
	}
}

func TestCorruptScopedCommandNamespaceFailsClosedWithoutWrites(t *testing.T) {
	for _, test := range []struct {
		name    string
		corrupt func(*matchups.DraftScopedCommandNamespace, matchups.DraftID)
	}{
		{name: "schema", corrupt: func(namespace *matchups.DraftScopedCommandNamespace, _ matchups.DraftID) { namespace.SchemaVersion = 0 }},
		{name: "natural key", corrupt: func(namespace *matchups.DraftScopedCommandNamespace, _ matchups.DraftID) {
			namespace.Subject = "other-owner"
		}},
		{name: "duplicate legacy IDs", corrupt: func(namespace *matchups.DraftScopedCommandNamespace, id matchups.DraftID) {
			namespace.LegacyDraftIDs = []matchups.DraftID{id, id}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			var writes []DraftFailurePoint
			repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
				writes = append(writes, point)
				return nil
			})
			principal := matchups.DraftPrincipal{Subject: "namespace-corrupt-owner", SpaceID: "namespace-corrupt-space"}
			now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
			start := matchups.StartOrResumeDraftCommand{CommandID: "namespace-corrupt-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			slot := draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
			repository.mu.Lock()
			namespace := repository.state.scopedCommandNamespaces[slot]
			test.corrupt(&namespace, start.DraftID)
			repository.state.scopedCommandNamespaces[slot] = namespace
			before, err := cloneState(repository.state)
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			writes = nil
			command := matchups.CreateAdditionalDraftCommand{CommandID: "namespace-corrupt-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-additional"}
			if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, matchups.ErrInvalidDraft) {
				t.Fatalf("corrupt namespace command = %v, want ErrInvalidDraft", err)
			}
			if len(writes) != 0 {
				t.Fatalf("corrupt namespace command reached write boundaries: %v", writes)
			}
			repository.mu.RLock()
			after, err := cloneState(repository.state)
			repository.mu.RUnlock()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(after, before) {
				t.Fatal("corrupt namespace command mutated memory state")
			}
		})
	}
}

func TestLegacyStartReceiptLazilyReservesSharedCommandNamespace(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "legacy-scope-owner", SpaceID: "legacy-scope-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-scope-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-scope-a"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := matchups.CreateAdditionalDraftCommand{CommandID: "legacy-scope-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-scope-b"}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	key := draftReceiptKey{slot: draftSlot(matchups.AuthenticatedDraftOwner(principal), "chess-raiders"), commandID: start.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommands, key)
	repository.mu.Unlock()
	if _, err := repository.MakePrimaryDraft(ctx, matchups.MakePrimaryDraftCommand{CommandID: start.CommandID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrCommandConflict) {
		t.Fatalf("legacy start/switch collision = %v, want ErrCommandConflict", err)
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	repository.mu.RLock()
	_, reserved := repository.state.scopedCommands[key]
	repository.mu.RUnlock()
	if !reserved {
		t.Fatal("matching legacy start replay did not lazily reserve the shared namespace")
	}
}

func TestSubmittedCompetitionSourceAssociationFailsClosed(t *testing.T) {
	ctx := context.Background()
	principal := matchups.DraftPrincipal{Subject: "source-owner", SpaceID: "source-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)

	for _, test := range []struct {
		name    string
		corrupt func(*Repository, matchups.CompetitionID)
	}{
		{
			name: "source draft deleted",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				delete(repository.state.drafts, repository.state.competitionSourceDrafts[competitionID])
			},
		},
		{
			name: "source draft terms changed",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				draft := repository.state.drafts[repository.state.competitionSourceDrafts[competitionID]]
				draft.Content.Title = "tampered source terms"
			},
		},
		{
			name: "association deleted",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				delete(repository.state.competitionSourceDrafts, competitionID)
			},
		},
		{
			name: "association points to non submitted draft",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				active, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
					ID: "active-source", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID,
					RulesetVersion: "v1", CreatedAt: now,
				})
				if err != nil {
					panic(err)
				}
				repository.state.drafts[active.ID] = active
				repository.state.competitionSourceDrafts[competitionID] = "active-source"
			},
		},
		{
			name: "association pointer damaged",
			corrupt: func(repository *Repository, competitionID matchups.CompetitionID) {
				repository.state.competitionSourceDrafts[competitionID] = "bad/source"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := New()
			start := matchups.StartOrResumeDraftCommand{CommandID: "source-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "source-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			submitted, err := repository.SubmitDraft(ctx, matchups.DraftSubmitCommand{CommandID: "source-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}

			repository.mu.Lock()
			test.corrupt(repository, submitted.CompetitionID)
			repository.mu.Unlock()

			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.Update(ctx, submitted.CompetitionID, func(*matchups.Competition) error { return nil }); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestLegacySourceLessDraftCompetitionFailsClosed(t *testing.T) {
	ctx := context.Background()
	repository := New()
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               matchups.DraftCompetitionID("legacy-source-less"),
		Name:             "Legacy source-less cup",
		OwnerSpaceID:     "legacy-space",
		GameID:           "legacy-game",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindIndividual,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	repository.mu.Lock()
	repository.state.competitions[competition.ID] = competition
	repository.mu.Unlock()

	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestCloneStatePreservesCompetitionSourceAssociation(t *testing.T) {
	state := repositoryState{
		competitions:            map[matchups.CompetitionID]*matchups.Competition{},
		drafts:                  map[matchups.DraftID]*matchups.Draft{},
		competitionSourceDrafts: map[matchups.CompetitionID]matchups.DraftID{"competition-draft-source": "source"},
		primaryDrafts:           map[draftSlotKey]matchups.DraftID{},
		startReceipts:           map[draftReceiptKey]matchups.DraftCreationReceipt{},
		mutationResults:         map[draftMutationResultKey]matchups.DraftMutationResult{},
	}
	clone, err := cloneState(state)
	if err != nil {
		t.Fatal(err)
	}
	clone.competitionSourceDrafts["competition-draft-source"] = "changed"
	if state.competitionSourceDrafts["competition-draft-source"] != "source" {
		t.Fatal("cloneState leaked competition source association storage")
	}
}

func TestDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckMultiDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	}) {
		t.Error(violation)
	}
}

func TestProvisionalDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckProvisionalDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	}) {
		t.Error(violation)
	}
}

func TestMakePrimaryDraftFailsClosedForMissingPrimarySlotTarget(t *testing.T) {
	var failureTrace []DraftFailurePoint
	for _, violation := range matchupstest.CheckMissingPrimarySlotFailsClosed(func() matchupstest.MissingPrimarySlotFixture {
		repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			failureTrace = append(failureTrace, point)
			return nil
		})
		return matchupstest.MissingPrimarySlotFixture{
			Repository: repository,
			CorruptPrimarySlot: func(principal matchups.DraftPrincipal, gameID string, missingID matchups.DraftID) error {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				repository.state.primaryDrafts[draftSlot(matchups.AuthenticatedDraftOwner(principal), gameID)] = missingID
				failureTrace = nil
				return nil
			},
			ClearPrimarySlot: func(principal matchups.DraftPrincipal, gameID string) error {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				delete(repository.state.primaryDrafts, draftSlot(matchups.AuthenticatedDraftOwner(principal), gameID))
				failureTrace = nil
				return nil
			},
			ReadPrimarySlot: func(principal matchups.DraftPrincipal, gameID string) (matchups.DraftID, bool, error) {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				id, exists := repository.state.primaryDrafts[draftSlot(matchups.AuthenticatedDraftOwner(principal), gameID)]
				return id, exists, nil
			},
			VerifyNoWriteTrace: func() error {
				if len(failureTrace) != 0 {
					return fmt.Errorf("dangling-slot rejection reached write/commit/response hooks: %v", failureTrace)
				}
				return nil
			},
		}
	}) {
		t.Error(violation)
	}
}

func TestGetDraftRulesetPinRejectsInvalidAndForeignReads(t *testing.T) {
	repository := New()
	principal := matchups.DraftPrincipal{Subject: "pin-owner", SpaceID: "pin-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	command := matchups.StartOrResumeDraftCommand{
		CommandID: "pin-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "pin-v1", DraftID: "pin-draft",
	}
	if _, err := repository.StartOrResumeDraft(context.Background(), command, now); err != nil {
		t.Fatal(err)
	}
	if pin, err := repository.GetDraftRulesetPin(context.Background(), principal, command.DraftID); err != nil || pin != command.RulesetVersion {
		t.Fatalf("pin = %q, %v; want %q", pin, err, command.RulesetVersion)
	}
	outsider := matchups.DraftPrincipal{Subject: "pin-outsider", SpaceID: principal.SpaceID}
	if _, err := repository.GetDraftRulesetPin(context.Background(), outsider, command.DraftID); !errors.Is(err, matchups.ErrDraftNotFound) {
		t.Fatalf("foreign pin error = %v, want ErrDraftNotFound", err)
	}
	if _, err := repository.GetDraftRulesetPin(context.Background(), principal, "pin-missing"); !errors.Is(err, matchups.ErrDraftNotFound) {
		t.Fatalf("missing pin error = %v, want ErrDraftNotFound", err)
	}
	if _, err := repository.GetDraftRulesetPin(context.Background(), matchups.DraftPrincipal{}, command.DraftID); !errors.Is(err, matchups.ErrInvalidDraftCommand) {
		t.Fatalf("invalid pin error = %v, want ErrInvalidDraftCommand", err)
	}
}
