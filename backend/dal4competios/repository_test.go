package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type fixedIndividualEnrollmentAuthority struct{}

func (fixedIndividualEnrollmentAuthority) ResolveIndividualEnrollmentIdentity(
	context.Context,
	contract4competios.CallerContext,
) (competios.IndividualEnrollmentIdentity, error) {
	return competios.IndividualEnrollmentIdentity{
		UserID:     "replay-user",
		EvidenceID: "replay-evidence",
	}, nil
}

// byeRoundTripPorts keeps the persistence test on the public service path:
// no fixture may manufacture entries, games, or results merely to encode a
// bye-capable bracket.
type byeRoundTripPorts struct{}

func (byeRoundTripPorts) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}
func (byeRoundTripPorts) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}
func (byeRoundTripPorts) AuthorizeResult(context.Context, competios.Competition, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (byeRoundTripPorts) ValidateCompetition(context.Context, competios.RulesetRef) error { return nil }
func (byeRoundTripPorts) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (byeRoundTripPorts) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (byeRoundTripPorts) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (byeRoundTripPorts) CreateSchedulingRequest(context.Context, string, competios.CompetitionID, competios.Contest, time.Time, time.Time, time.Time) (string, error) {
	return "not-used", nil
}
func (byeRoundTripPorts) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}
func (byeRoundTripPorts) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "not-used", Method: "POST", Resource: "/executions", ContentType: "application/json", RawBody: raw}, nil
}
func (byeRoundTripPorts) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	return contract4competios.ExecutionReceipt{RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID, AdapterID: request.AdapterID, ProviderInstanceID: "not-used", Status: contract4competios.ReceiptAccepted}, nil
}
func (byeRoundTripPorts) ProviderID() contract4competios.ProviderID { return "chess-raiders" }
func (byeRoundTripPorts) AdapterID() contract4competios.AdapterID   { return "chess-raiders" }
func (byeRoundTripPorts) GameID() string                            { return "chess-raiders" }
func (byeRoundTripPorts) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}

func TestRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckRepository(func() competios.Repository {
		return New(sneatcoretesting.NewInMemoryTestDB())
	}) {
		t.Error(violation)
	}
}

func TestRepositoryRoundTripsByeCapableKnockoutSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	ports := byeRoundTripPorts{}
	service, err := competios.NewService(repository, ports, nil, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	createdAt := time.Date(2026, time.August, 5, 12, 0, 0, 0, time.UTC)
	_, competition, err := service.CreateCompetition(ctx, "create-bye-roundtrip", competios.NewCompetitionInput{
		ID: "bye-roundtrip", Name: "Bye round-trip", OwnerSpaceID: "space-1", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindByeCapableKnockoutV1, KnockoutRounds: 4},
		ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:       createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	order := make([]competios.EntryID, 9)
	for index := range order {
		entryID := competios.EntryID(fmt.Sprintf("bye-entry-%d", index+1))
		order[index] = entryID
		if _, err := service.Enroll(ctx, competition.ID, fmt.Sprintf("enrol-bye-%d", index+1), competios.Entry{
			ID: entryID, ParticipantID: competios.ParticipantID(fmt.Sprintf("bye-participant-%d", index+1)), Kind: competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{ActorUserID: fmt.Sprintf("user-%d", index+1), ActorRole: "self", EvidenceID: fmt.Sprintf("evidence-%d", index+1), AcceptedAt: createdAt},
		}, createdAt.Add(time.Duration(index)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock-bye-roundtrip", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: order, ActorUserID: "organiser"}, createdAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	decoded, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || len(decoded.ByeAdvances()) != 7 || len(decoded.Stages[0].Contests) != 1 {
		t.Fatalf("persisted bye bracket = %+v, %v", decoded, err)
	}
}

func TestIndividualEnrollmentApplicationConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckIndividualEnrollmentApplication(
		func() competios.Repository {
			return New(sneatcoretesting.NewInMemoryTestDB())
		},
	) {
		t.Error(violation)
	}
}

func TestManagedEnrollmentApplicationConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckManagedEnrollmentApplication(
		func() competios.Repository {
			return New(sneatcoretesting.NewInMemoryTestDB())
		},
	) {
		t.Error(violation)
	}
}

func TestExecutionPolicyIsolationConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckExecutionPolicyIsolation(
		func() competios.Repository {
			return New(sneatcoretesting.NewInMemoryTestDB())
		},
	) {
		t.Error(violation)
	}
}

func TestCompetitionNoopUpdateSkipsPhysicalWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	injected := errors.New("physical write must not run")
	armed := false
	repository := NewWithDraftFailureHook(
		rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()},
		func(point string) error {
			if armed && strings.HasPrefix(point, "before-write:competition-") {
				return injected
			}
			return nil
		},
	)
	competition, err := competios.NewCompetitionFromDraftSubmission(
		competios.NewCompetitionInput{
			ID:               "noop-update-cup",
			Name:             "No-op update cup",
			OwnerSpaceID:     "owner-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  competios.ParticipantKindPerson,
			Visibility:       competios.VisibilityPublic,
			EnrollmentPolicy: competios.EnrollmentPolicyOpen,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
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
		func(*competios.Competition) error {
			return nil
		},
	)
	if err != nil || result == nil || result.Version != competition.Version {
		t.Fatalf("no-op update = %#v, %v", result, err)
	}
}

func TestIndividualEnrollmentReplaySurvivesArmedPhysicalWriteFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	injected := errors.New("physical replay write")
	armed := false
	repository := NewWithDraftFailureHook(
		rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()},
		func(point string) error {
			if armed && strings.HasPrefix(point, "before-write:competition-") {
				return injected
			}
			return nil
		},
	)
	competition, err := competios.NewCompetitionFromDraftSubmission(
		competios.NewCompetitionInput{
			ID:               "physical-replay-cup",
			Name:             "Physical replay cup",
			OwnerSpaceID:     "owner-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  competios.ParticipantKindPerson,
			Visibility:       competios.VisibilityPublic,
			EnrollmentPolicy: competios.EnrollmentPolicyOpen,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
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
	service, err := competios.NewIndividualEnrollmentApplicationService(
		repository,
		fixedIndividualEnrollmentAuthority{},
		func() time.Time {
			return time.Date(2026, 7, 29, 13, 0, 0, 0, time.UTC)
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	command := contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller: contract4competios.CallerContext{
				Principal: contract4competios.NewAuthenticatedPrincipal(
					"replay-actor",
				),
			},
			CompetitionID: contract4competios.CompetitionID(competition.ID),
			EntryID:       "physical-replay-entry",
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "physical-replay-request",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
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
	t.Parallel()
	for _, violation := range competiostest.CheckMultiDraftRepository(func(hook func(string) error) competios.DraftRepository {
		return NewWithDraftFailureHook(rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}, hook)
	}) {
		t.Error(violation)
	}
}

func TestProvisionalDraftRepositoryConformance(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckProvisionalDraftRepository(func(hook func(string) error) competios.DraftRepository {
		return NewWithDraftFailureHook(rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}, hook)
	}) {
		t.Error(violation)
	}
}

func TestScopedCommandNamespaceBusinessMigrationConformanceMemory(t *testing.T) {
	t.Parallel()
	runScopedCommandNamespaceBusinessMigrationConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	})
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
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
	competition, err := repository.Get(ctx, submitted.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	tamperedInput := competios.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := competios.NewCompetitionFromDraftSubmission(tamperedInput, submit.CommandID)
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
	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Update(ctx, submitted.CompetitionID, func(*competios.Competition) error { return nil }); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestPersistedSubmitCompetitionSnapshotFailsClosedWhenTampered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, _, err := loadDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(principal), start.DraftID, submit.CommandID)
		if err != nil {
			return err
		}
		if result == nil || result.CompetitionSnapshot == nil {
			return errors.New("submit result has no competition snapshot")
		}
		result.CompetitionSnapshot.Title = "Other valid competition title"
		return writeDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(principal), start.DraftID, *result, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraftMutationResult(ctx, principal, start.DraftID, submit.CommandID); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted competition snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPersistedPrimarySwitchSnapshotFailsClosedWhenTampered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, _, err := loadDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(principal), additional.DraftID, switchCommand.CommandID)
		if err != nil {
			return err
		}
		if result == nil || result.Snapshot == nil {
			return errors.New("switch result has no draft snapshot")
		}
		result.Snapshot.Content.Title = "Other valid draft title"
		return writeDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(principal), additional.DraftID, *result, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraftMutationResult(ctx, principal, additional.DraftID, switchCommand.CommandID); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("corrupt persisted primary-switch snapshot result error = %v, want ErrInvalidDraft", err)
	}
}

func TestPrimarySwitchReplayRequiresValidPriorPrimaryHistory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction, *Repository, competios.DraftID, competios.MakePrimaryDraftCommand) error
	}{
		{
			name: "prior aggregate deleted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, _ *Repository, priorID competios.DraftID, _ competios.MakePrimaryDraftCommand) error {
				return tx.Delete(ctx, newPersistedDraftEntry(priorID).Record.Key())
			},
		},
		{
			name: "prior receipt missing",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
				delete(prior.CommandReceipts, command.CommandID)
				return writeDraft(ctx, tx, prior, persisted, repository.failDraft)
			},
		},
		{
			name: "prior mutation result corrupted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				result, _, err := loadDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(command.Principal), priorID, command.CommandID)
				if err != nil {
					return err
				}
				if result == nil || result.Snapshot == nil {
					return errors.New("prior switch result has no snapshot")
				}
				result.Snapshot.Content.Title = "Other valid prior title"
				return writeDraftMutationResult(ctx, tx, competios.AuthenticatedDraftOwner(command.Principal), priorID, *result, repository.failDraft)
			},
		},
		{
			name: "prior aggregate unauthorized",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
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
				if err := prior.Validate(); err != nil {
					return err
				}
				return writeDraft(ctx, tx, prior, persisted, repository.failDraft)
			},
		},
		{
			name: "prior receipt cross-link corrupted",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, repository *Repository, priorID competios.DraftID, command competios.MakePrimaryDraftCommand) error {
				prior, persisted, err := loadDraft(ctx, tx, priorID)
				if err != nil {
					return err
				}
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
				if err := prior.Validate(); err != nil {
					return err
				}
				return writeDraft(ctx, tx, prior, persisted, repository.failDraft)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			replaying := false
			var replayWrites []string
			repository := NewWithDraftFailureHook(db, func(point string) error {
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
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(ctx, tx, repository, start.DraftID, command)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}

			beforeTarget, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(3*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			var beforeReceipt *competios.DraftPrimarySwitchReceipt
			var beforeSlot *persistedDraftSlot
			var beforeScope *competios.DraftScopedCommand
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				beforeReceipt, _, err = loadDraftPrimarySwitchReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil {
					return err
				}
				beforeSlot, err = loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err != nil {
					return err
				}
				beforeScope, err = loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil {
					return err
				}
				if beforeScope == nil {
					return errors.New("fixture lost scoped command ledger")
				}
				return competios.ValidateDraftPrimarySwitchReceiptAgainstDraft(command, *beforeReceipt, beforeTarget)
			}); err != nil {
				t.Fatalf("fixture damaged promoted target history: %v", err)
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
			afterTarget, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(3*time.Minute))
			if err != nil || !reflect.DeepEqual(afterTarget, beforeTarget) {
				t.Fatalf("failed replay mutated target: before=%+v after=%+v err=%v", beforeTarget, afterTarget, err)
			}
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				afterReceipt, _, err := loadDraftPrimarySwitchReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
				if err != nil || !reflect.DeepEqual(afterReceipt, beforeReceipt) {
					return fmt.Errorf("failed replay mutated switch receipt: before=%+v after=%+v err=%v", beforeReceipt, afterReceipt, err)
				}
				afterSlot, err := loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err != nil || !reflect.DeepEqual(afterSlot, beforeSlot) {
					return fmt.Errorf("failed replay mutated primary slot: before=%+v after=%+v err=%v", beforeSlot, afterSlot, err)
				}
				scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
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
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name     string
		sourceID competios.DraftID
	}{
		{name: "association missing"},
		{name: "association points elsewhere", sourceID: "different-source-draft"},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			repository := New(db)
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
			draft, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			competition, err := repository.Get(ctx, submitted.CompetitionID)
			if err != nil || competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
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
			if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, competios.ErrInvalidCompetition) {
				t.Fatalf("ordinary competition read error = %v, want ErrInvalidCompetition", err)
			}
			if _, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrInvalidCompetition) {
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "dal-limit-owner", SpaceID: "dal-limit-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{CommandID: "dal-limit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "dal-limit-primary"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
		command := competios.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("dal-limit-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: competios.DraftID(fmt.Sprintf("dal-limit-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Recreate a real pre-M2 owner: the complete over-page draft history and
	// receipts remain, while the new seal and direct ledgers are absent.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
			if err := tx.Delete(ctx, draftScopedCommandKey(
				competios.AuthenticatedDraftOwner(principal),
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

	command := competios.DraftSubmitCommand{CommandID: "dal-limit-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Hour))
	if err != nil || submitted.CompetitionID != competios.DraftCompetitionID(start.DraftID) {
		t.Fatalf("over-limit submit = %+v, %v", submitted, err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
		if err != nil {
			return err
		}
		if scope == nil {
			return errors.New("over-limit submit did not write scoped command ledger")
		}
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if want := competios.MaxLegacyScopedCommandDrafts + 1; namespace == nil || namespace.Validate() != nil || len(namespace.LegacyDraftIDs) != want {
			return fmt.Errorf("migrated owner namespace = %+v; want %d frozen drafts", namespace, want)
		}
		manifest := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err := tx.Get(ctx, manifest.Record); err != nil {
			return err
		}
		if manifest.Data.LegacyDraftCount != competios.MaxLegacyScopedCommandDrafts+1 || manifest.Data.PageCount != 2 {
			return fmt.Errorf("migrated namespace manifest = %+v; want 257 drafts in 2 pages", *manifest.Data)
		}
		for pageNumber, wantCount := range []int{competios.DraftScopedCommandNamespacePageSize, 1} {
			page := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", manifest.Data.LegacyDigest, pageNumber)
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	injected := errors.New("second namespace page failed")
	armed := false
	repository := NewWithDraftFailureHook(db, func(point string) error {
		if armed && point == draftScopedCommandNamespacePageSetPoint(1) {
			return injected
		}
		return nil
	})
	principal := competios.DraftPrincipal{Subject: "paged-failure-owner", SpaceID: "paged-failure-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID: "paged-failure-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "paged-failure-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
		command := competios.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("paged-failure-add-%03d", index), Principal: principal,
			GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: competios.DraftID(fmt.Sprintf("paged-failure-draft-%03d", index)),
		}
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
			if err := tx.Delete(ctx, draftScopedCommandKey(
				competios.AuthenticatedDraftOwner(principal),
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
	command := competios.DraftSubmitCommand{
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
	if _, err := repository.Get(ctx, competios.DraftCompetitionID(start.DraftID)); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("failed paged migration competition error = %v, want ErrCompetitionNotFound", err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil || namespace != nil {
			return fmt.Errorf("failed paged migration namespace = %+v, %v; want absent", namespace, err)
		}
		scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", command.CommandID)
		if err != nil || scope != nil {
			return fmt.Errorf("failed paged migration ledger = %+v, %v; want absent", scope, err)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyAggregateReceiptMigrationSealsDALNamespaceAndRejectsCollisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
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

	// Keep the aggregate-local receipt but remove the post-migration index so
	// this database represents a pre-ledger owner at its first migration.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		return tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", legacyUpdate.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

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
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil || namespace != nil {
			return fmt.Errorf("rejected legacy collision namespace = %+v, %v; want absent", namespace, err)
		}
		scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", legacyUpdate.CommandID)
		if err != nil || scope != nil {
			return fmt.Errorf("rejected legacy collision direct ledger = %+v, %v; want absent", scope, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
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
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if namespace == nil || namespace.Validate() != nil || !reflect.DeepEqual(namespace.LegacyDraftIDs, []competios.DraftID{start.DraftID, additional.DraftID}) {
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

func TestCorruptScopedCommandNamespaceFailsClosedWithoutWrites(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction, competios.DraftPrincipal, competios.DraftID) error
	}{
		{
			name: "schema",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.SchemaVersion = 0
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "natural key",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.Subject = "other-owner"
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "page count",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.PageCount++
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "legacy command index digest",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.LegacyCommandIndexDigest = strings.Repeat("f", sha256DigestHexLength)
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "legacy count above persistence bound",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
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
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftPrincipal, _ competios.DraftID) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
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
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			var writes []string
			repository := NewWithDraftFailureHook(db, func(point string) error {
				writes = append(writes, point)
				return nil
			})
			principal := competios.DraftPrincipal{Subject: "namespace-corrupt-owner", SpaceID: "namespace-corrupt-space"}
			now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
			start := competios.StartOrResumeDraftCommand{CommandID: "namespace-corrupt-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "namespace-corrupt-draft"}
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
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				beforeManifest = *entry.Data
				if entry.Data.PageCount > 0 {
					page := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
					if err := tx.Get(ctx, page.Record); err != nil {
						if record.IsNotFound(err) {
							return nil
						}
						return err
					}
					value := *page.Data
					value.LegacyDraftIDs = append([]competios.DraftID(nil), value.LegacyDraftIDs...)
					beforePage = &value
				}
				return nil
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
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
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				entry := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				if !reflect.DeepEqual(*entry.Data, beforeManifest) {
					return fmt.Errorf("corrupt namespace changed from %+v to %+v", beforeManifest, *entry.Data)
				}
				if beforePage != nil {
					page := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
					if err := tx.Get(ctx, page.Record); err != nil {
						return err
					}
					if !reflect.DeepEqual(*page.Data, *beforePage) {
						return fmt.Errorf("corrupt namespace page changed from %+v to %+v", *beforePage, *page.Data)
					}
				} else if entry.Data.PageCount > 0 {
					page := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", entry.Data.LegacyDigest, 0)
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
		writes = append(writes, point)
		return nil
	})
	principal := competios.DraftPrincipal{Subject: "namespace-digest-owner", SpaceID: "namespace-digest-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID: "namespace-digest-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-a",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	additional := competios.CreateAdditionalDraftCommand{
		CommandID: "namespace-digest-additional", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-b",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Recreate the pre-ledger state, then let a successful command seal the two
	// historical drafts under a digest-bound page.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)); err != nil {
			return err
		}
		return tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", additional.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	title := "digest-sealed namespace"
	migration := competios.DraftUpdateCommand{
		CommandID: "namespace-digest-migration", Principal: principal, Target: start.DraftID,
		ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, migration, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// A post-seal draft is valid and owned but is not part of the immutable
	// legacy set. Substituting it for one historical ID preserves page/count
	// shape, so only the manifest digest can expose the omission.
	replacement := competios.CreateAdditionalDraftCommand{
		CommandID: "namespace-digest-replacement", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "namespace-digest-c",
	}
	if _, err := repository.CreateAdditionalDraft(ctx, replacement, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		manifest := newPersistedDraftScopedCommandNamespaceEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err := tx.Get(ctx, manifest.Record); err != nil {
			return err
		}
		if manifest.Data.LegacyDraftCount != 2 || manifest.Data.PageCount != 1 {
			return fmt.Errorf("sealed namespace manifest = %+v; want two IDs on one page", *manifest.Data)
		}
		page := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", manifest.Data.LegacyDigest, 0)
		if err := tx.Get(ctx, page.Record); err != nil {
			return err
		}
		if !reflect.DeepEqual(page.Data.LegacyDraftIDs, []competios.DraftID{start.DraftID, additional.DraftID}) {
			return fmt.Errorf("sealed namespace IDs = %v, want original drafts", page.Data.LegacyDraftIDs)
		}
		page.Data.LegacyDraftIDs[1] = replacement.DraftID
		return tx.Set(ctx, page.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		_, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("same-count namespace substitution audit error = %v, want ErrInvalidDraft", err)
	}
}

func TestLegacyStartReceiptLazilyReservesSharedCommandNamespace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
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
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID))
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: start.CommandID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("legacy start/switch collision = %v, want ErrCommandConflict", err)
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", start.CommandID)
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
	t.Parallel()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "legacy-replay-owner", SpaceID: "legacy-replay-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	type legacyReplayCase struct {
		name string
		seed func(*Repository) (competios.DraftScopedCommand, func() error)
	}
	cases := []legacyReplayCase{
		{
			name: "start",
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				command := competios.StartOrResumeDraftCommand{CommandID: "legacy-replay-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-start"}
				if _, err := repository.StartOrResumeDraft(ctx, command, now); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftStartOrResumeScope(command)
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
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				command := competios.CreateAdditionalDraftCommand{CommandID: "legacy-replay-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-additional"}
				if _, err := repository.CreateAdditionalDraft(ctx, command, now); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftCreateAdditionalScope(command)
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
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				start := competios.StartOrResumeDraftCommand{CommandID: "legacy-replay-switch-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-switch-primary"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				additional := competios.CreateAdditionalDraftCommand{CommandID: "legacy-replay-switch-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-switch-target"}
				if _, err := repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				command := competios.MakePrimaryDraftCommand{CommandID: "legacy-replay-switch", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.MakePrimaryDraft(ctx, command, now.Add(2*time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftMakePrimaryScope(command, "chess-raiders", start.DraftID)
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
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				start := competios.StartOrResumeDraftCommand{CommandID: "legacy-replay-update-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-update"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				title := "Legacy replay update"
				command := competios.DraftUpdateCommand{CommandID: "legacy-replay-update", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
				if _, err := repository.UpdateDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftUpdateScope(command, "chess-raiders")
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
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				start := competios.StartOrResumeDraftCommand{CommandID: "legacy-replay-abandon-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-abandon"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				command := competios.DraftAbandonCommand{CommandID: "legacy-replay-abandon", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.AbandonDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftAbandonScope(command, "chess-raiders")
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
			seed: func(repository *Repository) (competios.DraftScopedCommand, func() error) {
				start := competios.StartOrResumeDraftCommand{CommandID: "legacy-replay-submit-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "legacy-replay-submit"}
				if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
					t.Fatal(err)
				}
				command := competios.DraftSubmitCommand{CommandID: "legacy-replay-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
				if _, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				scope, err := competios.DraftSubmitScope(command, "chess-raiders")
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
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			repository := New(db)
			scope, replay := test.seed(repository)
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), scope.GameID, scope.CommandID))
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
				stored, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), scope.GameID, scope.CommandID)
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	competition := testCompetition(t)
	competition.ID = competios.DraftCompetitionID("legacy-source-less")
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}

	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestDraftPayloadRoundTripsAcrossChunks(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := competios.NewChessRaidersDraft(competios.NewDraftInput{
		ID: "chunked-draft", OwnerSubject: "owner", OwnerSpaceID: "space", RulesetVersion: "v1", CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := competios.DraftPrincipal{Subject: "owner", SpaceID: "space"}
	for index := range 1_200 {
		title := deterministicText(index, 180)
		if _, err := draft.Update(competios.DraftUpdateCommand{
			CommandID: fmt.Sprintf("payload-%04d", index), Principal: principal, Target: draft.ID,
			ExpectedAggregateVersion: draft.AggregateVersion, Patch: competios.DraftPatch{Title: &title},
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
	var decoded competios.Draft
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
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "storage-owner", SpaceID: "storage-space"}
	command := competios.StartOrResumeDraftCommand{CommandID: "storage-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "storage-draft"}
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
	if _, err := repository.GetDraft(ctx, principal, command.DraftID, time.Date(2026, 7, 28, 13, 0, 0, 0, time.UTC)); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("tampered GetDraft error = %v, want ErrInvalidDraft", err)
	}
}

func TestStartReceiptPinsActiveDraftRuleset(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "ruleset-owner", SpaceID: "ruleset-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	first := competios.StartOrResumeDraftCommand{
		CommandID:      "ruleset-first",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "pinned-v1",
		DraftID:        "ruleset-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, first, now); err != nil {
		t.Fatal(err)
	}
	resume := competios.StartOrResumeDraftCommand{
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
	var receipt *competios.DraftCreationReceipt
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		receipt, _, loadErr = loadDraftStartReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), resume.GameID, resume.CommandID)
		return loadErr
	}); err != nil {
		t.Fatal(err)
	}
	canonical := resume
	canonical.RulesetVersion = first.RulesetVersion
	if receipt == nil || competios.ValidateDraftStartReceipt(canonical, receipt.Receipt) != nil {
		t.Fatalf("stored receipt is not pinned to active ruleset: %+v", receipt)
	}
}

func TestStartReceiptPayloadRemainsReadableByMilestoneOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "m1-readable-owner", SpaceID: "m1-readable-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	command := competios.StartOrResumeDraftCommand{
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
		entry := newPersistedDraftStartReceiptEntry(competios.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		chunks, err := getDraftChunks(ctx, tx, func(index int) *record.Key {
			return draftStartReceiptChunkKey(competios.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID, index)
		}, entry.Data.ChunkCount)
		if err != nil {
			return err
		}
		// This is exactly the flat decode performed by the released M1 reader.
		var m1Receipt competios.DraftStartReceipt
		if err := decodeDraftPayload(entry.Data.persistedDraftPayload, chunks, 64*1024, &m1Receipt); err != nil {
			return err
		}
		if err := competios.ValidateStoredDraftStartReceipt(principal, command.GameID, m1Receipt); err != nil {
			return fmt.Errorf("M1 reader rejected M2 start receipt: %w", err)
		}
		if entry.Data.Action != competios.DraftCreationActionStartOrResume || entry.Data.Snapshot == nil {
			return fmt.Errorf("additive M2 receipt metadata = %+v", *entry.Data)
		}
		m2Receipt, _, err := loadDraftStartReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if m2Receipt == nil || m2Receipt.Action != competios.DraftCreationActionStartOrResume ||
			m2Receipt.Snapshot == nil || !reflect.DeepEqual(m2Receipt.Receipt, m1Receipt) {
			return fmt.Errorf("M2 receipt = %+v; flat M1 receipt = %+v", m2Receipt, m1Receipt)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestStartResumeDoesNotApplyCreationCeilingToExistingPrimary(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "ceiling-resume-owner", SpaceID: "ceiling-resume-space"}
	now := time.Date(2026, time.July, 29, 13, 0, 0, 0, time.UTC)
	first := competios.StartOrResumeDraftCommand{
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
		ids, _, found, err := loadDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0)
		if err != nil || !found {
			return fmt.Errorf("load primary owner page: found=%t err=%v", found, err)
		}
		for index := len(ids); index < maxDraftsPerOwnerPage; index++ {
			ids = append(ids, competios.DraftID(fmt.Sprintf("ceiling-resume-history-%02d", index)))
		}
		if err := writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, ids, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal), persistedDraftOwnerIndex{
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
	resumed, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	var writes []string
	repository := NewWithDraftFailureHook(db, func(point string) error {
		writes = append(writes, point)
		return nil
	})
	principal := competios.DraftPrincipal{Subject: "migration-cap-owner", SpaceID: "migration-cap-space"}
	now := time.Date(2026, time.July, 29, 14, 0, 0, 0, time.UTC)
	ids := seedUnsealedLegacyDraftOwner(
		t,
		ctx,
		db,
		principal,
		competios.MaxSynchronousLegacyScopedCommandDrafts+1,
		now,
	)
	writes = nil
	command := competios.DraftSubmitCommand{
		CommandID:                "migration-cap-submit",
		Principal:                principal,
		Target:                   ids[0],
		ExpectedAggregateVersion: 1,
	}
	if _, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, competios.ErrDraftMigrationRequired) {
		t.Fatalf("oversized synchronous DAL migration = %v, want ErrDraftMigrationRequired", err)
	}
	if len(writes) != 0 {
		t.Fatalf("oversized synchronous DAL migration reached write boundaries: %v", writes)
	}
}

func TestDraftOwnerIndexPreservesHistoryBeyondOnePage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "paged-owner", SpaceID: "paged-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	const closedDrafts = maxDraftsPerOwnerPage + 17
	for index := range closedDrafts {
		start := competios.StartOrResumeDraftCommand{
			CommandID:      fmt.Sprintf("paged-start-%02d", index),
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        competios.DraftID(fmt.Sprintf("paged-draft-%02d", index)),
		}
		startedAt := now.Add(time.Duration(index) * time.Hour)
		if _, err := repository.StartOrResumeDraft(ctx, start, startedAt); err != nil {
			t.Fatalf("start %d: %v", index, err)
		}
		if _, err := repository.AbandonDraft(ctx, competios.DraftAbandonCommand{
			CommandID:                fmt.Sprintf("paged-abandon-%02d", index),
			Principal:                principal,
			Target:                   start.DraftID,
			ExpectedAggregateVersion: 1,
		}, startedAt.Add(time.Minute)); err != nil {
			t.Fatalf("abandon %d: %v", index, err)
		}
	}
	active := competios.StartOrResumeDraftCommand{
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
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal))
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
	t.Parallel()
	ctx := context.Background()
	injected := errors.New("rollback before draft write")
	fail := true
	repository := NewWithDraftFailureHook(sneatcoretesting.NewInMemoryTestDB(), func(point string) error {
		if fail && point == draftManifestSetPoint() {
			return injected
		}
		return nil
	})
	principal := competios.DraftPrincipal{Subject: "rollback-owner", SpaceID: "rollback-space"}
	command := competios.StartOrResumeDraftCommand{CommandID: "rollback-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "rollback-draft"}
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
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "expiry-replay-owner", SpaceID: "expiry-replay-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	if _, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{CommandID: "expiry-replay-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expiry-replay-primary"}, now); err != nil {
		t.Fatal(err)
	}
	additionalCommand := competios.CreateAdditionalDraftCommand{CommandID: "expiry-replay-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expiry-replay-additional"}
	additional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "expiry-replay-promote", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	promoted, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.CreateAdditionalDraft(ctx, additionalCommand, promoted.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) {
		t.Fatalf("expired additional replay = %v, want ErrDraftExpired", err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		slot, err := loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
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
	t.Parallel()
	for _, test := range []struct {
		name string
		ids  []competios.DraftID
	}{
		{name: "target", ids: []competios.DraftID{"index-primary", "index-filler"}},
		{name: "previous", ids: []competios.DraftID{"index-additional", "index-filler"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			repository := New(db)
			principal := competios.DraftPrincipal{Subject: "index-owner", SpaceID: "index-space"}
			now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
			if _, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{CommandID: "index-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "index-primary"}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.CreateAdditionalDraft(ctx, competios.CreateAdditionalDraftCommand{CommandID: "index-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "index-additional"}, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				index, exists, err := loadDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal))
				if err != nil || !exists {
					return fmt.Errorf("load owner index: %+v, %v", index, err)
				}
				_, previous, found, err := loadDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0)
				if err != nil || !found {
					return fmt.Errorf("load owner page: %+v, %v", previous, err)
				}
				return writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, test.ids, repository.failDraft)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "index-promote", Principal: principal, Target: "index-additional", ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
				t.Fatalf("corrupt %s owner page error = %v, want ErrInvalidDraft", test.name, err)
			}
		})
	}
}

func TestDraftFailureHooksNameEveryPhysicalWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var points []string
	repository := NewWithDraftFailureHook(sneatcoretesting.NewInMemoryTestDB(), func(point string) error {
		points = append(points, point)
		return nil
	})
	principal := competios.DraftPrincipal{Subject: "hook-owner", SpaceID: "hook-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := competios.NewChessRaidersDraft(competios.NewDraftInput{
		ID: "hook-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID,
		RulesetVersion: "v1", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(competios.AuthenticatedDraftOwner(principal), draft.GameID, []competios.DraftID{draft.ID})
	if err != nil {
		t.Fatal(err)
	}
	namespaceSnapshot := &draftScopedCommandNamespaceSnapshot{
		Namespace:                  competios.CloneDraftScopedCommandNamespace(namespace),
		Digest:                     draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs),
		LegacyDraftCount:           len(namespace.LegacyDraftIDs),
		LegacyDraftPageCount:       draftScopedCommandNamespacePageCount(len(namespace.LegacyDraftIDs)),
		LegacyCommandBucketDigests: make([]string, draftScopedCommandLegacyBucketCount),
		LegacyCommands:             map[string]draftScopedCommandLegacySummary{},
	}
	namespaceSnapshot.LegacyCommandIndexDigest = draftScopedCommandLegacyIndexDigest(
		competios.AuthenticatedDraftOwner(principal),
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
		if err := writeDraft(ctx, tx, draft, persistedDraftRecord{persistedDraftPayload: persistedDraftPayload{ChunkCount: 2}}, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), draft.GameID, draft.ID, repository.failDraft); err != nil {
			return err
		}
		if err := deleteDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), draft.GameID, repository.failDraft); err != nil {
			return err
		}
		receipt, err := competios.NewDraftCreationReceipt(competios.StartOrResumeDraftCommand{
			CommandID:      "hook-receipt",
			Principal:      principal,
			GameID:         draft.GameID,
			RulesetVersion: draft.RulesetVersion,
			DraftID:        draft.ID,
		}, competios.DraftCreationActionStartOrResume, draft, now)
		if err != nil {
			return err
		}
		if err := writeDraftStartReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), draft.GameID, receipt, repository.failDraft); err != nil {
			return err
		}
		primaryReceipt, err := competios.NewDraftPrimarySwitchReceipt(competios.MakePrimaryDraftCommand{
			CommandID: "hook-switch-receipt", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1,
		}, "", competios.DraftMutationOutcome{
			DraftID: draft.ID, State: draft.State, AggregateVersion: 2, ContentRevision: draft.ContentRevision, ExpiresAt: draft.ExpiresAt,
		}, now)
		if err != nil {
			return err
		}
		if err := writeDraftPrimarySwitchReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), draft.GameID, primaryReceipt, repository.failDraft); err != nil {
			return err
		}
		scope, err := competios.DraftStartOrResumeScope(competios.StartOrResumeDraftCommand{CommandID: "hook-scoped-command", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID})
		if err != nil {
			return err
		}
		if err := writeDraftScopedCommandNamespace(ctx, tx, &namespace, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), scope, repository.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, []competios.DraftID{draft.ID}, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal), persistedDraftOwnerIndex{SchemaVersion: draftOwnerSchemaVersion, Subject: principal.Subject, SpaceID: principal.SpaceID, PageCount: 1, DraftCount: 1, Revision: 1}, repository.failDraft)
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
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	principal := competios.DraftPrincipal{Subject: "contention-owner", SpaceID: "contention-space"}
	const contenders = 32
	results := make(chan competios.StartOrResumeDraftOutcome, contenders)
	errors := make(chan error, contenders)
	var wait sync.WaitGroup
	for index := range contenders {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			outcome, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{CommandID: fmt.Sprintf("contention-%d", index), Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: competios.DraftID(fmt.Sprintf("contention-candidate-%d", index))}, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC))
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
	var committedDraftID competios.DraftID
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
	t.Parallel()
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
	want, err := competios.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("round trip mismatch:\n got: %#v\nwant: %#v", decoded, want)
	}
}

func TestRepositoryRoundTripsCompetitionLargerThanFirestoreDocumentLimit(t *testing.T) {
	t.Parallel()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID:               "large-cup",
		Name:             "Large Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  competios.ParticipantKindTeam,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 8,
		},
		RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for entryIndex := range 256 {
		entry := competios.Entry{
			ID:            competios.EntryID(fmt.Sprintf("entry-%03d", entryIndex)),
			ParticipantID: competios.ParticipantID(fmt.Sprintf("team-%03d", entryIndex)),
			Kind:          competios.ParticipantKindTeam,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "captain",
				ActorRole:   "captain",
				EvidenceID:  "authority",
				AcceptedAt:  competition.CreatedAt,
			},
		}
		for memberIndex := range 8 {
			entry.Roster = append(entry.Roster, competios.RosterMember{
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

	repository := New(sneatcoretesting.NewInMemoryTestDB())
	ctx := context.Background()
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := competios.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, want) {
		t.Fatal("large chunked competition did not round trip")
	}
}

func TestManagedAggregateJSONBudgetFitsEffectiveChunkCapacity(t *testing.T) {
	t.Parallel()
	const managedAggregateJSONBytes = 4 * 1024 * 1024
	const envelopeBytes = len(`{"padding":""}`)
	raw := []byte(
		`{"padding":"` +
			deterministicText(
				17,
				managedAggregateJSONBytes-envelopeBytes,
			) +
			`"}`,
	)
	if len(raw) != managedAggregateJSONBytes {
		t.Fatalf(
			"managed JSON envelope = %d bytes, want %d",
			len(raw),
			managedAggregateJSONBytes,
		)
	}
	manifest, chunks, err := encodeCompetitionJSON(
		"managed-envelope",
		raw,
	)
	if err != nil {
		t.Fatalf("encode managed JSON envelope: %v", err)
	}
	if manifest.ChunkCount != len(chunks) ||
		manifest.ChunkCount > maxPersistedCompetitionChunks {
		t.Fatalf(
			"managed JSON chunks = %d/%d, max %d",
			manifest.ChunkCount,
			len(chunks),
			maxPersistedCompetitionChunks,
		)
	}
	if manifest.PayloadSize >=
		maxPersistedCompetitionChunks*persistedCompetitionChunkSize {
		t.Fatalf(
			"managed compressed envelope = %d bytes, capacity %d",
			manifest.PayloadSize,
			maxPersistedCompetitionChunks*persistedCompetitionChunkSize,
		)
	}
	t.Logf(
		"high-entropy envelope: %d JSON bytes, %d gzip bytes, %d chunks",
		len(raw),
		manifest.PayloadSize,
		manifest.ChunkCount,
	)
}

func encodeCompetitionJSON(id competios.CompetitionID, raw []byte) (persistedCompetitionRecord, [][]byte, error) {
	manifest, chunks, err := competitionFormat.seal(json.RawMessage(raw))
	return persistedCompetitionRecord{
		SchemaVersion: manifest.SchemaVersion, Encoding: manifest.Encoding, ChunkCount: manifest.ChunkCount,
		PayloadSize: manifest.PayloadSize, PayloadSHA256: manifest.PayloadSHA256,
	}, chunks, err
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
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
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
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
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
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	competition := testCompetition(t)
	competition.Entries = []competios.Entry{
		{
			ID:            "entry-1",
			ParticipantID: "participant-1",
			Kind:          competios.ParticipantKindTeam,
			Roster:        []competios.RosterMember{{UserID: "user-1"}},
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "user-1",
				ActorRole:   "captain",
				EvidenceID:  "authority-1",
				AcceptedAt:  competition.CreatedAt,
			},
		},
		{
			ID:            "entry-2",
			ParticipantID: "participant-1", // Deliberately duplicates entry-1.
			Kind:          competios.ParticipantKindTeam,
			Roster:        []competios.RosterMember{{UserID: "user-2"}},
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "user-2",
				ActorRole:   "captain",
				EvidenceID:  "authority-2",
				AcceptedAt:  competition.CreatedAt,
			},
		},
	}
	competition.ParticipantKind = competios.ParticipantKindTeam
	competition.RosterPolicy = competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}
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
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func writePersistedCompetition(
	ctx context.Context,
	db dal.DB,
	competitionID competios.CompetitionID,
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
	t.Parallel()
	ctx := context.Background()
	repository := New(nil)
	for _, id := range []competios.CompetitionID{"", "a/b", "a%2Fb"} {
		competition := testCompetition(t)
		competition.ID = id
		if err := repository.Create(ctx, competition); !errors.Is(err, competios.ErrInvalidCompetition) {
			t.Fatalf("Create(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Get(ctx, id); !errors.Is(err, competios.ErrInvalidCompetition) {
			t.Fatalf("Get(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Update(ctx, id, func(*competios.Competition) error {
			return nil
		}); !errors.Is(err, competios.ErrInvalidCompetition) {
			t.Fatalf("Update(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
	}
}

func TestRepositoryRejectsMissingDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(nil)
	competition := testCompetition(t)

	if err := repository.Create(ctx, competition); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("Create() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("Get() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(*competios.Competition) error {
		return nil
	}); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("Update() error = %v, want ErrPortNotConfigured", err)
	}
}

func TestRepositoryRejectsCallbackIdentityChange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	competition := testCompetition(t)
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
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
	t.Parallel()
	ctx := context.Background()
	backingDB := sneatcoretesting.NewInMemoryTestDB()
	competition := testCompetition(t)
	if err := New(backingDB).Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	commitErr := errors.New("commit failed")
	repository := New(commitFailingDB{DB: backingDB, commitErr: commitErr})

	result, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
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

func testCompetition(t *testing.T) *competios.Competition {
	t.Helper()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID:               "dalgo-cup",
		Name:             "DALgo Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindTeam,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 2,
		},
		RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return competition
}
