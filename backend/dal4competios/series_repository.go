package dal4competios

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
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

type persistedSeriesChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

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
	if manifest == nil || manifest.PageCount < 0 || manifest.PageCount > maxSeriesCataloguePages || manifest.EntryCount < 0 || manifest.EntryCount > maxSeriesCataloguePages*seriesCataloguePageSize {
		return false
	}
	expectedPages := 0
	if manifest.EntryCount > 0 {
		expectedPages = (manifest.EntryCount + seriesCataloguePageSize - 1) / seriesCataloguePageSize
	}
	return manifest.PageCount == expectedPages
}

func validSeriesCataloguePage(page *persistedSeriesCataloguePage, pageIndex, entryCount int) bool {
	if page == nil || pageIndex < 0 || len(page.SpaceIDs) == 0 || len(page.SpaceIDs) > seriesCataloguePageSize || len(page.Entries) != len(page.SpaceIDs) {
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

func validateSeriesCatalogueBinding(ctx context.Context, getter seriesGetter, entry series.SeriesCatalogueEntry, ordinal int) error {
	value, persisted, err := loadSeries(ctx, getter, entry.SpaceID)
	if err != nil || persisted.CatalogueOrdinal != ordinal {
		return series.ErrInvalidSeries
	}
	expected, err := series.CatalogueEntry(value)
	if err != nil || expected != entry {
		return series.ErrInvalidSeries
	}
	slug := newPersistedSeriesSlugEntry(value.Slug)
	if err := getter.Get(ctx, slug.Record); err != nil || slug.Data.SpaceID != value.SpaceID {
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
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > maxSeriesJSONBytes {
		return persistedSeriesRecord{}, nil, series.ErrInvalidSeries
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		return persistedSeriesRecord{}, nil, err
	}
	if err := writer.Close(); err != nil {
		return persistedSeriesRecord{}, nil, err
	}
	payload := compressed.Bytes()
	count := (len(payload) + persistedSeriesChunkSize - 1) / persistedSeriesChunkSize
	if count < 1 || count > maxPersistedSeriesChunks {
		return persistedSeriesRecord{}, nil, series.ErrInvalidSeries
	}
	chunks := make([][]byte, count)
	for i := range chunks {
		start := i * persistedSeriesChunkSize
		end := min(start+persistedSeriesChunkSize, len(payload))
		chunks[i] = append([]byte(nil), payload[start:end]...)
	}
	digest := sha256.Sum256(payload)
	return persistedSeriesRecord{SchemaVersion: persistedSeriesSchemaVersion, Encoding: persistedCompetitionEncoding, ChunkCount: count, PayloadSize: len(payload), PayloadSHA256: fmt.Sprintf("%x", digest), Slug: value.Slug}, chunks, nil
}

func decodeSeries(id series.SpaceID, persisted persistedSeriesRecord, chunks [][]byte) (*series.Series, error) {
	if persisted.SchemaVersion != persistedSeriesSchemaVersion || persisted.Encoding != persistedCompetitionEncoding || persisted.ChunkCount < 1 || persisted.ChunkCount > maxPersistedSeriesChunks || len(chunks) != persisted.ChunkCount || persisted.PayloadSize < 1 || len(persisted.PayloadSHA256) != sha256.Size*2 || persisted.Slug == "" {
		return nil, series.ErrInvalidSeries
	}
	payload := make([]byte, 0, persisted.PayloadSize)
	for i, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedSeriesChunkSize || (i < len(chunks)-1 && len(chunk) != persistedSeriesChunkSize) {
			return nil, series.ErrInvalidSeries
		}
		payload = append(payload, chunk...)
	}
	if len(payload) != persisted.PayloadSize {
		return nil, series.ErrInvalidSeries
	}
	digest := sha256.Sum256(payload)
	if fmt.Sprintf("%x", digest) != persisted.PayloadSHA256 {
		return nil, series.ErrInvalidSeries
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, series.ErrInvalidSeries
	}
	raw, readErr := io.ReadAll(io.LimitReader(reader, maxSeriesJSONBytes+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || len(raw) > maxSeriesJSONBytes {
		return nil, series.ErrInvalidSeries
	}
	var value series.Series
	if err := json.Unmarshal(raw, &value); err != nil || value.SpaceID != id || value.Slug != persisted.Slug || validatePersistentSeries(&value) != nil {
		return nil, series.ErrInvalidSeries
	}
	return &value, nil
}

type seriesGetter interface {
	Get(context.Context, record.Record) error
}

func loadSeries(ctx context.Context, getter seriesGetter, id series.SpaceID) (*series.Series, persistedSeriesRecord, error) {
	if id == "" || record.ValidateStringID(string(id)) != nil {
		return nil, persistedSeriesRecord{}, series.ErrInvalidSeries
	}
	entry := newPersistedSeriesEntry(id)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedSeriesRecord{}, series.ErrSeriesNotFound
		}
		return nil, persistedSeriesRecord{}, err
	}
	persisted := *entry.Data
	if persisted.SchemaVersion != persistedSeriesSchemaVersion || persisted.Encoding != persistedCompetitionEncoding ||
		persisted.ChunkCount < 1 || persisted.ChunkCount > maxPersistedSeriesChunks ||
		persisted.PayloadSize < 1 || persisted.PayloadSize > persisted.ChunkCount*persistedSeriesChunkSize ||
		persisted.PayloadSize <= (persisted.ChunkCount-1)*persistedSeriesChunkSize ||
		len(persisted.PayloadSHA256) != sha256.Size*2 || persisted.Slug == "" {
		return nil, persistedSeriesRecord{}, series.ErrInvalidSeries
	}
	chunks := make([][]byte, persisted.ChunkCount)
	for i := range chunks {
		chunk := newPersistedSeriesChunkEntry(id, i)
		if err := getter.Get(ctx, chunk.Record); err != nil {
			return nil, persistedSeriesRecord{}, err
		}
		chunks[i] = append([]byte(nil), chunk.Data.Data...)
	}
	value, err := decodeSeries(id, persisted, chunks)
	return value, persisted, err
}

func (r *Repository) CreateSeries(ctx context.Context, value *series.Series) error {
	return r.createSeries(ctx, value)
}

// CreateSeries is intentionally exposed under a distinct name to keep the
// pre-existing competition Repository interface source compatible. SeriesRepository
// returns the same adapter through NewSeriesRepository below.
func (r *Repository) createSeries(ctx context.Context, value *series.Series) error {
	persisted, chunks, err := encodeSeries(value)
	if err != nil {
		return err
	}
	if r == nil || r.DB == nil {
		return series.ErrPortNotConfigured
	}
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if existing, _, getErr := loadSeries(ctx, tx, value.SpaceID); getErr == nil && existing != nil {
			return series.ErrSeriesAlreadyExists
		} else if getErr != nil && getErr != series.ErrSeriesNotFound {
			return getErr
		}
		slug := newPersistedSeriesSlugEntry(value.Slug)
		if err := tx.Get(ctx, slug.Record); err == nil {
			if slug.Data.SpaceID != value.SpaceID {
				return series.ErrSeriesSlugTaken
			}
			return series.ErrSeriesAlreadyExists
		} else if !record.IsNotFound(err) {
			return err
		}
		manifest := newPersistedSeriesCatalogueManifestEntry()
		manifestExists := true
		if err := tx.Get(ctx, manifest.Record); err != nil {
			if !record.IsNotFound(err) {
				return err
			}
			manifestExists = false
		}
		if !validSeriesCatalogueManifest(manifest.Data) {
			return series.ErrInvalidSeries
		}
		pageIndex := manifest.Data.PageCount - 1
		pageExists := pageIndex >= 0
		var page persistedSeriesCataloguePageEntry
		if pageExists {
			page = newPersistedSeriesCataloguePageEntry(pageIndex)
			if err := tx.Get(ctx, page.Record); err != nil {
				return err
			}
			if !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) {
				return series.ErrInvalidSeries
			}
			for _, id := range page.Data.SpaceIDs {
				if id == value.SpaceID {
					return series.ErrSeriesAlreadyExists
				}
			}
		}
		if !pageExists || len(page.Data.SpaceIDs) == seriesCataloguePageSize {
			if manifest.Data.PageCount >= maxSeriesCataloguePages {
				return series.ErrInvalidSeries
			}
			pageIndex = manifest.Data.PageCount
			page = newPersistedSeriesCataloguePageEntry(pageIndex)
			manifest.Data.PageCount++
			pageExists = false
		}
		catalogueEntry, err := series.CatalogueEntry(value)
		if err != nil {
			return err
		}
		persisted.CatalogueOrdinal = manifest.Data.EntryCount
		entry := newPersistedSeriesEntry(value.SpaceID)
		*entry.Data = persisted
		if err := tx.Insert(ctx, entry.Record); err != nil {
			return err
		}
		for i, data := range chunks {
			chunk := newPersistedSeriesChunkEntry(value.SpaceID, i)
			chunk.Data.Data = data
			if err := tx.Insert(ctx, chunk.Record); err != nil {
				return err
			}
		}
		slug.Data.SpaceID = value.SpaceID
		if err := tx.Insert(ctx, slug.Record); err != nil {
			return err
		}
		page.Data.SpaceIDs = append(page.Data.SpaceIDs, value.SpaceID)
		page.Data.Entries = append(page.Data.Entries, catalogueEntry)
		manifest.Data.EntryCount++
		if pageExists {
			if err := tx.Set(ctx, page.Record); err != nil {
				return err
			}
		} else if err := tx.Insert(ctx, page.Record); err != nil {
			return err
		}
		if manifestExists {
			return tx.Set(ctx, manifest.Record)
		}
		return tx.Insert(ctx, manifest.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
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
	if r == nil || r.DB == nil {
		return nil, false, series.ErrPortNotConfigured
	}
	persisted, chunks, err := encodeSeries(value)
	if err != nil {
		return nil, false, err
	}
	catalogueEntry, err := series.CatalogueEntry(value)
	if err != nil {
		return nil, false, err
	}
	observedAt := r.referenceBootstrapNow()
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created = nil, false
		if !series.ValidSeriesCatalogueBootstrapCandidateAt(value, receipt, observedAt) ||
			r.validateReferenceBootstrapAuthority(txCtx, tx, receipt.Authority, observedAt) != nil {
			return series.ErrInvalidSeries
		}

		receiptEntry := newPersistedSeriesCatalogueBootstrapReceiptEntry(value.SpaceID)
		receiptExists := false
		if getErr := tx.Get(txCtx, receiptEntry.Record); getErr == nil {
			receiptExists = true
			if !validPersistedSeriesCatalogueBootstrapReceipt(*receiptEntry.Data, value.SpaceID) {
				return series.ErrInvalidSeries
			}
		} else if !record.IsNotFound(getErr) {
			return getErr
		}

		existing, existingPersisted, getErr := loadSeries(txCtx, tx, value.SpaceID)
		seriesExists := getErr == nil
		if getErr != nil && getErr != series.ErrSeriesNotFound {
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
		slugExists := false
		if getErr := tx.Get(txCtx, slug.Record); getErr == nil {
			slugExists = true
			if slug.Data.SpaceID == "" {
				return series.ErrInvalidSeries
			}
		} else if !record.IsNotFound(getErr) {
			return getErr
		}

		manifest := newPersistedSeriesCatalogueManifestEntry()
		manifestExists := false
		if getErr := tx.Get(txCtx, manifest.Record); getErr == nil {
			manifestExists = true
			if !validSeriesCatalogueManifest(manifest.Data) {
				return series.ErrInvalidSeries
			}
		} else if !record.IsNotFound(getErr) {
			return getErr
		}

		if seriesExists {
			if !slugExists || slug.Data.SpaceID != value.SpaceID || !manifestExists ||
				existingPersisted.CatalogueOrdinal < 0 || existingPersisted.CatalogueOrdinal >= manifest.Data.EntryCount {
				return series.ErrInvalidSeries
			}
			pageIndex := existingPersisted.CatalogueOrdinal / seriesCataloguePageSize
			pageOffset := existingPersisted.CatalogueOrdinal % seriesCataloguePageSize
			page := newPersistedSeriesCataloguePageEntry(pageIndex)
			if getErr := tx.Get(txCtx, page.Record); getErr != nil ||
				!validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) ||
				page.Data.SpaceIDs[pageOffset] != value.SpaceID {
				if getErr != nil && !record.IsNotFound(getErr) {
					return getErr
				}
				return series.ErrInvalidSeries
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
			stored, err = series.Clone(existing)
			return err
		}

		if slugExists {
			if slug.Data.SpaceID != value.SpaceID {
				return series.ErrSeriesSlugTaken
			}
			return series.ErrInvalidSeries // slug index without its aggregate
		}
		if !manifestExists {
			manifest.Data.PageCount, manifest.Data.EntryCount = 0, 0
		}
		pageIndex := manifest.Data.PageCount - 1
		pageExists := pageIndex >= 0
		var page persistedSeriesCataloguePageEntry
		if pageExists {
			page = newPersistedSeriesCataloguePageEntry(pageIndex)
			if getErr := tx.Get(txCtx, page.Record); getErr != nil {
				if record.IsNotFound(getErr) {
					return series.ErrInvalidSeries
				}
				return getErr
			}
			if !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) {
				return series.ErrInvalidSeries
			}
			for _, id := range page.Data.SpaceIDs {
				if id == value.SpaceID {
					return series.ErrInvalidSeries
				}
			}
		}
		if !pageExists || len(page.Data.SpaceIDs) == seriesCataloguePageSize {
			if manifest.Data.PageCount >= maxSeriesCataloguePages {
				return series.ErrInvalidSeries
			}
			pageIndex = manifest.Data.PageCount
			page = newPersistedSeriesCataloguePageEntry(pageIndex)
			manifest.Data.PageCount++
			pageExists = false
		}

		persisted.CatalogueOrdinal = manifest.Data.EntryCount
		entry := newPersistedSeriesEntry(value.SpaceID)
		*entry.Data = persisted
		if insertErr := tx.Insert(txCtx, entry.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesAggregateWritePoint); hookErr != nil {
			return hookErr
		}
		for index, data := range chunks {
			chunk := newPersistedSeriesChunkEntry(value.SpaceID, index)
			chunk.Data.Data = data
			if insertErr := tx.Insert(txCtx, chunk.Record); insertErr != nil {
				return insertErr
			}
			if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesChunkWritePoint(index)); hookErr != nil {
				return hookErr
			}
		}
		slug.Data.SpaceID = value.SpaceID
		if insertErr := tx.Insert(txCtx, slug.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesSlugWritePoint); hookErr != nil {
			return hookErr
		}
		page.Data.SpaceIDs = append(page.Data.SpaceIDs, value.SpaceID)
		page.Data.Entries = append(page.Data.Entries, catalogueEntry)
		manifest.Data.EntryCount++
		if pageExists {
			if setErr := tx.Set(txCtx, page.Record); setErr != nil {
				return setErr
			}
		} else if insertErr := tx.Insert(txCtx, page.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesPageWritePoint); hookErr != nil {
			return hookErr
		}
		if manifestExists {
			if setErr := tx.Set(txCtx, manifest.Record); setErr != nil {
				return setErr
			}
		} else if insertErr := tx.Insert(txCtx, manifest.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterSeriesManifestWritePoint); hookErr != nil {
			return hookErr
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
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, false, err
	}
	return stored, created, nil
}

func (r *Repository) GetSeries(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	if r == nil || r.DB == nil {
		return nil, series.ErrPortNotConfigured
	}
	var result *series.Series
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		result, _, err = loadSeries(ctx, tx, id)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *Repository) GetSeriesBySlug(ctx context.Context, slugValue string) (*series.Series, error) {
	if slugValue == "" {
		return nil, series.ErrInvalidSeries
	}
	if r == nil || r.DB == nil {
		return nil, series.ErrPortNotConfigured
	}
	var result *series.Series
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		slug := newPersistedSeriesSlugEntry(slugValue)
		if err := tx.Get(ctx, slug.Record); err != nil {
			if record.IsNotFound(err) {
				return series.ErrSeriesNotFound
			}
			return err
		}
		if slug.Data.SpaceID == "" {
			return series.ErrInvalidSeries
		}
		var err error
		result, _, err = loadSeries(ctx, tx, slug.Data.SpaceID)
		if err == nil && result.Slug != slugValue {
			return series.ErrInvalidSeries
		}
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *Repository) ListSeries(ctx context.Context) ([]*series.Series, error) {
	if r == nil || r.DB == nil {
		return nil, series.ErrPortNotConfigured
	}
	values := make([]*series.Series, 0)
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a retried attempt cannot duplicate
		// entries appended by a prior aborted attempt.
		values = values[:0]
		manifest := newPersistedSeriesCatalogueManifestEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil {
			if record.IsNotFound(err) {
				return nil
			}
			return err
		}
		if !validSeriesCatalogueManifest(manifest.Data) {
			return series.ErrInvalidSeries
		}
		if manifest.Data.PageCount > maxLegacySeriesCatalogueListPages {
			return series.ErrInvalidSeries
		}
		for pageIndex := 0; pageIndex < manifest.Data.PageCount; pageIndex++ {
			page := newPersistedSeriesCataloguePageEntry(pageIndex)
			if err := tx.Get(ctx, page.Record); err != nil {
				return err
			}
			if !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) {
				return series.ErrInvalidSeries
			}
			for _, id := range page.Data.SpaceIDs {
				value, _, err := loadSeries(ctx, tx, id)
				if err != nil {
					return err
				}
				values = append(values, value)
			}
		}
		sort.Slice(values, func(i, j int) bool { return values[i].SpaceID < values[j].SpaceID })
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return values, err
}

// ListSeriesPage reads exactly one bounded identifier page and its Series
// aggregates. It is the queryable catalogue seam for public callers; unlike
// ListSeries it never scans a catalogue-sized transaction.
func (r *Repository) ListSeriesPage(ctx context.Context, pageIndex int) ([]*series.Series, bool, error) {
	if r == nil || r.DB == nil || pageIndex < 0 {
		return nil, false, series.ErrInvalidSeries
	}
	values := make([]*series.Series, 0, seriesCataloguePageSize)
	hasNext := false
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a retried attempt cannot duplicate
		// entries or carry over a stale hasNext from a prior aborted attempt.
		values = values[:0]
		hasNext = false
		manifest := newPersistedSeriesCatalogueManifestEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil {
			if record.IsNotFound(err) {
				return nil
			}
			return err
		}
		if !validSeriesCatalogueManifest(manifest.Data) {
			return series.ErrInvalidSeries
		}
		if pageIndex >= manifest.Data.PageCount {
			return nil
		}
		page := newPersistedSeriesCataloguePageEntry(pageIndex)
		if err := tx.Get(ctx, page.Record); err != nil {
			return err
		}
		if !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) {
			return series.ErrInvalidSeries
		}
		for _, id := range page.Data.SpaceIDs {
			value, _, err := loadSeries(ctx, tx, id)
			if err != nil {
				return err
			}
			values = append(values, value)
		}
		sort.Slice(values, func(i, j int) bool { return values[i].SpaceID < values[j].SpaceID })
		hasNext = pageIndex+1 < manifest.Data.PageCount
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return values, hasNext, err
}

func (r *Repository) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	if r == nil || r.DB == nil {
		return series.SeriesCataloguePage{}, series.ErrPortNotConfigured
	}
	if limit < 1 || limit > series.MaxSeriesCataloguePageEntries {
		return series.SeriesCataloguePage{}, series.ErrInvalidCommand
	}
	offset, err := series.SeriesCatalogueCursorOffset(cursor)
	if err != nil {
		return series.SeriesCataloguePage{}, err
	}
	result := series.SeriesCataloguePage{Entries: make([]series.SeriesCatalogueEntry, 0, limit)}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a retried attempt cannot duplicate
		// entries or carry over a stale NextCursor from a prior aborted
		// attempt.
		result.Entries = result.Entries[:0]
		result.NextCursor = ""
		manifest := newPersistedSeriesCatalogueManifestEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil {
			if record.IsNotFound(err) {
				return nil
			}
			return err
		}
		if !validSeriesCatalogueManifest(manifest.Data) {
			return series.ErrInvalidSeries
		}
		if offset > manifest.Data.EntryCount {
			return series.ErrInvalidCommand
		}
		end := min(offset+limit, manifest.Data.EntryCount)
		for current := offset; current < end; {
			pageIndex := current / seriesCataloguePageSize
			page := newPersistedSeriesCataloguePageEntry(pageIndex)
			if err := tx.Get(ctx, page.Record); err != nil {
				return err
			}
			if !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) {
				return series.ErrInvalidSeries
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
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return series.SeriesCataloguePage{}, err
	}
	return result, nil
}

func (r *Repository) UpdateSeries(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	if update == nil {
		return nil, series.ErrInvalidCommand
	}
	if r == nil || r.DB == nil {
		return nil, series.ErrPortNotConfigured
	}
	var result *series.Series
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		current, previous, err := loadSeries(ctx, tx, id)
		if err != nil {
			return err
		}
		candidate, err := series.Clone(current)
		if err != nil {
			return err
		}
		if err := update(candidate); err != nil {
			return err
		}
		if candidate.SpaceID != id || candidate.Slug != current.Slug {
			return series.ErrInvalidSeries
		}
		persisted, chunks, err := encodeSeries(candidate)
		if err != nil {
			return err
		}
		persisted.CatalogueOrdinal = previous.CatalogueOrdinal
		catalogueEntry, err := series.CatalogueEntry(candidate)
		if err != nil {
			return err
		}
		manifest := newPersistedSeriesCatalogueManifestEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil || !validSeriesCatalogueManifest(manifest.Data) || previous.CatalogueOrdinal < 0 || previous.CatalogueOrdinal >= manifest.Data.EntryCount {
			return series.ErrInvalidSeries
		}
		pageIndex := previous.CatalogueOrdinal / seriesCataloguePageSize
		pageOffset := previous.CatalogueOrdinal % seriesCataloguePageSize
		page := newPersistedSeriesCataloguePageEntry(pageIndex)
		if err := tx.Get(ctx, page.Record); err != nil || !validSeriesCataloguePage(page.Data, pageIndex, manifest.Data.EntryCount) || page.Data.SpaceIDs[pageOffset] != id {
			return series.ErrInvalidSeries
		}
		page.Data.Entries[pageOffset] = catalogueEntry
		if err := tx.Set(ctx, page.Record); err != nil {
			return err
		}
		entry := newPersistedSeriesEntry(id)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for i, data := range chunks {
			chunk := newPersistedSeriesChunkEntry(id, i)
			chunk.Data.Data = data
			if err := tx.Set(ctx, chunk.Record); err != nil {
				return err
			}
		}
		for i := len(chunks); i < previous.ChunkCount; i++ {
			if err := tx.Delete(ctx, seriesChunkKey(id, i)); err != nil {
				return err
			}
		}
		result, err = series.Clone(candidate)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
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
func (r *SeriesRepository) Create(ctx context.Context, value *series.Series) error {
	if r == nil {
		return series.ErrPortNotConfigured
	}
	return r.repository.createSeries(ctx, value)
}
func (r *SeriesRepository) EnsureSeriesCatalogueBootstrap(ctx context.Context, value *series.Series, receipt series.SeriesCatalogueBootstrapReceipt) (*series.Series, bool, error) {
	if r == nil || r.repository == nil {
		return nil, false, series.ErrPortNotConfigured
	}
	return r.repository.EnsureSeriesCatalogueBootstrap(ctx, value, receipt)
}
func (r *SeriesRepository) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	if r == nil {
		return nil, series.ErrPortNotConfigured
	}
	return r.repository.GetSeries(ctx, id)
}
func (r *SeriesRepository) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	if r == nil {
		return nil, series.ErrPortNotConfigured
	}
	return r.repository.GetSeriesBySlug(ctx, slug)
}
func (r *SeriesRepository) List(ctx context.Context) ([]*series.Series, error) {
	if r == nil {
		return nil, series.ErrPortNotConfigured
	}
	return r.repository.ListSeries(ctx)
}
func (r *SeriesRepository) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	if r == nil || r.repository == nil {
		return series.SeriesCataloguePage{}, series.ErrPortNotConfigured
	}
	return r.repository.ListSeriesCataloguePage(ctx, cursor, limit)
}
func (r *SeriesRepository) ScanPrivateDataRedactionDue(ctx context.Context, before time.Time, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionScan, error) {
	if r == nil || r.repository == nil {
		return series.PrivateDataRedactionScan{}, series.ErrPortNotConfigured
	}
	return series.ScanPrivateDataRedactionDueFromSource(ctx, r, before, cursor, limit)
}
func (r *SeriesRepository) Update(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	if r == nil {
		return nil, series.ErrPortNotConfigured
	}
	return r.repository.UpdateSeries(ctx, id, update)
}

var _ series.Repository = (*SeriesRepository)(nil)
var _ series.SeriesCatalogueBootstrapRepository = (*SeriesRepository)(nil)
