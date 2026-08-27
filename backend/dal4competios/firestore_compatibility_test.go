package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// TestProductionFirestoreAdapterCompatibility prevents the Competios adapter
// from upgrading DALgo beyond the version implemented by the production
// Firestore adapter. The storage-shape test below verifies public adapter
// behaviour without credentials or a running Firestore emulator.
func TestProductionFirestoreAdapterCompatibility(_ *testing.T) {
	_ = dalgo2firestore.NewDatabase
}

// TestFirestoreExtensionNamespace covers every Competios-owned root key. It
// protects the global extension boundary: every Competios key must remain
// below the canonical /ext/competios namespace.
func TestFirestoreExtensionNamespace(t *testing.T) {
	if got, want := contract4competios.ExtensionID, "competios"; got != want {
		t.Fatalf("Competios contract extension ID = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(extensionKey()), "ext/competios"; got != want {
		t.Fatalf("Competios extension root = %q, want %q", got, want)
	}
	owner := competios.AuthenticatedDraftOwner(competios.DraftPrincipal{Subject: "namespace-owner", SpaceID: "namespace-space"})
	keys := []*record.Key{
		competitionKey("namespace-competition"),
		draftKey("namespace-draft"),
		draftSlotKey(owner, "chess-raiders"),
		draftStartReceiptKey(owner, "chess-raiders", "namespace-command"),
		draftPrimarySwitchReceiptKey(owner, "chess-raiders", "namespace-command"),
		draftMutationResultKey(owner, "namespace-draft", "namespace-command"),
		draftScopedCommandKey(owner, "chess-raiders", "namespace-command"),
		draftScopedCommandNamespaceKey(owner, "chess-raiders"),
		draftOwnerIndexKey(owner),
		qualificationStateKey("namespace-competition"),
		qualificationOutboxBackfillKey(),
		rateLimitKey(strings.Repeat("a", 64)),
		organiserOperationKey(strings.Repeat("b", 64)),
		organiserOperationPlanKey("namespace-space", "namespace-edition"),
		seriesKey("namespace-space"),
		seriesSlugKey("namespace-series"),
		seriesCatalogueKey(),
		seriesInteractionKey(strings.Repeat("c", 64)),
		seriesInteractionCommandKey(strings.Repeat("d", 64)),
		seriesInteractionOperationKey(strings.Repeat("e", 64)),
		referenceBootstrapClaimKey("namespace-command"),
		seriesEditionKey("namespace-space", "namespace-edition"),
		seriesEditionSlugSpaceKey("namespace-space"),
		seriesEditionTargetKey("namespace-competition"),
		competitionCreationReceiptKey("namespace-competition"),
		seriesCatalogueBootstrapReceiptKey("namespace-space"),
	}
	for _, key := range keys {
		path := dalgo2firestore.PathFromKey(key)
		if !strings.HasPrefix(path, "ext/competios/") {
			t.Errorf("Competios key path = %q, want a child of ext/competios", path)
		}
	}

	// Queries are built from the same root helper. Keep it as the only direct
	// ext key constructor in production code so a new query cannot silently
	// become unnamespaced or return to the old extension ID.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	directRootConstructors := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		source, err := os.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		directRootConstructors += strings.Count(string(source), `record.NewKeyWithID("ext",`)
	}
	if directRootConstructors != 1 {
		t.Fatalf("production direct /ext key constructors = %d, want only extensionKey", directRootConstructors)
	}
}

func TestFirestoreAdapterStorageShape(t *testing.T) {
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := dalgo2firestore.PathFromKey(competitionKey(competition.ID)), "ext/competios/competitions/dalgo-cup"; got != want {
		t.Fatalf("Firestore path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(
		competitionChunkKey(competition.ID, 0),
	), "ext/competios/competitions/dalgo-cup/chunks/000000"; got != want {
		t.Fatalf("Firestore chunk path = %q, want %q", got, want)
	}
	if persisted.SchemaVersion != persistedCompetitionSchemaVersion ||
		persisted.ChunkCount != len(chunks) ||
		len(chunks) == 0 {
		t.Fatalf("invalid Firestore envelope: %+v", persisted)
	}
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedCompetitionChunkSize {
			t.Fatalf("chunk %d size = %d", index, len(chunk))
		}
	}
	envelopeType := reflect.TypeFor[persistedCompetitionRecord]()
	for _, field := range []struct {
		name string
		tag  string
	}{
		{name: "SchemaVersion", tag: "schemaVersion"},
		{name: "Encoding", tag: "encoding"},
		{name: "ChunkCount", tag: "chunkCount"},
		{name: "PayloadSize", tag: "payloadSize"},
		{name: "PayloadSHA256", tag: "payloadSHA256"},
		{name: "SourceDraftID", tag: "sourceDraftID,omitempty"},
	} {
		structField, ok := envelopeType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	chunkField, ok := reflect.TypeFor[persistedCompetitionChunk]().FieldByName("Data")
	if !ok || chunkField.Tag.Get("firestore") != "data" {
		t.Fatalf("Firestore chunk data tag = %q, want %q", chunkField.Tag.Get("firestore"), "data")
	}
}

func TestFirestoreAdapterDraftStorageShape(t *testing.T) {
	principal := competios.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"}
	owner := competios.AuthenticatedDraftOwner(principal)
	draftID := competios.DraftID("draft-id")
	namespaceDigest := draftScopedCommandNamespaceDigest([]competios.DraftID{"draft-a"})
	if got, want := dalgo2firestore.PathFromKey(draftKey(draftID)), "ext/competios/drafts/"+hashedDraftStorageID("draft", string(draftID)); got != want {
		t.Fatalf("Firestore draft path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftSlotKey(owner, "chess-raiders")), "ext/competios/draftSlots/"+hashedDraftStorageID("slot", principal.Subject, string(principal.SpaceID), "chess-raiders"); got != want {
		t.Fatalf("Firestore primary-slot path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftStartReceiptKey(owner, "chess-raiders", "command")), "ext/competios/draftStartReceipts/"+hashedDraftStorageID("start-receipt", principal.Subject, string(principal.SpaceID), "chess-raiders", "command"); got != want {
		t.Fatalf("Firestore receipt path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftScopedCommandNamespaceKey(owner, "chess-raiders")), "ext/competios/draftScopedCommandNamespaces/"+hashedDraftStorageID("scoped-command-namespace", principal.Subject, string(principal.SpaceID), "chess-raiders"); got != want {
		t.Fatalf("Firestore scoped-command namespace path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftScopedCommandNamespacePageKey(owner, "chess-raiders", namespaceDigest, 3)), "ext/competios/draftScopedCommandNamespaces/"+hashedDraftStorageID("scoped-command-namespace", principal.Subject, string(principal.SpaceID), "chess-raiders")+"/legacyDraftPages/"+namespaceDigest+"-000003"; got != want {
		t.Fatalf("Firestore scoped-command namespace page path = %q, want %q", got, want)
	}
	legacyScope := testLegacyScopedCommand("storage-shape-command", "storage-shape-draft", "a")
	legacyCommands := map[string]draftScopedCommandLegacySummary{legacyScope.CommandID: {Scope: legacyScope}}
	buckets, bucketDigests, err := buildDraftScopedCommandLegacyBuckets(owner, "chess-raiders", namespaceDigest, legacyCommands)
	if err != nil || len(buckets) != 1 {
		t.Fatalf("build Firestore legacy command bucket = %+v, %v", buckets, err)
	}
	bucket := buckets[0]
	bucketPath := "ext/competios/draftScopedCommandNamespaces/" +
		hashedDraftStorageID("scoped-command-namespace", principal.Subject, string(principal.SpaceID), "chess-raiders") +
		"/legacyCommandBuckets/" +
		hashedDraftStorageID("legacy-command-bucket", namespaceDigest, fmt.Sprintf("%03d", bucket.Number), bucket.BucketDigest)
	if got := dalgo2firestore.PathFromKey(draftScopedCommandLegacyBucketKey(
		owner, "chess-raiders", namespaceDigest, bucket.Number, bucket.BucketDigest,
	)); got != bucketPath {
		t.Fatalf("Firestore legacy command bucket path = %q, want %q", got, bucketPath)
	}
	if got, want := dalgo2firestore.PathFromKey(draftScopedCommandLegacyPageKey(
		owner, "chess-raiders", namespaceDigest, bucket.Number, bucket.BucketDigest, 0,
	)), bucketPath+"/pages/000000"; got != want {
		t.Fatalf("Firestore legacy command page path = %q, want %q", got, want)
	}
	if !validDraftScopedCommandLegacyBucketDigests(bucketDigests, len(legacyCommands)) {
		t.Fatal("built Firestore legacy command bucket digest vector is invalid")
	}
	if got, want := dalgo2firestore.PathFromKey(draftOwnerPageKey(owner, 3)), "ext/competios/draftOwners/"+hashedDraftStorageID("owner", principal.Subject, string(principal.SpaceID))+"/pages/000003"; got != want {
		t.Fatalf("Firestore owner-page path = %q, want %q", got, want)
	}
	manifestType := reflect.TypeFor[persistedDraftRecord]()
	for _, field := range []struct{ name, tag string }{{"DraftID", "draftID"}, {"OwnerSubject", "ownerSubject"}, {"OwnerSpaceID", "ownerSpaceID"}, {"GameID", "gameID"}, {"OwnerPage", "ownerPage"}} {
		structField, ok := manifestType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore draft field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	indexType := reflect.TypeFor[persistedDraftOwnerIndex]()
	for _, field := range []struct{ name, tag string }{{"SchemaVersion", "schemaVersion"}, {"PageCount", "pageCount"}, {"DraftCount", "draftCount"}, {"Revision", "revision"}} {
		structField, ok := indexType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore owner-index field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	startReceiptType := reflect.TypeFor[persistedDraftStartReceipt]()
	for _, field := range []struct{ name, tag string }{
		{"Action", "action,omitempty"},
		{"Snapshot", "snapshot,omitempty"},
	} {
		structField, ok := startReceiptType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore start-receipt field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	namespaceType := reflect.TypeFor[persistedDraftScopedCommandNamespace]()
	for _, field := range []struct{ name, tag string }{
		{"SchemaVersion", "schemaVersion"},
		{"Subject", "subject"},
		{"SpaceID", "spaceID"},
		{"GameID", "gameID"},
		{"LegacyDigest", "legacyDigest"},
		{"LegacyDraftCount", "legacyDraftCount"},
		{"PageCount", "pageCount"},
		{"LegacyCommandCount", "legacyCommandCount"},
		{"LegacyCommandBucketDigests", "legacyCommandBucketDigests"},
		{"LegacyCommandIndexDigest", "legacyCommandIndexDigest"},
		{"OwnerRevision", "ownerRevision"},
		{"OwnerDraftCount", "ownerDraftCount"},
	} {
		structField, ok := namespaceType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore scoped-command namespace field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	legacyBucketType := reflect.TypeFor[persistedDraftScopedCommandLegacyBucket]()
	for _, field := range []struct{ name, tag string }{
		{"NamespaceDigest", "namespaceDigest"},
		{"BucketNumber", "bucketNumber"},
		{"EntryCount", "entryCount"},
		{"PageCount", "pageCount"},
		{"FirstHashes", "firstHashes"},
		{"PageDigests", "pageDigests"},
		{"BucketDigest", "bucketDigest"},
	} {
		structField, ok := legacyBucketType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore legacy command bucket field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	legacyPageType := reflect.TypeFor[persistedDraftScopedCommandLegacyPage]()
	for _, field := range []struct{ name, tag string }{
		{"NamespaceDigest", "namespaceDigest"},
		{"BucketNumber", "bucketNumber"},
		{"BucketDigest", "bucketDigest"},
		{"PageNumber", "pageNumber"},
		{"PageDigest", "pageDigest"},
		{"Entries", "entries"},
	} {
		structField, ok := legacyPageType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore legacy command page field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	namespacePageType := reflect.TypeFor[persistedDraftScopedCommandNamespacePage]()
	for _, field := range []struct{ name, tag string }{
		{"SchemaVersion", "schemaVersion"},
		{"Subject", "subject"},
		{"SpaceID", "spaceID"},
		{"GameID", "gameID"},
		{"NamespaceDigest", "namespaceDigest"},
		{"PageNumber", "pageNumber"},
		{"LegacyDraftIDs", "legacyDraftIDs"},
	} {
		structField, ok := namespacePageType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore scoped-command namespace page field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
}

// TestFirestoreEmulatorRepositoryConformance runs the identical repository
// contract against the actual DALgo Firestore adapter when CI provides a
// Firebase/Firestore emulator. The emulator uses FIRESTORE_EMULATOR_HOST, so
// this test needs neither Google credentials nor a real cloud project.
//
// Local and default CI runs intentionally skip it when no emulator is
// provisioned. The credential-free storage-shape test above remains a focused
// guard for the adapter's public key-path and envelope boundary, but cannot
// prove Firestore transaction retries or commits on its own.
func TestFirestoreEmulatorRepositoryConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	for _, violation := range competiostest.CheckRepository(func() competios.Repository {
		return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
	}) {
		t.Error(violation)
	}
	for _, violation := range competiostest.CheckIndividualEnrollmentApplication(
		func() competios.Repository {
			return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
		},
	) {
		t.Error(violation)
	}
	for _, violation := range competiostest.CheckManagedEnrollmentApplication(
		func() competios.Repository {
			return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
		},
	) {
		t.Error(violation)
	}
	for _, violation := range competiostest.CheckExecutionPolicyIsolation(
		func() competios.Repository {
			return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
		},
	) {
		t.Error(violation)
	}
	for _, violation := range competiostest.CheckMultiDraftRepository(func(hook func(string) error) competios.DraftRepository {
		return NewWithDraftFailureHook(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()), hook)
	}) {
		t.Error(violation)
	}
	for _, violation := range competiostest.CheckProvisionalDraftRepository(func(hook func(string) error) competios.DraftRepository {
		return NewWithDraftFailureHook(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()), hook)
	}) {
		t.Error(violation)
	}
	runPhysicalWriteRollbackConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	runSubmittedCompetitionSourceOwnerIntegrityConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	runMissingPrimarySlotConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	runClaimMovedDraftOwnerPageFailureConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	runScopedCommandNamespacePagingConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
}

func TestFirestoreEmulatorReferenceBootstrapConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	for _, violation := range seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
		return New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
	}) {
		t.Error(violation)
	}
	for _, violation := range seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
		return NewWithReferenceBootstrapClock(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()), clock)
	}) {
		t.Error(violation)
	}
	runReferenceBootstrapReferenceIntegrity(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	runReferenceBootstrapRollbackConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
	sharedClient := newClient()
	runReferenceBootstrapCrossRepositoryConcurrency(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", sharedClient)
	})
}

func TestFirestoreEmulatorSeriesCatalogueBootstrapConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	runFirestoreSeriesCatalogueBootstrapConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
}

// runFirestoreSeriesCatalogueBootstrapConformance keeps the durable catalogue
// bootstrap probe deliberately compact while exercising the actual Firestore
// transaction implementation. The broader corruption matrix remains covered
// by the storage-adapter suite; these cases prove its protected state is never
// partially committed, can only replay a complete closure, and converges under
// concurrent bootstrap workers.
func runFirestoreSeriesCatalogueBootstrapConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	newService := func(repository *Repository) *series.Service {
		t.Helper()
		return newSeriesCatalogueBootstrapTestService(t, NewSeriesRepository(repository), now)
	}
	assertAbsent := func(t *testing.T, db dal.DB, request series.EnsureSeriesCatalogueRequest) {
		t.Helper()
		for _, protected := range []struct {
			name   string
			record record.Record
		}{
			{name: "aggregate", record: newPersistedSeriesEntry(request.SpaceID).Record},
			{name: "aggregate chunk", record: newPersistedSeriesChunkEntry(request.SpaceID, 0).Record},
			{name: "slug", record: newPersistedSeriesSlugEntry(request.Spec.Slug).Record},
			{name: "catalogue page", record: newPersistedSeriesCataloguePageEntry(0).Record},
			{name: "catalogue manifest", record: newPersistedSeriesCatalogueManifestEntry().Record},
			{name: "bootstrap receipt", record: newPersistedSeriesCatalogueBootstrapReceiptEntry(request.SpaceID).Record},
		} {
			if err := db.Get(ctx, protected.record); !record.IsNotFound(err) {
				t.Fatalf("partial Series catalogue bootstrap %s = %v", protected.name, err)
			}
		}
	}

	t.Run("atomic rollback", func(t *testing.T) {
		db := newDB()
		request := dalSeriesCatalogueBootstrapRequest("firestore-atomic-root", now)
		failure := errors.New("injected Firestore Series catalogue bootstrap failure")
		failing := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(point string) error {
			if point == referenceBootstrapAfterSeriesReceiptWritePoint {
				return failure
			}
			return nil
		})
		if err := newService(failing).EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, failure) {
			t.Fatalf("late transactional failure = %v", err)
		}
		assertAbsent(t, db, request)

		clean := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
		if err := newService(clean).EnsureBootstrapCatalogue(ctx, request); err != nil {
			t.Fatalf("clean retry after rollback = %v", err)
		}
		stored, err := NewSeriesRepository(clean).Get(ctx, request.SpaceID)
		if err != nil || stored.Slug != request.Spec.Slug || stored.Name != request.Spec.Name {
			t.Fatalf("clean retry stored (%+v, %v)", stored, err)
		}
	})

	t.Run("exact and convergent replay reject broken closure", func(t *testing.T) {
		db := newDB()
		service := newService(NewWithReferenceBootstrapClock(db, func() time.Time { return now }))
		request := dalSeriesCatalogueBootstrapRequest("firestore-replay-root", now)
		if err := service.EnsureBootstrapCatalogue(ctx, request); err != nil {
			t.Fatal(err)
		}
		before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID)
		for _, replay := range []struct {
			name    string
			request series.EnsureSeriesCatalogueRequest
		}{
			{name: "exact", request: request},
			{name: "convergent new root", request: dalSeriesCatalogueBootstrapRequest("firestore-convergent-root", now)},
		} {
			t.Run(replay.name, func(t *testing.T) {
				if err := service.EnsureBootstrapCatalogue(ctx, replay.request); err != nil {
					t.Fatalf("replay = %v", err)
				}
				if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID); string(after) != string(before) {
					t.Fatalf("replay changed durable state\nbefore=%s\nafter=%s", before, after)
				}
			})
		}

		if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(txCtx, seriesSlugKey(request.Spec.Slug))
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
		corruptBefore := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID)
		brokenClosure := dalSeriesCatalogueBootstrapRequest("firestore-broken-closure-root", now)
		brokenClosure.Spec.Slug = "different-series"
		if err := service.EnsureBootstrapCatalogue(ctx, brokenClosure); !errors.Is(err, series.ErrInvalidSeries) {
			t.Fatalf("replay over broken slug closure = %v", err)
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID); string(after) != string(corruptBefore) {
			t.Fatalf("broken-closure replay changed durable state\nbefore=%s\nafter=%s", corruptBefore, after)
		}
	})

	t.Run("two repository workers converge", func(t *testing.T) {
		db := newDB()
		services := []*series.Service{
			newService(NewWithReferenceBootstrapClock(db, func() time.Time { return now })),
			newService(NewWithReferenceBootstrapClock(db, func() time.Time { return now })),
		}
		requests := []series.EnsureSeriesCatalogueRequest{
			dalSeriesCatalogueBootstrapRequest("firestore-contention-left", now),
			dalSeriesCatalogueBootstrapRequest("firestore-contention-right", now),
		}
		errs := make(chan error, len(services))
		var ready sync.WaitGroup
		ready.Add(len(services))
		start := make(chan struct{})
		for index, service := range services {
			go func() {
				ready.Done()
				<-start
				errs <- service.EnsureBootstrapCatalogue(ctx, requests[index])
			}()
		}
		ready.Wait()
		close(start)
		for range services {
			if err := <-errs; err != nil {
				t.Fatalf("concurrent catalogue bootstrap = %v", err)
			}
		}

		repository := NewSeriesRepository(NewWithReferenceBootstrapClock(db, func() time.Time { return now }))
		stored, err := repository.Get(ctx, requests[0].SpaceID)
		if err != nil || len(stored.Commands) != 1 {
			t.Fatalf("concurrent bootstrap stored (%+v, %v)", stored, err)
		}
		before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, requests[0].SpaceID)
		for index, service := range services {
			if err := service.EnsureBootstrapCatalogue(ctx, requests[index]); err != nil {
				t.Fatalf("concurrent winner/loser replay %d = %v", index, err)
			}
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, requests[0].SpaceID); string(after) != string(before) {
			t.Fatalf("concurrent replays changed durable state\nbefore=%s\nafter=%s", before, after)
		}
	})
}

func TestFirestoreEmulatorScopedCommandNamespaceBusinessMigration(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	runScopedCommandNamespaceBusinessMigrationConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
	})
}

func TestFirestoreEmulatorCrossRepositoryDraftAuthority(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not configured")
	}
	ctx := context.Background()
	projectID := fmt.Sprintf("competios-cross-%x", time.Now().UnixNano())
	newClient := func() *firestore.Client {
		client, err := firestore.NewClient(ctx, projectID)
		if err != nil {
			t.Fatalf("create Firestore emulator client for %q: %v", projectID, err)
		}
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Errorf("close Firestore emulator client for %q: %v", projectID, closeErr)
			}
		})
		return client
	}
	repositories := []*Repository{
		New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())),
		New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())),
	}
	principal := competios.DraftPrincipal{
		Subject: "cross-repository-owner",
		SpaceID: "cross-repository-space",
	}
	now := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	type result struct {
		outcome competios.StartOrResumeDraftOutcome
		err     error
	}
	results := make(chan result, len(repositories))
	var ready sync.WaitGroup
	ready.Add(len(repositories))
	start := make(chan struct{})
	for index, repository := range repositories {
		go func() {
			ready.Done()
			<-start
			outcome, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
				CommandID:      fmt.Sprintf("cross-repository-start-%d", index),
				Principal:      principal,
				GameID:         "chess-raiders",
				RulesetVersion: "v1",
				DraftID:        competios.DraftID(fmt.Sprintf("cross-repository-draft-%d", index)),
			}, now)
			results <- result{outcome: outcome, err: err}
		}()
	}
	ready.Wait()
	close(start)

	var committed competios.DraftID
	for range repositories {
		result := <-results
		if result.err != nil {
			t.Fatalf("cross-repository start: %v", result.err)
		}
		if committed == "" {
			committed = result.outcome.DraftID
		} else if result.outcome.DraftID != committed {
			t.Fatalf("cross-repository starts returned %q and %q", committed, result.outcome.DraftID)
		}
	}
	drafts, err := repositories[0].ListDrafts(ctx, principal, now)
	if err != nil || len(drafts) != 1 || drafts[0].ID != committed {
		t.Fatalf("cross-repository committed drafts = %+v, %v; want %q", drafts, err, committed)
	}
}

func newFirestoreEmulatorClientFactory(t *testing.T) func() *firestore.Client {
	t.Helper()
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not configured")
	}
	projectPrefix := os.Getenv("FIREBASE_PROJECT_ID")
	if projectPrefix == "" {
		projectPrefix = "competios"
	}
	runID := fmt.Sprintf("%x", time.Now().UnixNano())
	if len(projectPrefix) > 8 {
		projectPrefix = projectPrefix[:8]
	}
	var clientNumber atomic.Uint32
	return func() *firestore.Client {
		projectID := fmt.Sprintf("%s-%s-%02d", projectPrefix, runID, clientNumber.Add(1))
		client, err := firestore.NewClient(context.Background(), projectID)
		if err != nil {
			t.Fatalf("create Firestore emulator client for %q: %v", projectID, err)
		}
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Errorf("close Firestore emulator client for %q: %v", projectID, closeErr)
			}
		})
		return client
	}
}

func runScopedCommandNamespacePagingConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "namespace-page-owner", SpaceID: "namespace-page-space"}
	ids := make([]competios.DraftID, competios.DraftScopedCommandNamespacePageSize+1)
	for index := range ids {
		ids[index] = competios.DraftID(fmt.Sprintf("namespace-page-draft-%03d", index))
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(competios.AuthenticatedDraftOwner(principal), "chess-raiders", ids)
	if err != nil {
		t.Fatal(err)
	}
	newSnapshot := func() *draftScopedCommandNamespaceSnapshot {
		snapshot := &draftScopedCommandNamespaceSnapshot{
			Namespace:                  competios.CloneDraftScopedCommandNamespace(namespace),
			Digest:                     draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs),
			LegacyDraftCount:           len(namespace.LegacyDraftIDs),
			LegacyDraftPageCount:       draftScopedCommandNamespacePageCount(len(namespace.LegacyDraftIDs)),
			LegacyCommandBucketDigests: make([]string, draftScopedCommandLegacyBucketCount),
			HasOwnerIndex:              false,
			Active:                     false,
			LegacyCommands:             map[string]draftScopedCommandLegacySummary{},
		}
		snapshot.LegacyCommandIndexDigest = draftScopedCommandLegacyIndexDigest(
			competios.AuthenticatedDraftOwner(principal),
			namespace.GameID,
			snapshot.Digest,
			snapshot.LegacyCommandCount,
			snapshot.LegacyCommandBucketDigests,
		)
		return snapshot
	}

	t.Run("round-trip", func(t *testing.T) {
		db := newDB()
		repository := New(db)
		snapshot := newSnapshot()
		if err := repository.stageDraftScopedCommandNamespacePages(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			ctx = context.WithValue(ctx, draftScopedCommandNamespaceSnapshotContextKey{}, snapshot)
			return writeDraftScopedCommandNamespace(ctx, tx, &namespace, repository.failDraft)
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
		if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
			stored, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(stored, &namespace) {
				return fmt.Errorf("paged namespace = %+v, want %+v", stored, namespace)
			}
			return nil
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("second-page-failure-leaves-manifest-inactive", func(t *testing.T) {
		db := newDB()
		injected := errors.New("namespace second page failed")
		repository := NewWithDraftFailureHook(db, func(point string) error {
			if point == draftScopedCommandNamespacePageSetPoint(1) {
				return injected
			}
			return nil
		})
		snapshot := newSnapshot()
		err := repository.stageDraftScopedCommandNamespacePages(ctx, snapshot)
		if !errors.Is(err, injected) {
			t.Fatalf("paged namespace staging error = %v, want %v", err, injected)
		}
		if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
			stored, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
			if err != nil || stored != nil {
				return fmt.Errorf("failed paged namespace = %+v, %v; want absent", stored, err)
			}
			firstPage := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", snapshot.Digest, 0)
			if err := tx.Get(ctx, firstPage.Record); err != nil {
				return fmt.Errorf("first immutable staging page: %w", err)
			}
			secondPage := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", snapshot.Digest, 1)
			if err := tx.Get(ctx, secondPage.Record); err == nil || !record.IsNotFound(err) {
				return fmt.Errorf("second staging page error = %v, want not found", err)
			}
			return nil
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
	})
}

// runScopedCommandNamespaceBusinessMigrationConformance proves the actual
// pre-M2 owner migration path against Firestore. The fixtures are written with
// production persistence helpers but deliberately omit the M2 namespace and
// direct ledgers; every seal and activation below is performed by a public
// business command.
func runScopedCommandNamespaceBusinessMigrationConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()

	for _, legacyCount := range []int{
		1,
		competios.DraftScopedCommandNamespacePageSize + 1,
		competios.MaxSynchronousLegacyScopedCommandDrafts,
	} {
		t.Run(fmt.Sprintf("business-migration-%d-drafts", legacyCount), func(t *testing.T) {
			ctx := context.Background()
			db := newDB()
			repository := New(db)
			principal := competios.DraftPrincipal{
				Subject: fmt.Sprintf("firestore-migration-%d-owner", legacyCount),
				SpaceID: competios.SpaceID(fmt.Sprintf("firestore-migration-%d-space", legacyCount)),
			}
			now := time.Date(2026, time.July, 29, 16, 0, 0, 0, time.UTC)
			ids := seedUnsealedLegacyDraftOwner(t, ctx, db, principal, legacyCount, now)
			legacyCommandID := seedUnsealedLegacyDraftReceipt(t, ctx, db, principal, ids[0], now.Add(time.Minute))
			command := competios.DraftSubmitCommand{
				CommandID:                fmt.Sprintf("firestore-migration-%d-submit", legacyCount),
				Principal:                principal,
				Target:                   ids[0],
				ExpectedAggregateVersion: 2,
			}
			outcome, err := repository.SubmitDraft(ctx, command, now.Add(2*time.Minute))
			if err != nil || outcome.Replayed || outcome.Draft.State != competios.DraftStateSubmitted ||
				outcome.CompetitionID == "" {
				t.Fatalf("business migration submit = %+v, %v", outcome, err)
			}
			assertMigratedScopedCommandNamespace(t, ctx, db, principal, ids, command.CommandID, competios.DraftStateSubmitted)
			assertMigratedScopedCommandLegacyIndex(t, ctx, db, principal, legacyCommandID)
			if _, err := repository.Get(ctx, outcome.CompetitionID); err != nil {
				t.Fatalf("business migration competition %q: %v", outcome.CompetitionID, err)
			}
			resume := competios.StartOrResumeDraftCommand{
				CommandID:      fmt.Sprintf("firestore-migration-%d-post-active", legacyCount),
				Principal:      principal,
				GameID:         "chess-raiders",
				RulesetVersion: "v1",
				DraftID:        competios.DraftID(fmt.Sprintf("firestore-migration-%d-post-active", legacyCount)),
			}
			if postActive, err := repository.StartOrResumeDraft(ctx, resume, now.Add(3*time.Minute)); err != nil ||
				postActive.Replayed {
				t.Fatalf("post-activation command = %+v, %v", postActive, err)
			}
		})
	}

	t.Run("rejected-legacy-collision-leaves-only-orphan-pages", func(t *testing.T) {
		ctx := context.Background()
		db := newDB()
		repository := New(db)
		principal := competios.DraftPrincipal{Subject: "firestore-rejected-owner", SpaceID: "firestore-rejected-space"}
		now := time.Date(2026, time.July, 29, 17, 0, 0, 0, time.UTC)
		start := competios.StartOrResumeDraftCommand{
			CommandID:      "firestore-rejected-start",
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        "firestore-rejected-draft",
		}
		if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
			t.Fatal(err)
		}
		title := "legacy aggregate receipt"
		legacy := competios.DraftUpdateCommand{
			CommandID:                "firestore-rejected-collision",
			Principal:                principal,
			Target:                   start.DraftID,
			ExpectedAggregateVersion: 1,
			Patch:                    competios.DraftPatch{Title: &title},
		}
		if _, err := repository.UpdateDraft(ctx, legacy, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		before, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.Delete(ctx, draftScopedCommandNamespaceKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders")); err != nil {
				return err
			}
			for _, commandID := range []string{start.CommandID, legacy.CommandID} {
				if err := tx.Delete(ctx, draftScopedCommandKey(competios.AuthenticatedDraftOwner(principal), "chess-raiders", commandID)); err != nil {
					return err
				}
			}
			return nil
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}

		rejected := competios.CreateAdditionalDraftCommand{
			CommandID:      legacy.CommandID,
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        "firestore-rejected-additional",
		}
		if _, err := repository.CreateAdditionalDraft(ctx, rejected, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
			t.Fatalf("legacy collision = %v, want ErrCommandConflict", err)
		}
		after, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Minute))
		if err != nil || !reflect.DeepEqual(after, before) {
			t.Fatalf("rejected migration changed aggregate: before=%+v after=%+v err=%v", before, after, err)
		}
		digest := draftScopedCommandNamespaceDigest([]competios.DraftID{start.DraftID})
		if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
			manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
			if err != nil || manifest != nil {
				return fmt.Errorf("rejected migration manifest = %+v, %v; want absent", manifest, err)
			}
			direct, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", rejected.CommandID)
			if err != nil || direct != nil {
				return fmt.Errorf("rejected migration ledger = %+v, %v; want absent", direct, err)
			}
			orphan := newPersistedDraftScopedCommandNamespacePageEntry(competios.AuthenticatedDraftOwner(principal), "chess-raiders", digest, 0)
			if err := tx.Get(ctx, orphan.Record); err != nil {
				return fmt.Errorf("unreachable immutable staging page: %w", err)
			}
			if orphan.Data.NamespaceDigest != digest ||
				!reflect.DeepEqual(orphan.Data.LegacyDraftIDs, []competios.DraftID{start.DraftID}) {
				return fmt.Errorf("orphan staging page = %+v", *orphan.Data)
			}
			return nil
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("concurrent-identical-submit-activates-once", func(t *testing.T) {
		ctx := context.Background()
		db := newDB()
		repository := New(db)
		principal := competios.DraftPrincipal{Subject: "firestore-concurrent-owner", SpaceID: "firestore-concurrent-space"}
		now := time.Date(2026, time.July, 29, 18, 0, 0, 0, time.UTC)
		ids := seedUnsealedLegacyDraftOwner(t, ctx, db, principal, 1, now)
		command := competios.DraftSubmitCommand{
			CommandID:                "firestore-concurrent-submit",
			Principal:                principal,
			Target:                   ids[0],
			ExpectedAggregateVersion: 1,
		}
		outcomes := make([]competios.DraftSubmissionOutcome, 2)
		errs := make([]error, 2)
		var wait sync.WaitGroup
		wait.Add(len(outcomes))
		for index := range outcomes {
			go func() {
				defer wait.Done()
				outcomes[index], errs[index] = repository.SubmitDraft(ctx, command, now.Add(time.Minute))
			}()
		}
		wait.Wait()
		for index, err := range errs {
			if err != nil {
				t.Fatalf("concurrent submit %d = %+v, %v", index, outcomes[index], err)
			}
		}
		if outcomes[0].CompetitionID == "" || outcomes[0].CompetitionID != outcomes[1].CompetitionID ||
			outcomes[0].Replayed == outcomes[1].Replayed {
			t.Fatalf("concurrent activation outcomes = %+v, %+v; want one commit and one replay", outcomes[0], outcomes[1])
		}
		assertMigratedScopedCommandNamespace(t, ctx, db, principal, ids, command.CommandID, competios.DraftStateSubmitted)
	})
}

func seedUnsealedLegacyDraftOwner(
	t *testing.T,
	ctx context.Context,
	db dal.DB,
	principal competios.DraftPrincipal,
	count int,
	createdAt time.Time,
) []competios.DraftID {
	t.Helper()
	if count < 1 {
		t.Fatalf("legacy draft count = %d, want positive", count)
	}
	ids := make([]competios.DraftID, count)
	for pageNumber := 0; pageNumber < ownerPageCount(int64(count)); pageNumber++ {
		start := pageNumber * maxDraftsPerOwnerPage
		end := start + maxDraftsPerOwnerPage
		if end > count {
			end = count
		}
		pageIDs := make([]competios.DraftID, 0, end-start)
		drafts := make([]*competios.Draft, 0, end-start)
		for index := start; index < end; index++ {
			id := competios.DraftID(fmt.Sprintf("firestore-legacy-draft-%06d", index))
			draft, err := competios.NewChessRaidersDraft(competios.NewDraftInput{
				ID:             id,
				OwnerSubject:   principal.Subject,
				OwnerSpaceID:   principal.SpaceID,
				GameID:         "chess-raiders",
				RulesetVersion: "v1",
				CreatedAt:      createdAt,
			})
			if err != nil {
				t.Fatal(err)
			}
			ids[index] = id
			pageIDs = append(pageIDs, id)
			drafts = append(drafts, draft)
		}
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			for _, draft := range drafts {
				if err := writeDraft(ctx, tx, draft, persistedDraftRecord{OwnerPage: pageNumber}, false, func(string) error { return nil }); err != nil {
					return err
				}
			}
			return writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), pageNumber, pageIDs, persistedDraftOwnerPage{}, false, func(string) error { return nil })
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatalf("seed legacy owner page %d: %v", pageNumber, err)
		}
	}
	index := persistedDraftOwnerIndex{
		SchemaVersion: draftOwnerSchemaVersion,
		Subject:       principal.Subject,
		SpaceID:       principal.SpaceID,
		PageCount:     ownerPageCount(int64(count)),
		DraftCount:    int64(count),
		Revision:      int64(count),
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal), index, func(string) error { return nil })
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatalf("seed legacy owner index: %v", err)
	}
	return ids
}

func seedUnsealedLegacyDraftReceipt(
	t *testing.T,
	ctx context.Context,
	db dal.DB,
	principal competios.DraftPrincipal,
	draftID competios.DraftID,
	now time.Time,
) string {
	t.Helper()
	commandID := "firestore-legacy-indexed-update"
	title := "legacy indexed title"
	command := competios.DraftUpdateCommand{
		CommandID:                commandID,
		Principal:                principal,
		Target:                   draftID,
		ExpectedAggregateVersion: 1,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		draft, persisted, err := loadDraft(ctx, tx, draftID)
		if err != nil {
			return err
		}
		if _, err := competios.UpdateDraft(draft, command, now); err != nil {
			return err
		}
		return writeDraft(ctx, tx, draft, persisted, true, func(string) error { return nil })
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatalf("seed legacy aggregate receipt: %v", err)
	}
	return commandID
}

func assertMigratedScopedCommandLegacyIndex(
	t *testing.T,
	ctx context.Context,
	db dal.DB,
	principal competios.DraftPrincipal,
	commandID string,
) {
	t.Helper()
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if manifest == nil || manifest.LegacyCommandCount != 1 ||
			!validDraftScopedCommandLegacyBucketDigests(
				manifest.LegacyCommandBucketDigests,
				manifest.LegacyCommandCount,
			) {
			return fmt.Errorf("migration command index manifest = %+v; want one indexed command", manifest)
		}
		summary, err := loadDraftScopedCommandLegacySummary(ctx, tx, competios.AuthenticatedDraftOwner(principal), manifest, commandID)
		if err != nil {
			return err
		}
		if summary == nil || summary.Conflicting || summary.Scope.CommandID != commandID {
			return fmt.Errorf("migration command index summary = %+v", summary)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}

func assertMigratedScopedCommandNamespace(
	t *testing.T,
	ctx context.Context,
	db dal.DB,
	principal competios.DraftPrincipal,
	ids []competios.DraftID,
	commandID string,
	wantState competios.DraftState,
) {
	t.Helper()
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if manifest == nil || manifest.LegacyDraftCount != len(ids) ||
			manifest.PageCount != draftScopedCommandNamespacePageCount(len(ids)) {
			return fmt.Errorf("migration manifest = %+v; want count=%d pages=%d", manifest, len(ids), draftScopedCommandNamespacePageCount(len(ids)))
		}
		namespace, err := loadDraftScopedCommandNamespace(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders")
		if err != nil {
			return err
		}
		if namespace == nil || !reflect.DeepEqual(namespace.LegacyDraftIDs, ids) {
			return fmt.Errorf("migration namespace = %+v; want IDs=%v", namespace, ids)
		}
		direct, err := loadDraftScopedCommand(ctx, tx, competios.AuthenticatedDraftOwner(principal), "chess-raiders", commandID)
		if err != nil || direct == nil {
			return fmt.Errorf("migration direct ledger = %+v, %v", direct, err)
		}
		draft, _, err := loadDraft(ctx, tx, ids[0])
		if err != nil {
			return err
		}
		if draft.State != wantState {
			return fmt.Errorf("migration target state = %q, want %q", draft.State, wantState)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
}
