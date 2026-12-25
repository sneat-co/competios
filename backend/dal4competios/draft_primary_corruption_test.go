package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestMakePrimaryDraftFailsClosedForMissingPrimarySlotTarget(t *testing.T) {
	t.Parallel()
	runMissingPrimarySlotConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	})
}

func runMissingPrimarySlotConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	var failureTrace []string
	traceArmed := false
	for _, violation := range competiostest.CheckMissingPrimarySlotFailsClosed(func() competiostest.MissingPrimarySlotFixture {
		db := newDB()
		repository := NewWithDraftFailureHook(db, func(point string) error {
			if traceArmed {
				failureTrace = append(failureTrace, point)
			}
			return nil
		})
		return competiostest.MissingPrimarySlotFixture{
			Repository: repository,
			CorruptPrimarySlot: func(principal competios.DraftPrincipal, gameID string, missingID competios.DraftID) error {
				err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
					return writeDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), gameID, missingID, func(string) error { return nil })
				}, dal.TxWithIsolationLevel(dal.TxSerializable))
				if err == nil {
					failureTrace = nil
					traceArmed = true
				}
				return err
			},
			ClearPrimarySlot: func(principal competios.DraftPrincipal, gameID string) error {
				err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
					return deleteDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), gameID, func(string) error { return nil })
				}, dal.TxWithIsolationLevel(dal.TxSerializable))
				if err == nil {
					failureTrace = nil
					traceArmed = true
				}
				return err
			},
			ReadPrimarySlot: func(principal competios.DraftPrincipal, gameID string) (id competios.DraftID, exists bool, err error) {
				err = db.RunReadonlyTransaction(context.Background(), func(ctx context.Context, tx dal.ReadTransaction) error {
					slot, loadErr := loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), gameID)
					if loadErr != nil {
						return loadErr
					}
					if slot != nil {
						id = slot.DraftID
						exists = true
					}
					return nil
				}, dal.TxWithIsolationLevel(dal.TxSerializable))
				return id, exists, err
			},
			VerifyNoWriteTrace: func() error {
				traceArmed = false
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
	t.Parallel()
	repository := New(rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()})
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
