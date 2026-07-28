package dal4matchups

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/matchups/backend/matchups"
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
	draftPayloadSchemaVersion    = 1
	draftPayloadEncoding         = "json+gzip"
	persistedDraftChunkSize      = 192 * 1024
	maxPersistedDraftChunks      = 8
	maxDraftJSONBytes            = 2 * 1024 * 1024
	maxDraftsPerOwner            = 32
	beforeDraftWrite             = "before-write:draft"
	beforePrimarySlotWrite       = "before-write:primary-slot"
	beforeStartReceiptWrite      = "before-write:start-receipt"
	beforeCompetitionWrite       = "before-write:competition"
	beforeCommit                 = "before-commit"
	responseAfterCommit          = "response-after-commit"
)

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
	persistedDraftPayload
	Subject string           `json:"subject" firestore:"subject"`
	SpaceID matchups.SpaceID `json:"spaceID" firestore:"spaceID"`
}

type persistedDraftRecordEntry = record.DataWithID[string, *persistedDraftRecord]
type persistedDraftSlotEntry = record.DataWithID[string, *persistedDraftSlot]
type persistedDraftStartReceiptEntry = record.DataWithID[string, *persistedDraftStartReceipt]
type persistedDraftOwnerIndexEntry = record.DataWithID[string, *persistedDraftOwnerIndex]
type persistedDraftChunkEntry = record.DataWithID[string, *persistedDraftChunk]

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

func draftOwnerIndexChunkKey(principal matchups.DraftPrincipal, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftOwnerIndexKey(principal), chunksCollection, fmt.Sprintf("%06d", index))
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
	if persisted.DraftID != id {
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

func loadDraftOwnerIndex(ctx context.Context, getter competitionGetter, principal matchups.DraftPrincipal) ([]matchups.DraftID, persistedDraftOwnerIndex, bool, error) {
	entry := newPersistedDraftOwnerIndexEntry(principal)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftOwnerIndex{}, false, nil
		}
		return nil, persistedDraftOwnerIndex{}, false, err
	}
	persisted := *entry.Data
	if persisted.Subject != principal.Subject || persisted.SpaceID != principal.SpaceID {
		return nil, persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftOwnerIndexChunkKey(principal, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftOwnerIndex{}, false, err
	}
	var ids []matchups.DraftID
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &ids); err != nil || len(ids) > maxDraftsPerOwner {
		return nil, persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
	}
	seen := make(map[matchups.DraftID]struct{}, len(ids))
	for _, id := range ids {
		if matchups.ValidateDraftID(id) != nil {
			return nil, persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
		}
		if _, exists := seen[id]; exists {
			return nil, persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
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

func noDraftHook(string) error { return nil }

// DALgo's in-memory test adapter stages writes eagerly. Preflighting every
// deterministic conformance boundary before the first write therefore gives
// the hook the same all-or-nothing crash shape as a real transaction. The
// production hook is nil, so this is otherwise a no-op.
func (r *Repository) preflightDraftWrites(points ...string) error {
	seen := make(map[string]struct{}, len(points))
	for _, point := range points {
		if _, exists := seen[point]; exists {
			continue
		}
		seen[point] = struct{}{}
		if err := r.failDraft(point); err != nil {
			return err
		}
	}
	return nil
}

func writeDraft(ctx context.Context, tx dal.ReadwriteTransaction, draft *matchups.Draft, previous persistedDraftRecord, hasPrevious bool, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		return err
	}
	entry := newPersistedDraftEntry(draft.ID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.DraftID, entry.Data.OwnerSubject, entry.Data.OwnerSpaceID, entry.Data.GameID = draft.ID, draft.OwnerSubject, draft.OwnerSpaceID, draft.GameID
	if err := hook(beforeDraftWrite); err != nil {
		return err
	}
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftChildKey(draft.ID, chunksCollection, index), &persistedDraftChunk{Data: data})
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	if hasPrevious {
		for index := len(chunks); index < previous.ChunkCount; index++ {
			if err := tx.Delete(ctx, draftChildKey(draft.ID, chunksCollection, index)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, id matchups.DraftID, hook func(string) error) error {
	if err := hook(beforePrimarySlotWrite); err != nil {
		return err
	}
	entry := newPersistedDraftSlotEntry(principal, gameID)
	*entry.Data = persistedDraftSlot{Subject: principal.Subject, SpaceID: principal.SpaceID, GameID: gameID, DraftID: id}
	return tx.Set(ctx, entry.Record)
}

func deleteDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, hook func(string) error) error {
	if err := hook(beforePrimarySlotWrite); err != nil {
		return err
	}
	return tx.Delete(ctx, draftSlotKey(principal, gameID))
}

func writeDraftStartReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, gameID string, receipt matchups.DraftStartReceipt, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(receipt, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(beforeStartReceiptWrite); err != nil {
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
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftOwnerIndex(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftPrincipal, ids []matchups.DraftID, previous persistedDraftOwnerIndex, hasPrevious bool) error {
	manifest, chunks, err := encodeDraftPayload(ids, 64*1024)
	if err != nil {
		return err
	}
	entry := newPersistedDraftOwnerIndexEntry(principal)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.Subject, entry.Data.SpaceID = principal.Subject, principal.SpaceID
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftOwnerIndexChunkKey(principal, index), &persistedDraftChunk{Data: data})
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	if hasPrevious {
		for index := len(chunks); index < previous.ChunkCount; index++ {
			if err := tx.Delete(ctx, draftOwnerIndexChunkKey(principal, index)); err != nil {
				return err
			}
		}
	}
	return nil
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

func (r *Repository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (outcome matchups.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || matchups.ValidateStartOrResumeDraftCommand(command) != nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			draft, previous, err := loadDraft(ctx, tx, receipt.Outcome.DraftID)
			if err != nil || !ownsDraft(command.Principal, draft) || draft.GameID != command.GameID || matchups.ValidateDraftStartReceipt(command, *receipt) != nil {
				return matchups.ErrCommandConflict
			}
			if draft.ExpireIfDue(now) {
				slot, slotErr := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
				if slotErr != nil {
					return slotErr
				}
				if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
					return err
				}
				if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, noDraftHook); err != nil {
						return err
					}
				}
				return matchups.ErrDraftExpired
			}
			if draft.State == matchups.DraftStateExpired {
				return matchups.ErrDraftExpired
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
		ids, ownerPersisted, hasOwner, err := loadDraftOwnerIndex(ctx, tx, command.Principal)
		if err != nil {
			return err
		}
		if current != nil {
			indexed := false
			for _, id := range ids {
				if id == current.ID {
					indexed = true
					break
				}
			}
			if !hasOwner || !indexed {
				return matchups.ErrInvalidDraft
			}
		}

		if current != nil && !current.ExpireIfDue(now) && current.State == matchups.DraftStateActive {
			outcome = draftStartOutcome(current)
			if err := r.preflightDraftWrites(beforeStartReceiptWrite, beforeCommit); err != nil {
				return err
			}
			return r.persistStart(ctx, tx, command, current, now)
		}
		if candidate != nil {
			return matchups.ErrInvalidDraft
		}
		if len(ids) >= maxDraftsPerOwner {
			return matchups.ErrInvalidDraft
		}
		created, err := matchups.NewDraft(matchups.NewDraftInput{ID: command.DraftID, OwnerSubject: command.Principal.Subject, OwnerSpaceID: command.Principal.SpaceID, GameID: command.GameID, RulesetVersion: command.RulesetVersion, CreatedAt: now.UTC()})
		if err != nil {
			return err
		}
		// All required records (including any stale slot/draft and owner index)
		// have been read before the first write below.
		if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeStartReceiptWrite, beforeCommit); err != nil {
			return err
		}
		if current != nil {
			if err := writeDraft(ctx, tx, current, currentPersisted, true, noDraftHook); err != nil {
				return err
			}
			if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, noDraftHook); err != nil {
				return err
			}
		}
		if err := writeDraft(ctx, tx, created, persistedDraftRecord{}, false, noDraftHook); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, command.Principal, command.GameID, created.ID, noDraftHook); err != nil {
			return err
		}
		ids = append(ids, created.ID)
		if err := writeDraftOwnerIndex(ctx, tx, command.Principal, ids, ownerPersisted, hasOwner); err != nil {
			return err
		}
		outcome = draftStartOutcome(created)
		return r.persistStart(ctx, tx, command, created, now)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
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
	if err := writeDraftStartReceipt(ctx, tx, command.Principal, command.GameID, receipt, noDraftHook); err != nil {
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
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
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
			if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
				return err
			}
			if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == id {
				if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, noDraftHook); err != nil {
					return err
				}
			}
		}
		result, err = matchups.CloneDraft(draft)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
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
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		ids, _, _, err := loadDraftOwnerIndex(ctx, tx, principal)
		if err != nil {
			return err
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
			if !ownsDraft(principal, draft) {
				return matchups.ErrInvalidDraft
			}
			slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
			if err != nil {
				return err
			}
			loadedDrafts = append(loadedDrafts, loaded{draft, persisted, slot})
		}
		toExpire := make([]loaded, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			if value.draft.ExpireIfDue(now) {
				toExpire = append(toExpire, value)
			}
		}
		if len(toExpire) > 0 {
			if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
				return err
			}
			for _, value := range toExpire {
				if err := writeDraft(ctx, tx, value.draft, value.persisted, true, noDraftHook); err != nil {
					return err
				}
				if value.slot != nil && value.slot.DraftID == value.draft.ID {
					if err := deleteDraftSlot(ctx, tx, principal, value.draft.GameID, noDraftHook); err != nil {
						return err
					}
				}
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
		sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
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
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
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
				if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
					return err
				}
				if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == id {
					if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, noDraftHook); err != nil {
						return err
					}
				}
			}
			return mutationErr
		}
		if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
			return err
		}
		if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
			return err
		}
		if draft.State != matchups.DraftStateActive && slot != nil && slot.DraftID == id {
			if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, noDraftHook); err != nil {
				return err
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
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
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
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
				if err := r.preflightDraftWrites(beforeDraftWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
					return err
				}
				if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, draft.GameID, noDraftHook); err != nil {
						return err
					}
				}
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
			outcome = matchups.DraftSubmissionOutcome{Replayed: true, Draft: submission.Outcome, CompetitionID: competitionID}
			return nil
		}
		competition, err := matchups.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
		if err != nil {
			return err
		}
		// Competition manifest/chunks have no prior records; all records that may
		// be touched or deleted have been read before this point.
		if err := r.preflightDraftWrites(beforeDraftWrite, beforeCompetitionWrite, beforePrimarySlotWrite, beforeCommit); err != nil {
			return err
		}
		if err := writeDraft(ctx, tx, draft, previous, true, noDraftHook); err != nil {
			return err
		}
		persisted, chunks, err := encodeCompetition(competition)
		if err != nil {
			return err
		}
		entry := newPersistedCompetitionEntry(competition.ID)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunk := newPersistedCompetitionChunkEntry(competition.ID, index)
			chunk.Data.Data = data
			if err := tx.Set(ctx, chunk.Record); err != nil {
				return err
			}
		}
		if slot != nil && slot.DraftID == draft.ID {
			if err := deleteDraftSlot(ctx, tx, command.Principal, draft.GameID, noDraftHook); err != nil {
				return err
			}
		}
		outcome = matchups.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return outcome, nil
}
