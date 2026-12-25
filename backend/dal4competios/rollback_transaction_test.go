package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// rollbackOnCallbackErrorDB defers the primitive writes used by this
// repository until its worker returns nil. It gives tests the same callback
// error rollback contract as Firestore instead of dalgo2memory's eager writes.
type rollbackOnCallbackErrorDB struct {
	dal.DB
}

func (db rollbackOnCallbackErrorDB) RunReadwriteTransaction(
	ctx context.Context,
	worker dal.RWTxWorker,
	options ...dal.TransactionOption,
) error {
	return db.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		deferred := &rollbackOnCallbackErrorTx{ReadwriteTransaction: tx}
		if err := worker(ctx, deferred); err != nil {
			return err
		}
		return deferred.flush(ctx)
	}, options...)
}

type rollbackOnCallbackErrorTx struct {
	dal.ReadwriteTransaction
	writes []func(context.Context) error
}

func (tx *rollbackOnCallbackErrorTx) Set(_ context.Context, value record.Record) error {
	tx.writes = append(tx.writes, func(ctx context.Context) error {
		return tx.ReadwriteTransaction.Set(ctx, value)
	})
	return nil
}

func (tx *rollbackOnCallbackErrorTx) Insert(_ context.Context, value record.Record, options ...dal.InsertOption) error {
	tx.writes = append(tx.writes, func(ctx context.Context) error {
		return tx.ReadwriteTransaction.Insert(ctx, value, options...)
	})
	return nil
}

func (tx *rollbackOnCallbackErrorTx) Delete(_ context.Context, key *record.Key) error {
	tx.writes = append(tx.writes, func(ctx context.Context) error {
		return tx.ReadwriteTransaction.Delete(ctx, key)
	})
	return nil
}

func (tx *rollbackOnCallbackErrorTx) flush(ctx context.Context) error {
	for _, write := range tx.writes {
		if err := write(ctx); err != nil {
			return err
		}
	}
	return nil
}

func TestRollbackTransactionDiscardsWritesOnCallbackError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	principal := competios.DraftPrincipal{Subject: "rollback-contract-owner", SpaceID: "rollback-contract-space"}
	entry := newPersistedDraftSlotEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	*entry.Data = persistedDraftSlot{
		Subject: principal.Subject,
		SpaceID: principal.SpaceID,
		GameID:  "chess-raiders",
		DraftID: "must-not-commit",
	}
	callbackErr := errors.New("callback failed")
	err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		return callbackErr
	})
	if !errors.Is(err, callbackErr) {
		t.Fatalf("transaction error = %v, want callback error", err)
	}
	stored := newPersistedDraftSlotEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders")
	if err := db.Get(ctx, stored.Record); !record.IsNotFound(err) {
		t.Fatalf("rolled-back record Get() error = %v, want not found", err)
	}
}

func TestSubmitExpiryCommitsWithRollbackTransactions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()})
	principal := competios.DraftPrincipal{Subject: "submit-expiry-owner", SpaceID: "submit-expiry-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID:      "submit-expiry-start",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "submit-expiry-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	draft, err := repository.GetDraft(ctx, principal, start.DraftID, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repository.SubmitDraft(ctx, competios.DraftSubmitCommand{
		CommandID:                "submit-at-expiry",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
	}, draft.ExpiresAt)
	if !errors.Is(err, competios.ErrDraftExpired) {
		t.Fatalf("SubmitDraft() error = %v, want ErrDraftExpired", err)
	}
	persisted, err := repository.GetDraft(ctx, principal, draft.ID, draft.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateExpired {
		t.Fatalf("persisted expiry = %+v, %v", persisted, err)
	}
	if _, err := repository.Get(ctx, competios.DraftCompetitionID(draft.ID)); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("expired submit competition Get() error = %v, want not found", err)
	}
}

func TestGetPrimaryExpiryCommitsWithRollbackTransactions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftPrincipal{Subject: "primary-expiry-owner", SpaceID: "primary-expiry-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID: "primary-expiry-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "primary-expiry-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	draft, err := repository.GetDraft(ctx, principal, start.DraftID, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", draft.ExpiresAt); !errors.Is(err, competios.ErrDraftNotFound) {
		t.Fatalf("GetPrimaryDraft() expiry error = %v, want ErrDraftNotFound", err)
	}
	persisted, err := repository.GetDraft(ctx, principal, start.DraftID, draft.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateExpired {
		t.Fatalf("durable expired primary = %+v, %v", persisted, err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		slot, err := loadDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if slot != nil {
			t.Fatalf("expired primary slot persisted after rollback-aware read: %+v", slot)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResponseAfterCommitTakesPrecedenceOverExpiryError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	responseErr := errors.New("response lost after commit")
	var failingPoint string
	repository := NewWithDraftFailureHook(
		rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()},
		func(point string) error {
			if point == failingPoint {
				return responseErr
			}
			return nil
		},
	)
	principal := competios.DraftPrincipal{Subject: "expiry-response-owner", SpaceID: "expiry-response-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := competios.StartOrResumeDraftCommand{
		CommandID:      "expiry-response-start",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "expiry-response-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	draft, err := repository.GetDraft(ctx, principal, start.DraftID, now)
	if err != nil {
		t.Fatal(err)
	}
	title := "must not apply"
	command := competios.DraftUpdateCommand{
		CommandID:                "update-at-expiry-response",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	failingPoint = responseAfterCommit
	if _, err := repository.UpdateDraft(ctx, command, draft.ExpiresAt); !errors.Is(err, responseErr) {
		t.Fatalf("UpdateDraft() error = %v, want response-after-commit error", err)
	}
	failingPoint = ""
	if _, err := repository.UpdateDraft(ctx, command, draft.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) {
		t.Fatalf("expiry retry error = %v, want ErrDraftExpired", err)
	}
	persisted, err := repository.GetDraft(ctx, principal, draft.ID, draft.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateExpired || persisted.Content.Title == title {
		t.Fatalf("persisted expiry after lost response = %+v, %v", persisted, err)
	}
}
