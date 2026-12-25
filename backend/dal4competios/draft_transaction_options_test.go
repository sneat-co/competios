package dal4competios

import (
	"context"
	"errors"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDraftTransactionsDelegateBoundedAttemptBatchToAdapter(t *testing.T) {
	t.Parallel()
	transactionErr := errors.New("stop after capturing options")
	db := &transactionOptionsCapturingDB{transactionErr: transactionErr}
	repository := &Repository{DB: db}

	err := repository.runDraftReadwriteTransaction(
		context.Background(),
		func(context.Context, dal.ReadwriteTransaction) error {
			t.Fatal("capturing DB must not invoke the transaction worker")
			return nil
		},
	)

	if !errors.Is(err, transactionErr) {
		t.Fatalf("runDraftReadwriteTransaction() error = %v, want %v", err, transactionErr)
	}
	if db.calls != 1 {
		t.Fatalf("adapter transaction calls = %d, want 1", db.calls)
	}
	if db.attempts != draftAdapterTransactionAttempts {
		t.Fatalf("adapter maximum attempts = %d, want %d", db.attempts, draftAdapterTransactionAttempts)
	}
	if db.isolationLevel != dal.TxSerializable {
		t.Fatalf("adapter isolation level = %v, want %v", db.isolationLevel, dal.TxSerializable)
	}
}

func TestDraftTransactionsBoundOuterContentionBatches(t *testing.T) {
	t.Parallel()
	db := &transactionOptionsCapturingDB{
		transactionErr: status.Error(codes.Aborted, "contention"),
	}
	repository := &Repository{DB: db}

	err := repository.runDraftReadwriteTransaction(
		context.Background(),
		func(context.Context, dal.ReadwriteTransaction) error { return nil },
	)

	if status.Code(err) != codes.Aborted {
		t.Fatalf("runDraftReadwriteTransaction() error = %v, want Aborted", err)
	}
	if db.calls != maxDraftTransactionBatches {
		t.Fatalf("adapter transaction batches = %d, want %d", db.calls, maxDraftTransactionBatches)
	}
	if db.attempts != draftAdapterTransactionAttempts {
		t.Fatalf("adapter maximum attempts = %d, want %d", db.attempts, draftAdapterTransactionAttempts)
	}
}

type transactionOptionsCapturingDB struct {
	dal.DB
	transactionErr error
	calls          int
	attempts       int
	isolationLevel dal.TxIsolationLevel
}

func (db *transactionOptionsCapturingDB) RunReadwriteTransaction(
	_ context.Context,
	_ dal.RWTxWorker,
	options ...dal.TransactionOption,
) error {
	db.calls++
	transactionOptions := dal.NewTransactionOptions(options...)
	db.attempts = transactionOptions.Attempts()
	db.isolationLevel = transactionOptions.IsolationLevel()
	return db.transactionErr
}
