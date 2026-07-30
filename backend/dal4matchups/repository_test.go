package dal4matchups

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

type fixedIndividualEnrollmentAuthority struct{}

func (fixedIndividualEnrollmentAuthority) ResolveIndividualEnrollmentIdentity(
	context.Context,
	matchupscontract.CallerContext,
) (matchups.IndividualEnrollmentIdentity, error) {
	return matchups.IndividualEnrollmentIdentity{
		UserID:     "replay-user",
		EvidenceID: "replay-evidence",
	}, nil
}

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New(dalgo2memory.NewDB())
	}) {
		t.Error(violation)
	}
}

func TestIndividualEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckIndividualEnrollmentApplication(
		func() matchups.Repository {
			return New(dalgo2memory.NewDB())
		},
	) {
		t.Error(violation)
	}
}

func TestManagedEnrollmentApplicationConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckManagedEnrollmentApplication(
		func() matchups.Repository {
			return New(dalgo2memory.NewDB())
		},
	) {
		t.Error(violation)
	}
}

func TestCompetitionNoopUpdateSkipsPhysicalWrites(t *testing.T) {
	ctx := context.Background()
	injected := errors.New("physical write must not run")
	armed := false
	repository := NewWithDraftFailureHook(
		rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()},
		func(point string) error {
			if armed && strings.HasPrefix(point, "before-write:competition-") {
				return injected
			}
			return nil
		},
	)
	competition, err := matchups.NewCompetitionFromDraftSubmission(
		matchups.NewCompetitionInput{
			ID:               "noop-update-cup",
			Name:             "No-op update cup",
			OwnerSpaceID:     "owner-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  matchups.ParticipantKindIndividual,
			Visibility:       matchups.VisibilityPublic,
			EnrollmentPolicy: matchups.EnrollmentPolicyOpen,
			Format: matchups.Format{
				Kind:           matchups.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			CreatedAt: time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC),
		},
		"submit-noop-update-cup",
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	armed = true
	result, err := repository.Update(
		ctx,
		competition.ID,
		func(*matchups.Competition) error {
			return nil
		},
	)
	if err != nil || result == nil || result.Version != competition.Version {
		t.Fatalf("no-op update = %#v, %v", result, err)
	}
}

func TestIndividualEnrollmentReplaySurvivesArmedPhysicalWriteFailure(t *testing.T) {
	ctx := context.Background()
	injected := errors.New("physical replay write")
	armed := false
	repository := NewWithDraftFailureHook(
		rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()},
		func(point string) error {
			if armed && strings.HasPrefix(point, "before-write:competition-") {
				return injected
			}
			return nil
		},
	)
	competition, err := matchups.NewCompetitionFromDraftSubmission(
		matchups.NewCompetitionInput{
			ID:               "physical-replay-cup",
			Name:             "Physical replay cup",
			OwnerSpaceID:     "owner-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  matchups.ParticipantKindIndividual,
			Visibility:       matchups.VisibilityPublic,
			EnrollmentPolicy: matchups.EnrollmentPolicyOpen,
			Format: matchups.Format{
				Kind:           matchups.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			CreatedAt: time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC),
		},
		"submit-physical-replay-cup",
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	service, err := matchups.NewIndividualEnrollmentApplicationService(
		repository,
		fixedIndividualEnrollmentAuthority{},
		func() time.Time {
			return time.Date(2026, 7, 29, 13, 0, 0, 0, time.UTC)
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	command := matchupscontract.RequestEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller: matchupscontract.CallerContext{
				Principal: matchupscontract.NewAuthenticatedPrincipal(
					"replay-actor",
				),
			},
			CompetitionID: matchupscontract.CompetitionID(competition.ID),
			EntryID:       "physical-replay-entry",
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "physical-replay-request",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: matchupscontract.ParticipantReference{
			Kind:   matchupscontract.ParticipantIndividual,
			UserID: "replay-user",
		},
	}
	if _, err := service.RequestEntry(ctx, command); err != nil {
		t.Fatal(err)
	}
	armed = true
	replayed, err := service.RequestEntry(ctx, command)
	if err != nil || !replayed.Replayed {
		t.Fatalf("physical replay = %#v, %v", replayed, err)
	}
}

func TestDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckMultiDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}, hook)
	}) {
		t.Error(violation)
	}
}

func TestProvisionalDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckProvisionalDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}, hook)
	}) {
		t.Error(violation)
	}
}

func TestScopedCommandNamespaceBusinessMigrationConformanceMemory(t *testing.T) {
	runScopedCommandNamespaceBusinessMigrationConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	})
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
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
	competition, err := repository.Get(ctx, submitted.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	tamperedInput := matchups.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := matchups.NewCompetitionFromDraftSubmission(tamperedInput, submit.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	persisted, chunks, err := encodeCompetition(tampered)
	if err != nil {
		t.Fatal(err)
	}
	persisted.SourceDraftID = start.DraftID
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedCompetitionEntry(tampered.ID)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunk := newPersistedCompetitionChunkEntry(tampered.ID, index)
			chunk.Data.Data = data
			if err := tx.Set(ctx, chunk.Record); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Update(ctx, submitted.CompetitionID, func(*matchups.Competition) error { return nil }); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestPersistedSubmitCompetitionSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, _, err := loadDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(principal), start.DraftID, submit.CommandID)
		if err != nil {
			return err
		}
		if result == nil || result.CompetitionSnapshot == nil {
			return errors.New("submit result has no competition snapshot")
		}
		result.CompetitionSnapshot.Title = "Other valid competition title"
		return writeDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(principal), start.DraftID, *result, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraftMutationResult(ctx, principal, start.DraftID, submit.CommandID); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted competition snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPersistedPrimarySwitchSnapshotFailsClosedWhenTampered(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, _, err := loadDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(principal), additional.DraftID, switchCommand.CommandID)
		if err != nil {
			return err
		}
		if result == nil || result.Snapshot == nil {
			return errors.New("switch result has no draft snapshot")
		}
		result.Snapshot.Content.Title = "Other valid draft title"
		return writeDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(principal), additional.DraftID, *result, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraftMutationResult(ctx, principal, additional.DraftID, switchCommand.CommandID); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted primary-switch snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPrimarySwitchReplayRequiresValidPriorPrimaryHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction, *Repository, matchups.DraftID, matchups.MakePrimaryDraftCommand) error
	}{
		{
			name: "prior aggregate deleted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, _ *Repository, priorID matchups.DraftID, _ matchups.MakePrimaryDraftCommand) error {
				return tx.Delete(ctx, newPersistedDraftEntry(priorID).Record.Key())
			},
		},
		{
			name: "prior receipt missing",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
				delete(prior.CommandReceipts, command.CommandID)
				return writeDraft(ctx, tx, prior, persisted, true, repository.failDraft)
			},
		},
		{
			name: "prior mutation result corrupted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				result, _, err := loadDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(command.Principal), priorID, command.CommandID)
				if err != nil {
					return err
				}
				if result == nil || result.Snapshot == nil {
					return errors.New("prior switch result has no snapshot")
				}
				result.Snapshot.Content.Title = "Other valid prior title"
				return writeDraftMutationResult(ctx, tx, matchups.AuthenticatedDraftOwner(command.Principal), priorID, *result, repository.failDraft)
			},
		},
		{
			name: "prior aggregate unauthorized",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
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
				if err := prior.Validate(); err != nil {
					return err
				}
				return writeDraft(ctx, tx, prior, persisted, true, repository.failDraft)
			},
		},
		{
			name: "prior receipt cross-link corrupted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID matchups.DraftID, command matchups.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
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
				if err := prior.Validate(); err != nil {
					return err
				}
				return writeDraft(ctx, tx, prior, persisted, true, repository.failDraft)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
			replaying := false
			var replayWrites []string
			repository := NewWithDraftFailureHook(db, func(point string) error {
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
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(ctx, tx, repository, start.DraftID, command)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}

			beforeTarget, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(3*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			var beforeReceipt *matchups.DraftPrimarySwitchReceipt
			var beforeSlot *persistedDraftSlot
			var beforeScope *matchups.DraftScopedCommand
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				beforeReceipt, _, err = loadDraftPrimarySwitchReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil {
					return err
				}
				beforeSlot, err = loadDraftSlot(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err != nil {
					return err
				}
				beforeScope, err = loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil {
					return err
				}
				if beforeScope == nil {
					return errors.New("fixture lost scoped command ledger")
				}
				return matchups.ValidateDraftPrimarySwitchReceiptAgainstDraft(command, *beforeReceipt, beforeTarget)
			}); err != nil {
				t.Fatalf("fixture damaged promoted target history: %v", err)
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
			afterTarget, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(3*time.Minute))
			if err != nil || !reflect.DeepEqual(afterTarget, beforeTarget) {
				t.Fatalf("failed replay mutated target: before=%+v after=%+v err=%v", beforeTarget, afterTarget, err)
			}
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				afterReceipt, _, err := loadDraftPrimarySwitchReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil || !reflect.DeepEqual(afterReceipt, beforeReceipt) {
					return fmt.Errorf("failed replay mutated switch receipt: before=%+v after=%+v err=%v", beforeReceipt, afterReceipt, err)
				}
				afterSlot, err := loadDraftSlot(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err != nil || !reflect.DeepEqual(afterSlot, beforeSlot) {
					return fmt.Errorf("failed replay mutated primary slot: before=%+v after=%+v err=%v", beforeSlot, afterSlot, err)
				}
				scope, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(scope, beforeScope) {
					return errors.New("failed replay changed scoped command ledger")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSubmitReplayRequiresCompetitionSourceAssociation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name     string
		sourceID matchups.DraftID
	}{
		{name: "association missing"},
		{name: "association points elsewhere", sourceID: "different-source-draft"},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
			repository := New(db)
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
			draft, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			competition, err := repository.Get(ctx, submitted.CompetitionID)
			if err != nil || matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
				t.Fatalf("fixture draft/competition join is invalid before association corruption: %v", err)
			}
			var corrupted persistedCompetitionRecord
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newPersistedCompetitionEntry(submitted.CompetitionID)
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.SourceDraftID = test.sourceID
				corrupted = *entry.Data
				return tx.Set(ctx, entry.Record)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("ordinary competition read error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrInvalidCompetition) {
				t.Fatalf("submit replay association error = %v, want ErrInvalidCompetition", err)
			}
			afterDraft, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Minute))
			if err != nil || !reflect.DeepEqual(afterDraft, draft) {
				t.Fatalf("failed submit replay mutated draft: before=%+v after=%+v err=%v", draft, afterDraft, err)
			}
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				entry := newPersistedCompetitionEntry(submitted.CompetitionID)
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				if !reflect.DeepEqual(*entry.Data, corrupted) {
					return errors.New("failed submit replay backfilled or changed source association")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacyScopedCommandBoundaryMigratesUnsealedOverPageDALOwner(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "dal-limit-owner", SpaceID: "dal-limit-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "dal-limit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "dal-limit-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < matchups.MaxLegacyScopedCommandDrafts; index++ {
		command := matchups.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("dal-limit-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: matchups.DraftID(fmt.Sprintf("dal-limit-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Recreate a real pre-M2 owner: the complete over-page draft history and
	// receipts remain, while the new seal and direct ledgers are absent.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		for index := 0; index < matchups.MaxLegacyScopedCommandDrafts; index++ {
			if err := tx.Delete(ctx, draftScopedCommandKey(
				matchups.AuthenticatedDraftOwner(principal),
				"chess-raiders",
				fmt.Sprintf("dal-limit-add-%03d", index),
			)); err != nil {
				return err
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	command := matchups.DraftSubmitCommand{CommandID: "dal-limit-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Hour))
	if err != nil || submitted.CompetitionID != matchups.DraftCompetitionID(start.DraftID) {
		t.Fatalf("over-limit submit = %+v, %v", submitted, err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		scope, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
		if err != nil {
			return err
		}
		if scope == nil {
			return errors.New("over-limit submit did not write scoped command ledger")
		}
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if want := matchups.MaxLegacyScopedCommandDrafts + 1; namespace == nil || namespace.Validate() != nil || len(namespace.LegacyDraftIDs) != want {
			return fmt.Errorf("migrated owner namespace = %+v; want %d frozen drafts", namespace, want)
		}
		manifest := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err := tx.Get(ctx, manifest.Record); err != nil {
			return err
		}
		if manifest.Data.LegacyDraftCount != matchups.MaxLegacyScopedCommandDrafts+1 || manifest.Data.PageCount != 2 {
			return fmt.Errorf("migrated namespace manifest = %+v; want 257 drafts in 2 pages", *manifest.Data)
		}
		for pageNumber, wantCount := range []int{matchups.DraftScopedCommandNamespacePageSize, 1} {
			page := newPersistedDraftScopedCommandNamespacePageEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", manifest.Data.LegacyDigest, pageNumber)
			if err := tx.Get(ctx, page.Record); err != nil {
				return err
			}
			if page.Data.PageNumber != pageNumber || len(page.Data.LegacyDraftIDs) != wantCount {
				return fmt.Errorf("migrated namespace page %d = %+v; want %d IDs", pageNumber, *page.Data, wantCount)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyScopedCommandNamespacePageFailureRollsBackMigration(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	injected := errors.New("second namespace page failed")
	armed := false
	repository := NewWithDraftFailureHook(db, func(point string) error {
		if armed && point == draftScopedCommandNamespacePageSetPoint(1) {
			return injected
		}
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "paged-failure-owner", SpaceID: "paged-failure-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{
		CommandID: "paged-failure-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "paged-failure-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < matchups.MaxLegacyScopedCommandDrafts; index++ {
		command := matchups.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("paged-failure-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: matchups.DraftID(fmt.Sprintf("paged-failure-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		for index := 0; index < matchups.MaxLegacyScopedCommandDrafts; index++ {
			if err := tx.Delete(ctx, draftScopedCommandKey(
				matchups.AuthenticatedDraftOwner(principal),
				"chess-raiders",
				fmt.Sprintf("paged-failure-add-%03d", index),
			)); err != nil {
				return err
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	before, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	command := matchups.DraftSubmitCommand{
		CommandID: "paged-failure-submit", Principal: principal, Target: start.DraftID,
		ExpectedAggregateVersion: before.AggregateVersion,
	}
	armed = true
	_, err = repository.SubmitDraft(ctx, command, now.Add(2*time.Hour))
	armed = false
	if !errors.Is(err, injected) {
		t.Fatalf("paged migration submit error = %v, want %v", err, injected)
	}
	after, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("failed paged migration changed draft: before=%+v after=%+v err=%v", before, after, err)
	}
	if _, err := repository.Get(ctx, matchups.DraftCompetitionID(start.DraftID)); !errors.Is(err, matchups.ErrCompetitionNotFound) {
		t.Fatalf("failed paged migration competition error = %v, want ErrCompetitionNotFound", err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil || namespace != nil {
			return fmt.Errorf("failed paged migration namespace = %+v, %v; want absent", namespace, err)
		}
		scope, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
		if err != nil || scope != nil {
			return fmt.Errorf("failed paged migration ledger = %+v, %v; want absent", scope, err)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyAggregateReceiptMigrationSealsDALNamespaceAndRejectsCollisions(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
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

	// Keep the aggregate-local receipt but remove the post-migration index so
	// this database represents a pre-ledger owner at its first migration.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		return tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", legacyUpdate.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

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
	_, legacyBucket, hashErr := draftScopedCommandLegacyHash(legacyUpdate.CommandID)
	if hashErr != nil {
		t.Fatal(hashErr)
	}
	if want := []string{
		draftScopedCommandNamespacePageSetPoint(0),
		draftScopedCommandLegacyPageSetPoint(legacyBucket, 0),
		draftScopedCommandLegacyBucketSetPoint(legacyBucket),
	}; !reflect.DeepEqual(writes, want) {
		t.Fatalf("rejected legacy collision write boundaries = %v, want immutable staging only %v", writes, want)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil || namespace != nil {
			return fmt.Errorf("rejected legacy collision namespace = %+v, %v; want absent", namespace, err)
		}
		scope, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", legacyUpdate.CommandID)
		if err != nil || scope != nil {
			return fmt.Errorf("rejected legacy collision direct ledger = %+v, %v; want absent", scope, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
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
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if namespace == nil || namespace.Validate() != nil || !reflect.DeepEqual(namespace.LegacyDraftIDs, []matchups.DraftID{start.DraftID, additional.DraftID}) {
			return fmt.Errorf("sealed legacy namespace = %+v; want frozen primary and additional", namespace)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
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

func TestCorruptScopedCommandNamespaceFailsClosedWithoutWrites(t *testing.T) {
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction, matchups.DraftPrincipal, matchups.DraftID) error
	}{
		{
			name: "schema",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.SchemaVersion = 0
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "natural key",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.Subject = "other-owner"
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "page count",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.PageCount++
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "legacy command index digest",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.LegacyCommandIndexDigest = strings.Repeat("f", sha256DigestHexLength)
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "legacy count above persistence bound",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.LegacyDraftCount = maxPersistedDraftsPerOwner + 1
				entry.Data.PageCount = draftScopedCommandNamespacePageCount(entry.Data.LegacyDraftCount)
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "legacy count max int",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, _ matchups.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.LegacyDraftCount = int(^uint(0) >> 1)
				entry.Data.PageCount = draftScopedCommandNamespacePageCount(entry.Data.LegacyDraftCount)
				return tx.Set(ctx, entry.Record)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
			var writes []string
			repository := NewWithDraftFailureHook(db, func(point string) error {
				writes = append(writes, point)
				return nil
			})
			principal := matchups.DraftPrincipal{Subject: "namespace-corrupt-owner", SpaceID: "namespace-corrupt-space"}
			now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
			start := matchups.StartOrResumeDraftCommand{CommandID: "namespace-corrupt-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-draft"}
			if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
				t.Fatal(err)
			}
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(ctx, tx, principal, start.DraftID)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			var beforeManifest persistedDraftScopedCommandNamespace
			var beforePage *persistedDraftScopedCommandNamespacePage
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				beforeManifest = *entry.Data
				if entry.Data.PageCount > 0 {
					page := newPersistedDraftScopedCommandNamespacePageEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
					if err := tx.Get(ctx, page.Record); err != nil {
						if record.IsNotFound(err) {
							return nil
						}
						return err
					}
					value := *page.Data
					value.LegacyDraftIDs = append([]matchups.DraftID(nil), value.LegacyDraftIDs...)
					beforePage = &value
				}
				return nil
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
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
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				if !reflect.DeepEqual(*entry.Data, beforeManifest) {
					return fmt.Errorf("corrupt namespace changed from %+v to %+v", beforeManifest, *entry.Data)
				}
				if beforePage != nil {
					page := newPersistedDraftScopedCommandNamespacePageEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
					if err := tx.Get(ctx, page.Record); err != nil {
						return err
					}
					if !reflect.DeepEqual(*page.Data, *beforePage) {
						return fmt.Errorf("corrupt namespace page changed from %+v to %+v", *beforePage, *page.Data)
					}
				} else if entry.Data.PageCount > 0 {
					page := newPersistedDraftScopedCommandNamespacePageEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
					if err := tx.Get(ctx, page.Record); err == nil || !record.IsNotFound(err) {
						return fmt.Errorf("failed command created corrupt namespace page: %v", err)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestScopedCommandNamespaceDigestRejectsSameCountIDSubstitutionOnAudit(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
		writes = append(writes, point)
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "namespace-digest-owner", SpaceID: "namespace-digest-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{
		CommandID: "namespace-digest-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-a",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := matchups.CreateAdditionalDraftCommand{
		CommandID: "namespace-digest-additional", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-b",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Recreate the pre-ledger state, then let a successful command seal the two
	// historical drafts under a digest-bound page.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		return tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", additional.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	title := "digest-sealed namespace"
	migration := matchups.DraftUpdateCommand{
		CommandID: "namespace-digest-migration", Principal: principal, Target: start.DraftID,
		ExpectedAggregateVersion: 1, Patch: matchups.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, migration, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// A post-seal draft is valid and owned but is not part of the immutable
	// legacy set. Substituting it for one historical ID preserves page/count
	// shape, so only the manifest digest can expose the omission.
	replacement := matchups.CreateAdditionalDraftCommand{
		CommandID: "namespace-digest-replacement", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-c",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, replacement, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		manifest := newPersistedDraftScopedCommandNamespaceEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err := tx.Get(ctx, manifest.Record); err != nil {
			return err
		}
		if manifest.Data.LegacyDraftCount != 2 || manifest.Data.PageCount != 1 {
			return fmt.Errorf("sealed namespace manifest = %+v; want two IDs on one page", *manifest.Data)
		}
		page := newPersistedDraftScopedCommandNamespacePageEntry(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", manifest.Data.LegacyDigest, 0)
		if err := tx.Get(ctx, page.Record); err != nil {
			return err
		}
		if !reflect.DeepEqual(page.Data.LegacyDraftIDs, []matchups.DraftID{start.DraftID, additional.DraftID}) {
			return fmt.Errorf("sealed namespace IDs = %v, want original drafts", page.Data.LegacyDraftIDs)
		}
		page.Data.LegacyDraftIDs[1] = replacement.DraftID
		return tx.Set(ctx, page.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		_, err := loadDraftScopedCommandNamespace(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("same-count namespace substitution audit error = %v, want ErrInvalidDraft", err)
	}
}

func TestLegacyStartReceiptLazilyReservesSharedCommandNamespace(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.MakePrimaryDraft(ctx, matchups.MakePrimaryDraftCommand{CommandID: start.CommandID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrCommandConflict) {
		t.Fatalf("legacy start/switch collision = %v, want ErrCommandConflict", err)
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		scope, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)
		if err != nil {
			return err
		}
		if scope == nil {
			t.Fatal("matching legacy start replay did not lazily reserve the shared namespace")
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyReceiptReplaysBackfillScopedLedgerOnce(t *testing.T) {
	ctx := context.Background()
	principal := matchups.DraftPrincipal{Subject: "legacy-replay-owner", SpaceID: "legacy-replay-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	type legacyReplayCase struct {
		name string
		seed func(*Repository) (matchups.DraftScopedCommand, func() error)
	}
	cases := []legacyReplayCase{
		{
			name: "start",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				command := matchups.StartOrResumeDraftCommand{CommandID: "legacy-replay-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-start"}
				if _, err := repository.StartOrResumeDraft(ctx, command, now); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftStartOrResumeScope(command)
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.StartOrResumeDraft(ctx, command, now.Add(time.Minute))
					if err == nil && !outcome.Replayed {
						return errors.New("start legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
		{
			name: "additional",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				command := matchups.CreateAdditionalDraftCommand{CommandID: "legacy-replay-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-additional"}
				if _, err := repository.CreateAdditionalDraft(ctx, command, now); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftCreateAdditionalScope(command)
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute))
					if err == nil && !outcome.Replayed {
						return errors.New("additional legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
		{
			name: "primary switch",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-replay-switch-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-switch-primary"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				additional := matchups.CreateAdditionalDraftCommand{CommandID: "legacy-replay-switch-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-switch-target"}
				if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				command := matchups.MakePrimaryDraftCommand{CommandID: "legacy-replay-switch", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.MakePrimaryDraft(ctx, command, now.Add(2*time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftMakePrimaryScope(command, "chess-raiders", start.DraftID)
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.MakePrimaryDraft(ctx, command, now.Add(3*time.Minute))
					if err == nil && !outcome.Replayed {
						return errors.New("primary-switch legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
		{
			name: "update",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-replay-update-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-update"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				title := "Legacy replay update"
				command := matchups.DraftUpdateCommand{CommandID: "legacy-replay-update", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1, Patch: matchups.DraftPatch{Title: &title}}
				if _, err := repository.UpdateDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftUpdateScope(command, "chess-raiders")
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.UpdateDraft(ctx, command, now.Add(2*time.Minute))
					if err == nil && !outcome.Replayed {
						return errors.New("update legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
		{
			name: "abandon",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-replay-abandon-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-abandon"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				command := matchups.DraftAbandonCommand{CommandID: "legacy-replay-abandon", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.AbandonDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftAbandonScope(command, "chess-raiders")
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.AbandonDraft(ctx, command, now.Add(2*time.Minute))
					if err == nil && !outcome.Replayed {
						return errors.New("abandon legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
		{
			name: "submit",
			seed: func(repository *Repository) (matchups.DraftScopedCommand, func() error) {
				start := matchups.StartOrResumeDraftCommand{CommandID: "legacy-replay-submit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-submit"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				command := matchups.DraftSubmitCommand{CommandID: "legacy-replay-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := matchups.DraftSubmitScope(command, "chess-raiders")
				if err != nil {
					t.Fatal(err)
				}
				return scope, func() error {
					outcome, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute))
					if err == nil && (!outcome.Replayed || !outcome.Draft.Replayed) {
						return errors.New("submit legacy replay was not marked replayed")
					}
					return err
				}
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
			repository := New(db)
			scope, replay := test.seed(repository)
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(ctx, draftScopedCommandKey(matchups.AuthenticatedDraftOwner(principal), scope.GameID, scope.CommandID))
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			var trace []string
			repository.draftFailureHook = func(point string) error {
				trace = append(trace, point)
				return nil
			}
			if err := replay(); err != nil {
				t.Fatalf("legacy replay: %v", err)
			}
			wantTrace := []string{draftScopedCommandSetPoint(), beforeCommit, responseAfterCommit}
			if !reflect.DeepEqual(trace, wantTrace) {
				t.Fatalf("legacy replay backfill trace = %v, want only scoped ledger/commit/response %v", trace, wantTrace)
			}
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				stored, err := loadDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), scope.GameID, scope.CommandID)
				if err != nil {
					return err
				}
				if stored == nil || !stored.Matches(scope) {
					return fmt.Errorf("backfilled scoped ledger = %+v, want %+v", stored, scope)
				}
				return nil
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacySourceLessDraftCompetitionFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	competition := testCompetition(t)
	competition.ID = matchups.DraftCompetitionID("legacy-source-less")
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}

	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestDraftPayloadRoundTripsAcrossChunks(t *testing.T) {
	createdAt := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
		ID: "chunked-draft", OwnerSubject: "owner", OwnerSpaceID: "space", RulesetVersion: "v1", CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := matchups.DraftPrincipal{Subject: "owner", SpaceID: "space"}
	for index := range 1_200 {
		title := deterministicText(index, 180)
		if _, err := draft.Update(matchups.DraftUpdateCommand{
			CommandID: fmt.Sprintf("payload-%04d", index), Principal: principal, Target: draft.ID,
			ExpectedAggregateVersion: draft.AggregateVersion, Patch: matchups.DraftPatch{Title: &title},
		}, createdAt.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatalf("update %d: %v", index, err)
		}
	}
	manifest, chunks, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ChunkCount < 2 || len(chunks) != manifest.ChunkCount {
		t.Fatalf("draft chunks = %d/%d, want multiple", len(chunks), manifest.ChunkCount)
	}
	var decoded matchups.Draft
	if err := decodeDraftPayload(manifest, chunks, maxDraftJSONBytes, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("decoded draft validation: %v", err)
	}
	if !reflect.DeepEqual(&decoded, draft) {
		t.Fatal("multi-chunk draft did not round trip")
	}
}

func TestDraftStorageShapeAndTamperFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "storage-owner", SpaceID: "storage-space"}
	command := matchups.StartOrResumeDraftCommand{CommandID: "storage-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "storage-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(draftKey(command.DraftID).ID), hashedDraftStorageID("draft", string(command.DraftID)); got != want {
		t.Fatalf("draft storage ID = %q, want safe hash %q", got, want)
	}
	entry := newPersistedDraftEntry(command.DraftID)
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		if entry.Data.DraftID != command.DraftID || entry.Data.OwnerSubject != principal.Subject || entry.Data.OwnerSpaceID != principal.SpaceID || entry.Data.GameID != command.GameID {
			return fmt.Errorf("stored natural key = %+v", entry.Data)
		}
		entry.Data.OwnerSubject = "tampered-owner"
		return tx.Set(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraft(ctx, principal, command.DraftID, time.Date(2026, 7, 28, 13, 0, 0, 0, time.UTC)); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("tampered GetDraft error = %v, want ErrInvalidDraft", err)
	}
}

func TestStartReceiptPinsActiveDraftRuleset(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "ruleset-owner", SpaceID: "ruleset-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	first := matchups.StartOrResumeDraftCommand{
		CommandID:      "ruleset-first",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "pinned-v1",
		DraftID:        "ruleset-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, first, now); err != nil {
		t.Fatal(err)
	}
	resume := matchups.StartOrResumeDraftCommand{
		CommandID:      "ruleset-resume",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "provider-v2",
		DraftID:        "ruleset-unused-candidate",
	}
	outcome, err := repository.StartOrResumeDraft(ctx, resume, now.Add(time.Minute))
	if err != nil || outcome.DraftID != first.DraftID {
		t.Fatalf("resume outcome = %+v, %v", outcome, err)
	}
	resume.RulesetVersion = "provider-v3"
	replayed, err := repository.StartOrResumeDraft(ctx, resume, now.Add(2*time.Minute))
	if err != nil || !replayed.Replayed || replayed.DraftID != first.DraftID {
		t.Fatalf("ruleset-race replay = %+v, %v", replayed, err)
	}
	var receipt *matchups.DraftCreationReceipt
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		receipt, _, loadErr = loadDraftStartReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), resume.GameID, resume.CommandID)
		return loadErr
	}); err != nil {
		t.Fatal(err)
	}
	canonical := resume
	canonical.RulesetVersion = first.RulesetVersion
	if receipt == nil || matchups.ValidateDraftStartReceipt(canonical, receipt.Receipt) != nil {
		t.Fatalf("stored receipt is not pinned to active ruleset: %+v", receipt)
	}
}

func TestStartReceiptPayloadRemainsReadableByMilestoneOne(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "m1-readable-owner", SpaceID: "m1-readable-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	command := matchups.StartOrResumeDraftCommand{
		CommandID:      "m1-readable-start",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "m1-readable-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, command, now); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newPersistedDraftStartReceiptEntry(matchups.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		chunks, err := getDraftChunks(ctx, tx, func(index int) *record.Key {
			return draftStartReceiptChunkKey(matchups.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID, index)
		}, entry.Data.ChunkCount)
		if err != nil {
			return err
		}
		// This is exactly the flat decode performed by the released M1 reader.
		var m1Receipt matchups.DraftStartReceipt
		if err := decodeDraftPayload(entry.Data.persistedDraftPayload, chunks, 64*1024, &m1Receipt); err != nil {
			return err
		}
		if err := matchups.ValidateStoredDraftStartReceipt(principal, command.GameID, m1Receipt); err != nil {
			return fmt.Errorf("M1 reader rejected M2 start receipt: %w", err)
		}
		if entry.Data.Action != matchups.DraftCreationActionStartOrResume || entry.Data.Snapshot == nil {
			return fmt.Errorf("additive M2 receipt metadata = %+v", *entry.Data)
		}
		m2Receipt, _, err := loadDraftStartReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if m2Receipt == nil || m2Receipt.Action != matchups.DraftCreationActionStartOrResume ||
			m2Receipt.Snapshot == nil || !reflect.DeepEqual(m2Receipt.Receipt, m1Receipt) {
			return fmt.Errorf("M2 receipt = %+v; flat M1 receipt = %+v", m2Receipt, m1Receipt)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestStartResumeDoesNotApplyCreationCeilingToExistingPrimary(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "ceiling-resume-owner", SpaceID: "ceiling-resume-space"}
	now := time.Date(2026, time.July, 29, 13, 0, 0, 0, time.UTC)
	first := matchups.StartOrResumeDraftCommand{
		CommandID:      "ceiling-resume-first",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "ceiling-resume-primary",
	}
	started, err := repository.StartOrResumeDraft(ctx, first, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		ids, previous, found, err := loadDraftOwnerPage(ctx, tx, matchups.AuthenticatedDraftOwner(principal), 0)
		if err != nil || !found {
			return fmt.Errorf("load primary owner page: found=%t err=%v", found, err)
		}
		for index := len(ids); index < maxDraftsPerOwnerPage; index++ {
			ids = append(ids, matchups.DraftID(fmt.Sprintf("ceiling-resume-history-%02d", index)))
		}
		if err := writeDraftOwnerPage(ctx, tx, matchups.AuthenticatedDraftOwner(principal), 0, ids, previous, true, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, matchups.AuthenticatedDraftOwner(principal), persistedDraftOwnerIndex{
			SchemaVersion: draftOwnerSchemaVersion,
			Subject:       principal.Subject,
			SpaceID:       principal.SpaceID,
			PageCount:     ownerPageCount(maxPersistedDraftsPerOwner),
			DraftCount:    maxPersistedDraftsPerOwner,
			Revision:      maxPersistedDraftsPerOwner,
		}, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	resumed, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{
		CommandID:      "ceiling-resume-second",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "provider-v2",
		DraftID:        "ceiling-resume-unused",
	}, now.Add(time.Minute))
	if err != nil || resumed.DraftID != started.DraftID {
		t.Fatalf("resume at persistence ceiling = %+v, %v; want existing %q", resumed, err, started.DraftID)
	}
}

func TestSynchronousLegacyNamespaceMigrationLimitDAL(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
		writes = append(writes, point)
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "migration-cap-owner", SpaceID: "migration-cap-space"}
	now := time.Date(2026, time.July, 29, 14, 0, 0, 0, time.UTC)
	ids := seedUnsealedLegacyDraftOwner(
		t,
		ctx,
		db,
		principal,
		matchups.MaxSynchronousLegacyScopedCommandDrafts+1,
		now,
	)
	writes = nil
	command := matchups.DraftSubmitCommand{
		CommandID:                "migration-cap-submit",
		Principal:                principal,
		Target:                   ids[0],
		ExpectedAggregateVersion: 1,
	}
	if _, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, matchups.ErrDraftMigrationRequired) {
		t.Fatalf("oversized synchronous DAL migration = %v, want ErrDraftMigrationRequired", err)
	}
	if len(writes) != 0 {
		t.Fatalf("oversized synchronous DAL migration reached write boundaries: %v", writes)
	}
}

func TestDraftOwnerIndexPreservesHistoryBeyondOnePage(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "paged-owner", SpaceID: "paged-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	const closedDrafts = maxDraftsPerOwnerPage + 17
	for index := range closedDrafts {
		start := matchups.StartOrResumeDraftCommand{
			CommandID:      fmt.Sprintf("paged-start-%02d", index),
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        matchups.DraftID(fmt.Sprintf("paged-draft-%02d", index)),
		}
		startedAt := now.Add(time.Duration(index) * time.Hour)
		if _, err := repository.StartOrResumeDraft(ctx, start, startedAt); err != nil {
			t.Fatalf("start %d: %v", index, err)
		}
		if _, err := repository.AbandonDraft(ctx, matchups.DraftAbandonCommand{
			CommandID:                fmt.Sprintf("paged-abandon-%02d", index),
			Principal:                principal,
			Target:                   start.DraftID,
			ExpectedAggregateVersion: 1,
		}, startedAt.Add(time.Minute)); err != nil {
			t.Fatalf("abandon %d: %v", index, err)
		}
	}
	active := matchups.StartOrResumeDraftCommand{
		CommandID:      "paged-active-start",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "paged-active-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, active, now.Add(closedDrafts*time.Hour)); err != nil {
		t.Fatal(err)
	}
	drafts, err := repository.ListDrafts(ctx, principal, now.Add(closedDrafts*time.Hour+time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(drafts), closedDrafts+1; got != want {
		t.Fatalf("ListDrafts() count = %d, want all %d historical drafts", got, want)
	}
	var index persistedDraftOwnerIndex
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var exists bool
		var loadErr error
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, matchups.AuthenticatedDraftOwner(principal))
		if loadErr == nil && !exists {
			return errors.New("owner index not found")
		}
		return loadErr
	}); err != nil {
		t.Fatal(err)
	}
	if index.PageCount < 2 || index.DraftCount != int64(closedDrafts+1) {
		t.Fatalf("paged owner index = %+v", index)
	}
}

func TestDraftTransactionRollbackThenRetry(t *testing.T) {
	ctx := context.Background()
	injected := errors.New("rollback before draft write")
	fail := true
	repository := NewWithDraftFailureHook(dalgo2memory.NewDB(), func(point string) error {
		if fail && point == draftManifestSetPoint() {
			return injected
		}
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "rollback-owner", SpaceID: "rollback-space"}
	command := matchups.StartOrResumeDraftCommand{CommandID: "rollback-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "rollback-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)); !errors.Is(err, injected) {
		t.Fatalf("injected start error = %v", err)
	}
	fail = false
	outcome, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || outcome.Replayed || outcome.DraftID != command.DraftID {
		t.Fatalf("retry outcome = %+v, %v", outcome, err)
	}
	drafts, err := repository.ListDrafts(ctx, principal, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || len(drafts) != 1 || drafts[0].ID != command.DraftID {
		t.Fatalf("rollback/retry drafts = %+v, %v", drafts, err)
	}
}

func TestAdditionalReplayExpiryClearsPromotedPrimarySlot(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "expiry-replay-owner", SpaceID: "expiry-replay-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	if _, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{CommandID: "expiry-replay-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expiry-replay-primary"}, now); err != nil {
		t.Fatal(err)
	}
	additionalCommand := matchups.CreateAdditionalDraftCommand{CommandID: "expiry-replay-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expiry-replay-additional"}
	additional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.MakePrimaryDraft(ctx, matchups.MakePrimaryDraftCommand{CommandID: "expiry-replay-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	promoted, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additionalCommand, promoted.ExpiresAt); !errors.Is(err, matchups.ErrDraftExpired) {
		t.Fatalf("expired additional replay = %v, want ErrDraftExpired", err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		slot, err := loadDraftSlot(ctx, tx, matchups.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if slot != nil {
			return fmt.Errorf("expired promoted additional left primary slot: %+v", slot)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMakePrimaryFailsClosedWhenOwnerIndexOmitsAffectedDraft(t *testing.T) {
	for _, test := range []struct {
		name string
		ids  []matchups.DraftID
	}{
		{name: "target", ids: []matchups.DraftID{"index-primary", "index-filler"}},
		{name: "previous", ids: []matchups.DraftID{"index-additional", "index-filler"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
			repository := New(db)
			principal := matchups.DraftPrincipal{Subject: "index-owner", SpaceID: "index-space"}
			now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
			if _, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{CommandID: "index-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "index-primary"}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.CreateAdditionalDraft(ctx, matchups.CreateAdditionalDraftCommand{CommandID: "index-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "index-additional"}, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				index, exists, err := loadDraftOwnerIndex(ctx, tx, matchups.AuthenticatedDraftOwner(principal))
				if err != nil || !exists {
					return fmt.Errorf("load owner index: %+v, %v", index, err)
				}
				_, previous, found, err := loadDraftOwnerPage(ctx, tx, matchups.AuthenticatedDraftOwner(principal), 0)
				if err != nil || !found {
					return fmt.Errorf("load owner page: %+v, %v", previous, err)
				}
				return writeDraftOwnerPage(ctx, tx, matchups.AuthenticatedDraftOwner(principal), 0, test.ids, previous, true, repository.failDraft)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.MakePrimaryDraft(ctx, matchups.MakePrimaryDraftCommand{CommandID: "index-promote", Principal: principal, Target: "index-additional", ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrInvalidDraft) {
				t.Fatalf("corrupt %s owner page error = %v, want ErrInvalidDraft", test.name, err)
			}
		})
	}
}

func TestDraftFailureHooksNameEveryPhysicalWrite(t *testing.T) {
	ctx := context.Background()
	var points []string
	repository := NewWithDraftFailureHook(dalgo2memory.NewDB(), func(point string) error {
		points = append(points, point)
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "hook-owner", SpaceID: "hook-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
		ID: "hook-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID,
		RulesetVersion: "v1", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := matchups.NewDraftScopedCommandNamespaceForOwner(matchups.AuthenticatedDraftOwner(principal), draft.GameID, []matchups.DraftID{draft.ID})
	if err != nil {
		t.Fatal(err)
	}
	namespaceSnapshot := &draftScopedCommandNamespaceSnapshot{
		Namespace:                  matchups.CloneDraftScopedCommandNamespace(namespace),
		Digest:                     draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs),
		LegacyDraftCount:           len(namespace.LegacyDraftIDs),
		LegacyDraftPageCount:       draftScopedCommandNamespacePageCount(len(namespace.LegacyDraftIDs)),
		LegacyCommandBucketDigests: make([]string, draftScopedCommandLegacyBucketCount),
		LegacyCommands:             map[string]draftScopedCommandLegacySummary{},
	}
	namespaceSnapshot.LegacyCommandIndexDigest = draftScopedCommandLegacyIndexDigest(
		matchups.AuthenticatedDraftOwner(principal),
		namespace.GameID,
		namespaceSnapshot.Digest,
		namespaceSnapshot.LegacyCommandCount,
		namespaceSnapshot.LegacyCommandBucketDigests,
	)
	if err := repository.stageDraftScopedCommandNamespacePages(ctx, namespaceSnapshot); err != nil {
		t.Fatal(err)
	}
	competition := testCompetition(t)
	if err := repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		ctx = context.WithValue(ctx, draftScopedCommandNamespaceSnapshotContextKey{}, namespaceSnapshot)
		if err := writeDraft(ctx, tx, draft, persistedDraftRecord{persistedDraftPayload: persistedDraftPayload{ChunkCount: 2}}, true, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, matchups.AuthenticatedDraftOwner(principal), draft.GameID, draft.ID, repository.failDraft); err != nil {
			return err
		}
		if err := deleteDraftSlot(ctx, tx, matchups.AuthenticatedDraftOwner(principal), draft.GameID, repository.failDraft); err != nil {
			return err
		}
		receipt, err := matchups.NewDraftCreationReceipt(matchups.StartOrResumeDraftCommand{
			CommandID:      "hook-receipt",
			Principal:      principal,
			GameID:         draft.GameID,
			RulesetVersion: draft.RulesetVersion,
			DraftID:        draft.ID,
		}, matchups.DraftCreationActionStartOrResume, draft, now)
		if err != nil {
			return err
		}
		if err := writeDraftStartReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), draft.GameID, receipt, repository.failDraft); err != nil {
			return err
		}
		primaryReceipt := matchups.DraftPrimarySwitchReceipt{CommandID: "hook-switch-receipt", Target: draft.ID, CanonicalPayload: []byte(`{}`)}
		if err := writeDraftPrimarySwitchReceipt(ctx, tx, matchups.AuthenticatedDraftOwner(principal), draft.GameID, primaryReceipt, repository.failDraft); err != nil {
			return err
		}
		scope, err := matchups.DraftStartOrResumeScope(matchups.StartOrResumeDraftCommand{CommandID: "hook-scoped-command", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID})
		if err != nil {
			return err
		}
		if err := writeDraftScopedCommandNamespace(ctx, tx, &namespace, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommand(ctx, tx, matchups.AuthenticatedDraftOwner(principal), scope, repository.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftOwnerPage(ctx, tx, matchups.AuthenticatedDraftOwner(principal), 0, []matchups.DraftID{draft.ID}, persistedDraftOwnerPage{persistedDraftPayload: persistedDraftPayload{ChunkCount: 2}}, true, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, matchups.AuthenticatedDraftOwner(principal), persistedDraftOwnerIndex{SchemaVersion: draftOwnerSchemaVersion, Subject: principal.Subject, SpaceID: principal.SpaceID, PageCount: 1, DraftCount: 1, Revision: 1}, repository.failDraft)
	}); err != nil {
		t.Fatal(err)
	}

	seen := make(map[string]bool, len(points))
	for _, point := range points {
		seen[point] = true
	}
	for _, point := range []string{
		draftManifestSetPoint(), draftChunkSetPoint(0), draftChunkDeletePoint(1),
		draftSlotSetPoint(), draftSlotDeletePoint(),
		draftReceiptManifestSetPoint(), draftReceiptChunkSetPoint(0),
		draftPrimarySwitchReceiptManifestSetPoint(), draftPrimarySwitchReceiptChunkSetPoint(0),
		draftScopedCommandNamespacePageSetPoint(0), draftScopedCommandNamespaceSetPoint(),
		draftScopedCommandSetPoint(),
		submittedCompetitionManifestSetPoint(), submittedCompetitionChunkSetPoint(0),
		draftOwnerPageManifestSetPoint(), draftOwnerPageChunkSetPoint(0),
		draftOwnerIndexSetPoint(),
	} {
		if !seen[point] {
			t.Errorf("physical write did not emit failure point %q; got %v", point, points)
		}
	}
}

func TestDraftContentionCommitsOnePrimaryDraft(t *testing.T) {
	ctx := context.Background()
	repository := New(dalgo2memory.NewDB())
	principal := matchups.DraftPrincipal{Subject: "contention-owner", SpaceID: "contention-space"}
	const contenders = 32
	results := make(chan matchups.StartOrResumeDraftOutcome, contenders)
	errors := make(chan error, contenders)
	var wait sync.WaitGroup
	for index := range contenders {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			outcome, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{CommandID: fmt.Sprintf("contention-%d", index), Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: matchups.DraftID(fmt.Sprintf("contention-candidate-%d", index))}, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC))
			if err != nil {
				errors <- err
				return
			}
			results <- outcome
		}(index)
	}
	wait.Wait()
	close(results)
	close(errors)
	successfulCommits := 0
	var committedDraftID matchups.DraftID
	for outcome := range results {
		successfulCommits++
		if committedDraftID == "" {
			committedDraftID = outcome.DraftID
		} else if committedDraftID != outcome.DraftID {
			t.Fatalf("contenders committed %q and %q", committedDraftID, outcome.DraftID)
		}
	}
	for err := range errors {
		t.Errorf("contention start: %v", err)
	}
	if successfulCommits == 0 {
		t.Fatal("no contention command committed")
	}
	drafts, err := repository.ListDrafts(ctx, principal, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || len(drafts) != 1 || drafts[0].ID != committedDraftID {
		t.Fatalf("committed primary drafts = %+v, %v", drafts, err)
	}
}

func TestCompetitionEnvelopeRoundTrip(t *testing.T) {
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.SchemaVersion != persistedCompetitionSchemaVersion ||
		persisted.Encoding != persistedCompetitionEncoding ||
		persisted.ChunkCount != len(chunks) ||
		len(chunks) == 0 {
		t.Fatalf("unexpected persisted competition: %+v", persisted)
	}

	data, err := json.Marshal(persisted)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 5 ||
		fields["schemaVersion"] == nil ||
		fields["encoding"] == nil ||
		fields["chunkCount"] == nil ||
		fields["payloadSize"] == nil ||
		fields["payloadSHA256"] == nil {
		t.Fatalf("persisted envelope fields = %#v", fields)
	}

	decoded, err := decodeCompetition(competition.ID, persisted, chunks)
	if err != nil {
		t.Fatal(err)
	}
	want, err := matchups.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("round trip mismatch:\n got: %#v\nwant: %#v", decoded, want)
	}
}

func TestRepositoryRoundTripsCompetitionLargerThanFirestoreDocumentLimit(t *testing.T) {
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "large-cup",
		Name:             "Large Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  matchups.ParticipantKindTeam,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 8,
		},
		RosterPolicy: matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for entryIndex := range 256 {
		entry := matchups.Entry{
			ID:            matchups.EntryID(fmt.Sprintf("entry-%03d", entryIndex)),
			ParticipantID: matchups.ParticipantID(fmt.Sprintf("team-%03d", entryIndex)),
			Kind:          matchups.ParticipantKindTeam,
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "captain",
				ActorRole:   "captain",
				EvidenceID:  "authority",
				AcceptedAt:  competition.CreatedAt,
			},
		}
		for memberIndex := range 8 {
			entry.Roster = append(entry.Roster, matchups.RosterMember{
				UserID: fmt.Sprintf(
					"user-%03d-%d-%s",
					entryIndex,
					memberIndex,
					deterministicText(entryIndex*8+memberIndex, 600),
				),
			})
		}
		competition.Entries = append(competition.Entries, entry)
	}
	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	const firestoreDocumentLimit = 1_048_576
	if len(raw) <= firestoreDocumentLimit {
		t.Fatalf("test aggregate JSON = %d bytes, want over Firestore document limit", len(raw))
	}
	manifest, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ChunkCount != len(chunks) || len(chunks) < 2 {
		t.Fatalf("large aggregate chunks = %d/%d, want multiple", manifest.ChunkCount, len(chunks))
	}

	repository := New(dalgo2memory.NewDB())
	ctx := context.Background()
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := matchups.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, want) {
		t.Fatal("large chunked competition did not round trip")
	}
}

func TestManagedReceiptBudgetLeavesPersistenceHeadroom(t *testing.T) {
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "managed-envelope",
		Name:             "Managed Envelope",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  matchups.ParticipantKindTeam,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 8,
		},
		RosterPolicy: matchups.RosterPolicy{
			MinTeamMembers: 1,
			MaxTeamMembers: 64,
		},
		CreatedAt: time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	// The managed-enrolment domain reserves at most 12 MiB for its compact
	// receipt JSON. Exercise that complete envelope together with deliberately
	// pessimistic accepted-entry snapshots and withdrawal history.
	const managedReceiptBudgetBytes = 12 * 1024 * 1024
	const receiptEnvelopeBytes = len(`{"padding":""}`)
	competition.ProcessedCommands["managed-budget-envelope"] =
		matchups.ProcessedCommand{
			Action: "managed-invite-entry",
			Outcome: json.RawMessage(
				`{"padding":"` +
					strings.Repeat(
						"x",
						managedReceiptBudgetBytes-receiptEnvelopeBytes,
					) +
					`"}`,
			),
		}
	maximumMemberID := strings.Repeat("u", 128)
	roster := make([]matchups.RosterMember, 64)
	for index := range roster {
		roster[index].UserID = maximumMemberID
	}
	for index := range 512 {
		entry := matchups.Entry{
			ID: matchups.EntryID(fmt.Sprintf(
				"entry-%03d-%s",
				index,
				strings.Repeat("e", 118),
			)),
			ParticipantID: matchups.ParticipantID(fmt.Sprintf(
				"team-%03d-%s",
				index,
				strings.Repeat("p", 119),
			)),
			Kind:   matchups.ParticipantKindTeam,
			Roster: append([]matchups.RosterMember(nil), roster...),
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: strings.Repeat("a", 128),
				ActorRole:   strings.Repeat("r", 64),
				EvidenceID:  strings.Repeat("v", 128),
				AcceptedAt:  competition.CreatedAt,
			},
		}
		competition.Withdrawals = append(
			competition.Withdrawals,
			matchups.WithdrawalRecord{
				CommandID:     fmt.Sprintf("withdraw-%03d", index),
				EntrySnapshot: entry,
				WithdrawnAt:   competition.CreatedAt,
			},
		)
		if index < 256 {
			competition.Entries = append(competition.Entries, entry)
		}
	}

	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= maxCompetitionJSONBytes {
		t.Fatalf(
			"managed persistence envelope = %d bytes, limit = %d",
			len(raw),
			maxCompetitionJSONBytes,
		)
	}
	if maxCompetitionJSONBytes-len(raw) < 4*1024*1024 {
		t.Fatalf(
			"managed persistence headroom = %d bytes, want at least 4 MiB",
			maxCompetitionJSONBytes-len(raw),
		)
	}
	if _, _, err := encodeCompetitionJSON(competition.ID, raw); err != nil {
		t.Fatalf("encode managed persistence envelope: %v", err)
	}
	if bytes.Count(raw, []byte(maximumMemberID)) == 0 {
		t.Fatal("managed persistence fixture omitted maximum member IDs")
	}
}

func deterministicText(seed, length int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	value := uint64(seed + 1)
	result := make([]byte, length)
	for index := range result {
		value ^= value << 13
		value ^= value >> 7
		value ^= value << 17
		result[index] = alphabet[value%uint64(len(alphabet))]
	}
	return string(result)
}

func TestRepositoryRejectsUnsupportedPersistedSchema(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	persisted.SchemaVersion++
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, competition.ID); err == nil {
		t.Fatal("Get() error = nil, want unsupported schema version error")
	}
}

func TestRepositoryRejectsMalformedPersistedAggregate(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	entry := newPersistedCompetitionEntry("malformed")
	*entry.Data = persistedCompetitionRecord{SchemaVersion: persistedCompetitionSchemaVersion}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, "malformed"); err == nil {
		t.Fatal("Get() error = nil, want malformed-manifest error")
	}
}

func TestRepositoryRejectsSemanticallyMalformedPersistedAggregate(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	competition := testCompetition(t)
	competition.Entries = []matchups.Entry{
		{
			ID:            "entry-1",
			ParticipantID: "participant-1",
			Kind:          matchups.ParticipantKindTeam,
			Roster:        []matchups.RosterMember{{UserID: "user-1"}},
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "user-1",
				ActorRole:   "captain",
				EvidenceID:  "authority-1",
				AcceptedAt:  competition.CreatedAt,
			},
		},
		{
			ID:            "entry-2",
			ParticipantID: "participant-1", // Deliberately duplicates entry-1.
			Kind:          matchups.ParticipantKindTeam,
			Roster:        []matchups.RosterMember{{UserID: "user-2"}},
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "user-2",
				ActorRole:   "captain",
				EvidenceID:  "authority-2",
				AcceptedAt:  competition.CreatedAt,
			},
		},
	}
	competition.ParticipantKind = matchups.ParticipantKindTeam
	competition.RosterPolicy = matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}
	payload, err := json.Marshal(competition) // Deliberately bypass encodeCompetition.
	if err != nil {
		t.Fatal(err)
	}
	persisted, chunks, err := encodeCompetitionJSON(competition.ID, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func writePersistedCompetition(
	ctx context.Context,
	db dal.DB,
	competitionID matchups.CompetitionID,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedCompetitionEntry(competitionID)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunkEntry := newPersistedCompetitionChunkEntry(competitionID, index)
			chunkEntry.Data.Data = data
			if err := tx.Set(ctx, chunkEntry.Record); err != nil {
				return err
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func TestRepositoryRejectsUnsafeIDsBeforeDatabaseAccess(t *testing.T) {
	ctx := context.Background()
	repository := New(nil)
	for _, id := range []matchups.CompetitionID{"", "a/b", "a%2Fb"} {
		competition := testCompetition(t)
		competition.ID = id
		if err := repository.Create(ctx, competition); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Create(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Get(ctx, id); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Get(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Update(ctx, id, func(*matchups.Competition) error {
			return nil
		}); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Update(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
	}
}

func TestRepositoryRejectsMissingDatabase(t *testing.T) {
	ctx := context.Background()
	repository := New(nil)
	competition := testCompetition(t)

	if err := repository.Create(ctx, competition); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Create() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Get() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(*matchups.Competition) error {
		return nil
	}); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Update() error = %v, want ErrPortNotConfigured", err)
	}
}

func TestRepositoryRejectsCallbackIdentityChange(t *testing.T) {
	ctx := context.Background()
	repository := New(dalgo2memory.NewDB())
	competition := testCompetition(t)
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
		candidate.ID = "different"
		return nil
	}); err == nil {
		t.Fatal("Update() error = nil, want changed aggregate ID rejection")
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != competition.ID {
		t.Fatalf("stored competition ID = %q, want %q", stored.ID, competition.ID)
	}
}

func TestRepositoryUpdateDoesNotReturnProvisionalAggregateAfterCommitFailure(t *testing.T) {
	ctx := context.Background()
	backingDB := dalgo2memory.NewDB()
	competition := testCompetition(t)
	if err := New(backingDB).Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	commitErr := errors.New("commit failed")
	repository := New(commitFailingDB{DB: backingDB, commitErr: commitErr})

	result, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
		candidate.Name = "Provisional name"
		return nil
	})
	if !errors.Is(err, commitErr) {
		t.Fatalf("Update() error = %v, want commit failure", err)
	}
	if result != nil {
		t.Fatalf("Update() result = %+v, want nil when commit fails", result)
	}
}

// commitFailingDB invokes the callback against a real transactional adapter
// then returns a deterministic outer error. That is the repository-visible
// shape of a commit/network failure: callback success is not a commit success.
type commitFailingDB struct {
	dal.DB
	commitErr error
}

func (db commitFailingDB) RunReadwriteTransaction(
	ctx context.Context,
	worker dal.RWTxWorker,
	options ...dal.TransactionOption,
) error {
	if err := db.DB.RunReadwriteTransaction(ctx, worker, options...); err != nil {
		return err
	}
	return db.commitErr
}

func testCompetition(t *testing.T) *matchups.Competition {
	t.Helper()
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "dalgo-cup",
		Name:             "DALgo Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindTeam,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 2,
		},
		RosterPolicy: matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return competition
}
