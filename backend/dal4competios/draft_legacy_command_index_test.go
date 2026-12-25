package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func testLegacyScopedCommand(commandID, target, fingerprintByte string) competios.DraftScopedCommand {
	return competios.DraftScopedCommand{
		CommandID:   commandID,
		GameID:      "chess-raiders",
		Action:      "draft.update",
		Target:      competios.DraftID(target),
		Fingerprint: strings.Repeat(fingerprintByte, 64),
	}
}

func stageTestLegacyCommandIndex(
	t *testing.T,
	commands map[string]draftScopedCommandLegacySummary,
) (
	context.Context,
	dal.DB,
	*Repository,
	competios.DraftOwner,
	*persistedDraftScopedCommandNamespace,
	*draftScopedCommandNamespaceSnapshot,
) {
	t.Helper()
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	repository := New(db)
	principal := competios.DraftOwner{Subject: "legacy-index-owner", SpaceID: "legacy-index-space"}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(principal, "chess-raiders", nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &draftScopedCommandNamespaceSnapshot{
		Namespace:            namespace,
		Digest:               draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs),
		LegacyDraftCount:     0,
		LegacyDraftPageCount: 0,
		LegacyCommands:       commands,
	}
	if err := repository.stageDraftScopedCommandNamespacePages(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := repository.stageDraftScopedCommandLegacyIndex(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		txCtx = context.WithValue(txCtx, draftScopedCommandNamespaceSnapshotContextKey{}, snapshot)
		return writeDraftScopedCommandNamespace(txCtx, tx, &namespace, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, db, principal, "chess-raiders")
	if err != nil || manifest == nil {
		t.Fatalf("load staged command index manifest = %+v, %v", manifest, err)
	}
	active, err := repository.stageDraftScopedCommandNamespaceSnapshot(ctx, principal, "chess-raiders")
	if err != nil {
		t.Fatal(err)
	}
	return ctx, db, repository, principal, manifest, active
}

func TestDraftScopedCommandLegacyIndexExactLookup(t *testing.T) {
	t.Parallel()
	scope := testLegacyScopedCommand("legacy-index-command", "legacy-index-draft", "a")
	commands := map[string]draftScopedCommandLegacySummary{
		scope.CommandID: {Scope: scope},
	}
	ctx, db, _, principal, manifest, _ := stageTestLegacyCommandIndex(t, commands)

	if got, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, scope.CommandID); err != nil ||
		got == nil || got.Conflicting || !got.Scope.Matches(scope) {
		t.Fatalf("matching legacy index lookup = %+v, %v", got, err)
	}

	_, occupiedBucket, err := draftScopedCommandLegacyHash(scope.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	absentSameBucket := ""
	for suffix := 0; suffix < 10000; suffix++ {
		candidate := fmt.Sprintf("legacy-index-absent-%d", suffix)
		_, bucket, hashErr := draftScopedCommandLegacyHash(candidate)
		if hashErr == nil && bucket == occupiedBucket {
			absentSameBucket = candidate
			break
		}
	}
	if absentSameBucket == "" {
		t.Fatal("failed to find absent command in occupied bucket")
	}
	if got, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, absentSameBucket); err != nil || got != nil {
		t.Fatalf("occupied-bucket absence lookup = %+v, %v; want nil", got, err)
	}

	absentEmptyBucket := ""
	for suffix := 0; suffix < 10000; suffix++ {
		candidate := fmt.Sprintf("legacy-index-empty-bucket-%d", suffix)
		_, bucket, hashErr := draftScopedCommandLegacyHash(candidate)
		if hashErr == nil && manifest.LegacyCommandBucketDigests[bucket] == "" {
			absentEmptyBucket = candidate
			break
		}
	}
	if absentEmptyBucket == "" {
		t.Fatal("failed to find command in empty bucket")
	}
	if got, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, absentEmptyBucket); err != nil || got != nil {
		t.Fatalf("empty-bucket absence lookup = %+v, %v; want nil", got, err)
	}
}

func TestDraftScopedCommandLegacyIndexConflictSummary(t *testing.T) {
	t.Parallel()
	scope := testLegacyScopedCommand("legacy-index-conflict", "legacy-index-draft", "a")
	conflicting := scope
	conflicting.Fingerprint = strings.Repeat("b", 64)
	if scope.Validate() != nil || conflicting.Validate() != nil {
		t.Fatal("test scopes are invalid")
	}
	commands := map[string]draftScopedCommandLegacySummary{scope.CommandID: {Scope: scope}}
	existing := commands[scope.CommandID]
	if !existing.Scope.Matches(conflicting) {
		existing.Conflicting = true
		commands[scope.CommandID] = existing
	}
	ctx, db, _, principal, manifest, _ := stageTestLegacyCommandIndex(t, commands)
	got, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, scope.CommandID)
	if err != nil || got == nil || !got.Conflicting {
		t.Fatalf("conflicting legacy index lookup = %+v, %v", got, err)
	}
}

type legacyHistoryRejectingGetter struct {
	recordGetter
	reads []string
}

func (g *legacyHistoryRejectingGetter) Get(ctx context.Context, target record.Record) error {
	path := target.Key().String()
	g.reads = append(g.reads, path)
	for _, forbidden := range []string{
		"/" + draftsCollection + "/",
		"/" + draftOwnersCollection + "/",
		"/" + draftScopedCommandNamespacePages + "/",
	} {
		if strings.Contains(path, forbidden) {
			return fmt.Errorf("active command lookup read legacy history: %s", path)
		}
	}
	return g.recordGetter.Get(ctx, target)
}

func TestActiveDraftScopedCommandLookupDoesNotReadLegacyHistory(t *testing.T) {
	t.Parallel()
	scope := testLegacyScopedCommand("legacy-index-active", "legacy-index-draft", "a")
	ctx, db, _, principal, _, active := stageTestLegacyCommandIndex(t, map[string]draftScopedCommandLegacySummary{
		scope.CommandID: {Scope: scope},
	})
	if !active.Active || len(active.Namespace.LegacyDraftIDs) != 0 {
		t.Fatalf("active snapshot retained legacy IDs: %+v", active)
	}
	if err := db.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		txCtx = context.WithValue(txCtx, draftScopedCommandNamespaceSnapshotContextKey{}, active)
		getter := &legacyHistoryRejectingGetter{recordGetter: tx}
		_, matched, err := findDraftScopedCommand(txCtx, getter, principal, scope)
		if err != nil {
			return err
		}
		if !matched {
			return errors.New("active matching legacy command was not found")
		}
		if len(getter.reads) > 6 {
			return fmt.Errorf("active lookup used %d reads (%v), want at most 6", len(getter.reads), getter.reads)
		}
		getter.reads = nil
		conflicting := scope
		conflicting.Fingerprint = strings.Repeat("b", 64)
		if _, _, err := findDraftScopedCommand(txCtx, getter, principal, conflicting); !errors.Is(err, competios.ErrCommandConflict) {
			return fmt.Errorf("active conflicting lookup = %v, want ErrCommandConflict", err)
		}
		if len(getter.reads) > 6 {
			return fmt.Errorf("active conflict lookup used %d reads (%v), want at most 6", len(getter.reads), getter.reads)
		}
		getter.reads = nil
		absent := testLegacyScopedCommand("legacy-index-active-absent", "legacy-index-absent-draft", "c")
		_, matched, err = findDraftScopedCommand(txCtx, getter, principal, absent)
		if err != nil {
			return err
		}
		if matched {
			return errors.New("active absent command unexpectedly matched")
		}
		if len(getter.reads) > 6 {
			return fmt.Errorf("active absent lookup used %d reads (%v), want at most 6", len(getter.reads), getter.reads)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func TestDraftScopedCommandLegacyIndexCorruptionFailsClosed(t *testing.T) {
	t.Parallel()
	scope := testLegacyScopedCommand("legacy-index-corrupt", "legacy-index-draft", "a")
	_, bucketNumber, err := draftScopedCommandLegacyHash(scope.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction, competios.DraftOwner, *persistedDraftScopedCommandNamespace) error
	}{
		{
			name: "missing bucket",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, manifest *persistedDraftScopedCommandNamespace) error {
				return tx.Delete(ctx, draftScopedCommandLegacyBucketKey(
					principal, manifest.GameID, manifest.LegacyDigest, bucketNumber,
					manifest.LegacyCommandBucketDigests[bucketNumber],
				))
			},
		},
		{
			name: "bucket directory digest",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, manifest *persistedDraftScopedCommandNamespace) error {
				entry := newPersistedDraftScopedCommandLegacyBucketEntry(
					principal, manifest.GameID, manifest.LegacyDigest, bucketNumber,
					manifest.LegacyCommandBucketDigests[bucketNumber],
				)
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.FirstHashes[0] = strings.Repeat("f", sha256DigestHexLength)
				return tx.Set(ctx, entry.Record)
			},
		},
		{
			name: "missing page",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, manifest *persistedDraftScopedCommandNamespace) error {
				bucketDigest := manifest.LegacyCommandBucketDigests[bucketNumber]
				return tx.Delete(ctx, draftScopedCommandLegacyPageKey(
					principal, manifest.GameID, manifest.LegacyDigest, bucketNumber, bucketDigest, 0,
				))
			},
		},
		{
			name: "page content digest",
			corrupt: func(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, manifest *persistedDraftScopedCommandNamespace) error {
				bucketDigest := manifest.LegacyCommandBucketDigests[bucketNumber]
				entry := newPersistedDraftScopedCommandLegacyPageEntry(
					principal, manifest.GameID, manifest.LegacyDigest, bucketNumber, bucketDigest, 0,
				)
				if err := tx.Get(ctx, entry.Record); err != nil {
					return err
				}
				entry.Data.Entries[0].Conflicting = !entry.Data.Entries[0].Conflicting
				return tx.Set(ctx, entry.Record)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, db, _, principal, manifest, _ := stageTestLegacyCommandIndex(t, map[string]draftScopedCommandLegacySummary{
				scope.CommandID: {Scope: scope},
			})
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(ctx, tx, principal, manifest)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			if got, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, scope.CommandID); got != nil ||
				!errors.Is(err, competios.ErrInvalidDraft) {
				t.Fatalf("corrupt legacy index lookup = %+v, %v; want ErrInvalidDraft", got, err)
			}
		})
	}
}

func TestDraftScopedCommandLegacyIndexBuildIsDeterministic(t *testing.T) {
	t.Parallel()
	principal := competios.DraftOwner{Subject: "legacy-index-owner", SpaceID: "legacy-index-space"}
	namespaceDigest := draftScopedCommandNamespaceDigest(nil)
	commands := map[string]draftScopedCommandLegacySummary{
		"legacy-index-a": {Scope: testLegacyScopedCommand("legacy-index-a", "legacy-index-draft-a", "a")},
		"legacy-index-b": {Scope: testLegacyScopedCommand("legacy-index-b", "legacy-index-draft-b", "b")},
	}
	firstBuckets, firstDigests, err := buildDraftScopedCommandLegacyBuckets(
		principal, "chess-raiders", namespaceDigest, commands,
	)
	if err != nil {
		t.Fatal(err)
	}
	secondBuckets, secondDigests, err := buildDraftScopedCommandLegacyBuckets(
		principal, "chess-raiders", namespaceDigest, commands,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(firstBuckets, secondBuckets) || !reflect.DeepEqual(firstDigests, secondDigests) {
		t.Fatal("legacy command index build is not deterministic")
	}
}

func TestDraftScopedCommandLegacyIndexDocumentsStayBelowFirestoreLimit(t *testing.T) {
	t.Parallel()
	const conservativeDocumentLimit = 900 * 1024
	pageCount := draftScopedCommandLegacyPageCount(maxPersistedLegacyScopedCommands)
	bucket := persistedDraftScopedCommandLegacyBucket{
		FirstHashes: make([]string, pageCount),
		PageDigests: make([]string, pageCount),
	}
	for index := 0; index < pageCount; index++ {
		bucket.FirstHashes[index] = fmt.Sprintf("%064x", index)
		bucket.PageDigests[index] = strings.Repeat("f", sha256DigestHexLength)
	}
	if encoded, err := json.Marshal(bucket); err != nil {
		t.Fatal(err)
	} else if len(encoded) >= conservativeDocumentLimit {
		t.Fatalf("maximum legacy bucket JSON = %d bytes, want below %d", len(encoded), conservativeDocumentLimit)
	}

	page := persistedDraftScopedCommandLegacyPage{
		Entries: make([]persistedDraftScopedCommandLegacyEntry, draftScopedCommandLegacyPageSize),
	}
	for index := range page.Entries {
		commandID := fmt.Sprintf("%0120d-command", index)
		target := fmt.Sprintf("%0121d-target", index)
		page.Entries[index] = persistedDraftScopedCommandLegacyEntry{
			CommandHash: fmt.Sprintf("%064x", index),
			Command:     testLegacyScopedCommand(commandID, target, "a"),
		}
	}
	if encoded, err := json.Marshal(page); err != nil {
		t.Fatal(err)
	} else if len(encoded) >= conservativeDocumentLimit {
		t.Fatalf("maximum legacy page JSON = %d bytes, want below %d", len(encoded), conservativeDocumentLimit)
	}
}

const sha256DigestHexLength = 64
