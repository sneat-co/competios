package memoryrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckRepository(func() competios.Repository {
		return New()
	}) {
		t.Error(violation)
	}
}

// protectedCompetition returns an empty repository and one valid protected
// creation for it.
func protectedCompetition(t *testing.T) (*Repository, *competios.Competition, competios.CompetitionCreationReceipt) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	competition, err := competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{
		ID: "protected-competition", Name: "Protected Competition", OwnerSpaceID: "owner-space",
		GameID: "generic-game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	}, "create-command")
	if err != nil {
		t.Fatal(err)
	}
	request := competios.CompetitionCreationAuthorityRequest{
		CommandID: "create-command", CompetitionID: competition.ID, OwnerSpaceID: competition.OwnerSpaceID, ActorID: "organiser",
	}
	receipt := competios.CompetitionCreationReceipt{
		Request: request,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "create-reservation", CommandID: request.CommandID,
			SubjectUserID: "user", ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
		Delegation: &competios.CompetitionCreationDelegation{
			ProviderID: "bootstrap", ReservationID: "bootstrap-reservation", RootCommandID: "bootstrap-root",
			CommandID: request.CommandID, ActorID: request.ActorID, SpaceID: request.OwnerSpaceID,
			Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: "bootstrap-revision", EvidenceID: "bootstrap-evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
	}
	return NewWithCompetitionCreationClock(func() time.Time { return now }), competition, receipt
}

func TestProtectedCompetitionReceiptIsStoredByValueAndBindsLoadedOwner(t *testing.T) {
	repository, competition, receipt := protectedCompetition(t)
	stored, created, err := repository.EnsureCompetitionCreation(context.Background(), competition, receipt)
	if err != nil || !created || stored.ID != competition.ID {
		t.Fatalf("protected create = (%+v, %v, %v)", stored, created, err)
	}
	receipt.Delegation.EvidenceID = "caller-mutation"
	persisted, exists := repository.CompetitionCreationReceipt(competition.ID)
	if !exists || persisted.Delegation.EvidenceID != "bootstrap-evidence" {
		t.Fatalf("persisted receipt aliases caller: %+v", persisted)
	}
	persisted.Delegation.EvidenceID = "returned-value-mutation"
	persistedAgain, _ := repository.CompetitionCreationReceipt(competition.ID)
	if persistedAgain.Delegation.EvidenceID != "bootstrap-evidence" {
		t.Fatalf("receipt read aliases storage: %+v", persistedAgain)
	}
	replayReceipt := competios.CloneCompetitionCreationReceipt(persistedAgain)
	if _, created, err = repository.EnsureCompetitionCreation(context.Background(), competition, replayReceipt); err != nil || created {
		t.Fatalf("protected replay = (%v, %v)", created, err)
	}
	repository.mu.Lock()
	corrupt := repository.competitionCreationReceipts[competition.ID]
	corrupt.Request.OwnerSpaceID = "other-space"
	corrupt.Authority.ScopeID = "other-space"
	corrupt.Delegation.SpaceID = "other-space"
	repository.competitionCreationReceipts[competition.ID] = corrupt
	repository.mu.Unlock()
	if _, _, err = repository.EnsureCompetitionCreation(context.Background(), competition, replayReceipt); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("receipt owner mismatch = %v", err)
	}
}

func TestIndividualEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range competiostest.CheckIndividualEnrollmentApplication(
		func() competios.Repository {
			return New()
		},
	) {
		t.Error(violation)
	}
}

func TestManagedEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range competiostest.CheckManagedEnrollmentApplication(
		func() competios.Repository {
			return New()
		},
	) {
		t.Error(violation)
	}
}

func TestExecutionPolicyIsolationConformance(t *testing.T) {
	for _, violation := range competiostest.CheckExecutionPolicyIsolation(
		func() competios.Repository {
			return New()
		},
	) {
		t.Error(violation)
	}
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := competios.DraftPrincipal{Subject: "tamper-owner", SpaceID: "tamper-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "tamper-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "tamper-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := competios.DraftSubmitCommand{CommandID: "tamper-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	repository.mu.Lock()
	draft := repository.state.drafts[start.DraftID]
	competition := repository.state.competitions[submitted.CompetitionID]
	input := competios.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := competios.NewCompetitionFromDraftSubmission(input, submit.CommandID)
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

	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestPersistedSubmitCompetitionSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := competios.DraftPrincipal{Subject: "snapshot-owner", SpaceID: "snapshot-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "snapshot-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "snapshot-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := competios.DraftSubmitCommand{CommandID: "snapshot-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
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
	if _, err := repository.GetDraftMutationResult(ctx, principal, start.DraftID, submit.CommandID); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted competition snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPersistedPrimarySwitchSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := competios.DraftPrincipal{Subject: "switch-snapshot-owner", SpaceID: "switch-snapshot-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "switch-snapshot-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-snapshot-a"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := competios.CreateAdditionalDraftCommand{CommandID: "switch-snapshot-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-snapshot-b"}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	switchCommand := competios.MakePrimaryDraftCommand{CommandID: "switch-snapshot-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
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
	if _, err := repository.GetDraftMutationResult(ctx, principal, additional.DraftID, switchCommand.CommandID); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted primary-switch snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPrimarySwitchReplayRequiresValidPriorPrimaryHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(*Repository, competios.DraftID, competios.DraftID, competios.MakePrimaryDraftCommand) error
	}{
		{
			name: "prior aggregate deleted",
			corrupt: func(repository *Repository, priorID, _ competios.DraftID, _ competios.MakePrimaryDraftCommand) error {
				delete(repository.state.drafts, priorID)
				return nil
			},
		},
		{
			name: "prior receipt missing",
			corrupt: func(repository *Repository, priorID, _ competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				delete(repository.state.drafts[priorID].CommandReceipts, command.CommandID)
				return nil
			},
		},
		{
			name: "prior mutation result corrupted",
			corrupt: func(repository *Repository, priorID, _ competios.DraftID, command competios.MakePrimaryDraftCommand) error {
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
			corrupt: func(repository *Repository, priorID, _ competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				prior := repository.state.drafts[priorID]
				prior.OwnerSubject = "other-switch-owner"
				prior.Genesis.OwnerSubject = "other-switch-owner"
				receipt := prior.CommandReceipts[command.CommandID]
				otherPrincipal := competios.DraftPrincipal{Subject: prior.OwnerSubject, SpaceID: prior.OwnerSpaceID}
				fingerprint, err := competios.DraftCommandFingerprint(
					otherPrincipal,
					receipt.Action,
					prior.ID,
					receipt.ExpectedAggregateVersion,
					struct {
						OtherDraftID competios.DraftID `json:"otherDraftID,omitempty"`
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
			corrupt: func(repository *Repository, priorID, _ competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				prior := repository.state.drafts[priorID]
				receipt := prior.CommandReceipts[command.CommandID]
				payload := struct {
					OtherDraftID competios.DraftID `json:"otherDraftID,omitempty"`
				}{OtherDraftID: "different-switch-target"}
				canonical, err := json.Marshal(payload)
				if err != nil {
					return err
				}
				fingerprint, err := competios.DraftCommandFingerprint(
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
			principal := competios.DraftPrincipal{Subject: "switch-history-owner", SpaceID: "switch-history-space"}
			start := competios.StartOrResumeDraftCommand{CommandID: "switch-history-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-history-a"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			additional := competios.CreateAdditionalDraftCommand{CommandID: "switch-history-add", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-history-b"}
			if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			command := competios.MakePrimaryDraftCommand{CommandID: "switch-history-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
			if _, err := repository.MakePrimaryDraft(ctx, command, now.Add(2*time.Minute)); err != nil {
				t.Fatal(err)
			}

			key := draftReceiptKey{slot: draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders"), commandID: command.CommandID}
			repository.mu.Lock()
			if err := test.corrupt(repository, start.DraftID, additional.DraftID, command); err != nil {
				repository.mu.Unlock()
				t.Fatal(err)
			}
			target := repository.state.drafts[additional.DraftID]
			scopedReceipt := repository.state.primarySwitchReceipts[key]
			if err := competios.ValidateDraftPrimarySwitchReceiptAgainstDraft(command, scopedReceipt, target); err != nil {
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
			if !errors.Is(replayErr, competios.ErrInvalidDraft) {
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
		corrupt func(*Repository, competios.CompetitionID)
	}{
		{
			name: "association missing",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				delete(repository.state.competitionSourceDrafts, competitionID)
			},
		},
		{
			name: "association points elsewhere",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				repository.state.competitionSourceDrafts[competitionID] = "different-source-draft"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := New()
			principal := competios.DraftPrincipal{Subject: "submit-source-owner", SpaceID: "submit-source-space"}
			start := competios.StartOrResumeDraftCommand{CommandID: "submit-source-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "submit-source-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			command := competios.DraftSubmitCommand{CommandID: "submit-source-final", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
			submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			repository.mu.Lock()
			test.corrupt(repository, submitted.CompetitionID)
			draft := repository.state.drafts[start.DraftID]
			competition := repository.state.competitions[submitted.CompetitionID]
			if draft.Validate() != nil || competition.Validate() != nil ||
				competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
				repository.mu.Unlock()
				t.Fatal("fixture damaged the draft or competition instead of only its source association")
			}
			before, err := cloneState(repository.state)
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, competios.ErrInvalidCompetition) {
				t.Fatalf("ordinary competition read error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrInvalidCompetition) {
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
	principal := competios.DraftPrincipal{Subject: "memory-limit-owner", SpaceID: "memory-limit-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "memory-limit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "memory-limit-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
		command := competios.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("memory-limit-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: competios.DraftID(fmt.Sprintf("memory-limit-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Recreate the pre-M2 state that the migration must support: more than one
	// page of owner history exists, but neither the seal nor direct ledgers do.
	slot := draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	for key := range repository.state.scopedCommands {
		if key.slot == slot {
			delete(repository.state.scopedCommands, key)
		}
	}
	repository.mu.Unlock()

	command := competios.DraftSubmitCommand{CommandID: "memory-limit-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Hour))
	if err != nil || submitted.CompetitionID != competios.DraftCompetitionID(start.DraftID) {
		t.Fatalf("over-limit submit = %+v, %v", submitted, err)
	}
	repository.mu.RLock()
	namespace, sealed := repository.state.scopedCommandNamespaces[slot]
	_, ledgered := repository.state.scopedCommands[draftReceiptKey{slot: slot, commandID: command.CommandID}]
	repository.mu.RUnlock()
	if want := competios.MaxLegacyScopedCommandDrafts + 1; !sealed || namespace.Validate() != nil || len(namespace.LegacyDraftIDs) != want {
		t.Fatalf("migrated owner namespace = %+v, sealed=%v; want %d frozen drafts", namespace, sealed, want)
	}
	if !ledgered {
		t.Fatal("over-limit submit did not write the direct scoped-command ledger")
	}
}

func TestSynchronousLegacyNamespaceMigrationLimitMemory(t *testing.T) {
	principal := competios.DraftPrincipal{Subject: "memory-migration-cap-owner", SpaceID: "memory-migration-cap-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	state := New().state
	for index := 0; index <= competios.MaxSynchronousLegacyScopedCommandDrafts; index++ {
		draft, err := competios.NewChessRaidersDraft(competios.NewDraftInput{
			ID:             competios.DraftID(fmt.Sprintf("memory-migration-cap-%04d", index)),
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
	if _, _, err := prepareScopedCommandNamespace(state, competios.AuthenticatedDraftOwner(principal), competios.DraftScopedCommand{GameID: "chess-raiders"}); !errors.Is(err, competios.ErrDraftMigrationRequired) {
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
	principal := competios.DraftPrincipal{Subject: "legacy-aggregate-owner", SpaceID: "legacy-aggregate-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "legacy-aggregate-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-aggregate-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := competios.CreateAdditionalDraftCommand{CommandID: "legacy-aggregate-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-aggregate-secondary"}
	created, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	title := "legacy aggregate receipt"
	legacyUpdate := competios.DraftUpdateCommand{
		CommandID:                "legacy-aggregate-update",
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: created.AggregateVersion,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, legacyUpdate, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Simulate an owner created before the direct ledger/seal migration: the
	// aggregate receipt remains the historical source of truth.
	slot := draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	legacyKey := draftReceiptKey{slot: slot, commandID: legacyUpdate.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	delete(repository.state.scopedCommands, legacyKey)
	repository.mu.Unlock()

	writes = nil
	conflict := competios.MakePrimaryDraftCommand{
		CommandID:                legacyUpdate.CommandID,
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: created.AggregateVersion + 1,
	}
	if _, err := repository.MakePrimaryDraft(ctx, conflict, now.Add(3*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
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
	migration := competios.DraftUpdateCommand{
		CommandID:                "legacy-aggregate-migration",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: 1,
		Patch:                    competios.DraftPatch{Title: &migrationTitle},
	}
	updated, err := repository.UpdateDraft(ctx, migration, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	repository.mu.RLock()
	namespace, sealed := repository.state.scopedCommandNamespaces[slot]
	repository.mu.RUnlock()
	if !sealed || namespace.Validate() != nil || !reflect.DeepEqual(namespace.LegacyDraftIDs, []competios.DraftID{start.DraftID, additional.DraftID}) {
		t.Fatalf("sealed legacy namespace = %+v, sealed=%v; want frozen primary and additional", namespace, sealed)
	}

	before, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	writes = nil
	conflict.ExpectedAggregateVersion = updated.AggregateVersion
	if _, err := repository.MakePrimaryDraft(ctx, conflict, now.Add(5*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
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
	principal := competios.DraftPrincipal{Subject: "memory-summary-owner", SpaceID: "memory-summary-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID: "memory-summary-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "memory-summary-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := competios.CreateAdditionalDraftCommand{
		CommandID: "memory-summary-additional", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "memory-summary-secondary",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	legacyTitle := "legacy summary"
	legacy := competios.DraftUpdateCommand{
		CommandID: "memory-summary-legacy", Principal: principal, Target: additional.DraftID,
		ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &legacyTitle},
	}
	if _, err := repository.UpdateDraft(ctx, legacy, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	slot := draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	repository.mu.Lock()
	delete(repository.state.scopedCommandNamespaces, slot)
	for key := range repository.state.scopedCommands {
		if key.slot == slot {
			delete(repository.state.scopedCommands, key)
		}
	}
	repository.mu.Unlock()

	migrationTitle := "seal summaries"
	migration := competios.DraftUpdateCommand{
		CommandID: "memory-summary-migration", Principal: principal, Target: start.DraftID,
		ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &migrationTitle},
	}
	if _, err := repository.UpdateDraft(ctx, migration, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	legacyScope, err := competios.DraftUpdateScope(legacy, "chess-raiders")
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
	postSeal := competios.DraftUpdateCommand{
		CommandID: "memory-summary-post-seal", Principal: principal, Target: additional.DraftID,
		ExpectedAggregateVersion: 2, Patch: competios.DraftPatch{Title: &postTitle},
	}
	if _, err := repository.UpdateDraft(ctx, postSeal, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	postScope, err := competios.DraftUpdateScope(postSeal, "chess-raiders")
	if err != nil {
		t.Fatal(err)
	}
	postKey := draftReceiptKey{slot: slot, commandID: postSeal.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommands, postKey)
	_, indexedPostSeal := repository.state.legacyScopedCommands[postKey]
	matched, checkErr := checkScopedCommand(repository.state, competios.AuthenticatedDraftOwner(principal), postScope)
	repository.mu.Unlock()
	if checkErr != nil || matched || indexedPostSeal {
		t.Fatalf("post-seal live receipt became legacy: matched=%v indexed=%v err=%v", matched, indexedPostSeal, checkErr)
	}
}

func TestScopedCommandNamespaceCloneAndStateValidation(t *testing.T) {
	ctx := context.Background()
	repository := New()
	principal := competios.DraftPrincipal{Subject: "namespace-clone-owner", SpaceID: "namespace-clone-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "namespace-clone-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-clone-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	repository.mu.RLock()
	state, err := cloneState(repository.state)
	repository.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	slot := draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(competios.AuthenticatedDraftOwner(principal), "chess-raiders", []competios.DraftID{start.DraftID})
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
	if err := validateState(cloned); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("state with missing frozen legacy draft = %v, want ErrInvalidDraft", err)
	}
}

func TestCorruptScopedCommandNamespaceFailsClosedWithoutWrites(t *testing.T) {
	for _, test := range []struct {
		name    string
		corrupt func(*competios.DraftScopedCommandNamespace, competios.DraftID)
	}{
		{name: "schema", corrupt: func(namespace *competios.DraftScopedCommandNamespace, _ competios.DraftID) {
			namespace.SchemaVersion = 0
		}},
		{name: "natural key", corrupt: func(namespace *competios.DraftScopedCommandNamespace, _ competios.DraftID) {
			namespace.Subject = "other-owner"
		}},
		{name: "duplicate legacy IDs", corrupt: func(namespace *competios.DraftScopedCommandNamespace, id competios.DraftID) {
			namespace.LegacyDraftIDs = []competios.DraftID{id, id}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			var writes []DraftFailurePoint
			repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
				writes = append(writes, point)
				return nil
			})
			principal := competios.DraftPrincipal{Subject: "namespace-corrupt-owner", SpaceID: "namespace-corrupt-space"}
			now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
			start := competios.StartOrResumeDraftCommand{CommandID: "namespace-corrupt-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			slot := draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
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
			command := competios.CreateAdditionalDraftCommand{CommandID: "namespace-corrupt-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-additional"}
			if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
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
	principal := competios.DraftPrincipal{Subject: "legacy-scope-owner", SpaceID: "legacy-scope-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "legacy-scope-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-scope-a"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := competios.CreateAdditionalDraftCommand{CommandID: "legacy-scope-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-scope-b"}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	key := draftReceiptKey{slot: draftSlot(competios.AuthenticatedDraftOwner(principal), "chess-raiders"), commandID: start.CommandID}
	repository.mu.Lock()
	delete(repository.state.scopedCommands, key)
	repository.mu.Unlock()
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: start.CommandID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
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
	principal := competios.DraftPrincipal{Subject: "source-owner", SpaceID: "source-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)

	for _, test := range []struct {
		name    string
		corrupt func(*Repository, competios.CompetitionID)
	}{
		{
			name: "source draft deleted",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				delete(repository.state.drafts, repository.state.competitionSourceDrafts[competitionID])
			},
		},
		{
			name: "source draft terms changed",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				draft := repository.state.drafts[repository.state.competitionSourceDrafts[competitionID]]
				draft.Content.Title = "tampered source terms"
			},
		},
		{
			name: "association deleted",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				delete(repository.state.competitionSourceDrafts, competitionID)
			},
		},
		{
			name: "association points to non submitted draft",
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				active, err := competios.NewChessRaidersDraft(competios.NewDraftInput{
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
			corrupt: func(repository *Repository, competitionID competios.CompetitionID) {
				repository.state.competitionSourceDrafts[competitionID] = "bad/source"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := New()
			start := competios.StartOrResumeDraftCommand{CommandID: "source-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "source-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			submitted, err := repository.SubmitDraft(ctx, competios.DraftSubmitCommand{CommandID: "source-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}

			repository.mu.Lock()
			test.corrupt(repository, submitted.CompetitionID)
			repository.mu.Unlock()

			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, competios.ErrInvalidCompetition) {
				t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.Update(ctx, submitted.CompetitionID, func(*competios.Competition) error { return nil }); !errors.Is(err, competios.ErrInvalidCompetition) {
				t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestLegacySourceLessDraftCompetitionFailsClosed(t *testing.T) {
	ctx := context.Background()
	repository := New()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID:               competios.DraftCompetitionID("legacy-source-less"),
		Name:             "Legacy source-less cup",
		OwnerSpaceID:     "legacy-space",
		GameID:           "legacy-game",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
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

	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestCloneStatePreservesCompetitionSourceAssociation(t *testing.T) {
	state := repositoryState{
		competitions:            map[competios.CompetitionID]*competios.Competition{},
		drafts:                  map[competios.DraftID]*competios.Draft{},
		competitionSourceDrafts: map[competios.CompetitionID]competios.DraftID{"competition-draft-source": "source"},
		primaryDrafts:           map[draftSlotKey]competios.DraftID{},
		startReceipts:           map[draftReceiptKey]competios.DraftCreationReceipt{},
		mutationResults:         map[draftMutationResultKey]competios.DraftMutationResult{},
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
	for _, violation := range competiostest.CheckMultiDraftRepository(func(hook func(string) error) competios.DraftRepository {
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
	for _, violation := range competiostest.CheckProvisionalDraftRepository(func(hook func(string) error) competios.DraftRepository {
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
	for _, violation := range competiostest.CheckMissingPrimarySlotFailsClosed(func() competiostest.MissingPrimarySlotFixture {
		repository := NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			failureTrace = append(failureTrace, point)
			return nil
		})
		return competiostest.MissingPrimarySlotFixture{
			Repository: repository,
			CorruptPrimarySlot: func(principal competios.DraftPrincipal, gameID string, missingID competios.DraftID) error {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				repository.state.primaryDrafts[draftSlot(competios.AuthenticatedDraftOwner(principal), gameID)] = missingID
				failureTrace = nil
				return nil
			},
			ClearPrimarySlot: func(principal competios.DraftPrincipal, gameID string) error {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				delete(repository.state.primaryDrafts, draftSlot(competios.AuthenticatedDraftOwner(principal), gameID))
				failureTrace = nil
				return nil
			},
			ReadPrimarySlot: func(principal competios.DraftPrincipal, gameID string) (competios.DraftID, bool, error) {
				repository.mu.Lock()
				defer repository.mu.Unlock()
				id, exists := repository.state.primaryDrafts[draftSlot(competios.AuthenticatedDraftOwner(principal), gameID)]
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
	principal := competios.DraftPrincipal{Subject: "pin-owner", SpaceID: "pin-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	command := competios.StartOrResumeDraftCommand{
		CommandID: "pin-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "pin-v1", DraftID: "pin-draft",
	}
	if _, err := repository.StartOrResumeDraft(context.Background(), command, now); err != nil {
		t.Fatal(err)
	}
	if pin, err := repository.GetDraftRulesetPin(context.Background(), principal, command.DraftID); err != nil || pin != command.RulesetVersion {
		t.Fatalf("pin = %q, %v; want %q", pin, err, command.RulesetVersion)
	}
	outsider := competios.DraftPrincipal{Subject: "pin-outsider", SpaceID: principal.SpaceID}
	if _, err := repository.GetDraftRulesetPin(context.Background(), outsider, command.DraftID); !errors.Is(err, competios.ErrDraftNotFound) {
		t.Fatalf("foreign pin error = %v, want ErrDraftNotFound", err)
	}
	if _, err := repository.GetDraftRulesetPin(context.Background(), principal, "pin-missing"); !errors.Is(err, competios.ErrDraftNotFound) {
		t.Fatalf("missing pin error = %v, want ErrDraftNotFound", err)
	}
	if _, err := repository.GetDraftRulesetPin(context.Background(), competios.DraftPrincipal{}, command.DraftID); !errors.Is(err, competios.ErrInvalidDraftCommand) {
		t.Fatalf("invalid pin error = %v, want ErrInvalidDraftCommand", err)
	}
}
