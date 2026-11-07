package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestReferenceBootstrapDALRepositoryConformance(t *testing.T) {
	for _, violation := range seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger {
		return New(dalgo2memory.New(dalgo2memory.FirestoreProfile()))
	}) {
		t.Error(violation)
	}
	for _, violation := range seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
		return NewWithReferenceBootstrapClock(dalgo2memory.New(dalgo2memory.FirestoreProfile()), clock)
	}) {
		t.Error(violation)
	}
}

func TestReferenceBootstrapFirestoreStorageShape(t *testing.T) {
	paths := map[string]string{
		dalgo2firestore.PathFromKey(referenceBootstrapClaimKey("command/with/unsafe/path")): "ext/competios/referenceBootstrapClaims/claim-",
		dalgo2firestore.PathFromKey(seriesEditionKey("space", "edition")):                   "ext/competios/seriesEditions/edition-",
		dalgo2firestore.PathFromKey(seriesEditionTargetKey("competition")):                  "ext/competios/seriesEditionTargets/edition-target-",
		dalgo2firestore.PathFromKey(competitionCreationReceiptKey("competition")):           "ext/competios/competitionCreationReceipts/competition-creation-",
		dalgo2firestore.PathFromKey(seriesCatalogueBootstrapReceiptKey("space")):            "ext/competios/seriesCatalogueBootstrapReceipts/series-catalogue-bootstrap-",
	}
	for path, prefix := range paths {
		if !strings.HasPrefix(path, prefix) || len(path) != len(prefix)+sha256HexLength {
			t.Errorf("Firestore reference path = %q, want prefix %q plus SHA-256", path, prefix)
		}
	}
	slugPath := dalgo2firestore.PathFromKey(seriesEditionSlugKey("space", "season"))
	slugPrefix := "ext/competios/seriesEditionSlugSpaces/edition-slug-space-"
	slugMiddle := "/seriesEditionSlugs/edition-slug-"
	if !strings.HasPrefix(slugPath, slugPrefix) ||
		len(slugPath) != len(slugPrefix)+sha256HexLength+len(slugMiddle)+sha256HexLength ||
		slugPath[len(slugPrefix)+sha256HexLength:len(slugPrefix)+sha256HexLength+len(slugMiddle)] != slugMiddle {
		t.Fatalf("Firestore Series-scoped Edition slug path = %q", slugPath)
	}
}

func TestEnsureSeriesCatalogueBootstrapClosesPersistentGenesisAndRejectsCorruptReplay(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	newService := func(db dal.DB) *series.Service {
		t.Helper()
		service, err := series.NewService(
			NewSeriesRepository(NewWithReferenceBootstrapClock(db, func() time.Time { return now })),
			&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
			&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
			&seriestest.Associations{Official: map[series.SpaceID]bool{}},
			&seriestest.Editions{Capacity: 4},
			func() time.Time { return now },
		)
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	seed := func(db dal.DB) (*series.Service, series.EnsureSeriesCatalogueRequest) {
		t.Helper()
		service, request := newService(db), dalSeriesCatalogueBootstrapRequest("root-a", now)
		if err := service.EnsureBootstrapCatalogue(ctx, request); err != nil {
			t.Fatal(err)
		}
		return service, request
	}

	t.Run("exact replay and a convergent new root", func(t *testing.T) {
		db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
		service, request := seed(db)
		before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space")
		if err := service.EnsureBootstrapCatalogue(ctx, request); err != nil {
			t.Fatalf("exact replay = %v", err)
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space"); string(after) != string(before) {
			t.Fatalf("exact replay changed durable state\nbefore=%s\nafter=%s", before, after)
		}
		otherRoot := dalSeriesCatalogueBootstrapRequest("root-b", now)
		if err := service.EnsureBootstrapCatalogue(ctx, otherRoot); err != nil {
			t.Fatalf("convergent root = %v", err)
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space"); string(after) != string(before) {
			t.Fatalf("convergent root changed durable state\nbefore=%s\nafter=%s", before, after)
		}
		conflictingReceipt := request
		conflictingReceipt.AuthorityReservation.EvidenceID = "changed-evidence"
		if err := service.EnsureBootstrapCatalogue(ctx, conflictingReceipt); !errors.Is(err, series.ErrCommandConflict) {
			t.Fatalf("same stage receipt conflict = %v", err)
		}
		conflictingPayload := dalSeriesCatalogueBootstrapRequest("root-c", now)
		conflictingPayload.Spec.Name = "Conflicting catalogue"
		if err := service.EnsureBootstrapCatalogue(ctx, conflictingPayload); !errors.Is(err, series.ErrCommandConflict) {
			t.Fatalf("catalogue payload conflict = %v", err)
		}
		conflictingSlug := dalSeriesCatalogueBootstrapRequest("root-d", now)
		conflictingSlug.Spec.Slug = "different-series"
		if err := service.EnsureBootstrapCatalogue(ctx, conflictingSlug); !errors.Is(err, series.ErrCommandConflict) {
			t.Fatalf("catalogue slug conflict = %v", err)
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space"); string(after) != string(before) {
			t.Fatalf("conflicting replay repaired or changed durable state\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("different submitted slug cannot bypass stored slug corruption", func(t *testing.T) {
		db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
		service, _ := seed(db)
		if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(txCtx, seriesSlugKey("series"))
		}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
			t.Fatal(err)
		}
		before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space")
		request := dalSeriesCatalogueBootstrapRequest("different-slug-root", now)
		request.Spec.Slug = "different-series"
		if err := service.EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, series.ErrInvalidSeries) {
			t.Fatalf("different-slug replay over corrupt stored closure = %v", err)
		}
		if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space"); string(after) != string(before) {
			t.Fatalf("different-slug corrupt replay changed state\nbefore=%s\nafter=%s", before, after)
		}
	})

	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction) error
	}{
		{name: "missing receipt", corrupt: func(_ context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(ctx, seriesCatalogueBootstrapReceiptKey("space"))
		}},
		{name: "forged receipt", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			receipt := newPersistedSeriesCatalogueBootstrapReceiptEntry("space")
			if err := tx.Get(txCtx, receipt.Record); err != nil {
				return err
			}
			receipt.Data.SpaceID = "other-space"
			return tx.Set(txCtx, receipt.Record)
		}},
		{name: "missing slug index", corrupt: func(_ context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(ctx, seriesSlugKey("series"))
		}},
		{name: "forged catalogue entry", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			page := newPersistedSeriesCataloguePageEntry(0)
			if err := tx.Get(txCtx, page.Record); err != nil {
				return err
			}
			page.Data.Entries[0].Name = "Forged catalogue"
			return tx.Set(txCtx, page.Record)
		}},
		{name: "ordinal outside manifest", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			aggregate := newPersistedSeriesEntry("space")
			if err := tx.Get(txCtx, aggregate.Record); err != nil {
				return err
			}
			aggregate.Data.CatalogueOrdinal = 99
			return tx.Set(txCtx, aggregate.Record)
		}},
		{name: "detached aggregate genesis receipt", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			loaded, previous, err := loadSeries(txCtx, tx, "space")
			if err != nil {
				return err
			}
			commandID := series.CommandID(series.BootstrapStageCommandID("root-a", series.BootstrapStageSeries))
			genesis := loaded.Commands[commandID]
			delete(loaded.Commands, commandID)
			loaded.Commands["forged-genesis-command"] = genesis
			persisted, chunks, err := encodeSeries(loaded)
			if err != nil || persisted.ChunkCount != previous.ChunkCount {
				return errors.New("corrupt genesis fixture changed series chunks")
			}
			persisted.CatalogueOrdinal = previous.CatalogueOrdinal
			aggregate := newPersistedSeriesEntry("space")
			*aggregate.Data = persisted
			if err := tx.Set(txCtx, aggregate.Record); err != nil {
				return err
			}
			for index, data := range chunks {
				chunk := newPersistedSeriesChunkEntry("space", index)
				chunk.Data.Data = data
				if err := tx.Set(txCtx, chunk.Record); err != nil {
					return err
				}
			}
			return nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
			service, request := seed(db)
			if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(txCtx, tx)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space")
			if err := service.EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("corrupt replay = %v", err)
			}
			if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, "space"); string(after) != string(before) {
				t.Fatalf("corrupt replay mutated durable state\nbefore=%s\nafter=%s", before, after)
			}
		})
	}
}

func TestSeriesCreateAndBootstrapRejectMultiMiBDisplayNameInMemoryAndDAL(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	oversizedName := strings.Repeat("x", 4*1024*1024)
	for _, test := range []struct {
		name       string
		repository func() series.Repository
	}{
		{name: "memory", repository: func() series.Repository { return seriesmemory.NewRepositoryWithClock(func() time.Time { return now }) }},
		{name: "dal", repository: func() series.Repository {
			return NewSeriesRepository(NewWithReferenceBootstrapClock(dalgo2memory.New(dalgo2memory.FirestoreProfile()), func() time.Time { return now }))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := test.repository()
			direct := persistenceSeriesFixture("direct-space", "direct-series")
			direct.Name = oversizedName
			if err := repository.Create(ctx, direct); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("direct repository create with multi-MiB name = %v", err)
			}

			service := newSeriesCatalogueBootstrapTestService(t, repository, now)
			command := seriestest.CreateCommand("space")
			command.Name = oversizedName
			if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, command); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("service create with multi-MiB name = %v", err)
			}
			request := dalSeriesCatalogueBootstrapRequest("oversized-name", now)
			request.Spec.Name = oversizedName
			if err := service.EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("bootstrap with multi-MiB name = %v", err)
			}
			for _, id := range []series.SpaceID{"direct-space", "space"} {
				if _, err := repository.Get(ctx, id); !errors.Is(err, series.ErrSeriesNotFound) {
					t.Fatalf("rejected %q aggregate persisted: %v", id, err)
				}
			}
		})
	}
}

func TestSeriesCatalogueBootstrapEveryPhysicalWriteRollsBackAndCleanRetrySucceeds(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	for _, point := range []string{
		referenceBootstrapAfterSeriesAggregateWritePoint,
		referenceBootstrapAfterSeriesChunkWritePoint(0),
		referenceBootstrapAfterSeriesSlugWritePoint,
		referenceBootstrapAfterSeriesPageWritePoint,
		referenceBootstrapAfterSeriesManifestWritePoint,
		referenceBootstrapAfterSeriesReceiptWritePoint,
	} {
		t.Run(point, func(t *testing.T) {
			db := rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
			failure := errors.New("injected Series bootstrap write failure")
			failing := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(current string) error {
				if current == point {
					return failure
				}
				return nil
			})
			service := newSeriesCatalogueBootstrapTestService(t, NewSeriesRepository(failing), now)
			request := dalSeriesCatalogueBootstrapRequest("rollback-root", now)
			before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID)
			if err := service.EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, failure) {
				t.Fatalf("failure at %q = %v", point, err)
			}
			if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID); string(after) != string(before) {
				t.Fatalf("failure at %q left partial state\nbefore=%s\nafter=%s", point, before, after)
			}

			clean := NewSeriesRepository(NewWithReferenceBootstrapClock(db, func() time.Time { return now }))
			cleanService := newSeriesCatalogueBootstrapTestService(t, clean, now)
			if err := cleanService.EnsureBootstrapCatalogue(ctx, request); err != nil {
				t.Fatalf("clean retry after %q = %v", point, err)
			}
			stored, err := clean.Get(ctx, request.SpaceID)
			if err != nil || stored.Slug != request.Spec.Slug || stored.Name != request.Spec.Name {
				t.Fatalf("clean retry after %q stored (%+v, %v)", point, stored, err)
			}
		})
	}
}

func TestSeriesCatalogueBootstrapRejectsMissingOrInvalidFinalCataloguePageWithoutWrites(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.ReadwriteTransaction) error
	}{
		{name: "missing", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(txCtx, seriesCataloguePageKey(0))
		}},
		{name: "invalid", corrupt: func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			page := newPersistedSeriesCataloguePageEntry(0)
			if err := tx.Get(txCtx, page.Record); err != nil {
				return err
			}
			page.Data.Entries = nil
			return tx.Set(txCtx, page.Record)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
			repository := NewSeriesRepository(NewWithReferenceBootstrapClock(db, func() time.Time { return now }))
			if err := repository.Create(ctx, persistenceSeriesFixture("existing-space", "existing-series")); err != nil {
				t.Fatal(err)
			}
			if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				return test.corrupt(txCtx, tx)
			}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
				t.Fatal(err)
			}
			request := dalSeriesCatalogueBootstrapRequest("corrupt-final-page", now)
			before := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID)
			service := newSeriesCatalogueBootstrapTestService(t, repository, now)
			if err := service.EnsureBootstrapCatalogue(ctx, request); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("bootstrap over %s final page = %v", test.name, err)
			}
			if after := seriesCatalogueBootstrapPhysicalState(t, ctx, db, request.SpaceID); string(after) != string(before) {
				t.Fatalf("bootstrap over %s final page mutated state\nbefore=%s\nafter=%s", test.name, before, after)
			}
			if _, err := repository.Get(ctx, request.SpaceID); !errors.Is(err, series.ErrSeriesNotFound) {
				t.Fatalf("bootstrap over %s final page persisted aggregate: %v", test.name, err)
			}
		})
	}
}

func newSeriesCatalogueBootstrapTestService(t *testing.T, repository series.Repository, now time.Time) *series.Service {
	t.Helper()
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 4},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func dalSeriesCatalogueBootstrapRequest(root string, now time.Time) series.EnsureSeriesCatalogueRequest {
	provenance := series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, series.BootstrapStageSeries), ActorID: "organiser", Stage: series.BootstrapStageSeries}
	return series.EnsureSeriesCatalogueRequest{
		SpaceID: "space", Spec: series.SeriesCatalogueSpec{Slug: "series", Name: "Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 4}, Provenance: provenance,
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "spaces", ReservationID: "reservation-" + root, RootCommandID: root, StageCommandID: provenance.StageCommandID,
			ActorID: "organiser", SpaceID: "space", Stage: series.BootstrapStageSeries, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
	}
}

func seriesCatalogueBootstrapPhysicalState(t *testing.T, ctx context.Context, db dal.DB, spaceID series.SpaceID) []byte {
	t.Helper()
	var state [][]byte
	if err := db.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		aggregate := newPersistedSeriesEntry(spaceID)
		slug := newPersistedSeriesSlugEntry("series")
		manifest := newPersistedSeriesCatalogueManifestEntry()
		page := newPersistedSeriesCataloguePageEntry(0)
		receipt := newPersistedSeriesCatalogueBootstrapReceiptEntry(spaceID)
		for _, entry := range []struct {
			record record.Record
			data   any
		}{{aggregate.Record, aggregate.Data}, {slug.Record, slug.Data}, {manifest.Record, manifest.Data}, {page.Record, page.Data}, {receipt.Record, receipt.Data}} {
			if err := tx.Get(txCtx, entry.record); err != nil {
				if record.IsNotFound(err) {
					state = append(state, []byte("not-found"))
					continue
				}
				return err
			}
			encoded, err := json.Marshal(entry.data)
			if err != nil {
				return err
			}
			state = append(state, encoded)
		}
		if aggregate.Data.ChunkCount < 1 {
			return nil
		}
		for index := 0; index < aggregate.Data.ChunkCount; index++ {
			chunk := newPersistedSeriesChunkEntry(spaceID, index)
			if err := tx.Get(txCtx, chunk.Record); err != nil {
				if record.IsNotFound(err) {
					state = append(state, []byte("not-found"))
					continue
				}
				return err
			}
			encoded, err := json.Marshal(chunk.Data)
			if err != nil {
				return err
			}
			state = append(state, encoded)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// Public slug discovery must treat the physical key as part of the identity.
// A payload copy at another valid slug key must not become a second public
// summary or be silently ignored by the singular lookup.
func TestPublicEditionSlugRejectsCrossKeyDuplicateSummary(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	repository := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("root", "edition", "season", now)
	if err = service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err = db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		canonical := newSeriesEditionSlugEntry(request.SpaceID, request.Spec.Slug)
		if getErr := tx.Get(txCtx, canonical.Record); getErr != nil {
			return getErr
		}
		duplicateKey := seriesEditionSlugKey(request.SpaceID, "other-season")
		duplicate := record.NewRecordWithData(duplicateKey, canonical.Data)
		return tx.Insert(txCtx, duplicate)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetEditionBySlug(ctx, request.SpaceID, request.Spec.Slug); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("cross-key duplicate escaped singular public lookup: %v", err)
	}
	if _, err = repository.ListEditionSummaries(ctx, request.SpaceID, "", 10); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("cross-key duplicate escaped public list: %v", err)
	}
}

func TestReferenceBootstrapReferenceIntegrity(t *testing.T) {
	runReferenceBootstrapReferenceIntegrity(t, func() dal.DB { return dalgo2memory.New(dalgo2memory.FirestoreProfile()) })
}

func TestEnsureEditionTargetCompetitionRejectsCorruptLoadedGenesisWithoutWrites(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	repository := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("root", "edition", "season", now)
	if err = service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	binding, competition, receipt := dalEditionTargetCreation(t, "target-root", "competition", now)
	if _, _, err = repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, binding, competition, receipt); err != nil {
		t.Fatal(err)
	}
	// Keep the aggregate structurally valid and immutably equal to the replay
	// candidate, but detach its genesis command from the protected receipt.
	// This is exactly the corruption SameImmutableCompetition cannot detect.
	if err = db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		loaded, _, loadErr := loadCompetition(txCtx, tx, competition.ID)
		if loadErr != nil {
			return loadErr
		}
		processed := loaded.ProcessedCommands[receipt.Request.CommandID]
		delete(loaded.ProcessedCommands, receipt.Request.CommandID)
		loaded.ProcessedCommands["corrupt-create-command"] = processed
		if validateErr := loaded.Validate(); validateErr != nil {
			return validateErr
		}
		persisted, chunks, encodeErr := encodeCompetition(loaded)
		if encodeErr != nil {
			return encodeErr
		}

		// Collect: read the manifest and every chunk record before any write,
		// or dalgo2memory (and real Firestore) reject the transaction with
		// "read after write in transaction".
		manifest := newPersistedCompetitionEntry(competition.ID)
		if getErr := tx.Get(txCtx, manifest.Record); getErr != nil {
			return getErr
		}
		if persisted.ChunkCount != manifest.Data.ChunkCount {
			return errors.New("corrupt genesis fixture changed chunk count")
		}
		chunkEntries := make([]persistedCompetitionChunkEntry, len(chunks))
		for index := range chunks {
			chunkEntries[index] = newPersistedCompetitionChunkEntry(competition.ID, index)
			if getErr := tx.Get(txCtx, chunkEntries[index].Record); getErr != nil {
				return getErr
			}
		}

		// Apply: every write happens after every read above.
		*manifest.Data = persisted
		if setErr := tx.Set(txCtx, manifest.Record); setErr != nil {
			return setErr
		}
		for index, data := range chunks {
			chunkEntries[index].Data.Data = data
			if setErr := tx.Set(txCtx, chunkEntries[index].Record); setErr != nil {
				return setErr
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	before, err := referenceBootstrapCompetitionPhysicalState(ctx, db, request.SpaceID, request.Spec.ID, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, binding, competition, receipt); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("corrupt genesis replay = %v, want ErrInvalidSeries", err)
	}
	after, err := referenceBootstrapCompetitionPhysicalState(ctx, db, request.SpaceID, request.Spec.ID, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("corrupt genesis replay changed durable state, mirror, or bytes\nbefore=%s\nafter=%s", before, after)
	}
}

func referenceBootstrapCompetitionPhysicalState(ctx context.Context, db dal.DB, spaceID series.SpaceID, editionID series.EditionID, competitionID competios.CompetitionID) ([]byte, error) {
	var state [][]byte
	err := db.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		edition := newSeriesEditionEntry(spaceID, editionID)
		if err := tx.Get(txCtx, edition.Record); err != nil {
			return err
		}
		slug := newSeriesEditionSlugEntry(spaceID, edition.Data.Edition.Slug)
		target := newSeriesEditionTargetEntry(competitionID)
		receipt := newCompetitionCreationReceiptEntry(competitionID)
		manifest := newPersistedCompetitionEntry(competitionID)
		entries := []any{edition.Data, slug.Data, target.Data, receipt.Data, manifest.Data}
		for _, entry := range entries[1:] {
			switch entry.(type) {
			case *persistedSeriesEditionSlug:
				if err := tx.Get(txCtx, slug.Record); err != nil {
					return err
				}
			case *persistedSeriesEditionTarget:
				if err := tx.Get(txCtx, target.Record); err != nil {
					return err
				}
			case *persistedCompetitionCreationReceipt:
				if err := tx.Get(txCtx, receipt.Record); err != nil {
					return err
				}
			case *persistedCompetitionRecord:
				if err := tx.Get(txCtx, manifest.Record); err != nil {
					return err
				}
			}
		}
		for _, entry := range entries {
			encoded, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			state = append(state, encoded)
		}
		for index := 0; index < manifest.Data.ChunkCount; index++ {
			chunk := newPersistedCompetitionChunkEntry(competitionID, index)
			if err := tx.Get(txCtx, chunk.Record); err != nil {
				return err
			}
			encoded, err := json.Marshal(chunk.Data)
			if err != nil {
				return err
			}
			state = append(state, encoded)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return json.Marshal(state)
}

func TestReferenceBootstrapCrossRepositoryConcurrency(t *testing.T) {
	runReferenceBootstrapCrossRepositoryConcurrency(t, func() dal.DB { return dalgo2memory.New(dalgo2memory.FirestoreProfile()) })
}

func runReferenceBootstrapReferenceIntegrity(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	for _, test := range []struct {
		name    string
		corrupt func(context.Context, dal.DB, series.Edition, competios.CompetitionID) error
	}{
		{name: "missing forward edge", corrupt: func(ctx context.Context, db dal.DB, edition series.Edition, _ competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newSeriesEditionEntry(edition.SpaceID, edition.ID)
				if err := tx.Get(txCtx, entry.Record); err != nil {
					return err
				}
				entry.Data.Edition.Target = nil
				return tx.Set(txCtx, entry.Record)
			})
		}},
		{name: "wrong inverse edge", corrupt: func(ctx context.Context, db dal.DB, _ series.Edition, competitionID competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newSeriesEditionTargetEntry(competitionID)
				if err := tx.Get(txCtx, entry.Record); err != nil {
					return err
				}
				entry.Data.Reference.EditionID = "other-edition"
				return tx.Set(txCtx, entry.Record)
			})
		}},
		{name: "missing Competition", corrupt: func(ctx context.Context, db dal.DB, _ series.Edition, competitionID competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(txCtx, competitionKey(competitionID))
			})
		}},
		{name: "missing creation receipt", corrupt: func(ctx context.Context, db dal.DB, _ series.Edition, competitionID competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(txCtx, competitionCreationReceiptKey(competitionID))
			})
		}},
		{name: "missing public slug edge", corrupt: func(ctx context.Context, db dal.DB, edition series.Edition, _ competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(txCtx, seriesEditionSlugKey(edition.SpaceID, edition.Slug))
			})
		}},
		{name: "wrong public Competition reference", corrupt: func(ctx context.Context, db dal.DB, edition series.Edition, _ competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newSeriesEditionSlugEntry(edition.SpaceID, edition.Slug)
				if err := tx.Get(txCtx, entry.Record); err != nil {
					return err
				}
				entry.Data.TargetCompetitionID = "other-competition"
				return tx.Set(txCtx, entry.Record)
			})
		}},
		{name: "receipt delegation differs from Edition audit", corrupt: func(ctx context.Context, db dal.DB, _ series.Edition, competitionID competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newCompetitionCreationReceiptEntry(competitionID)
				if err := tx.Get(txCtx, entry.Record); err != nil {
					return err
				}
				entry.Data.Receipt.Delegation.EvidenceID = "different-evidence"
				return tx.Set(txCtx, entry.Record)
			})
		}},
		{name: "receipt owner differs from loaded Competition", corrupt: func(ctx context.Context, db dal.DB, _ series.Edition, competitionID competios.CompetitionID) error {
			return db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newCompetitionCreationReceiptEntry(competitionID)
				if err := tx.Get(txCtx, entry.Record); err != nil {
					return err
				}
				entry.Data.Receipt.Request.OwnerSpaceID = "other-space"
				entry.Data.Receipt.Authority.ScopeID = "other-space"
				entry.Data.Receipt.Delegation.SpaceID = "other-space"
				return tx.Set(txCtx, entry.Record)
			})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
			db := newDB()
			repository := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
			service, _ := series.NewEditionService(repository, func() time.Time { return now })
			request := dalEditionRequest("root", "edition", "season", now)
			if err := service.EnsureEdition(ctx, request); err != nil {
				t.Fatal(err)
			}
			binding, competition, receipt := dalEditionTargetCreation(t, "target-root", "competition", now)
			if _, _, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, binding, competition, receipt); err != nil {
				t.Fatal(err)
			}
			edition, err := repository.GetEdition(ctx, request.SpaceID, request.Spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = test.corrupt(ctx, db, edition, competition.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = repository.GetCompetitionSeriesReference(ctx, competition.ID); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("broken reference = %v", err)
			}
			if test.name != "missing public slug edge" {
				if _, err = repository.GetEditionBySlug(ctx, edition.SpaceID, edition.Slug); !errors.Is(err, series.ErrInvalidSeries) {
					t.Fatalf("broken public slug reference = %v", err)
				}
				if _, err = repository.ListEditionSummaries(ctx, edition.SpaceID, "", 10); !errors.Is(err, series.ErrInvalidSeries) {
					t.Fatalf("broken public Edition list = %v", err)
				}
			}
		})
	}
}

func runReferenceBootstrapCrossRepositoryConcurrency(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	db := newDB()
	repositories := []*Repository{
		NewWithReferenceBootstrapClock(db, func() time.Time { return now }),
		NewWithReferenceBootstrapClock(db, func() time.Time { return now }),
	}
	claimErrs := make(chan error, len(repositories))
	var ready sync.WaitGroup
	ready.Add(len(repositories))
	start := make(chan struct{})
	for index, repository := range repositories {
		go func() {
			ready.Done()
			<-start
			claim := series.ReferenceBootstrapClaim{
				CommandID:   "cross-repository-command",
				Fingerprint: strings.Repeat(string(rune('a'+index)), series.ReferenceBootstrapFingerprintLength),
			}
			provenance := dalBootstrapProvenance(claim.CommandID, series.BootstrapStageClaim)
			claimErrs <- repository.ClaimReferenceBootstrap(ctx, claim, dalBootstrapAuthority(provenance, "series-space", now))
		}()
	}
	ready.Wait()
	close(start)
	succeeded, conflicted := 0, 0
	for range repositories {
		switch err := <-claimErrs; {
		case err == nil:
			succeeded++
		case errors.Is(err, series.ErrReferenceBootstrapCommandConflict):
			conflicted++
		default:
			t.Fatalf("cross-repository claim = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("cross-repository claims success=%d conflict=%d", succeeded, conflicted)
	}

	for index, repository := range repositories {
		service, _ := series.NewEditionService(repository, func() time.Time { return now })
		request := dalEditionRequest(fmt.Sprintf("edition-root-%d", index), series.EditionID(fmt.Sprintf("edition-%d", index)), fmt.Sprintf("season-%d", index), now)
		if err := service.EnsureEdition(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	targetErrs := make(chan error, len(repositories))
	targets := make([]struct {
		binding     series.EditionCompetitionBinding
		competition *competios.Competition
		receipt     competios.CompetitionCreationReceipt
	}, len(repositories))
	for index := range repositories {
		targets[index].binding, targets[index].competition, targets[index].receipt =
			dalEditionTargetCreation(t, fmt.Sprintf("target-root-%d", index), "shared-competition", now)
	}
	ready = sync.WaitGroup{}
	ready.Add(len(repositories))
	start = make(chan struct{})
	for index, repository := range repositories {
		go func() {
			ready.Done()
			<-start
			_, _, err := repository.EnsureEditionTargetCompetition(
				ctx, "series-space", series.EditionID(fmt.Sprintf("edition-%d", index)),
				targets[index].binding, targets[index].competition, targets[index].receipt,
			)
			targetErrs <- err
		}()
	}
	ready.Wait()
	close(start)
	succeeded, conflicted = 0, 0
	for range repositories {
		switch err := <-targetErrs; {
		case err == nil:
			succeeded++
		case errors.Is(err, series.ErrEditionTargetConflict):
			conflicted++
		default:
			t.Fatalf("cross-repository target = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("cross-repository targets success=%d conflict=%d", succeeded, conflicted)
	}
}

const sha256HexLength = 64

func TestReferenceBootstrapEditionWritesRollbackAtomically(t *testing.T) {
	runReferenceBootstrapEditionWritesRollback(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func TestReferenceBootstrapRollbackConformance(t *testing.T) {
	runReferenceBootstrapRollbackConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runReferenceBootstrapEditionWritesRollback(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	for _, point := range []string{referenceBootstrapAfterEditionWritePoint, referenceBootstrapAfterEditionSlugWritePoint} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			db := newDB()
			failure := errors.New("injected Edition partial-write failure")
			repository := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(actual string) error {
				if actual == point {
					return failure
				}
				return nil
			})
			service, err := series.NewEditionService(repository, func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			request := dalEditionRequest("root", "edition", "season", now)
			if err = service.EnsureEdition(ctx, request); !errors.Is(err, failure) {
				t.Fatalf("injected Edition failure = %v", err)
			}
			clean := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
			if _, err = clean.GetEdition(ctx, request.SpaceID, request.Spec.ID); !errors.Is(err, series.ErrEditionNotFound) {
				t.Fatalf("partial Edition became visible = %v", err)
			}
			if _, err = clean.GetEditionBySlug(ctx, request.SpaceID, request.Spec.Slug); !errors.Is(err, series.ErrEditionNotFound) {
				t.Fatalf("partial Edition slug became visible = %v", err)
			}
			if err = db.Get(ctx, newSeriesEditionEntry(request.SpaceID, request.Spec.ID).Record); !record.IsNotFound(err) {
				t.Fatalf("partial Edition record after %q = %v", point, err)
			}
			if err = db.Get(ctx, newSeriesEditionSlugEntry(request.SpaceID, request.Spec.Slug).Record); !record.IsNotFound(err) {
				t.Fatalf("partial Edition summary after %q = %v", point, err)
			}
			cleanService, _ := series.NewEditionService(clean, func() time.Time { return now })
			if err = cleanService.EnsureEdition(ctx, request); err != nil {
				t.Fatalf("retry after rolled-back Edition = %v", err)
			}
			if err = cleanService.EnsureEdition(ctx, request); err != nil {
				t.Fatalf("identical Edition replay after retry = %v", err)
			}
		})
	}
}

func runReferenceBootstrapRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	runReferenceBootstrapClaimRollback(t, newDB)
	runReferenceBootstrapEditionWritesRollback(t, newDB)
	runEditionTargetCompetitionRollback(t, newDB)
	runProtectedCompetitionCreationRollback(t, newDB)
}

func TestReferenceBootstrapClaimWritesRollbackAtomically(t *testing.T) {
	runReferenceBootstrapClaimRollback(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runReferenceBootstrapClaimRollback(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	claim := series.ReferenceBootstrapClaim{CommandID: "rollback-claim", Fingerprint: strings.Repeat("a", series.ReferenceBootstrapFingerprintLength)}
	provenance := dalBootstrapProvenance(claim.CommandID, series.BootstrapStageClaim)
	authority := dalBootstrapAuthority(provenance, "series-space", now)
	failure := errors.New("injected claim partial-write failure")
	db := newDB()
	failing := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(point string) error {
		if point == referenceBootstrapAfterClaimWritePoint {
			return failure
		}
		return nil
	})
	if err := failing.ClaimReferenceBootstrap(ctx, claim, authority); !errors.Is(err, failure) {
		t.Fatalf("injected claim failure = %v", err)
	}
	entry := newReferenceBootstrapClaimEntry(claim.CommandID)
	if err := db.Get(ctx, entry.Record); !record.IsNotFound(err) {
		t.Fatalf("partial root claim after %q = %v", referenceBootstrapAfterClaimWritePoint, err)
	}
	clean := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
	if err := clean.ClaimReferenceBootstrap(ctx, claim, authority); err != nil {
		t.Fatalf("claim retry after rollback = %v", err)
	}
	if err := clean.ClaimReferenceBootstrap(ctx, claim, authority); err != nil {
		t.Fatalf("identical claim replay after retry = %v", err)
	}
}

func TestEditionTargetCompetitionRollsBackAfterEveryPhysicalWrite(t *testing.T) {
	runEditionTargetCompetitionRollback(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runEditionTargetCompetitionRollback(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	_, targetFixture, _ := dalEditionTargetCreationNamed(t, "target-root", "competition", deterministicText(81, 900*1024), now)
	_, chunks, err := encodeCompetition(targetFixture)
	if err != nil || len(chunks) < 2 {
		t.Fatalf("target rollback fixture chunks = %d, %v; want multiple", len(chunks), err)
	}
	points := []string{
		referenceBootstrapAfterEditionBindingWritePoint,
		referenceBootstrapAfterEditionSummaryWritePoint,
		referenceBootstrapAfterEditionTargetWritePoint,
		referenceBootstrapAfterCompetitionReceiptWritePoint,
		referenceBootstrapAfterCompetitionManifestWritePoint,
	}
	for index := range chunks {
		points = append(points, referenceBootstrapAfterCompetitionChunkWritePoint(index))
	}
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			db := newDB()
			clean := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
			service, _ := series.NewEditionService(clean, func() time.Time { return now })
			request := dalEditionRequest("root", "edition", "season", now)
			if err := service.EnsureEdition(ctx, request); err != nil {
				t.Fatal(err)
			}
			failure := errors.New("injected atomic target-creation failure")
			failing := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(actual string) error {
				if actual == point {
					return failure
				}
				return nil
			})
			binding, competition, receipt := dalEditionTargetCreationNamed(t, "target-root", "competition", deterministicText(81, 900*1024), now)
			if _, _, err := failing.EnsureEditionTargetCompetition(ctx, "series-space", request.Spec.ID, binding, competition, receipt); !errors.Is(err, failure) {
				t.Fatalf("failure after %q = %v", point, err)
			}
			stored, err := clean.GetEdition(ctx, request.SpaceID, request.Spec.ID)
			if err != nil || stored.Target != nil {
				t.Fatalf("partial forward binding after %q = (%+v, %v)", point, stored.Target, err)
			}
			if _, err = clean.GetCompetitionSeriesReference(ctx, competition.ID); !errors.Is(err, series.ErrEditionNotFound) {
				t.Fatalf("partial inverse binding after %q = %v", point, err)
			}
			if _, err = clean.Get(ctx, competition.ID); !errors.Is(err, competios.ErrCompetitionNotFound) {
				t.Fatalf("partial Competition after %q = %v", point, err)
			}
			assertNoProtectedCompetitionCreationPhysicalState(t, ctx, db, competition.ID, len(chunks))
			storedCompetition, created, err := clean.EnsureEditionTargetCompetition(ctx, "series-space", request.Spec.ID, binding, competition, receipt)
			if err != nil || !created || storedCompetition.ID != competition.ID {
				t.Fatalf("retry after %q = (%+v, %v, %v)", point, storedCompetition, created, err)
			}
			reference, err := clean.GetCompetitionSeriesReference(ctx, competition.ID)
			if err != nil || reference.SeriesSpaceID != request.SpaceID || reference.EditionID != request.Spec.ID {
				t.Fatalf("complete reference after %q = (%+v, %v)", point, reference, err)
			}
		})
	}
}

func TestProtectedCompetitionCreationWritesRollbackAtomically(t *testing.T) {
	runProtectedCompetitionCreationRollback(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runProtectedCompetitionCreationRollback(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	competition, receipt := dalProtectedCompetitionNamed(t, deterministicText(99, 900*1024), now)
	_, chunks, err := encodeCompetition(competition)
	if err != nil || len(chunks) < 2 {
		t.Fatalf("protected rollback fixture chunks = %d, %v; want multiple", len(chunks), err)
	}
	points := []string{referenceBootstrapAfterCompetitionReceiptWritePoint, referenceBootstrapAfterCompetitionManifestWritePoint}
	for index := range chunks {
		points = append(points, referenceBootstrapAfterCompetitionChunkWritePoint(index))
	}
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			db := newDB()
			failure := errors.New("injected protected creation partial-write failure")
			repository := NewWithReferenceBootstrapFailureHook(db, func() time.Time { return now }, func(actual string) error {
				if actual == point {
					return failure
				}
				return nil
			})
			if _, _, err := repository.EnsureCompetitionCreation(ctx, competition, receipt); !errors.Is(err, failure) {
				t.Fatalf("injected Competition failure = %v", err)
			}
			clean := NewWithReferenceBootstrapClock(db, func() time.Time { return now })
			if _, err := clean.Get(ctx, competition.ID); !errors.Is(err, competios.ErrCompetitionNotFound) {
				t.Fatalf("partial Competition became visible = %v", err)
			}
			assertNoProtectedCompetitionCreationPhysicalState(t, ctx, db, competition.ID, len(chunks))
			stored, created, err := clean.EnsureCompetitionCreation(ctx, competition, receipt)
			if err != nil || !created || stored.ID != competition.ID {
				t.Fatalf("Competition retry after rollback = (%+v, %v, %v)", stored, created, err)
			}
			replayed, created, err := clean.EnsureCompetitionCreation(ctx, competition, receipt)
			if err != nil || created || replayed.ID != competition.ID {
				t.Fatalf("Competition repository replay = (%+v, %v, %v)", replayed, created, err)
			}
		})
	}
}

func assertNoProtectedCompetitionCreationPhysicalState(t testing.TB, ctx context.Context, db dal.DB, competitionID competios.CompetitionID, chunkCount int) {
	t.Helper()
	if err := db.Get(ctx, newCompetitionCreationReceiptEntry(competitionID).Record); !record.IsNotFound(err) {
		t.Fatalf("partial creation receipt = %v", err)
	}
	if err := db.Get(ctx, newPersistedCompetitionEntry(competitionID).Record); !record.IsNotFound(err) {
		t.Fatalf("partial competition manifest = %v", err)
	}
	for index := range chunkCount {
		if err := db.Get(ctx, newPersistedCompetitionChunkEntry(competitionID, index).Record); !record.IsNotFound(err) {
			t.Fatalf("partial competition chunk %d = %v", index, err)
		}
	}
}

func dalEditionRequest(root string, editionID series.EditionID, slug string, now time.Time) series.EnsureEditionRequest {
	provenance := dalBootstrapProvenance(root, series.BootstrapStageEdition)
	return series.EnsureEditionRequest{
		SpaceID:              "series-space",
		Spec:                 series.EditionSpec{ID: editionID, Slug: slug, Name: "Season"},
		Provenance:           provenance,
		AuthorityReservation: dalBootstrapAuthority(provenance, "series-space", now),
	}
}

func dalTargetRequest(root string, editionID series.EditionID, competitionID competios.CompetitionID, now time.Time) series.EnsureTargetCompetitionRequest {
	provenance := dalBootstrapProvenance(root, series.BootstrapStageCompetition)
	return series.EnsureTargetCompetitionRequest{
		SpaceID: "series-space", EditionID: editionID,
		Spec:                 series.TargetCompetitionSpec{Input: competios.NewCompetitionInput{ID: competitionID}},
		Provenance:           provenance,
		AuthorityReservation: dalBootstrapAuthority(provenance, "series-space", now),
	}
}

func dalEditionTargetCreation(t *testing.T, root string, competitionID competios.CompetitionID, now time.Time) (series.EditionCompetitionBinding, *competios.Competition, competios.CompetitionCreationReceipt) {
	return dalEditionTargetCreationNamed(t, root, competitionID, "Competition", now)
}

func dalEditionTargetCreationNamed(t *testing.T, root string, competitionID competios.CompetitionID, name string, now time.Time) (series.EditionCompetitionBinding, *competios.Competition, competios.CompetitionCreationReceipt) {
	t.Helper()
	request := dalTargetRequest(root, "edition", competitionID, now)
	binding := series.EditionCompetitionBinding{CompetitionID: competitionID, Provenance: request.Provenance, Authority: request.AuthorityReservation}
	input := competios.NewCompetitionInput{
		ID: competitionID, Name: name, OwnerSpaceID: "series-space", GameID: "generic-game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	}
	competition, err := competios.NewCompetitionGenesisCandidate(input, string(request.Provenance.StageCommandID))
	if err != nil {
		t.Fatal(err)
	}
	creationRequest := competios.CompetitionCreationAuthorityRequest{
		CommandID: request.Provenance.StageCommandID, CompetitionID: competitionID, OwnerSpaceID: input.OwnerSpaceID, ActorID: request.Provenance.ActorID,
	}
	receipt := competios.CompetitionCreationReceipt{
		Request: creationRequest,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "creation-" + root, CommandID: creationRequest.CommandID,
			SubjectUserID: "organiser-user", ActorRole: "organiser", ScopeID: string(creationRequest.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
		Delegation: &competios.CompetitionCreationDelegation{
			ProviderID: binding.Authority.ProviderID, ReservationID: binding.Authority.ReservationID, RootCommandID: root,
			CommandID: creationRequest.CommandID, ActorID: creationRequest.ActorID, SpaceID: creationRequest.OwnerSpaceID,
			Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: binding.Authority.Revision,
			EvidenceID: binding.Authority.EvidenceID, ReservedAt: binding.Authority.ReservedAt, ExpiresAt: binding.Authority.ExpiresAt,
		},
	}
	return binding, competition, receipt
}

func dalBootstrapProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{
		RootCommandID:  root,
		StageCommandID: series.BootstrapStageCommandID(root, stage),
		ActorID:        "organiser",
		Stage:          stage,
	}
}

func dalBootstrapAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "spaces", ReservationID: "reservation-" + provenance.StageCommandID,
		RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID,
		ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage,
		Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
	}
}

func dalProtectedCompetitionNamed(t *testing.T, name string, now time.Time) (*competios.Competition, competios.CompetitionCreationReceipt) {
	t.Helper()
	input := competios.NewCompetitionInput{
		ID: "protected-competition", Name: name, OwnerSpaceID: "series-space",
		GameID: "generic-game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: now,
	}
	competition, err := competios.NewCompetitionGenesisCandidate(input, "create-command")
	if err != nil {
		t.Fatal(err)
	}
	request := competios.CompetitionCreationAuthorityRequest{
		CommandID: "create-command", CompetitionID: input.ID, OwnerSpaceID: input.OwnerSpaceID, ActorID: "organiser",
	}
	return competition, competios.CompetitionCreationReceipt{
		Request: request,
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "create-reservation", CommandID: request.CommandID,
			SubjectUserID: "organiser-user", ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute),
		},
	}
}

type revocationFence struct {
	calls int
	err   error
}

func (f *revocationFence) ValidateReferenceBootstrapAuthorityInTransaction(_ context.Context, _ dal.ReadwriteTransaction, _ series.ReferenceBootstrapAuthorityReservation, _ time.Time) error {
	f.calls++
	return f.err
}

type competitionCreationRevocationFence struct {
	calls int
	err   error
}

func (f *competitionCreationRevocationFence) ValidateCompetitionCreationAuthorityInTransaction(_ context.Context, _ dal.ReadwriteTransaction, _ competios.CompetitionCreationReceipt, _ time.Time) error {
	f.calls++
	return f.err
}

func TestReferenceBootstrapTransactionValidatorRejectsRevocationBeforeClaimWrite(t *testing.T) {
	now := time.Now().UTC()
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	fence := &revocationFence{err: errors.New("membership revoked")}
	guarded := NewWithReferenceBootstrapValidator(db, fence)
	provenance := dalBootstrapProvenance("root-command", series.BootstrapStageClaim)
	claim := series.ReferenceBootstrapClaim{CommandID: "root-command", Fingerprint: strings.Repeat("a", series.ReferenceBootstrapFingerprintLength)}
	if err := guarded.ClaimReferenceBootstrap(context.Background(), claim, dalBootstrapAuthority(provenance, "series-space", now)); !errors.Is(err, series.ErrInvalidSeries) || fence.calls != 1 {
		t.Fatalf("revoked authority claim = %v, validator calls=%d", err, fence.calls)
	}
	// The rejected transaction left no receipt that could poison a later valid
	// retry after the provider sees current membership again.
	if err := New(db).ClaimReferenceBootstrap(context.Background(), claim, dalBootstrapAuthority(provenance, "series-space", now)); err != nil {
		t.Fatalf("valid retry after revoked preflight = %v", err)
	}
}

func TestCompetitionCreationTransactionValidatorRejectsRevocationBeforeAggregateWrite(t *testing.T) {
	now := time.Now().UTC()
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	fence := &competitionCreationRevocationFence{err: errors.New("organiser role revoked")}
	guarded := NewWithTransactionValidators(db, nil, fence)
	competition, receipt := dalProtectedCompetitionNamed(t, "Protected competition", now)
	if _, _, err := guarded.EnsureCompetitionCreation(context.Background(), competition, receipt); !errors.Is(err, competios.ErrInvalidCompetition) || fence.calls != 1 {
		t.Fatalf("revoked competition creation = %v, validator calls=%d", err, fence.calls)
	}
	// No partial receipt or aggregate survives the rejected transaction. A
	// subsequently valid provider decision can therefore retry safely.
	if _, created, err := New(db).EnsureCompetitionCreation(context.Background(), competition, receipt); err != nil || !created {
		t.Fatalf("valid retry after revoked creation = (%v, %v)", created, err)
	}
}
