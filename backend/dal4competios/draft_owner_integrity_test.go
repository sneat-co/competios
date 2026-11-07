package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
)

type draftOwnerCorruption string

const (
	draftOwnerOmittedFromPage draftOwnerCorruption = "omitted-from-page"
	draftOwnerPageMismatch    draftOwnerCorruption = "owner-page-mismatch"
)

type draftOwnerIntegritySnapshot struct {
	Drafts              map[competios.DraftID]*competios.Draft
	DraftRecords        map[competios.DraftID]persistedDraftRecord
	Slot                *persistedDraftSlot
	OwnerIndex          persistedDraftOwnerIndex
	OwnerPageIDs        []competios.DraftID
	OwnerPage           persistedDraftOwnerPage
	StartReceipts       map[string]*competios.DraftCreationReceipt
	StartReceiptRecord  map[string]persistedDraftStartReceipt
	SwitchReceipts      map[string]*competios.DraftPrimarySwitchReceipt
	SwitchReceiptRecord map[string]persistedDraftPrimarySwitchReceipt
	ScopedCommands      map[string]*competios.DraftScopedCommand
	Competitions        map[competios.CompetitionID]*competios.Competition
	CompetitionRecords  map[competios.CompetitionID]persistedCompetitionRecord
}

func TestDirectDraftPathsRequireAuthoritativeOwnerMembershipBeforeStateChange(t *testing.T) {
	type operationCase struct {
		name       string
		corruptID  competios.DraftID
		seedSwitch bool
		invoke     func(context.Context, *Repository, competios.DraftPrincipal, time.Time) error
	}
	operations := []operationCase{
		{
			name:      "start-receipt-replay",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.StartOrResumeDraft(ctx, draftOwnerIntegrityStartCommand(principal), at)
				return err
			},
		},
		{
			name:      "start-slot-resume",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
					CommandID: "integrity-slot-resume", Principal: principal, GameID: "chess-raiders",
					RulesetVersion: "v1", DraftID: "integrity-slot-candidate",
				}, at)
				return err
			},
		},
		{
			name:      "start-slot-existing-candidate",
			corruptID: "integrity-additional",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
					CommandID: "integrity-slot-existing", Principal: principal, GameID: "chess-raiders",
					RulesetVersion: "v1", DraftID: "integrity-additional",
				}, at)
				return err
			},
		},
		{
			name:      "additional-receipt-replay",
			corruptID: "integrity-additional",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.CreateAdditionalDraft(ctx, draftOwnerIntegrityAdditionalCommand(principal), at)
				return err
			},
		},
		{
			name:      "get-draft",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.GetDraft(ctx, principal, "integrity-primary", at)
				return err
			},
		},
		{
			name:      "get-primary-draft",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", at)
				return err
			},
		},
		{
			name:      "update-draft",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				title := "must not persist"
				_, err := repository.UpdateDraft(ctx, competios.DraftUpdateCommand{
					CommandID: "integrity-update", Principal: principal, Target: "integrity-primary",
					ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title},
				}, at)
				return err
			},
		},
		{
			name:      "abandon-draft",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.AbandonDraft(ctx, competios.DraftAbandonCommand{
					CommandID: "integrity-abandon", Principal: principal, Target: "integrity-primary",
					ExpectedAggregateVersion: 1,
				}, at)
				return err
			},
		},
		{
			name:      "submit-draft",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.SubmitDraft(ctx, competios.DraftSubmitCommand{
					CommandID: "integrity-submit", Principal: principal, Target: "integrity-primary",
					ExpectedAggregateVersion: 1,
				}, at)
				return err
			},
		},
		{
			name:      "make-primary-target",
			corruptID: "integrity-additional",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.MakePrimaryDraft(ctx, draftOwnerIntegritySwitchCommand(principal), at)
				return err
			},
		},
		{
			name:      "make-primary-previous",
			corruptID: "integrity-primary",
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.MakePrimaryDraft(ctx, draftOwnerIntegritySwitchCommand(principal), at)
				return err
			},
		},
		{
			name:       "make-primary-replay-target",
			corruptID:  "integrity-additional",
			seedSwitch: true,
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.MakePrimaryDraft(ctx, draftOwnerIntegritySwitchCommand(principal), at)
				return err
			},
		},
		{
			name:       "make-primary-replay-previous",
			corruptID:  "integrity-primary",
			seedSwitch: true,
			invoke: func(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, at time.Time) error {
				_, err := repository.MakePrimaryDraft(ctx, draftOwnerIntegritySwitchCommand(principal), at)
				return err
			},
		},
	}

	for _, operation := range operations {
		for _, corruption := range []draftOwnerCorruption{draftOwnerOmittedFromPage, draftOwnerPageMismatch} {
			t.Run(operation.name+"/"+string(corruption), func(t *testing.T) {
				ctx := context.Background()
				db := rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
				var failureTrace []string
				repository := NewWithDraftFailureHook(db, func(point string) error {
					failureTrace = append(failureTrace, point)
					return nil
				})
				principal := competios.DraftPrincipal{Subject: "integrity-owner", SpaceID: "integrity-space"}
				now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
				if _, err := repository.StartOrResumeDraft(ctx, draftOwnerIntegrityStartCommand(principal), now); err != nil {
					t.Fatal(err)
				}
				if _, err := repository.CreateAdditionalDraft(ctx, draftOwnerIntegrityAdditionalCommand(principal), now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				if operation.seedSwitch {
					if _, err := repository.MakePrimaryDraft(ctx, draftOwnerIntegritySwitchCommand(principal), now.Add(2*time.Minute)); err != nil {
						t.Fatal(err)
					}
				}
				if err := corruptDraftOwnerMembership(ctx, repository, principal, operation.corruptID, corruption); err != nil {
					t.Fatal(err)
				}
				failureTrace = nil
				before, err := readDraftOwnerIntegritySnapshot(ctx, db, principal)
				if err != nil {
					t.Fatal(err)
				}
				corruptDraft := before.Drafts[operation.corruptID]
				if corruptDraft == nil {
					t.Fatalf("corrupt target %q not captured", operation.corruptID)
				}
				at := corruptDraft.ExpiresAt
				if operation.name == "make-primary-replay-previous" {
					// At the exact boundary both sides of the historical switch
					// are due, and current-primary expiry intentionally wins
					// before receipt-history validation.
					at = at.Add(-time.Nanosecond)
				}
				if err := operation.invoke(ctx, repository, principal, at); !errors.Is(err, competios.ErrInvalidDraft) {
					t.Fatalf("%s with %s owner membership error = %v, want ErrInvalidDraft", operation.name, corruption, err)
				}
				if len(failureTrace) != 0 {
					t.Fatalf("%s with %s owner corruption reached write/commit/response hooks: %v", operation.name, corruption, failureTrace)
				}
				after, err := readDraftOwnerIntegritySnapshot(ctx, db, principal)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(after, before) {
					t.Fatalf("%s with %s owner corruption changed durable state\nbefore=%+v\nafter=%+v", operation.name, corruption, before, after)
				}
			})
		}
	}
}

func TestSubmittedCompetitionSourceRequiresAuthoritativeOwnerMembershipBeforeReadOrUpdate(t *testing.T) {
	runSubmittedCompetitionSourceOwnerIntegrityConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runSubmittedCompetitionSourceOwnerIntegrityConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	for _, operation := range []string{"get", "update"} {
		for _, corruption := range []draftOwnerCorruption{draftOwnerOmittedFromPage, draftOwnerPageMismatch} {
			t.Run("competition-"+operation+"/"+string(corruption), func(t *testing.T) {
				ctx := context.Background()
				db := newDB()
				var failureTrace []string
				repository := NewWithDraftFailureHook(db, func(point string) error {
					failureTrace = append(failureTrace, point)
					return nil
				})
				principal := competios.DraftPrincipal{Subject: "integrity-owner", SpaceID: "integrity-space"}
				now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
				if _, err := repository.StartOrResumeDraft(ctx, draftOwnerIntegrityStartCommand(principal), now); err != nil {
					t.Fatal(err)
				}
				if _, err := repository.CreateAdditionalDraft(ctx, draftOwnerIntegrityAdditionalCommand(principal), now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				submitted, err := repository.SubmitDraft(ctx, competios.DraftSubmitCommand{
					CommandID: "integrity-submit", Principal: principal, Target: "integrity-primary",
					ExpectedAggregateVersion: 1,
				}, now.Add(2*time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				if err := corruptDraftOwnerMembership(ctx, repository, principal, "integrity-primary", corruption); err != nil {
					t.Fatal(err)
				}
				failureTrace = nil
				before, err := readDraftOwnerIntegritySnapshot(ctx, db, principal)
				if err != nil {
					t.Fatal(err)
				}
				updaterCalled := false
				switch operation {
				case "get":
					_, err = repository.Get(ctx, submitted.CompetitionID)
				case "update":
					_, err = repository.Update(ctx, submitted.CompetitionID, func(*competios.Competition) error {
						updaterCalled = true
						return nil
					})
				default:
					t.Fatalf("unknown competition operation %q", operation)
				}
				if !errors.Is(err, competios.ErrInvalidCompetition) {
					t.Fatalf("competition %s with %s source membership error = %v, want ErrInvalidCompetition", operation, corruption, err)
				}
				if updaterCalled {
					t.Fatalf("competition %s with %s source membership called updater", operation, corruption)
				}
				if len(failureTrace) != 0 {
					t.Fatalf("competition %s with %s source membership reached write/commit/response hooks: %v", operation, corruption, failureTrace)
				}
				after, err := readDraftOwnerIntegritySnapshot(ctx, db, principal)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(after, before) {
					t.Fatalf("competition %s with %s source corruption changed durable state\nbefore=%+v\nafter=%+v", operation, corruption, before, after)
				}
			})
		}
	}
}

func draftOwnerIntegrityStartCommand(principal competios.DraftPrincipal) competios.StartOrResumeDraftCommand {
	return competios.StartOrResumeDraftCommand{
		CommandID: "integrity-start", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "integrity-primary",
	}
}

func draftOwnerIntegrityAdditionalCommand(principal competios.DraftPrincipal) competios.CreateAdditionalDraftCommand {
	return competios.CreateAdditionalDraftCommand{
		CommandID: "integrity-add", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "integrity-additional",
	}
}

func draftOwnerIntegritySwitchCommand(principal competios.DraftPrincipal) competios.MakePrimaryDraftCommand {
	return competios.MakePrimaryDraftCommand{
		CommandID: "integrity-switch", Principal: principal, Target: "integrity-additional",
		ExpectedAggregateVersion: 1,
	}
}

func corruptDraftOwnerMembership(
	ctx context.Context,
	repository *Repository,
	principal competios.DraftPrincipal,
	id competios.DraftID,
	corruption draftOwnerCorruption,
) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		switch corruption {
		case draftOwnerOmittedFromPage:
			index, exists, err := loadDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal))
			if err != nil || !exists {
				return fmt.Errorf("load owner index: %+v, %w", index, err)
			}
			ids, page, found, err := loadDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0)
			if err != nil || !found {
				return fmt.Errorf("load owner page: %+v, %w", page, err)
			}
			kept := make([]competios.DraftID, 0, len(ids)-1)
			for _, candidate := range ids {
				if candidate != id {
					kept = append(kept, candidate)
				}
			}
			if len(kept) != len(ids)-1 {
				return fmt.Errorf("draft %q is not on owner page", id)
			}
			index.DraftCount--
			index.Revision++
			if err := writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, kept, page, true, repository.failDraft); err != nil {
				return err
			}
			return writeDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal), index, repository.failDraft)
		case draftOwnerPageMismatch:
			draft, persisted, err := loadDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			persisted.OwnerPage = 1
			return writeDraft(ctx, tx, draft, persisted, true, repository.failDraft)
		default:
			return fmt.Errorf("unknown owner corruption %q", corruption)
		}
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func readDraftOwnerIntegritySnapshot(
	ctx context.Context,
	db dal.DB,
	principal competios.DraftPrincipal,
) (snapshot draftOwnerIntegritySnapshot, err error) {
	err = db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		snapshot.Drafts = make(map[competios.DraftID]*competios.Draft)
		snapshot.DraftRecords = make(map[competios.DraftID]persistedDraftRecord)
		snapshot.StartReceipts = make(map[string]*competios.DraftCreationReceipt)
		snapshot.StartReceiptRecord = make(map[string]persistedDraftStartReceipt)
		snapshot.SwitchReceipts = make(map[string]*competios.DraftPrimarySwitchReceipt)
		snapshot.SwitchReceiptRecord = make(map[string]persistedDraftPrimarySwitchReceipt)
		snapshot.ScopedCommands = make(map[string]*competios.DraftScopedCommand)
		snapshot.Competitions = make(map[competios.CompetitionID]*competios.Competition)
		snapshot.CompetitionRecords = make(map[competios.CompetitionID]persistedCompetitionRecord)
		for _, id := range []competios.DraftID{"integrity-primary", "integrity-additional"} {
			draft, persisted, err := loadDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			snapshot.Drafts[id] = draft
			snapshot.DraftRecords[id] = persisted
			competitionID := competios.DraftCompetitionID(id)
			competition, competitionRecord, err := loadCompetition(ctx, tx, competitionID)
			if err != nil && !errors.Is(err, competios.ErrCompetitionNotFound) {
				return err
			}
			if competition != nil {
				snapshot.Competitions[competitionID] = competition
				snapshot.CompetitionRecords[competitionID] = competitionRecord
			}
		}
		snapshot.Slot, err = loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		var exists bool
		snapshot.OwnerIndex, exists, err = loadDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal))
		if err != nil || !exists {
			return fmt.Errorf("load snapshot owner index: %+v, %w", snapshot.OwnerIndex, err)
		}
		var found bool
		snapshot.OwnerPageIDs, snapshot.OwnerPage, found, err = loadDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0)
		if err != nil || !found {
			return fmt.Errorf("load snapshot owner page: %+v, %w", snapshot.OwnerPage, err)
		}
		for _, commandID := range []string{
			"integrity-start", "integrity-add", "integrity-slot-resume",
			"integrity-slot-existing", "integrity-update", "integrity-abandon",
			"integrity-submit", "integrity-switch",
		} {
			receipt, persisted, err := loadDraftStartReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", commandID)
			if err != nil {
				return err
			}
			if receipt != nil {
				snapshot.StartReceipts[commandID] = receipt
				snapshot.StartReceiptRecord[commandID] = persisted
			}
			switchReceipt, switchPersisted, err := loadDraftPrimarySwitchReceipt(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", commandID)
			if err != nil {
				return err
			}
			if switchReceipt != nil {
				snapshot.SwitchReceipts[commandID] = switchReceipt
				snapshot.SwitchReceiptRecord[commandID] = switchPersisted
			}
			scope, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", commandID)
			if err != nil {
				return err
			}
			if scope != nil {
				snapshot.ScopedCommands[commandID] = scope
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return snapshot, err
}
