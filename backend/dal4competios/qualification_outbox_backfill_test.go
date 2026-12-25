package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func seedLegacyQualificationOutbox(t *testing.T, repository *Repository, target competios.CompetitionID) {
	t.Helper()
	command := competiostest.QualificationFixture("backfill-" + string(target))
	command.TargetCompetitionID = target
	mirrorErr := errors.New("seed pending outbox")
	service, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, qualificationOutboxPersistenceMirror{err: mirrorErr}, qualificationPersistenceContests{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AssignQualifiedChampion(context.Background(), command, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)); !errors.Is(err, mirrorErr) {
		t.Fatalf("seed %q = %v", target, err)
	}
	if err := repository.DB.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedQualificationStateEntry(target)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		// Overwrite in place with Set rather than Delete-then-Insert: both the
		// read above and this write target the same document, and a
		// same-document Delete followed by an Insert collapses to a single
		// buffered write in dalgo2memory's atomic transaction model (and is
		// unsupported on real Firestore), so it must never be relied on. Set
		// achieves the same end state — a document with only the opaque Data
		// field populated, simulating the pre-migration legacy shape.
		legacy := newPersistedQualificationStateEntry(target)
		legacy.Data.Data = append([]byte(nil), entry.Data.Data...)
		return tx.Set(ctx, legacy.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func readQualificationIndex(t *testing.T, db dal.DB, target competios.CompetitionID) persistedQualificationState {
	t.Helper()
	entry := newPersistedQualificationStateEntry(target)
	if err := db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	return *entry.Data
}

func readQualificationBackfillCursor(t *testing.T, db dal.DB) (string, bool) {
	t.Helper()
	entry := newQualificationOutboxBackfillEntry()
	err := db.Get(context.Background(), entry.Record)
	if record.IsNotFound(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return entry.Data.Cursor, true
}

func requirePendingQualificationIndex(t *testing.T, value persistedQualificationState, target competios.CompetitionID) {
	t.Helper()
	if value.SchemaVersion != persistedQualificationStateSchemaV1 || value.TargetCompetitionID != target || !value.HasPendingOutbox || value.PendingOutboxCount == nil || *value.PendingOutboxCount != 1 || value.OldestPendingAt.IsZero() {
		t.Fatalf("pending index for %q = %+v", target, value)
	}
}

func TestQualificationOutboxBackfillIsBoundedExclusiveAndNullAfterCompletion(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	for _, target := range []competios.CompetitionID{"legacy-c", "legacy-a", "legacy-b"} {
		seedLegacyQualificationOutbox(t, repository, target)
	}

	for step, want := range []competios.CompetitionID{"legacy-a", "legacy-b", "legacy-c"} {
		if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); err != nil {
			t.Fatalf("step %d = %v", step, err)
		}
		if cursor, exists := readQualificationBackfillCursor(t, db); !exists || cursor != string(want) {
			t.Fatalf("step %d cursor = %q, exists=%v, want %q", step, cursor, exists, want)
		}
		requirePendingQualificationIndex(t, readQualificationIndex(t, db, want), want)
	}

	hookCalls := 0
	repository.qualificationOutboxBackfillFailureHook = func(string) error { hookCalls++; return nil }
	if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if hookCalls != 0 {
		t.Fatalf("completed backfill performed %d writes", hookCalls)
	}
	listed, err := repository.ListPendingQualificationOutboxTargets(context.Background(), 10)
	if err != nil || len(listed) != 3 {
		t.Fatalf("backfilled pending targets = %+v, %v", listed, err)
	}
}

func TestQualificationOutboxBackfillResumesAfterDeletedCursorDocument(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	seedLegacyQualificationOutbox(t, repository, "deleted-a")
	seedLegacyQualificationOutbox(t, repository, "deleted-b")
	if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, qualificationStateKey("deleted-a"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if cursor, exists := readQualificationBackfillCursor(t, db); !exists || cursor != "deleted-b" {
		t.Fatalf("cursor after deleted document = %q, exists=%v", cursor, exists)
	}
	requirePendingQualificationIndex(t, readQualificationIndex(t, db, "deleted-b"), "deleted-b")
}

func TestQualificationOutboxBackfillCrashRollsBackIndexAndCursorThenRetries(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"after-index", "after-cursor"} {
		t.Run(point, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
			repository := New(db)
			target := competios.CompetitionID("crash-" + point)
			seedLegacyQualificationOutbox(t, repository, target)
			crash := errors.New("simulated backfill crash")
			repository.qualificationOutboxBackfillFailureHook = func(actual string) error {
				if actual == point {
					return crash
				}
				return nil
			}
			if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); !errors.Is(err, crash) {
				t.Fatalf("crash = %v", err)
			}
			if index := readQualificationIndex(t, db, target); index.PendingOutboxCount != nil || index.HasPendingOutbox || index.SchemaVersion != 0 {
				t.Fatalf("crashed index committed = %+v", index)
			}
			if cursor, exists := readQualificationBackfillCursor(t, db); exists {
				t.Fatalf("crashed cursor committed = %q", cursor)
			}
			repository.qualificationOutboxBackfillFailureHook = nil
			if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); err != nil {
				t.Fatalf("retry = %v", err)
			}
			requirePendingQualificationIndex(t, readQualificationIndex(t, db, target), target)
			if cursor, exists := readQualificationBackfillCursor(t, db); !exists || cursor != string(target) {
				t.Fatalf("retry cursor = %q, exists=%v", cursor, exists)
			}
		})
	}
}

func TestQualificationOutboxBackfillConcurrentWorkersConverge(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	for i := 0; i < 6; i++ {
		seedLegacyQualificationOutbox(t, repository, competios.CompetitionID(fmt.Sprintf("concurrent-%d", i)))
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 2)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent worker = %v", err)
		}
	}
	for i := 0; i < 6; i++ {
		if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 2); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		target := competios.CompetitionID(fmt.Sprintf("concurrent-%d", i))
		requirePendingQualificationIndex(t, readQualificationIndex(t, db, target), target)
	}
	if cursor, exists := readQualificationBackfillCursor(t, db); !exists || cursor != "concurrent-5" {
		t.Fatalf("concurrent cursor = %q, exists=%v", cursor, exists)
	}
}

// A worker that listed its targets before another worker finished them must not
// move the cursor back.
func TestQualificationOutboxBackfillNeverMovesTheCursorBack(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	for _, target := range []competios.CompetitionID{"overtaken-a", "overtaken-b"} {
		seedLegacyQualificationOutbox(t, repository, target)
	}
	if err := repository.BackfillLegacyQualificationOutboxIndexes(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if err := repository.backfillQualificationOutboxIndex(t.Context(), "overtaken-a"); err != nil {
		t.Fatal(err)
	}
	if cursor, exists := readQualificationBackfillCursor(t, db); !exists || cursor != "overtaken-b" {
		t.Fatalf("cursor after an overtaken worker = %q, exists=%v", cursor, exists)
	}
}

func TestQualificationOutboxBackfillRejectsCorruptCursorWithoutMutation(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	seedLegacyQualificationOutbox(t, repository, "corrupt-cursor-target")
	manifest := newQualificationOutboxBackfillEntry()
	manifest.Data.Cursor = "invalid%cursor"
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, manifest.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if err := repository.BackfillLegacyQualificationOutboxIndexes(context.Background(), 1); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("corrupt cursor = %v", err)
	}
	if index := readQualificationIndex(t, db, "corrupt-cursor-target"); index.PendingOutboxCount != nil || index.HasPendingOutbox {
		t.Fatalf("corrupt cursor mutated index = %+v", index)
	}
}
