package dal4competios

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/series"
)

// Series are deliberately stored independently from competitions.  A
// competition only holds an immutable Space reference; this aggregate owns the
// programme's command receipts and potentially sensitive application data.
const (
	seriesCollection          = "series"
	seriesChunksCollection    = "chunks"
	seriesSlugsCollection     = "seriesSlugs"
	seriesCatalogueCollection = "seriesCatalogue"
	// seriesCatalogueBootstrapReceipts is the creation authority boundary for a
	// Series aggregate. It deliberately lives apart from the aggregate payload:
	// a malformed or missing receipt must never be silently repaired by a
	// bootstrap retry.
	seriesCatalogueBootstrapReceiptsCollection = "seriesCatalogueBootstrapReceipts"
	seriesCatalogueID                          = "manifest"
	seriesCataloguePagesCollection             = "pages"
	seriesCataloguePageSize                    = 256
	maxSeriesCataloguePages                    = 4096
	// The legacy ListSeries contract cannot carry a cursor. Keep its Firestore
	// read transaction bounded; catalogue consumers with more records use the
	// explicit page seam below.
	maxLegacySeriesCatalogueListPages = 4
	persistedSeriesSchemaVersion      = 1
	persistedSeriesChunkSize          = 256 * 1024
	maxPersistedSeriesChunks          = 32
	maxSeriesJSONBytes                = 32 * 1024 * 1024

	referenceBootstrapAfterSeriesAggregateWritePoint = "reference-bootstrap:after-series-aggregate-write"
	referenceBootstrapAfterSeriesSlugWritePoint      = "reference-bootstrap:after-series-slug-write"
	referenceBootstrapAfterSeriesPageWritePoint      = "reference-bootstrap:after-series-page-write"
	referenceBootstrapAfterSeriesManifestWritePoint  = "reference-bootstrap:after-series-manifest-write"
	referenceBootstrapAfterSeriesReceiptWritePoint   = "reference-bootstrap:after-series-receipt-write"
)

var seriesFormat = chunkedFormat{
	schemaVersion: persistedSeriesSchemaVersion, chunkSize: persistedSeriesChunkSize,
	maxChunks: maxPersistedSeriesChunks, maxJSONBytes: maxSeriesJSONBytes,
}

func referenceBootstrapAfterSeriesChunkWritePoint(index int) string {
	return fmt.Sprintf("reference-bootstrap:after-series-chunk-write:%d", index)
}

type persistedSeriesRecord struct {
	SchemaVersion    int    `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding         string `json:"encoding" firestore:"encoding"`
	ChunkCount       int    `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize      int    `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256    string `json:"payloadSHA256" firestore:"payloadSHA256"`
	Slug             string `json:"slug" firestore:"slug"`
	CatalogueOrdinal int    `json:"catalogueOrdinal" firestore:"catalogueOrdinal"`
}

type persistedSeriesChunk = persistedChunk

// persistedSeriesSlug is a separate, transactionally claimed natural key.
// It prevents two independently bootstrapped series from sharing a public URL.
type persistedSeriesSlug struct {
	SpaceID series.SpaceID `json:"spaceID" firestore:"spaceID"`
}

// Firestore has no portable DALgo collection scan API. The catalogue manifest
// is intentionally constant-size; identifiers live in bounded pages so a
// popular catalogue cannot grow a single document without bound.
type persistedSeriesCatalogueManifest struct {
	PageCount  int `json:"pageCount" firestore:"pageCount"`
	EntryCount int `json:"entryCount" firestore:"entryCount"`
}

type persistedSeriesCataloguePage struct {
	SpaceIDs []series.SpaceID              `json:"spaceIDs" firestore:"spaceIDs"`
	Entries  []series.SeriesCatalogueEntry `json:"entries" firestore:"entries"`
}

// persistedSeriesCatalogueBootstrapReceipt is the durable creation authority
// for a Series catalogue aggregate. The receipt is keyed by Space ID because
// one aggregate can only have one genesis write; a different root command may
// subsequently observe that same complete aggregate, but cannot adopt a
// receipt-less pre-existing one.
type persistedSeriesCatalogueBootstrapReceipt struct {
	SchemaVersion int                                    `json:"schemaVersion" firestore:"schemaVersion"`
	SpaceID       series.SpaceID                         `json:"spaceID" firestore:"spaceID"`
	Receipt       series.SeriesCatalogueBootstrapReceipt `json:"receipt" firestore:"receipt"`
	Spec          series.SeriesCatalogueSpec             `json:"spec" firestore:"spec"`
	Genesis       series.CommandReceipt                  `json:"genesis" firestore:"genesis"`
}

type persistedSeriesEntry = record.DataWithID[string, *persistedSeriesRecord]
type persistedSeriesChunkEntry = record.DataWithID[string, *persistedSeriesChunk]
type persistedSeriesSlugEntry = record.DataWithID[string, *persistedSeriesSlug]
type persistedSeriesCatalogueManifestEntry = record.DataWithID[string, *persistedSeriesCatalogueManifest]
type persistedSeriesCataloguePageEntry = record.DataWithID[string, *persistedSeriesCataloguePage]
type persistedSeriesCatalogueBootstrapReceiptEntry = record.DataWithID[string, *persistedSeriesCatalogueBootstrapReceipt]

func seriesKey(id series.SpaceID) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesCollection, string(id))
}

func seriesChunkKey(id series.SpaceID, index int) *record.Key {
	return record.NewKeyWithParentAndID(seriesKey(id), seriesChunksCollection, fmt.Sprintf("%06d", index))
}

func seriesSlugStorageID(slug string) string {
	digest := sha256.Sum256([]byte(slug))
	return fmt.Sprintf("%x", digest[:])
}

func seriesSlugKey(slug string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesSlugsCollection, seriesSlugStorageID(slug))
}

func seriesCatalogueKey() *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesCatalogueCollection, seriesCatalogueID)
}

func seriesCataloguePageKey(index int) *record.Key {
	return record.NewKeyWithParentAndID(seriesCatalogueKey(), seriesCataloguePagesCollection, fmt.Sprintf("%06d", index))
}

func seriesCatalogueBootstrapReceiptKey(spaceID series.SpaceID) *record.Key {
	return referenceBootstrapKey(seriesCatalogueBootstrapReceiptsCollection, "series-catalogue-bootstrap", string(spaceID))
}

func newPersistedSeriesEntry(id series.SpaceID) persistedSeriesEntry {
	return record.NewDataWithID(string(id), seriesKey(id), new(persistedSeriesRecord))
}

func newPersistedSeriesChunkEntry(id series.SpaceID, index int) persistedSeriesChunkEntry {
	return record.NewDataWithID(fmt.Sprintf("%06d", index), seriesChunkKey(id, index), new(persistedSeriesChunk))
}

func newPersistedSeriesSlugEntry(slug string) persistedSeriesSlugEntry {
	return record.NewDataWithID(seriesSlugStorageID(slug), seriesSlugKey(slug), new(persistedSeriesSlug))
}

func newPersistedSeriesCatalogueManifestEntry() persistedSeriesCatalogueManifestEntry {
	return record.NewDataWithID(seriesCatalogueID, seriesCatalogueKey(), new(persistedSeriesCatalogueManifest))
}

func newPersistedSeriesCataloguePageEntry(index int) persistedSeriesCataloguePageEntry {
	return record.NewDataWithID(fmt.Sprintf("%06d", index), seriesCataloguePageKey(index), new(persistedSeriesCataloguePage))
}

func newPersistedSeriesCatalogueBootstrapReceiptEntry(spaceID series.SpaceID) persistedSeriesCatalogueBootstrapReceiptEntry {
	key := seriesCatalogueBootstrapReceiptKey(spaceID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesCatalogueBootstrapReceipt))
}

func validSeriesCatalogueManifest(manifest *persistedSeriesCatalogueManifest) bool {
	if manifest.PageCount < 0 || manifest.PageCount > maxSeriesCataloguePages || manifest.EntryCount < 0 || manifest.EntryCount > maxSeriesCataloguePages*seriesCataloguePageSize {
		return false
	}
	expectedPages := 0
	if manifest.EntryCount > 0 {
		expectedPages = (manifest.EntryCount + seriesCataloguePageSize - 1) / seriesCataloguePageSize
	}
	return manifest.PageCount == expectedPages
}

func validSeriesCataloguePage(page *persistedSeriesCataloguePage, pageIndex, entryCount int) bool {
	if len(page.SpaceIDs) == 0 || len(page.SpaceIDs) > seriesCataloguePageSize || len(page.Entries) != len(page.SpaceIDs) {
		return false
	}
	expected := min(seriesCataloguePageSize, entryCount-pageIndex*seriesCataloguePageSize)
	if expected < 1 || len(page.SpaceIDs) != expected {
		return false
	}
	seen := make(map[series.SpaceID]struct{}, len(page.SpaceIDs))
	for i, id := range page.SpaceIDs {
		entry := page.Entries[i]
		if id == "" || entry.SpaceID != id || entry.Slug == "" || entry.Name == "" {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

// loadSeriesCatalogue loads the catalogue manifest. A catalogue that was never
// written is empty.
func loadSeriesCatalogue(ctx context.Context, getter recordGetter) (persistedSeriesCatalogueManifestEntry, bool, error) {
	manifest := newPersistedSeriesCatalogueManifestEntry()
	exists, err := getOptional(ctx, getter, manifest.Record)
	if err != nil {
		return manifest, false, err
	}
	if exists && !validSeriesCatalogueManifest(manifest.Data) {
		return manifest, false, series.ErrInvalidSeries
	}
	return manifest, exists, nil
}

// loadSeriesCataloguePage loads a page that the manifest counts.
func loadSeriesCataloguePage(ctx context.Context, getter recordGetter, pageIndex, entryCount int) (persistedSeriesCataloguePageEntry, error) {
	page := newPersistedSeriesCataloguePageEntry(pageIndex)
	if err := getRequired(ctx, getter, page.Record, series.ErrInvalidSeries); err != nil {
		return page, err
	}
	if !validSeriesCataloguePage(page.Data, pageIndex, entryCount) {
		return page, series.ErrInvalidSeries
	}
	return page, nil
}

// loadCataloguedSeries loads every Series of one catalogue page.
func loadCataloguedSeries(ctx context.Context, getter recordGetter, pageIndex, entryCount int) ([]*series.Series, error) {
	page, err := loadSeriesCataloguePage(ctx, getter, pageIndex, entryCount)
	if err != nil {
		return nil, err
	}
	values := make([]*series.Series, 0, len(page.Data.SpaceIDs))
	for _, id := range page.Data.SpaceIDs {
		value, _, err := loadSeries(ctx, getter, id)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func sortSeries(values []*series.Series) {
	sort.Slice(values, func(i, j int) bool { return values[i].SpaceID < values[j].SpaceID })
}

// seriesCatalogueAppend is the place of a new Series at the end of the
// catalogue.
type seriesCatalogueAppend struct {
	manifest       persistedSeriesCatalogueManifestEntry
	manifestExists bool
	page           persistedSeriesCataloguePageEntry
	pageExists     bool
}

// planSeriesCatalogueAppend reads what a new Series changes in the catalogue. It
// returns taken when the last page lists the Series already.
func planSeriesCatalogueAppend(ctx context.Context, getter recordGetter, id series.SpaceID, taken error) (seriesCatalogueAppend, error) {
	manifest, exists, err := loadSeriesCatalogue(ctx, getter)
	if err != nil {
		return seriesCatalogueAppend{}, err
	}
	plan := seriesCatalogueAppend{manifest: manifest, manifestExists: exists}
	if last := manifest.Data.PageCount - 1; last >= 0 {
		page, err := loadSeriesCataloguePage(ctx, getter, last, manifest.Data.EntryCount)
		if err != nil {
			return seriesCatalogueAppend{}, err
		}
		if slices.Contains(page.Data.SpaceIDs, id) {
			return seriesCatalogueAppend{}, taken
		}
		if len(page.Data.SpaceIDs) < seriesCataloguePageSize {
			plan.page, plan.pageExists = page, true
			return plan, nil
		}
	}
	if manifest.Data.PageCount >= maxSeriesCataloguePages {
		return seriesCatalogueAppend{}, series.ErrInvalidSeries
	}
	plan.page = newPersistedSeriesCataloguePageEntry(manifest.Data.PageCount)
	return plan, nil
}

// insertSeries writes a new Series, its slug and its catalogue entry. The hook
// is a test seam after each physical write.
func insertSeries(ctx context.Context, tx dal.ReadwriteTransaction, value *series.Series, persisted persistedSeriesRecord, chunks [][]byte, slug persistedSeriesSlugEntry, plan seriesCatalogueAppend, hook func(point string) error) error {
	replacing := func(exists bool) storeRecord {
		if exists {
			return tx.Set
		}
		return inserting(tx)
	}
	// encodeSeries validated the Series, so it has a catalogue entry.
	catalogueEntry, _ := series.CatalogueEntry(value)
	manifest, page := plan.manifest.Data, plan.page.Data
	persisted.CatalogueOrdinal = manifest.EntryCount
	page.SpaceIDs = append(page.SpaceIDs, value.SpaceID)
	page.Entries = append(page.Entries, catalogueEntry)
	manifest.EntryCount++
	if !plan.pageExists {
		manifest.PageCount++
	}
	entry := newPersistedSeriesEntry(value.SpaceID)
	*entry.Data = persisted
	slug.Data.SpaceID = value.SpaceID

	if err := tx.Insert(ctx, entry.Record); err != nil {
		return err
	}
	if err := hook(referenceBootstrapAfterSeriesAggregateWritePoint); err != nil {
		return err
	}
	if err := (chunkWrite{
		key: func(index int) *record.Key { return seriesChunkKey(value.SpaceID, index) }, chunks: chunks,
		after: at(hook, referenceBootstrapAfterSeriesChunkWritePoint),
	}).insert(ctx, tx); err != nil {
		return err
	}
	for _, write := range []struct {
		store  storeRecord
		record record.Record
		point  string
	}{
		{inserting(tx), slug.Record, referenceBootstrapAfterSeriesSlugWritePoint},
		{replacing(plan.pageExists), plan.page.Record, referenceBootstrapAfterSeriesPageWritePoint},
		{replacing(plan.manifestExists), plan.manifest.Record, referenceBootstrapAfterSeriesManifestWritePoint},
	} {
		if err := write.store(ctx, write.record); err != nil {
			return err
		}
		if err := hook(write.point); err != nil {
			return err
		}
	}
	return nil
}

// loadSeriesCataloguePlace loads the catalogue page that lists a Series at its
// ordinal.
func loadSeriesCataloguePlace(ctx context.Context, getter recordGetter, id series.SpaceID, ordinal int) (page persistedSeriesCataloguePageEntry, offset int, err error) {
	manifest, _, err := loadSeriesCatalogue(ctx, getter)
	if err != nil {
		return page, 0, err
	}
	if ordinal < 0 || ordinal >= manifest.Data.EntryCount {
		return page, 0, series.ErrInvalidSeries
	}
	page, err = loadSeriesCataloguePage(ctx, getter, ordinal/seriesCataloguePageSize, manifest.Data.EntryCount)
	offset = ordinal % seriesCataloguePageSize
	if err == nil && page.Data.SpaceIDs[offset] != id {
		err = series.ErrInvalidSeries
	}
	return page, offset, err
}

func validateSeriesCatalogueBinding(ctx context.Context, getter recordGetter, entry series.SeriesCatalogueEntry, ordinal int) error {
	value, persisted, err := loadSeries(ctx, getter, entry.SpaceID)
	if err != nil {
		return brokenBy(err, series.ErrInvalidSeries)
	}
	if persisted.CatalogueOrdinal != ordinal {
		return series.ErrInvalidSeries
	}
	expected, err := series.CatalogueEntry(value)
	if err != nil || expected != entry {
		return series.ErrInvalidSeries
	}
	slug := newPersistedSeriesSlugEntry(value.Slug)
	if err := getRequired(ctx, getter, slug.Record, series.ErrInvalidSeries); err != nil {
		return err
	}
	if slug.Data.SpaceID != value.SpaceID {
		return series.ErrInvalidSeries
	}
	return nil
}

func validPersistedSeriesCatalogueBootstrapReceipt(value persistedSeriesCatalogueBootstrapReceipt, spaceID series.SpaceID) bool {
	if value.SchemaVersion != referenceBootstrapSchemaVersion || value.SpaceID != spaceID ||
		!series.ValidSeriesCatalogueBootstrapReceiptAt(value.Receipt, spaceID, value.Receipt.Authority.ReservedAt) {
		return false
	}
	candidate := &series.Series{
		SpaceID: spaceID, Slug: value.Spec.Slug, Name: value.Spec.Name, Visibility: value.Spec.Visibility,
		EditorialRank: value.Spec.EditorialRank, ConfirmedCapacity: value.Spec.ConfirmedCapacity, Version: 1,
		Applications: map[series.CreatorID]series.CreatorApplication{},
		Commands:     map[series.CommandID]series.CommandReceipt{series.CommandID(value.Receipt.Provenance.StageCommandID): value.Genesis},
	}
	return series.ValidSeriesCatalogueBootstrapCandidateAt(candidate, value.Receipt, value.Receipt.Authority.ReservedAt)
}

func validatePersistentSeries(value *series.Series) error {
	if series.ValidatePersistedSeries(value) != nil || record.ValidateStringID(string(value.SpaceID)) != nil {
		return series.ErrInvalidSeries
	}
	return nil
}

func encodeSeries(value *series.Series) (persistedSeriesRecord, [][]byte, error) {
	if err := validatePersistentSeries(value); err != nil {
		return persistedSeriesRecord{}, nil, err
	}
	manifest, chunks, err := seriesFormat.seal(value)
	if err != nil {
		return persistedSeriesRecord{}, nil, series.ErrInvalidSeries
	}
	return persistedSeriesRecord{
		SchemaVersion: manifest.SchemaVersion, Encoding: manifest.Encoding, ChunkCount: manifest.ChunkCount,
		PayloadSize: manifest.PayloadSize, PayloadSHA256: manifest.PayloadSHA256, Slug: value.Slug,
	}, chunks, nil
}

func decodeSeries(id series.SpaceID, persisted persistedSeriesRecord, chunks [][]byte) (*series.Series, error) {
	var value series.Series
	if err := seriesFormat.open(chunkedPayload{
		SchemaVersion: persisted.SchemaVersion, Encoding: persisted.Encoding, ChunkCount: persisted.ChunkCount,
		PayloadSize: persisted.PayloadSize, PayloadSHA256: persisted.PayloadSHA256,
	}, chunks, &value); err != nil || value.SpaceID != id || value.Slug != persisted.Slug || validatePersistentSeries(&value) != nil {
		return nil, series.ErrInvalidSeries
	}
	return &value, nil
}

func loadSeries(ctx context.Context, getter recordGetter, id series.SpaceID) (*series.Series, persistedSeriesRecord, error) {
	if id == "" || record.ValidateStringID(string(id)) != nil {
		return nil, persistedSeriesRecord{}, series.ErrInvalidSeries
	}
	entry := newPersistedSeriesEntry(id)
	if err := getRequired(ctx, getter, entry.Record, series.ErrSeriesNotFound); err != nil {
		return nil, persistedSeriesRecord{}, err
	}
	persisted := *entry.Data
	if persisted.ChunkCount < 1 || persisted.ChunkCount > maxPersistedSeriesChunks {
		return nil, persistedSeriesRecord{}, series.ErrInvalidSeries
	}
	chunks, err := loadChunks(ctx, getter, func(index int) *record.Key { return seriesChunkKey(id, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedSeriesRecord{}, err
	}
	value, err := decodeSeries(id, persisted, chunks)
	return value, persisted, err
}

// CreateSeries is intentionally exposed under a distinct name to keep the
// pre-existing competition Repository interface source compatible. SeriesRepository
// returns the same adapter through NewSeriesRepository below.
func (r *Repository) CreateSeries(ctx context.Context, value *series.Series) error {
	persisted, chunks, err := encodeSeries(value)
	if err != nil {
		return err
	}
	return r.runSeriesReadwrite(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if _, _, err := loadSeries(ctx, tx, value.SpaceID); err == nil {
			return series.ErrSeriesAlreadyExists
		} else if !errors.Is(err, series.ErrSeriesNotFound) {
			return err
		}
		slug := newPersistedSeriesSlugEntry(value.Slug)
		if exists, err := getOptional(ctx, tx, slug.Record); err != nil {
			return err
		} else if exists {
			if slug.Data.SpaceID != value.SpaceID {
				return series.ErrSeriesSlugTaken
			}
			return series.ErrSeriesAlreadyExists
		}
		plan, err := planSeriesCatalogueAppend(ctx, tx, value.SpaceID, series.ErrSeriesAlreadyExists)
		if err != nil {
			return err
		}
		return insertSeries(ctx, tx, value, persisted, chunks, slug, plan, func(string) error { return nil })
	})
}

// EnsureSeriesCatalogueBootstrap commits the Series genesis aggregate, its
// public-catalogue closure, slug index and creation authority receipt in one
// serializable transaction. A complete existing aggregate can only be replayed
// when the receipt is present and every linked record still agrees; it is never
// retroactively adopted from an ordinary CreateSeries write.
func (r *Repository) EnsureSeriesCatalogueBootstrap(
	ctx context.Context,
	value *series.Series,
	receipt series.SeriesCatalogueBootstrapReceipt,
) (stored *series.Series, created bool, err error) {
	persisted, chunks, err := encodeSeries(value)
	if err != nil {
		return nil, false, err
	}
	observedAt := r.referenceBootstrapNow()
	err = r.runSeriesReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created = nil, false
		if !series.ValidSeriesCatalogueBootstrapCandidateAt(value, receipt, observedAt) ||
			r.validateReferenceBootstrapAuthority(txCtx, tx, receipt.Authority, observedAt) != nil {
			return series.ErrInvalidSeries
		}

		receiptEntry := newPersistedSeriesCatalogueBootstrapReceiptEntry(value.SpaceID)
		receiptExists, getErr := getOptional(txCtx, tx, receiptEntry.Record)
		if getErr != nil {
			return getErr
		}
		if receiptExists && !validPersistedSeriesCatalogueBootstrapReceipt(*receiptEntry.Data, value.SpaceID) {
			return series.ErrInvalidSeries
		}

		existing, existingPersisted, getErr := loadSeries(txCtx, tx, value.SpaceID)
		seriesExists := getErr == nil
		if getErr != nil && !errors.Is(getErr, series.ErrSeriesNotFound) {
			return getErr
		}
		if receiptExists != seriesExists {
			// These records are committed together. A one-sided state is
			// corruption, not an invitation to backfill a new authority receipt.
			return series.ErrInvalidSeries
		}

		slugValue := value.Slug
		if seriesExists {
			// Replay integrity is evaluated against the stored aggregate's own
			// natural key. A differing submitted slug is a command conflict only
			// after that durable closure has proved healthy.
			slugValue = existing.Slug
		}
		slug := newPersistedSeriesSlugEntry(slugValue)
		slugExists, getErr := getOptional(txCtx, tx, slug.Record)
		if getErr != nil {
			return getErr
		}
		if slugExists && slug.Data.SpaceID == "" {
			return series.ErrInvalidSeries
		}

		if seriesExists {
			if !slugExists || slug.Data.SpaceID != value.SpaceID {
				return series.ErrInvalidSeries
			}
			page, pageOffset, pageErr := loadSeriesCataloguePlace(txCtx, tx, value.SpaceID, existingPersisted.CatalogueOrdinal)
			if pageErr != nil {
				return pageErr
			}
			existingEntry, entryErr := series.CatalogueEntry(existing)
			if entryErr != nil || page.Data.Entries[pageOffset] != existingEntry {
				return series.ErrInvalidSeries
			}
			if existing.Commands[series.CommandID(receiptEntry.Data.Receipt.Provenance.StageCommandID)] != receiptEntry.Data.Genesis {
				return series.ErrInvalidSeries
			}
			if !series.SameSeriesCatalogueBootstrapCandidate(existing, value) {
				return series.ErrCommandConflict
			}
			if receiptEntry.Data.Receipt.Provenance.StageCommandID == receipt.Provenance.StageCommandID &&
				!series.SameSeriesCatalogueBootstrapReceipt(receiptEntry.Data.Receipt, receipt) {
				return series.ErrCommandConflict
			}
			stored = existing
			return nil
		}

		if slugExists {
			if slug.Data.SpaceID != value.SpaceID {
				return series.ErrSeriesSlugTaken
			}
			return series.ErrInvalidSeries // slug index without its aggregate
		}
		plan, planErr := planSeriesCatalogueAppend(txCtx, tx, value.SpaceID, series.ErrInvalidSeries)
		if planErr != nil {
			return planErr
		}
		if insertErr := insertSeries(txCtx, tx, value, persisted, chunks, slug, plan, r.failReferenceBootstrap); insertErr != nil {
			return insertErr
		}
		*receiptEntry.Data = persistedSeriesCatalogueBootstrapReceipt{
			SchemaVersion: referenceBootstrapSchemaVersion,
			SpaceID:       value.SpaceID,
			Receipt:       receipt,
			Spec: series.SeriesCatalogueSpec{
				Slug: value.Slug, Name: value.Name, Visibility: value.Visibility, EditorialRank: value.EditorialRank, ConfirmedCapacity: value.ConfirmedCapacity,
			},
			Genesis: value.Commands[series.CommandID(receipt.Provenance.StageCommandID)],
		}
		if insertErr := tx.Insert(txCtx, receiptEntry.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesReceiptWritePoint); hookErr != nil {
			return hookErr
		}
		stored, err = series.Clone(value)
		created = err == nil
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return stored, created, nil
}

func (r *Repository) GetSeries(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	var result *series.Series
	err := r.runSeriesReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		result, _, err = loadSeries(ctx, tx, id)
		return err
	})
	return result, err
}

func (r *Repository) GetSeriesBySlug(ctx context.Context, slugValue string) (*series.Series, error) {
	if slugValue == "" {
		return nil, series.ErrInvalidSeries
	}
	var result *series.Series
	err := r.runSeriesReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		slug := newPersistedSeriesSlugEntry(slugValue)
		if err := getRequired(ctx, tx, slug.Record, series.ErrSeriesNotFound); err != nil {
			return err
		}
		if slug.Data.SpaceID == "" {
			return series.ErrInvalidSeries
		}
		value, _, err := loadSeries(ctx, tx, slug.Data.SpaceID)
		if err != nil {
			return err
		}
		if value.Slug != slugValue {
			return series.ErrInvalidSeries
		}
		result = value
		return nil
	})
	return result, err
}

func (r *Repository) ListSeries(ctx context.Context) ([]*series.Series, error) {
	var values []*series.Series
	err := r.runSeriesReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The datastore may run the callback again on a retryable conflict, so
		// each attempt starts from nothing.
		values = make([]*series.Series, 0)
		manifest, _, err := loadSeriesCatalogue(ctx, tx)
		if err != nil {
			return err
		}
		if manifest.Data.PageCount > maxLegacySeriesCatalogueListPages {
			return series.ErrInvalidSeries
		}
		for pageIndex := range manifest.Data.PageCount {
			page, err := loadCataloguedSeries(ctx, tx, pageIndex, manifest.Data.EntryCount)
			if err != nil {
				return err
			}
			values = append(values, page...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sortSeries(values)
	return values, nil
}

// ListSeriesPage reads exactly one bounded identifier page and its Series
// aggregates. It is the queryable catalogue seam for public callers; unlike
// ListSeries it never scans a catalogue-sized transaction.
func (r *Repository) ListSeriesPage(ctx context.Context, pageIndex int) ([]*series.Series, bool, error) {
	if pageIndex < 0 {
		return nil, false, series.ErrInvalidSeries
	}
	var values []*series.Series
	hasNext := false
	err := r.runSeriesReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The datastore may run the callback again on a retryable conflict, so
		// each attempt starts from nothing.
		values, hasNext = make([]*series.Series, 0), false
		manifest, _, err := loadSeriesCatalogue(ctx, tx)
		if err != nil || pageIndex >= manifest.Data.PageCount {
			return err
		}
		hasNext = pageIndex+1 < manifest.Data.PageCount
		values, err = loadCataloguedSeries(ctx, tx, pageIndex, manifest.Data.EntryCount)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	sortSeries(values)
	return values, hasNext, nil
}

func (r *Repository) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	if limit < 1 || limit > series.MaxSeriesCataloguePageEntries {
		return series.SeriesCataloguePage{}, series.ErrInvalidCommand
	}
	offset, err := series.SeriesCatalogueCursorOffset(cursor)
	if err != nil {
		return series.SeriesCataloguePage{}, err
	}
	result := series.SeriesCataloguePage{Entries: make([]series.SeriesCatalogueEntry, 0, limit)}
	err = r.runSeriesReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a retried attempt cannot duplicate
		// entries or carry over a stale NextCursor from a prior aborted
		// attempt.
		result.Entries = result.Entries[:0]
		result.NextCursor = ""
		manifest, exists, err := loadSeriesCatalogue(ctx, tx)
		if err != nil || !exists {
			return err
		}
		if offset > manifest.Data.EntryCount {
			return series.ErrInvalidCommand
		}
		end := min(offset+limit, manifest.Data.EntryCount)
		for current := offset; current < end; {
			pageIndex := current / seriesCataloguePageSize
			page, err := loadSeriesCataloguePage(ctx, tx, pageIndex, manifest.Data.EntryCount)
			if err != nil {
				return err
			}
			pageOffset := current % seriesCataloguePageSize
			count := min(end-current, len(page.Data.Entries)-pageOffset)
			for index := 0; index < count; index++ {
				entry := page.Data.Entries[pageOffset+index]
				if err := validateSeriesCatalogueBinding(ctx, tx, entry, current+index); err != nil {
					return err
				}
				result.Entries = append(result.Entries, entry)
			}
			current += count
		}
		if end < manifest.Data.EntryCount {
			var err error
			result.NextCursor, err = series.NewSeriesCatalogueCursor(end)
			return err
		}
		return nil
	})
	if err != nil {
		return series.SeriesCataloguePage{}, err
	}
	return result, nil
}

func (r *Repository) UpdateSeries(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	if update == nil {
		return nil, series.ErrInvalidCommand
	}
	var result *series.Series
	err := r.runSeriesReadwrite(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		candidate, previous, err := loadSeries(ctx, tx, id)
		if err != nil {
			return err
		}
		slug := candidate.Slug
		if err := update(candidate); err != nil {
			return err
		}
		if candidate.SpaceID != id || candidate.Slug != slug {
			return series.ErrInvalidSeries
		}
		persisted, chunks, err := encodeSeries(candidate)
		if err != nil {
			return err
		}
		persisted.CatalogueOrdinal = previous.CatalogueOrdinal
		page, offset, err := loadSeriesCataloguePlace(ctx, tx, id, previous.CatalogueOrdinal)
		if err != nil {
			return err
		}
		// encodeSeries validated the Series, so it has a catalogue entry.
		page.Data.Entries[offset], _ = series.CatalogueEntry(candidate)
		if err := tx.Set(ctx, page.Record); err != nil {
			return err
		}
		entry := newPersistedSeriesEntry(id)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		if err := (chunkWrite{
			key: func(index int) *record.Key { return seriesChunkKey(id, index) }, chunks: chunks, previous: previous.ChunkCount,
		}).set(ctx, tx); err != nil {
			return err
		}
		result, err = series.Clone(candidate)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// SeriesRepository adapts the existing production repository without changing
// its longstanding competition-facing method names.
type SeriesRepository struct{ repository *Repository }

func NewSeriesRepository(repository *Repository) *SeriesRepository {
	return &SeriesRepository{repository: repository}
}

// storage is nil-safe: the methods of a nil Repository report
// series.ErrPortNotConfigured.
func (r *SeriesRepository) storage() *Repository {
	if r == nil {
		return nil
	}
	return r.repository
}

func (r *SeriesRepository) Create(ctx context.Context, value *series.Series) error {
	return r.storage().CreateSeries(ctx, value)
}
func (r *SeriesRepository) EnsureSeriesCatalogueBootstrap(ctx context.Context, value *series.Series, receipt series.SeriesCatalogueBootstrapReceipt) (*series.Series, bool, error) {
	return r.storage().EnsureSeriesCatalogueBootstrap(ctx, value, receipt)
}
func (r *SeriesRepository) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	return r.storage().GetSeries(ctx, id)
}
func (r *SeriesRepository) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	return r.storage().GetSeriesBySlug(ctx, slug)
}
func (r *SeriesRepository) List(ctx context.Context) ([]*series.Series, error) {
	return r.storage().ListSeries(ctx)
}
func (r *SeriesRepository) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	return r.storage().ListSeriesCataloguePage(ctx, cursor, limit)
}
func (r *SeriesRepository) ScanPrivateDataRedactionDue(ctx context.Context, before time.Time, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionScan, error) {
	return series.ScanPrivateDataRedactionDueFromSource(ctx, r, before, cursor, limit)
}
func (r *SeriesRepository) Update(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	return r.storage().UpdateSeries(ctx, id, update)
}

// runSeriesReadwrite is runReadwrite for the Series ports, which have their own
// error for a missing database.
func (r *Repository) runSeriesReadwrite(ctx context.Context, worker dal.RWTxWorker) error {
	if r == nil || r.DB == nil {
		return series.ErrPortNotConfigured
	}
	return r.runReadwrite(ctx, worker)
}

// runSeriesReadonly is runReadonly for the Series ports.
func (r *Repository) runSeriesReadonly(ctx context.Context, worker dal.ROTxWorker) error {
	if r == nil || r.DB == nil {
		return series.ErrPortNotConfigured
	}
	return r.runReadonly(ctx, worker)
}

var _ series.Repository = (*SeriesRepository)(nil)
var _ series.SeriesCatalogueBootstrapRepository = (*SeriesRepository)(nil)
