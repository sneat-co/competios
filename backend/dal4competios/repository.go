// Package dal4competios persists Competios competition aggregates through DALgo.
package dal4competios

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	competitionsCollection = "competitions"
	chunksCollection       = "chunks"

	persistedCompetitionSchemaVersion = 2
	persistedCompetitionEncoding      = "json+gzip"
	persistedCompetitionChunkSize     = 256 * 1024
	maxPersistedCompetitionChunks     = 32
	maxCompetitionJSONBytes           = 32 * 1024 * 1024
)

// extensionKey is the canonical root for every Competios-owned Firestore key.
// It mirrors the extension-key construction used by other extensions (for
// example Listus), while Competios is intentionally global rather than
// space-scoped.
func extensionKey() *record.Key {
	return record.NewKeyWithID("ext", contract4competios.ExtensionID)
}

// Repository is the production Competios repository backed by a DALgo database.
type Repository struct {
	_                                      noCopy
	DB                                     dal.DB
	draftFailureHook                       func(string) error
	draftStarts                            *draftStartContentionGate
	competitionUpdates                     *competitionUpdateContentionGate
	bootstrapClock                         func() time.Time
	bootstrapFailureHook                   func(string) error
	qualificationOutboxBackfillFailureHook func(string) error
	bootstrapValidator                     ReferenceBootstrapTransactionValidator
	competitionCreationValidator           CompetitionCreationTransactionValidator
	// Transaction read hooks are test seams only. Production constructors leave
	// them nil; they let emulator tests hold independent transactions after the
	// same aggregate read and prove Firestore retry behaviour.
	competitionTransactionReadHook  func(competios.CompetitionID)
	qualificationCorrectionReadHook func(competios.CompetitionID)
}

// ReferenceBootstrapTransactionValidator is a narrow provider seam invoked
// inside the same DAL transaction as each reference-bootstrap write. It is
// intentionally DAL-facing here rather than a Series-domain dependency: a
// provider validates its own durable evidence without leaking its store into
// the game-agnostic aggregate.
type ReferenceBootstrapTransactionValidator interface {
	ValidateReferenceBootstrapAuthorityInTransaction(context.Context, dal.ReadwriteTransaction, series.ReferenceBootstrapAuthorityReservation, time.Time) error
}

// CompetitionCreationTransactionValidator is the durable authority fence for
// protected Competition creation.  It is invoked in the same DAL transaction
// that writes (or reads for replay) the immutable creation receipt, so a
// provider can reject a role or membership revocation that happened after its
// short-lived reservation was issued.
type CompetitionCreationTransactionValidator interface {
	ValidateCompetitionCreationAuthorityInTransaction(context.Context, dal.ReadwriteTransaction, competios.CompetitionCreationReceipt, time.Time) error
}

func New(db dal.DB) *Repository {
	return &Repository{
		DB:                 db,
		draftStarts:        new(draftStartContentionGate),
		competitionUpdates: new(competitionUpdateContentionGate),
		bootstrapClock:     time.Now,
	}
}

// NewWithReferenceBootstrapValidator is the only production constructor for
// installations that enable reference bootstrap. A nil validator is rejected
// by Competios production composition; New remains available to historical
// repository conformance tests that exercise structural receipts only.
func NewWithReferenceBootstrapValidator(db dal.DB, validator ReferenceBootstrapTransactionValidator) *Repository {
	repository := New(db)
	repository.bootstrapValidator = validator
	return repository
}

// NewWithTransactionValidators is the production constructor for protected
// reference bootstraps.  It keeps each provider-specific proof behind a narrow
// transaction seam while the repository owns the atomic write itself.
func NewWithTransactionValidators(
	db dal.DB,
	bootstrapValidator ReferenceBootstrapTransactionValidator,
	competitionCreationValidator CompetitionCreationTransactionValidator,
) *Repository {
	repository := NewWithReferenceBootstrapValidator(db, bootstrapValidator)
	repository.competitionCreationValidator = competitionCreationValidator
	return repository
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
		bootstrapClock:     time.Now,
	}
}

// NewWithReferenceBootstrapClock supplies the transaction commit clock for
// deterministic claim, Edition, and protected Competition creation tests.
// Production composition must use New.
func NewWithReferenceBootstrapClock(db dal.DB, clock func() time.Time) *Repository {
	repository := New(db)
	if clock != nil {
		repository.bootstrapClock = clock
	}
	return repository
}

// NewWithReferenceBootstrapFailureHook exists only for atomic physical-write
// conformance. Production composition must use New.
func NewWithReferenceBootstrapFailureHook(db dal.DB, clock func() time.Time, hook func(string) error) *Repository {
	repository := NewWithReferenceBootstrapClock(db, clock)
	repository.bootstrapFailureHook = hook
	return repository
}

func (r *Repository) referenceBootstrapNow() time.Time {
	if r == nil || r.bootstrapClock == nil {
		return time.Now().UTC()
	}
	return r.bootstrapClock().UTC()
}

func (r *Repository) failReferenceBootstrap(point string) error {
	if r == nil || r.bootstrapFailureHook == nil {
		return nil
	}
	return r.bootstrapFailureHook(point)
}

func (r *Repository) validateCompetitionCreationAuthority(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	receipt competios.CompetitionCreationReceipt,
	observedAt time.Time,
) error {
	if r == nil || r.competitionCreationValidator == nil {
		return nil
	}
	return r.competitionCreationValidator.ValidateCompetitionCreationAuthorityInTransaction(ctx, tx, receipt, observedAt)
}

var (
	_ competios.Repository           = (*Repository)(nil)
	_ competios.DraftRepository      = (*Repository)(nil)
	_ competios.MultiDraftRepository = (*Repository)(nil)
)

// persistedCompetitionRecord is the atomic manifest for bounded child chunks.
// A competition can legitimately exceed Firestore's one-MiB document limit at
// the supported 256-team scale, so no aggregate payload is stored on this
// document.
type persistedCompetitionRecord struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding      string            `json:"encoding" firestore:"encoding"`
	ChunkCount    int               `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize   int               `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256 string            `json:"payloadSHA256" firestore:"payloadSHA256"`
	SourceDraftID competios.DraftID `json:"sourceDraftID,omitempty" firestore:"sourceDraftID,omitempty"`
}

type persistedCompetitionChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

type persistedCompetitionEntry = record.DataWithID[string, *persistedCompetitionRecord]
type persistedCompetitionChunkEntry = record.DataWithID[string, *persistedCompetitionChunk]

func competitionKey(competitionID competios.CompetitionID) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), competitionsCollection, string(competitionID))
}

func newPersistedCompetitionEntry(competitionID competios.CompetitionID) persistedCompetitionEntry {
	return record.NewDataWithID(string(competitionID), competitionKey(competitionID), new(persistedCompetitionRecord))
}

func competitionChunkKey(competitionID competios.CompetitionID, index int) *record.Key {
	return record.NewKeyWithParentAndID(
		competitionKey(competitionID),
		chunksCollection,
		fmt.Sprintf("%06d", index),
	)
}

func newPersistedCompetitionChunkEntry(
	competitionID competios.CompetitionID,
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
	competition *competios.Competition,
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
	competitionID competios.CompetitionID,
	competitionJSON []byte,
) (persistedCompetitionRecord, [][]byte, error) {
	if len(competitionJSON) > maxCompetitionJSONBytes {
		return persistedCompetitionRecord{}, nil, fmt.Errorf(
			"%w: competition %q JSON is %d bytes",
			competios.ErrInvalidCompetition,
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
			competios.ErrInvalidCompetition,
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
	competitionID competios.CompetitionID,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
) (*competios.Competition, error) {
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
	var competition competios.Competition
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

func validatePersistentCompetitionID(competitionID competios.CompetitionID) error {
	if err := competios.ValidateCompetitionID(competitionID); err != nil {
		return err
	}
	if err := record.ValidateStringID(string(competitionID)); err != nil {
		return competios.ErrInvalidCompetition
	}
	return nil
}

type competitionGetter interface {
	Get(ctx context.Context, record record.Record) error
}

func loadCompetition(
	ctx context.Context,
	getter competitionGetter,
	competitionID competios.CompetitionID,
) (*competios.Competition, persistedCompetitionRecord, error) {
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, persistedCompetitionRecord{}, err
	}
	entry := newPersistedCompetitionEntry(competitionID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedCompetitionRecord{}, competios.ErrCompetitionNotFound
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
	if persisted.SourceDraftID != "" && competios.ValidateDraftID(persisted.SourceDraftID) != nil {
		return nil, persistedCompetitionRecord{}, competios.ErrInvalidCompetition
	}
	if competios.IsDraftCompetitionID(competitionID) && persisted.SourceDraftID == "" {
		return nil, persistedCompetitionRecord{}, competios.ErrInvalidCompetition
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
	competitionID competios.CompetitionID,
	competition *competios.Competition,
	persisted persistedCompetitionRecord,
) (*competios.Draft, error) {
	if persisted.SourceDraftID == "" {
		if competios.IsDraftCompetitionID(competitionID) {
			return nil, competios.ErrInvalidCompetition
		}
		return nil, nil // Ordinary Repository.Create records predate draft submission.
	}
	draft, draftRecord, err := loadDraft(ctx, getter, persisted.SourceDraftID)
	if err != nil {
		return nil, competios.ErrInvalidCompetition
	}
	// The persisted draft shape and natural-key fields are validated by
	// loadDraft before they are trusted to identify the authoritative owner
	// index and page.
	principal := draft.EffectivePrincipal()
	if _, _, err := loadAndValidateDraftOwnerMembership(ctx, getter, principal, draft, draftRecord); err != nil {
		return nil, competios.ErrInvalidCompetition
	}
	if err := competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return nil, competios.ErrInvalidCompetition
	}
	return draft, nil
}

func (r *Repository) Create(ctx context.Context, competition *competios.Competition) error {
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return err
	}
	if competios.IsDraftCompetitionID(competition.ID) {
		return competios.ErrInvalidCompetition
	}
	if err := validatePersistentCompetitionID(competition.ID); err != nil {
		return err
	}
	if r == nil || r.DB == nil {
		return competios.ErrPortNotConfigured
	}
	entry := newPersistedCompetitionEntry(competition.ID)
	*entry.Data = persisted
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		existing := newPersistedCompetitionEntry(competition.ID)
		if getErr := tx.Get(ctx, existing.Record); getErr == nil {
			return competios.ErrCompetitionAlreadyExists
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
	competitionID competios.CompetitionID,
) (*competios.Competition, error) {
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	var competition *competios.Competition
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
	competitionID competios.CompetitionID,
	update func(competition *competios.Competition) error,
) (result *competios.Competition, err error) {
	if update == nil {
		return nil, competios.ErrInvalidCommand
	}
	if err := validatePersistentCompetitionID(competitionID); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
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
		if r.competitionTransactionReadHook != nil {
			r.competitionTransactionReadHook(competitionID)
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
				competios.ErrInvalidCompetition,
				competitionID,
			)
		}
		if sourceDraft != nil {
			if err := competios.ValidateCompetitionMatchesSubmittedDraft(sourceDraft, competition); err != nil {
				return competios.ErrInvalidCompetition
			}
		} else if competios.IsDraftCompetitionID(competitionID) {
			return competios.ErrInvalidCompetition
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
