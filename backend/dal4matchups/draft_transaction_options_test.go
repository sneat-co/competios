package dal4matchups

import (
	"context"
	"errors"
	"testing"

	"github.com/dal-go/dalgo/dal"
)

func TestDraftTransactionsDelegateOneAttemptToTheAdapter(t *testing.T) {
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
	if db.attempts != 1 {
		t.Fatalf("adapter maximum attempts = %d, want 1", db.attempts)
	}
	if db.isolationLevel != dal.TxSerializable {
		t.Fatalf("adapter isolation level = %v, want %v", db.isolationLevel, dal.TxSerializable)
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
