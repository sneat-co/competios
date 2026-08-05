// Package dal4matchups persists MatchUps competition aggregates through DALgo.
package dal4matchups

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/matchups/backend/matchups"
)

const (
	extensionID            = "matchups"
	competitionsCollection = "competitions"
	chunksCollection       = "chunks"

	persistedCompetitionSchemaVersion = 2
	persistedCompetitionEncoding      = "json+gzip"
	persistedCompetitionChunkSize     = 256 * 1024
	maxPersistedCompetitionChunks     = 32
	maxCompetitionJSONBytes           = 32 * 1024 * 1024
)

// Repository is the production MatchUps repository backed by a DALgo database.
type Repository struct {
	_                  noCopy
	DB                 dal.DB
	draftFailureHook   func(string) error
	draftStarts        *draftStartContentionGate
	competitionUpdates *competitionUpdateContentionGate
}

func New(db dal.DB) *Repository {
	return &Repository{
		DB:                 db,
		draftStarts:        new(draftStartContentionGate),
		competitionUpdates: new(competitionUpdateContentionGate),
	}
}

// NewWithDraftFailureHook exists only for deterministic physical-write
// conformance. It covers both draft workflows and ordinary competition
// Create/Update persistence. Production composition must use New.
func NewWithDraftFailureHook(db dal.DB, hook func(string) error) *Repository {
	return &Repository{
		DB:                 db,
		draftFailureHook:   hook,
		draftStarts:        new(draftStartContentionGate),
		competitionUpdates: new(competitionUpdateContentionGate),
	}
}

var (
	_ matchups.Repository           = (*Repository)(nil)
	_ matchups.DraftRepository      = (*Repository)(nil)
	_ matchups.MultiDraftRepository = (*Repository)(nil)
)

// persistedCompetitionRecord is the atomic manifest for bounded child chunks.
// A competition can legitimately exceed Firestore's one-MiB document limit at
// the supported 256-team scale, so no aggregate payload is stored on this
// document.
type persistedCompetitionRecord struct {
	SchemaVersion int              `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding      string           `json:"encoding" firestore:"encoding"`
	ChunkCount    int              `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize   int              `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256 string           `json:"payloadSHA256" firestore:"payloadSHA256"`
	SourceDraftID matchups.DraftID `json:"sourceDraftID,omitempty" firestore:"sourceDraftID,omitempty"`
}

type persistedCompetitionChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

type persistedCompetitionEntry = record.DataWithID[string, *persistedCompetitionRecord]
type persistedCompetitionChunkEntry = record.DataWithID[string, *persistedCompetitionChunk]

func competitionKey(competitionID matchups.CompetitionID) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, competitionsCollection, string(competitionID))
}

func newPersistedCompetitionEntry(competitionID matchups.CompetitionID) persistedCompetitionEntry {
	return record.NewDataWithID(string(competitionID), competitionKey(competitionID), new(persistedCompetitionRecord))
}

func competitionChunkKey(competitionID matchups.CompetitionID, index int) *record.Key {
	return record.NewKeyWithParentAndID(
		competitionKey(competitionID),
		chunksCollection,
		fmt.Sprintf("%06d", index),
	)
}

func newPersistedCompetitionChunkEntry(
	competitionID matchups.CompetitionID,
	index int,
) persistedCompetitionChunkEntry {
	id := fmt.Sprintf("%06d", index)
	return record.NewDataWithID(
		id,
		competitionChunkKey(competitionID, index),
		new(persistedCompetitionChunk),
	)
}

func encodeCompetition(
	competition *matchups.Competition,
) (persistedCompetitionRecord, [][]byte, error) {
	if err := competition.Validate(); err != nil {
		return persistedCompetitionRecord{}, nil, err
	}
	competitionJSON, err := json.Marshal(competition)
	if err != nil {
		return persistedCompetitionRecord{}, nil, fmt.Errorf("encode competition %q: %w", competition.ID, err)
	}
	return encodeCompetitionJSON(competition.ID, competitionJSON)
}

func encodeCompetitionJSON(
	competitionID matchups.CompetitionID,
	competitionJSON []byte,
) (persistedCompetitionRecord, [][]byte, error) {
	if len(competitionJSON) > maxCompetitionJSONBytes {
		return persistedCompetitionRecord{}, nil, fmt.Errorf(
			"%w: competition %q JSON is %d bytes",
			matchups.ErrInvalidCompetition,
			competitionID,
			len(competitionJSON),
		)
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(competitionJSON); err != nil {
		return persistedCompetitionRecord{}, nil, fmt.Errorf("compress competition %q: %w", competitionID, err)
	}
	if err := writer.Close(); err != nil {
		return persistedCompetitionRecord{}, nil, fmt.Errorf("compress competition %q: %w", competitionID, err)
	}
	payload := compressed.Bytes()
	chunkCount := (len(payload) + persistedCompetitionChunkSize - 1) /
		persistedCompetitionChunkSize
	if chunkCount < 1 || chunkCount > maxPersistedCompetitionChunks {
		return persistedCompetitionRecord{}, nil, fmt.Errorf(
			"%w: competition %q requires %d persistence chunks",
			matchups.ErrInvalidCompetition,
			competitionID,
			chunkCount,
		)
	}
	chunks := make([][]byte, chunkCount)
	for index := range chunks {
		start := index * persistedCompetitionChunkSize
		end := min(start+persistedCompetitionChunkSize, len(payload))
		chunks[index] = append([]byte(nil), payload[start:end]...)
	}
	checksum := sha256.Sum256(payload)
	return persistedCompetitionRecord{
		SchemaVersion: persistedCompetitionSchemaVersion,
		Encoding:      persistedCompetitionEncoding,
		ChunkCount:    chunkCount,
		PayloadSize:   len(payload),
		PayloadSHA256: fmt.Sprintf("%x", checksum),
	}, chunks, nil
}

func decodeCompetition(
	competitionID matchups.CompetitionID,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
) (*matchups.Competition, error) {
	if persisted.SchemaVersion != persistedCompetitionSchemaVersion ||
		persisted.Encoding != persistedCompetitionEncoding ||
		persisted.ChunkCount < 1 ||
		persisted.ChunkCount > maxPersistedCompetitionChunks ||
		persisted.ChunkCount != len(chunks) ||
		persisted.PayloadSize < 1 ||
		persisted.PayloadSize > persisted.ChunkCount*persistedCompetitionChunkSize ||
		persisted.PayloadSize <=
			(persisted.ChunkCount-1)*persistedCompetitionChunkSize ||
		len(persisted.PayloadSHA256) != sha256.Size*2 {
		return nil, fmt.Errorf(
			"decode competition %q: invalid persistence manifest",
			competitionID,
		)
	}
	payload := make([]byte, 0, persisted.PayloadSize)
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedCompetitionChunkSize {
			return nil, fmt.Errorf("decode competition %q: invalid chunk", competitionID)
		}
		if index < len(chunks)-1 &&
			len(chunk) != persistedCompetitionChunkSize {
			return nil, fmt.Errorf("decode competition %q: short non-final chunk", competitionID)
		}
		payload = append(payload, chunk...)
	}
	if len(payload) != persisted.PayloadSize {
		return nil, fmt.Errorf("decode competition %q: payload size mismatch", competitionID)
	}
	checksum := sha256.Sum256(payload)
	if fmt.Sprintf("%x", checksum) != persisted.PayloadSHA256 {
		return nil, fmt.Errorf("decode competition %q: payload checksum mismatch", competitionID)
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("decode competition %q: open compressed payload: %w", competitionID, err)
	}
	competitionJSON, err := io.ReadAll(io.LimitReader(reader, maxCompetitionJSONBytes+1))
	closeErr := reader.Close()
	if err != nil {
		return nil, fmt.Errorf("decode competition %q: decompress payload: %w", competitionID, err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("decode competition %q: close compressed payload: %w", competitionID, closeErr)
	}
	if len(competitionJSON) > maxCompetitionJSONBytes {
		return nil, fmt.Errorf("decode competition %q: decompressed payload is too large", competitionID)
	}
	var competition matchups.Competition
	if err := json.Unmarshal(competitionJSON, &competition); err != nil {
		return nil, fmt.Errorf("decode competition %q: %w", competitionID, err)
	}
	if competition.ID != competitionID {
		return nil, fmt.Errorf(
			"decode competition %q: aggregate ID %q does not match key",
			competitionID,
			competition.ID,
		)
	}
	if err := competition.Validate(); err != nil {
		return nil, fmt.Errorf("decode competition %q: %w", competitionID, err)
	}
	return &competition, nil
}

func validatePersistentCompetitionID(competitionID matchups.CompetitionID) error {
	if err := matchups.ValidateCompetitionID(competitionID); err != nil {
		return err
	}
	if err := record.ValidateStringID(string(competitionID)); err != nil {
		return matchups.ErrInvalidCompetition
	}
	return nil
}

type competitionGetter interface {
	Get(ctx context.Context, record record.Record) error
}

func loadCompetition(
	ctx context.Context,
	getter competitionGetter,
	competitionID matchups.CompetitionID,
) (*matchups.Competition, persistedCompetitionRecord, error) {
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, persistedCompetitionRecord{}, err
	}
	entry := newPersistedCompetitionEntry(competitionID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedCompetitionRecord{}, matchups.ErrCompetitionNotFound
		}
		return nil, persistedCompetitionRecord{}, err
	}
	persisted := *entry.Data
	if persisted.ChunkCount < 1 || persisted.ChunkCount > maxPersistedCompetitionChunks {
		return nil, persistedCompetitionRecord{}, fmt.Errorf(
			"decode competition %q: invalid chunk count",
			competitionID,
		)
	}
	if persisted.SourceDraftID != "" && matchups.ValidateDraftID(persisted.SourceDraftID) != nil {
		return nil, persistedCompetitionRecord{}, matchups.ErrInvalidCompetition
	}
	if matchups.IsDraftCompetitionID(competitionID) && persisted.SourceDraftID == "" {
		return nil, persistedCompetitionRecord{}, matchups.ErrInvalidCompetition
	}
	chunks := make([][]byte, persisted.ChunkCount)
	for index := range chunks {
		chunkEntry := newPersistedCompetitionChunkEntry(competitionID, index)
		if err := getter.Get(ctx, chunkEntry.Record); err != nil {
			return nil, persistedCompetitionRecord{}, err
		}
		chunks[index] = append([]byte(nil), chunkEntry.Data.Data...)
	}
	competition, err := decodeCompetition(competitionID, persisted, chunks)
	return competition, persisted, err
}

// loadAndValidateCompetitionSource proves the durable join for competitions
// created by SubmitDraft. A missing, malformed, deleted, unindexed, or
// non-submitted source draft is never treated as a readable or mutable
// competition.
func loadAndValidateCompetitionSource(
	ctx context.Context,
	getter competitionGetter,
	competitionID matchups.CompetitionID,
	competition *matchups.Competition,
	persisted persistedCompetitionRecord,
) (*matchups.Draft, error) {
	if persisted.SourceDraftID == "" {
		if matchups.IsDraftCompetitionID(competitionID) {
			return nil, matchups.ErrInvalidCompetition
		}
		return nil, nil // Ordinary Repository.Create records predate draft submission.
	}
	draft, draftRecord, err := loadDraft(ctx, getter, persisted.SourceDraftID)
	if err != nil {
		return nil, matchups.ErrInvalidCompetition
	}
	// The persisted draft shape and natural-key fields are validated by
	// loadDraft before they are trusted to identify the authoritative owner
	// index and page.
	principal := draft.EffectivePrincipal()
	if _, _, err := loadAndValidateDraftOwnerMembership(ctx, getter, principal, draft, draftRecord); err != nil {
		return nil, matchups.ErrInvalidCompetition
	}
	if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return nil, matchups.ErrInvalidCompetition
	}
	return draft, nil
}

func (r *Repository) Create(ctx context.Context, competition *matchups.Competition) error {
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return err
	}
	if matchups.IsDraftCompetitionID(competition.ID) {
		return matchups.ErrInvalidCompetition
	}
	if err := validatePersistentCompetitionID(competition.ID); err != nil {
		return err
	}
	if r == nil || r.DB == nil {
		return matchups.ErrPortNotConfigured
	}
	entry := newPersistedCompetitionEntry(competition.ID)
	*entry.Data = persisted
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		existing := newPersistedCompetitionEntry(competition.ID)
		if getErr := tx.Get(ctx, existing.Record); getErr == nil {
			return matchups.ErrCompetitionAlreadyExists
		} else if !record.IsNotFound(getErr) {
			return getErr
		}
		if err := r.failDraft(competitionManifestInsertPoint()); err != nil {
			return err
		}
		if err := tx.Insert(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunkEntry := newPersistedCompetitionChunkEntry(competition.ID, index)
			chunkEntry.Data.Data = data
			if err := r.failDraft(competitionChunkInsertPoint(index)); err != nil {
				return err
			}
			if err := tx.Insert(ctx, chunkEntry.Record); err != nil {
				return err
			}
		}
		return r.finishDraftCommit()
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return err
	}
	return r.finishDraftResponse(nil)
}

func (r *Repository) Get(
	ctx context.Context,
	competitionID matchups.CompetitionID,
) (*matchups.Competition, error) {
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}
	var competition *matchups.Competition
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		var persisted persistedCompetitionRecord
		competition, persisted, loadErr = loadCompetition(ctx, tx, competitionID)
		if loadErr != nil {
			return loadErr
		}
		_, loadErr = loadAndValidateCompetitionSource(ctx, tx, competitionID, competition, persisted)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return competition, nil
}

func (r *Repository) Update(
	ctx context.Context,
	competitionID matchups.CompetitionID,
	update func(competition *matchups.Competition) error,
) (result *matchups.Competition, err error) {
	if update == nil {
		return nil, matchups.ErrInvalidCommand
	}
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}
	release, err := r.acquireCompetitionUpdate(ctx, competitionID)
	if err != nil {
		return nil, err
	}
	defer release()
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		competition, previous, err := loadCompetition(ctx, tx, competitionID)
		if err != nil {
			return err
		}
		sourceDraft, err := loadAndValidateCompetitionSource(ctx, tx, competitionID, competition, previous)
		if err != nil {
			return err
		}
		if err := update(competition); err != nil {
			return err
		}
		if competition.ID != competitionID {
			return fmt.Errorf(
				"%w: update competition %q callback changed aggregate ID",
				matchups.ErrInvalidCompetition,
				competitionID,
			)
		}
		if sourceDraft != nil {
			if err := matchups.ValidateCompetitionMatchesSubmittedDraft(sourceDraft, competition); err != nil {
				return matchups.ErrInvalidCompetition
			}
		} else if matchups.IsDraftCompetitionID(competitionID) {
			return matchups.ErrInvalidCompetition
		}
		persisted, chunks, err := encodeCompetition(competition)
		if err != nil {
			return err
		}
		if persisted.SchemaVersion == previous.SchemaVersion &&
			persisted.Encoding == previous.Encoding &&
			persisted.ChunkCount == previous.ChunkCount &&
			persisted.PayloadSize == previous.PayloadSize &&
			persisted.PayloadSHA256 == previous.PayloadSHA256 {
			result = competition
			return nil
		}
		entry := newPersistedCompetitionEntry(competitionID)
		persisted.SourceDraftID = previous.SourceDraftID
		*entry.Data = persisted
		if err := r.failDraft(submittedCompetitionManifestSetPoint()); err != nil {
			return err
		}
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunkEntry := newPersistedCompetitionChunkEntry(competitionID, index)
			chunkEntry.Data.Data = data
			if err := r.failDraft(submittedCompetitionChunkSetPoint(index)); err != nil {
				return err
			}
			if err := tx.Set(ctx, chunkEntry.Record); err != nil {
				return err
			}
		}
		for index := len(chunks); index < previous.ChunkCount; index++ {
			if err := r.failDraft(competitionChunkDeletePoint(index)); err != nil {
				return err
			}
			if err := tx.Delete(ctx, competitionChunkKey(competitionID, index)); err != nil {
				return err
			}
		}
		result = competition
		return r.finishDraftCommit()
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		// The callback can finish before an adapter commits its transaction.
		// Never expose that provisional aggregate when the enclosing transaction
		// (including a Firestore commit) reports a failure.
		return nil, err
	}
	if err := r.finishDraftResponse(nil); err != nil {
		return nil, err
	}
	return result, nil
}
