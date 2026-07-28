package dal4matchups

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/matchups/backend/matchups"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// These limits keep every Firestore document substantially below 1 MiB and
// every transaction below the provider's 500-write limit. Owner history is a
// deliberately bounded, checked index: exceeding it fails the creating
// command rather than silently truncating ListDrafts.
const (
	draftsCollection             = "drafts"
	draftSlotsCollection         = "draftSlots"
	draftStartReceiptsCollection = "draftStartReceipts"
	draftOwnersCollection        = "draftOwners"
	draftOwnerPagesCollection    = "pages"
	draftPayloadSchemaVersion    = 1
	draftOwnerSchemaVersion      = 1
	draftPayloadEncoding         = "json+gzip"
	persistedDraftChunkSize      = 192 * 1024
	maxPersistedDraftChunks      = 8
	maxDraftJSONBytes            = 2 * 1024 * 1024
	maxDraftsPerOwnerPage        = 24
	maxOwnerListRetries          = 4
	maxDraftTransactionRetries   = 24
	beforeCommit                 = "before-commit"
	responseAfterCommit          = "response-after-commit"
)

// Failure point names identify the exact physical transactional operation.
// Indexed chunk points stay stable across retries and make conformance able to
// fail after an earlier staged write instead of only at logical boundaries.
func beforeWrite(recordKind, operation string) string {
	return "before-write:" + recordKind + ":" + operation
}

func beforeIndexedWrite(recordKind, operation string, index int) string {
	return fmt.Sprintf("before-write:%s:%s:%06d", recordKind, operation, index)
}

func draftManifestSetPoint() string       { return beforeWrite("draft-manifest", "set") }
func draftChunkSetPoint(index int) string { return beforeIndexedWrite("draft-chunk", "set", index) }
func draftChunkDeletePoint(index int) string {
	return beforeIndexedWrite("draft-chunk", "delete", index)
}
func draftSlotSetPoint() string            { return beforeWrite("primary-slot", "set") }
func draftSlotDeletePoint() string         { return beforeWrite("primary-slot", "delete") }
func draftReceiptManifestSetPoint() string { return beforeWrite("start-receipt-manifest", "set") }
func draftReceiptChunkSetPoint(index int) string {
	return beforeIndexedWrite("start-receipt-chunk", "set", index)
}
func submittedCompetitionManifestSetPoint() string { return beforeWrite("competition-manifest", "set") }
func submittedCompetitionChunkSetPoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "set", index)
}
func competitionChunkDeletePoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "delete", index)
}
func draftOwnerPageManifestSetPoint() string { return beforeWrite("owner-page-manifest", "set") }
func draftOwnerPageChunkSetPoint(index int) string {
	return beforeIndexedWrite("owner-page-chunk", "set", index)
}
func draftOwnerIndexSetPoint() string        { return beforeWrite("owner-index", "set") }
func competitionManifestInsertPoint() string { return beforeWrite("competition-manifest", "insert") }
func competitionChunkInsertPoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "insert", index)
}

type persistedDraftPayload struct {
	SchemaVersion int    `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding      string `json:"encoding" firestore:"encoding"`
	ChunkCount    int    `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize   int    `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256 string `json:"payloadSHA256" firestore:"payloadSHA256"`
}

type persistedDraftChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

// Every hashed storage key repeats its natural-key fields. This makes a hash
// collision or a copied/corrupt document fail closed before it is acted on.
type persistedDraftRecord struct {
	persistedDraftPayload
	DraftID      matchups.DraftID `json:"draftID" firestore:"draftID"`
	OwnerSubject string           `json:"ownerSubject" firestore:"ownerSubject"`
	OwnerSpaceID matchups.SpaceID `json:"ownerSpaceID" firestore:"ownerSpaceID"`
	GameID       string           `json:"gameID" firestore:"gameID"`
	OwnerPage    int              `json:"ownerPage" firestore:"ownerPage"`
}

type persistedDraftSlot struct {
	Subject string           `json:"subject" firestore:"subject"`
	SpaceID matchups.SpaceID `json:"spaceID" firestore:"spaceID"`
	GameID  string           `json:"gameID" firestore:"gameID"`
	DraftID matchups.DraftID `json:"draftID" firestore:"draftID"`
}

type persistedDraftStartReceipt struct {
	persistedDraftPayload
	Subject   string           `json:"subject" firestore:"subject"`
	SpaceID   matchups.SpaceID `json:"spaceID" firestore:"spaceID"`
	GameID    string           `json:"gameID" firestore:"gameID"`
	CommandID string           `json:"commandID" firestore:"commandID"`
}

type persistedDraftOwnerIndex struct {
	SchemaVersion int              `json:"schemaVersion" firestore:"schemaVersion"`
	Subject       string           `json:"subject" firestore:"subject"`
	SpaceID       matchups.SpaceID `json:"spaceID" firestore:"spaceID"`
	PageCount     int              `json:"pageCount" firestore:"pageCount"`
	DraftCount    int64            `json:"draftCount" firestore:"draftCount"`
	Revision      int64            `json:"revision" firestore:"revision"`
}

type persistedDraftOwnerPage struct {
	persistedDraftPayload
	Subject    string           `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID `json:"spaceID" firestore:"spaceID"`
	PageNumber int              `json:"pageNumber" firestore:"pageNumber"`
}

type persistedDraftRecordEntry = record.DataWithID[string, *persistedDraftRecord]
type persistedDraftSlotEntry = record.DataWithID[string, *persistedDraftSlot]
type persistedDraftStartReceiptEntry = record.DataWithID[string, *persistedDraftStartReceipt]
type persistedDraftOwnerIndexEntry = record.DataWithID[string, *persistedDraftOwnerIndex]
type persistedDraftOwnerPageEntry = record.DataWithID[string, *persistedDraftOwnerPage]

func hashedDraftStorageID(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func draftKey(draftID matchups.DraftID) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftsCollection, hashedDraftStorageID("draft", string(draftID)))
}

func draftChildKey(draftID matchups.DraftID, collection string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftKey(draftID), collection, fmt.Sprintf("%06d", index))
}

func draftSlotKey(principal matchups.DraftPrincipal, gameID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftSlotsCollection,
		hashedDraftStorageID("slot", principal.Subject, string(principal.SpaceID), gameID))
}

func draftStartReceiptKey(principal matchups.DraftPrincipal, gameID, commandID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftStartReceiptsCollection,
		hashedDraftStorageID("start-receipt", principal.Subject, string(principal.SpaceID), gameID, commandID))
}

func draftStartReceiptChunkKey(principal matchups.DraftPrincipal, gameID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftStartReceiptKey(principal, gameID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftOwnerIndexKey(principal matchups.DraftPrincipal) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftOwnersCollection,
		hashedDraftStorageID("owner", principal.Subject, string(principal.SpaceID)))
}

func draftOwnerPageKey(principal matchups.DraftPrincipal, pageNumber int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerIndexKey(principal),
		draftOwnerPagesCollection,
		fmt.Sprintf("%06d", pageNumber),
	)
}

func draftOwnerPageChunkKey(principal matchups.DraftPrincipal, pageNumber, index int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerPageKey(principal, pageNumber),
		chunksCollection,
		fmt.Sprintf("%06d", index),
	)
}

func newPersistedDraftEntry(id matchups.DraftID) persistedDraftRecordEntry {
	return record.NewDataWithID(string(id), draftKey(id), new(persistedDraftRecord))
}

func newPersistedDraftSlotEntry(principal matchups.DraftPrincipal, gameID string) persistedDraftSlotEntry {
	return record.NewDataWithID(hashedDraftStorageID("slot", principal.Subject, string(principal.SpaceID), gameID), draftSlotKey(principal, gameID), new(persistedDraftSlot))
}

func newPersistedDraftStartReceiptEntry(principal matchups.DraftPrincipal, gameID, commandID string) persistedDraftStartReceiptEntry {
	return record.NewDataWithID(hashedDraftStorageID("start-receipt", principal.Subject, string(principal.SpaceID), gameID, commandID), draftStartReceiptKey(principal, gameID, commandID), new(persistedDraftStartReceipt))
}

func newPersistedDraftOwnerIndexEntry(principal matchups.DraftPrincipal) persistedDraftOwnerIndexEntry {
	return record.NewDataWithID(hashedDraftStorageID("owner", principal.Subject, string(principal.SpaceID)), draftOwnerIndexKey(principal), new(persistedDraftOwnerIndex))
}

func newPersistedDraftOwnerPageEntry(principal matchups.DraftPrincipal, pageNumber int) persistedDraftOwnerPageEntry {
	return record.NewDataWithID(
		fmt.Sprintf("%06d", pageNumber),
		draftOwnerPageKey(principal, pageNumber),
		new(persistedDraftOwnerPage),
	)
}

func encodeDraftPayload(value any, maxJSONBytes int) (persistedDraftPayload, [][]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return persistedDraftPayload{}, nil, err
	}
	if len(raw) == 0 || len(raw) > maxJSONBytes {
		return persistedDraftPayload{}, nil, matchups.ErrInvalidDraft
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		return persistedDraftPayload{}, nil, err
	}
	if err := writer.Close(); err != nil {
		return persistedDraftPayload{}, nil, err
	}
	payload := compressed.Bytes()
	count := (len(payload) + persistedDraftChunkSize - 1) / persistedDraftChunkSize
	if count < 1 || count > maxPersistedDraftChunks {
		return persistedDraftPayload{}, nil, matchups.ErrInvalidDraft
	}
	chunks := make([][]byte, count)
	for index := range chunks {
		start := index * persistedDraftChunkSize
		end := min(start+persistedDraftChunkSize, len(payload))
		chunks[index] = append([]byte(nil), payload[start:end]...)
	}
	sum := sha256.Sum256(payload)
	return persistedDraftPayload{SchemaVersion: draftPayloadSchemaVersion, Encoding: draftPayloadEncoding, ChunkCount: count, PayloadSize: len(payload), PayloadSHA256: hex.EncodeToString(sum[:])}, chunks, nil
}

func decodeDraftPayload(manifest persistedDraftPayload, chunks [][]byte, maxJSONBytes int, target any) error {
	if manifest.SchemaVersion != draftPayloadSchemaVersion || manifest.Encoding != draftPayloadEncoding ||
		manifest.ChunkCount < 1 || manifest.ChunkCount > maxPersistedDraftChunks ||
		manifest.ChunkCount != len(chunks) || manifest.PayloadSize < 1 ||
		manifest.PayloadSize > manifest.ChunkCount*persistedDraftChunkSize ||
		manifest.PayloadSize <= (manifest.ChunkCount-1)*persistedDraftChunkSize ||
		len(manifest.PayloadSHA256) != sha256.Size*2 {
		return matchups.ErrInvalidDraft
	}
	payload := make([]byte, 0, manifest.PayloadSize)
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedDraftChunkSize || (index < len(chunks)-1 && len(chunk) != persistedDraftChunkSize) {
			return matchups.ErrInvalidDraft
		}
		payload = append(payload, chunk...)
	}
	if len(payload) != manifest.PayloadSize {
		return matchups.ErrInvalidDraft
	}
	sum := sha256.Sum256(payload)
	if hex.EncodeToString(sum[:]) != manifest.PayloadSHA256 {
		return matchups.ErrInvalidDraft
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return matchups.ErrInvalidDraft
	}
	raw, readErr := io.ReadAll(io.LimitReader(reader, int64(maxJSONBytes)+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || len(raw) == 0 || len(raw) > maxJSONBytes || json.Unmarshal(raw, target) != nil {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func getDraftChunks(ctx context.Context, getter competitionGetter, parent func(int) *record.Key, count int) ([][]byte, error) {
	if count < 1 || count > maxPersistedDraftChunks {
		return nil, matchups.ErrInvalidDraft
	}
	chunks := make([][]byte, count)
	for index := range chunks {
		entry := record.NewDataWithID(fmt.Sprintf("%06d", index), parent(index), new(persistedDraftChunk))
		if err := getter.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return nil, matchups.ErrInvalidDraft
			}
			return nil, err
		}
		chunks[index] = append([]byte(nil), entry.Data.Data...)
	}
	return chunks, nil
}

func loadDraft(ctx context.Context, getter competitionGetter, id matchups.DraftID) (*matchups.Draft, persistedDraftRecord, error) {
	if err := matchups.ValidateDraftID(id); err != nil {
		return nil, persistedDraftRecord{}, err
	}
	entry := newPersistedDraftEntry(id)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftRecord{}, matchups.ErrDraftNotFound
		}
		return nil, persistedDraftRecord{}, err
	}
	persisted := *entry.Data
	if persisted.DraftID != id || persisted.OwnerPage < 0 {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftChildKey(id, chunksCollection, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftRecord{}, err
	}
	var draft matchups.Draft
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, maxDraftJSONBytes, &draft); err != nil || draft.Validate() != nil ||
		draft.ID != id || draft.OwnerSubject != persisted.OwnerSubject || draft.OwnerSpaceID != persisted.OwnerSpaceID || draft.GameID != persisted.GameID {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	return &draft, persisted, nil
}

func loadDraftSlot(ctx context.Context, getter competitionGetter, principal matchups.DraftPrincipal, gameID string) (*persistedDraftSlot, error) {
	entry := newPersistedDraftSlotEntry(principal, gameID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if entry.Data.Subject != principal.Subject || entry.Data.SpaceID != principal.SpaceID || entry.Data.GameID != gameID || matchups.ValidateDraftID(entry.Data.DraftID) != nil {
		return nil, matchups.ErrInvalidDraft
	}
	return entry.Data, nil
}

func loadDraftStartReceipt(ctx context.Context, getter competitionGetter, principal matchups.DraftPrincipal, gameID, commandID string) (*matchups.DraftStartReceipt, persistedDraftStartReceipt, error) {
	entry := newPersistedDraftStartReceiptEntry(principal, gameID, commandID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftStartReceipt{}, nil
		}
		return nil, persistedDraftStartReceipt{}, err
	}
	persisted := *entry.Data
	if persisted.Subject != principal.Subject || persisted.SpaceID != principal.SpaceID || persisted.GameID != gameID || persisted.CommandID != commandID {
		return nil, persistedDraftStartReceipt{}, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftStartReceiptChunkKey(principal, gameID, commandID, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftStartReceipt{}, err
	}
	var receipt matchups.DraftStartReceipt
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &receipt); err != nil ||
		matchups.ValidateStoredDraftStartReceipt(principal, gameID, receipt) != nil {
		return nil, persistedDraftStartReceipt{}, matchups.ErrInvalidDraft
	}
	return &receipt, persisted, nil
}

func loadDraftOwnerIndex(ctx context.Context, getter competitionGetter, principal matchups.DraftPrincipal) (persistedDraftOwnerIndex, bool, error) {
	entry := newPersistedDraftOwnerIndexEntry(principal)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return persistedDraftOwnerIndex{}, false, nil
		}
		return persistedDraftOwnerIndex{}, false, err
	}
	persisted := *entry.Data
	if persisted.SchemaVersion != draftOwnerSchemaVersion ||
		persisted.Subject != principal.Subject ||
		persisted.SpaceID != principal.SpaceID ||
		persisted.PageCount < 1 ||
		persisted.DraftCount < 1 ||
		persisted.Revision < 1 ||
		persisted.DraftCount > int64(persisted.PageCount)*int64(maxDraftsPerOwnerPage) ||
		persisted.DraftCount <= int64(persisted.PageCount-1)*int64(maxDraftsPerOwnerPage) {
		return persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
	}
	return persisted, true, nil
}

func loadDraftOwnerPage(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftPrincipal,
	pageNumber int,
) ([]matchups.DraftID, persistedDraftOwnerPage, bool, error) {
	if pageNumber < 0 {
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
	}
	entry := newPersistedDraftOwnerPageEntry(principal, pageNumber)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftOwnerPage{}, false, nil
		}
		return nil, persistedDraftOwnerPage{}, false, err
	}
	persisted := *entry.Data
	if persisted.Subject != principal.Subject ||
		persisted.SpaceID != principal.SpaceID ||
		persisted.PageNumber != pageNumber {
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftOwnerPageChunkKey(principal, pageNumber, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftOwnerPage{}, false, err
	}
	var ids []matchups.DraftID
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &ids); err != nil ||
		len(ids) < 1 ||
		len(ids) > maxDraftsPerOwnerPage {
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
	}
	seen := make(map[matchups.DraftID]struct{}, len(ids))
	for _, id := range ids {
		if matchups.ValidateDraftID(id) != nil {
			return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
		}
		if _, exists := seen[id]; exists {
			return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
		}
		seen[id] = struct{}{}
	}
	return ids, persisted, true, nil
}

func (r *Repository) failDraft(point string) error {
	if r.draftFailureHook == nil {
		return nil
	}
	return r.draftFailureHook(point)
}

func (r *Repository) finishDraftCommit() error { return r.failDraft(beforeCommit) }

// runDraftReadwriteTransaction absorbs the retryable contention that can
// remain after Firestore's own transaction retries. Start/resume is a normal
// user command, not a best-effort operation: every concurrent caller must
// receive the winning primary draft rather than an exposed ABORTED response.
func (r *Repository) runDraftReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker) error {
	for attempt := 0; ; attempt++ {
		err := r.DB.RunReadwriteTransaction(
			ctx,
			worker,
			dal.TxWithIsolationLevel(dal.TxSerializable),
			dal.TxWithAttempts(1),
		)
		if err == nil || !isRetryableDraftContention(err) || attempt+1 >= maxDraftTransactionRetries {
			return err
		}
		delay := time.Duration(attempt+1) * 5 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isRetryableDraftContention(err error) bool {
	return status.Code(err) == codes.Aborted
}

// finishDraftResponse runs the uncertain-response hook after the database has
// confirmed commit. A simulated lost response takes precedence over a semantic
// post-commit error; a retry then observes the already-committed state.
func (r *Repository) finishDraftResponse(postCommitErr error) error {
	if err := r.failDraft(responseAfterCommit); err != nil {
		return err
	}
	return postCommitErr
}

func writeDraft(ctx context.Context, tx dal.ReadwriteTransaction, draft *matchups.Draft, previous persistedDraftRecord, hasPrevious bool, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		return err
	}
	entry := newPersistedDraftEntry(draft.ID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.DraftID, entry.Data.OwnerSubject, entry.Data.OwnerSpaceID, entry.Data.GameID = draft.ID, draft.OwnerSubject, draft.OwnerSpaceID, draft.GameID
	entry.Data.OwnerPage = previous.OwnerPage
	if err := hook(draftManifestSetPoint()); err != nil {
		return err
	}
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftChildKey(draft.ID, chunksCollection, index), &persistedDraftChunk{Data: data})
		if err := hook(draftChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	if hasPrevious {
		for index := len(chunks); index < previous.ChunkCount; index++ {
			if err := hook(draftChunkDeletePoint(index)); err != nil {
				return err
			}
			if err := tx.Delete(ctx, draftChildKey(draft.ID, chunksCollection, index)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, id matchups.DraftID, hook func(string) error) error {
	if err := hook(draftSlotSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftSlotEntry(principal, gameID)
	*entry.Data = persistedDraftSlot{Subject: principal.Subject, SpaceID: principal.SpaceID, GameID: gameID, DraftID: id}
	return tx.Set(ctx, entry.Record)
}

func deleteDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, hook func(string) error) error {
	if err := hook(draftSlotDeletePoint()); err != nil {
		return err
	}
	return tx.Delete(ctx, draftSlotKey(principal, gameID))
}

func writeDraftStartReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, receipt matchups.DraftStartReceipt, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(receipt, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftReceiptManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftStartReceiptEntry(principal, gameID, receipt.CommandID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.GameID, entry.Data.CommandID = principal.Subject, principal.SpaceID, gameID, receipt.CommandID
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftStartReceiptChunkKey(principal, gameID, receipt.CommandID, index), &persistedDraftChunk{Data: data})
		if err := hook(draftReceiptChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeSubmittedCompetition(ctx context.Context, tx dal.ReadwriteTransaction, draftID matchups.DraftID, competition *matchups.Competition, hook func(string) error) error {
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return err
	}
	persisted.SourceDraftID = draftID
	entry := newPersistedCompetitionEntry(competition.ID)
	*entry.Data = persisted
	if err := hook(submittedCompetitionManifestSetPoint()); err != nil {
		return err
	}
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := newPersistedCompetitionChunkEntry(competition.ID, index)
		chunk.Data.Data = data
		if err := hook(submittedCompetitionChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftOwnerPage(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal matchups.DraftPrincipal,
	pageNumber int,
	ids []matchups.DraftID,
	previous persistedDraftOwnerPage,
	hasPrevious bool,
	hook func(string) error,
) error {
	manifest, chunks, err := encodeDraftPayload(ids, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftOwnerPageManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftOwnerPageEntry(principal, pageNumber)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.PageNumber = principal.Subject, principal.SpaceID, pageNumber
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(
			fmt.Sprintf("%06d", index),
			draftOwnerPageChunkKey(principal, pageNumber, index),
			&persistedDraftChunk{Data: data},
		)
		if err := hook(draftOwnerPageChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	// Owner pages have a single reachable physical chunk. A valid page holds at
	// most maxDraftsPerOwnerPage safe draft IDs, while its encoded JSON is capped
	// at 64 KiB and a persistence chunk is 192 KiB. Consequently a valid prior
	// page cannot have a stale chunk to delete; advertising such a hook would
	// claim an impossible public aggregate boundary.
	_ = previous
	_ = hasPrevious
	return nil
}

func writeDraftOwnerIndex(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal matchups.DraftPrincipal,
	index persistedDraftOwnerIndex,
	hook func(string) error,
) error {
	if err := hook(draftOwnerIndexSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftOwnerIndexEntry(principal)
	*entry.Data = index
	return tx.Set(ctx, entry.Record)
}

func validDraftCall(principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) error {
	if now.IsZero() || matchups.ValidateDraftPrincipal(principal) != nil || matchups.ValidateDraftID(id) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

func ownsDraft(principal matchups.DraftPrincipal, draft *matchups.Draft) bool {
	return draft != nil && draft.OwnerSubject == principal.Subject && draft.OwnerSpaceID == principal.SpaceID
}

func ownerPageExpectedCount(index persistedDraftOwnerIndex, pageNumber int) int {
	if pageNumber < 0 || pageNumber >= index.PageCount {
		return 0
	}
	if pageNumber < index.PageCount-1 {
		return maxDraftsPerOwnerPage
	}
	return int(index.DraftCount) - (index.PageCount-1)*maxDraftsPerOwnerPage
}

func draftIDInPage(ids []matchups.DraftID, id matchups.DraftID) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func canonicalStartCommand(command matchups.StartOrResumeDraftCommand, draft *matchups.Draft) matchups.StartOrResumeDraftCommand {
	command.RulesetVersion = draft.RulesetVersion
	return command
}

func (r *Repository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (outcome matchups.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || matchups.ValidateStartOrResumeDraftCommand(command) != nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.StartOrResumeDraftOutcome{}
		postCommitErr = nil
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			draft, previous, err := loadDraft(ctx, tx, receipt.Outcome.DraftID)
			if err != nil || !ownsDraft(command.Principal, draft) || draft.GameID != command.GameID {
				return matchups.ErrCommandConflict
			}
			canonicalCommand := canonicalStartCommand(command, draft)
			if matchups.ValidateDraftStartReceipt(canonicalCommand, *receipt) != nil {
				return matchups.ErrCommandConflict
			}
			if draft.ExpireIfDue(now) {
				slot, slotErr := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
				if slotErr != nil {
					return slotErr
				}
				if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = matchups.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if draft.State == matchups.DraftStateExpired {
				postCommitErr = matchups.ErrDraftExpired
				return nil
			}
			outcome = receipt.Outcome
			outcome.Replayed = true
			return nil
		}

		slot, err := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
		if err != nil {
			return err
		}
		var current *matchups.Draft
		var currentPersisted persistedDraftRecord
		if slot != nil {
			current, currentPersisted, err = loadDraft(ctx, tx, slot.DraftID)
			if err != nil {
				return err
			}
			if !ownsDraft(command.Principal, current) || current.GameID != command.GameID {
				return matchups.ErrInvalidDraft
			}
		}
		candidate, _, candidateErr := loadDraft(ctx, tx, command.DraftID)
		if candidateErr != nil && candidateErr != matchups.ErrDraftNotFound {
			return candidateErr
		}
		ownerIndex, hasOwner, err := loadDraftOwnerIndex(ctx, tx, command.Principal)
		if err != nil {
			return err
		}
		if current != nil {
			currentPage, _, found, err := loadDraftOwnerPage(ctx, tx, command.Principal, currentPersisted.OwnerPage)
			if err != nil {
				return err
			}
			if !hasOwner || !found ||
				currentPersisted.OwnerPage >= ownerIndex.PageCount ||
				len(currentPage) != ownerPageExpectedCount(ownerIndex, currentPersisted.OwnerPage) ||
				!draftIDInPage(currentPage, current.ID) {
				return matchups.ErrInvalidDraft
			}
		}

		if current != nil && !current.ExpireIfDue(now) && current.State == matchups.DraftStateActive {
			outcome = draftStartOutcome(current)
			if err := r.persistStart(ctx, tx, canonicalStartCommand(command, current), current, now); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}
		if candidate != nil {
			return matchups.ErrInvalidDraft
		}

		pageNumber := 0
		var pageIDs []matchups.DraftID
		var ownerPage persistedDraftOwnerPage
		var hasOwnerPage bool
		if hasOwner {
			pageNumber = ownerIndex.PageCount - 1
			pageIDs, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if !hasOwnerPage || len(pageIDs) != ownerPageExpectedCount(ownerIndex, pageNumber) {
				return matchups.ErrInvalidDraft
			}
			if len(pageIDs) == maxDraftsPerOwnerPage {
				pageNumber++
				_, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(
					ctx,
					tx,
					command.Principal,
					pageNumber,
				)
				if err != nil {
					return err
				}
				if hasOwnerPage {
					return matchups.ErrInvalidDraft
				}
				pageIDs = nil
			}
		} else {
			pageIDs, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if hasOwnerPage {
				return matchups.ErrInvalidDraft
			}
		}
		created, err := matchups.NewDraft(matchups.NewDraftInput{ID: command.DraftID, OwnerSubject: command.Principal.Subject, OwnerSpaceID: command.Principal.SpaceID, GameID: command.GameID, RulesetVersion: command.RulesetVersion, CreatedAt: now.UTC()})
		if err != nil {
			return err
		}
		// All required records (including any stale slot/draft and owner index)
		// have been read before the first write below.
		if current != nil {
			if err := writeDraft(ctx, tx, current, currentPersisted, true, r.failDraft); err != nil {
				return err
			}
			if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, r.failDraft); err != nil {
				return err
			}
		}
		if err := writeDraft(ctx, tx, created, persistedDraftRecord{OwnerPage: pageNumber}, false, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, command.Principal, command.GameID, created.ID, r.failDraft); err != nil {
			return err
		}
		pageIDs = append(pageIDs, created.ID)
		if err := writeDraftOwnerPage(ctx, tx, command.Principal, pageNumber, pageIDs, ownerPage, hasOwnerPage, r.failDraft); err != nil {
			return err
		}
		if !hasOwner {
			ownerIndex = persistedDraftOwnerIndex{
				SchemaVersion: draftOwnerSchemaVersion,
				Subject:       command.Principal.Subject,
				SpaceID:       command.Principal.SpaceID,
				PageCount:     1,
				DraftCount:    1,
				Revision:      1,
			}
		} else {
			if pageNumber == ownerIndex.PageCount {
				ownerIndex.PageCount++
			}
			ownerIndex.DraftCount++
			ownerIndex.Revision++
		}
		if err := writeDraftOwnerIndex(ctx, tx, command.Principal, ownerIndex, r.failDraft); err != nil {
			return err
		}
		outcome = draftStartOutcome(created)
		if err := r.persistStart(ctx, tx, canonicalStartCommand(command, created), created, now); err != nil {
			return err
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if err := r.finishDraftResponse(postCommitErr); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	return outcome, nil
}

// persistStart is only called after its target has been read/created and all
// other transaction records have been read. It never calls external code.
func (r *Repository) persistStart(ctx context.Context, tx dal.ReadwriteTransaction, command matchups.StartOrResumeDraftCommand, draft *matchups.Draft, now time.Time) error {
	payload, err := matchups.StartOrResumeDraftPayload(command)
	if err != nil {
		return err
	}
	fingerprint, err := matchups.StartOrResumeDraftFingerprint(command, payload)
	if err != nil {
		return err
	}
	outcome := draftStartOutcome(draft)
	// The caller assigns its durable result by re-reading the receipt on a
	// retry. Keep the semantic outcome in the receipt; response values are
	// populated by the small wrapper below to avoid tentative callback leakage.
	receipt := matchups.DraftStartReceipt{CommandID: command.CommandID, Fingerprint: fingerprint, CanonicalPayload: payload, Outcome: outcome, ProcessedAt: now.UTC()}
	if err := writeDraftStartReceipt(ctx, tx, command.Principal, command.GameID, receipt, r.failDraft); err != nil {
		return err
	}
	return nil
}

func draftStartOutcome(draft *matchups.Draft) matchups.StartOrResumeDraftOutcome {
	return matchups.StartOrResumeDraftOutcome{DraftID: draft.ID, AggregateVersion: draft.AggregateVersion, ContentRevision: draft.ContentRevision, ExpiresAt: draft.ExpiresAt}
}

func (r *Repository) GetDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) (result *matchups.Draft, err error) {
	if err := validDraftCall(principal, id, now); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		draft, previous, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return err
		}
		if draft.ExpireIfDue(now) {
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == id {
				if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
					return err
				}
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
		}
		result, err = matchups.CloneDraft(draft)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) ListDrafts(ctx context.Context, principal matchups.DraftPrincipal, now time.Time) (result []*matchups.Draft, err error) {
	if now.IsZero() || matchups.ValidateDraftPrincipal(principal) != nil {
		return nil, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}

	for attempt := 0; attempt < maxOwnerListRetries; attempt++ {
		snapshot, exists, err := r.readDraftOwnerIndex(ctx, principal)
		if err != nil {
			return nil, err
		}
		if !exists {
			return []*matchups.Draft{}, nil
		}
		candidate := make([]*matchups.Draft, 0, int(snapshot.DraftCount))
		seen := make(map[matchups.DraftID]struct{}, int(snapshot.DraftCount))
		restart := false
		for pageNumber := 0; pageNumber < snapshot.PageCount; pageNumber++ {
			page, pageErr := r.listDraftOwnerPage(ctx, principal, now, snapshot, pageNumber)
			if errors.Is(pageErr, errDraftOwnerIndexChanged) {
				restart = true
				break
			}
			if pageErr != nil {
				return nil, pageErr
			}
			for _, draft := range page {
				if _, duplicate := seen[draft.ID]; duplicate {
					return nil, matchups.ErrInvalidDraft
				}
				seen[draft.ID] = struct{}{}
				candidate = append(candidate, draft)
			}
		}
		if restart {
			continue
		}
		current, currentExists, err := r.readDraftOwnerIndex(ctx, principal)
		if err != nil {
			return nil, err
		}
		if !currentExists || current != snapshot || int64(len(candidate)) != snapshot.DraftCount {
			continue
		}
		sort.Slice(candidate, func(i, j int) bool { return candidate[i].ID < candidate[j].ID })
		if err := r.failDraft(responseAfterCommit); err != nil {
			return nil, err
		}
		return candidate, nil
	}
	return nil, fmt.Errorf("list drafts: %w", errDraftOwnerIndexChanged)
}

var errDraftOwnerIndexChanged = errors.New("draft owner index changed during listing")

func (r *Repository) readDraftOwnerIndex(
	ctx context.Context,
	principal matchups.DraftPrincipal,
) (index persistedDraftOwnerIndex, exists bool, err error) {
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, principal)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return index, exists, err
}

func (r *Repository) listDraftOwnerPage(
	ctx context.Context,
	principal matchups.DraftPrincipal,
	now time.Time,
	snapshot persistedDraftOwnerIndex,
	pageNumber int,
) (result []*matchups.Draft, err error) {
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		current, exists, err := loadDraftOwnerIndex(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !exists || current != snapshot {
			return errDraftOwnerIndexChanged
		}
		ids, _, found, err := loadDraftOwnerPage(ctx, tx, principal, pageNumber)
		if err != nil {
			return err
		}
		if !found || len(ids) != ownerPageExpectedCount(snapshot, pageNumber) {
			return matchups.ErrInvalidDraft
		}
		type loaded struct {
			draft     *matchups.Draft
			persisted persistedDraftRecord
			slot      *persistedDraftSlot
		}
		loadedDrafts := make([]loaded, 0, len(ids))
		for _, id := range ids {
			draft, persisted, err := loadDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			if !ownsDraft(principal, draft) || persisted.OwnerPage != pageNumber {
				return matchups.ErrInvalidDraft
			}
			slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
			if err != nil {
				return err
			}
			loadedDrafts = append(loadedDrafts, loaded{draft: draft, persisted: persisted, slot: slot})
		}
		toExpire := make([]loaded, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			if value.draft.ExpireIfDue(now) {
				toExpire = append(toExpire, value)
			}
		}
		if len(toExpire) > 0 {
			for _, value := range toExpire {
				if err := writeDraft(ctx, tx, value.draft, value.persisted, true, r.failDraft); err != nil {
					return err
				}
				if value.slot != nil && value.slot.DraftID == value.draft.ID {
					if err := deleteDraftSlot(ctx, tx, principal, value.draft.GameID, r.failDraft); err != nil {
						return err
					}
				}
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
		}
		result = make([]*matchups.Draft, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			clone, err := matchups.CloneDraft(value.draft)
			if err != nil {
				return err
			}
			result = append(result, clone)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) { return d.Update(command, now) })
}
func (r *Repository) AbandonDraft(ctx context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) { return d.Abandon(command, now) })
}

func (r *Repository) mutateDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time, mutate func(*matchups.Draft) (matchups.DraftMutationOutcome, error)) (outcome matchups.DraftMutationOutcome, err error) {
	if mutate == nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if err := validDraftCall(principal, id, now); err != nil {
		return outcome, err
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.DraftMutationOutcome{}
		postCommitErr = nil
		draft, previous, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return err
		}
		expired := draft.ExpireIfDue(now)
		var mutationErr error
		outcome, mutationErr = mutate(draft)
		if mutationErr != nil {
			if expired {
				if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == id {
					if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = mutationErr
				return r.finishDraftCommit()
			}
			return mutationErr
		}
		if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
			return err
		}
		if draft.State != matchups.DraftStateActive && slot != nil && slot.DraftID == id {
			if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
				return err
			}
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if err := r.finishDraftResponse(postCommitErr); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	return outcome, nil
}

func (r *Repository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (outcome matchups.DraftSubmissionOutcome, err error) {
	if err := validDraftCall(command.Principal, command.Target, now); err != nil {
		return outcome, err
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.DraftSubmissionOutcome{}
		postCommitErr = nil
		draft, previous, err := loadDraft(ctx, tx, command.Target)
		if err != nil {
			return err
		}
		if !ownsDraft(command.Principal, draft) {
			return matchups.ErrDraftNotFound
		}
		slot, err := loadDraftSlot(ctx, tx, command.Principal, draft.GameID)
		if err != nil {
			return err
		}
		expired := draft.ExpireIfDue(now)
		submission, submitErr := draft.Submit(command, now)
		if submitErr != nil {
			if expired {
				if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, draft.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = submitErr
				return r.finishDraftCommit()
			}
			return submitErr
		}
		competitionID := submission.Outcome.CompetitionID
		existing, _, getErr := loadCompetition(ctx, tx, competitionID)
		if getErr != nil && getErr != matchups.ErrCompetitionNotFound {
			return getErr
		}
		if existing != nil {
			if !submission.Outcome.Replayed {
				return matchups.ErrCompetitionAlreadyExists
			}
			if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, existing); err != nil {
				return err
			}
			outcome = matchups.DraftSubmissionOutcome{Replayed: true, Draft: submission.Outcome, CompetitionID: competitionID}
			return nil
		}
		competition, err := matchups.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
		if err != nil {
			return err
		}
		if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
			return err
		}
		// Competition manifest/chunks have no prior records; all records that may
		// be touched or deleted have been read before this point.
		if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, r.failDraft); err != nil {
			return err
		}
		if slot != nil && slot.DraftID == draft.ID {
			if err := deleteDraftSlot(ctx, tx, command.Principal, draft.GameID, r.failDraft); err != nil {
				return err
			}
		}
		outcome = matchups.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if err := r.finishDraftResponse(postCommitErr); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return outcome, nil
}
