package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	seriesInteractionsCollection          = "seriesInteractions"
	seriesInteractionCommandsCollection   = "seriesInteractionCommands"
	seriesInteractionOperationsCollection = "seriesInteractionOperations"
	seriesInteractionSchemaVersion        = 1
	maxSeriesInteractionPayloadBytes      = 64 * 1024
	maxSeriesInteractionLifetime          = 7 * 24 * time.Hour
)

// SeriesInteractionRepository is the production persistence adapter for the
// opaque interaction layer. Document IDs are SHA-256 digests only; product and
// Telegram identities are already salted digests before this adapter receives
// them. The interaction binding is Competios-owned opaque implementation data.
type SeriesInteractionRepository struct {
	DB  dal.DB
	now func() time.Time
}

func NewSeriesInteractionRepository(db dal.DB, now func() time.Time) *SeriesInteractionRepository {
	return &SeriesInteractionRepository{DB: db, now: now}
}

var _ seriesinteraction.Repository = (*SeriesInteractionRepository)(nil)

type persistedSeriesInteraction struct {
	SchemaVersion int       `firestore:"schemaVersion"`
	Payload       []byte    `firestore:"payload"`
	PayloadSHA256 string    `firestore:"payloadSHA256"`
	ExpiresAt     time.Time `firestore:"expiresAt"`
}

type persistedSeriesInteractionEntry = record.DataWithID[string, *persistedSeriesInteraction]

func seriesInteractionKey(hash string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesInteractionsCollection, hash)
}

func seriesInteractionCommandKey(hash string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesInteractionCommandsCollection, hash)
}

func seriesInteractionOperationKey(hash string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), seriesInteractionOperationsCollection, hash)
}

func newSeriesInteractionEntry(hash string) persistedSeriesInteractionEntry {
	return record.NewDataWithID(hash, seriesInteractionKey(hash), new(persistedSeriesInteraction))
}

func newSeriesInteractionCommandEntry(hash string) persistedSeriesInteractionEntry {
	return record.NewDataWithID(hash, seriesInteractionCommandKey(hash), new(persistedSeriesInteraction))
}

func newSeriesInteractionOperationEntry(hash string) persistedSeriesInteractionEntry {
	return record.NewDataWithID(hash, seriesInteractionOperationKey(hash), new(persistedSeriesInteraction))
}

// persistedOperationClaim is deliberately tiny: operation identity is the
// document ID and only a command hash is retained, so no raw operation or
// principal value crosses the persistence boundary.
type persistedOperationClaim struct {
	OperationKey string `json:"operationKey"`
	CommandHash  string `json:"commandHash"`
}

func (r *SeriesInteractionRepository) Create(ctx context.Context, value seriesinteraction.StoredInteraction) error {
	if err := r.ready(); err != nil {
		return err
	}
	if err := r.validateInteraction(value); err != nil {
		return err
	}
	persisted, err := newInteractionPersistence(value)
	if err != nil {
		return err
	}
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		existing := newSeriesInteractionEntry(value.Hash)
		if getErr := tx.Get(ctx, existing.Record); getErr == nil {
			return seriesinteraction.ErrInvalidInteraction
		} else if !record.IsNotFound(getErr) {
			return getErr
		}
		entry := newSeriesInteractionEntry(value.Hash)
		*entry.Data = persisted
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func (r *SeriesInteractionRepository) Get(ctx context.Context, hash string) (seriesinteraction.StoredInteraction, error) {
	if err := r.ready(); err != nil || !seriesinteraction.ValidStorageHash(hash) {
		return seriesinteraction.StoredInteraction{}, seriesinteraction.ErrInteractionNotFound
	}
	var result seriesinteraction.StoredInteraction
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newSeriesInteractionEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return mapInteractionReadError(err)
		}
		value, err := decodeInteractionPersistence(*entry.Data, hash)
		if err != nil {
			return err
		}
		result = value
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *SeriesInteractionRepository) Update(ctx context.Context, hash string, update func(*seriesinteraction.StoredInteraction) error) (seriesinteraction.StoredInteraction, error) {
	if err := r.ready(); err != nil || !seriesinteraction.ValidStorageHash(hash) || update == nil {
		return seriesinteraction.StoredInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	var result seriesinteraction.StoredInteraction
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newSeriesInteractionEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return mapInteractionReadError(err)
		}
		value, err := decodeInteractionPersistence(*entry.Data, hash)
		original := cloneStoredInteraction(value)
		if err != nil {
			return err
		}
		if !value.ExpiresAt.After(r.now()) {
			return seriesinteraction.ErrInteractionNotFound
		}
		if err := update(&value); err != nil {
			return err
		}
		if !seriesinteraction.ValidateInteractionUpdate(original, value) {
			return seriesinteraction.ErrInvalidInteraction
		}
		if err := r.validateInteraction(value); err != nil {
			return err
		}
		stored, err := newInteractionPersistence(value)
		if err != nil {
			return err
		}
		*entry.Data = stored
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result = cloneStoredInteraction(value)
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *SeriesInteractionRepository) GetCommand(ctx context.Context, hash string) (seriesinteraction.StoredCommand, error) {
	if err := r.ready(); err != nil || !seriesinteraction.ValidStorageHash(hash) {
		return seriesinteraction.StoredCommand{}, seriesinteraction.ErrInteractionNotFound
	}
	var result seriesinteraction.StoredCommand
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newSeriesInteractionCommandEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return mapInteractionReadError(err)
		}
		value, err := decodeCommandPersistence(*entry.Data, hash)
		if err != nil {
			return err
		}
		result = value
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

// ReserveAndLinkCommand is deliberately one serializable transaction. It
// reads both manifests before either write, then either returns the existing
// linked receipt or writes the command and LastCommandID together.
func (r *SeriesInteractionRepository) ReserveAndLinkCommand(ctx context.Context, interactionHash string, candidate seriesinteraction.StoredCommand) (seriesinteraction.StoredCommand, bool, error) {
	if err := r.ready(); err != nil || !seriesinteraction.ValidStorageHash(interactionHash) || !seriesinteraction.ValidateStoredCommand(candidate) {
		return seriesinteraction.StoredCommand{}, false, seriesinteraction.ErrInvalidInteraction
	}
	var result seriesinteraction.StoredCommand
	created := false
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a stale "created" decision from an
		// aborted attempt can never survive into this attempt's outcome.
		created = false
		interactionEntry := newSeriesInteractionEntry(interactionHash)
		if err := tx.Get(ctx, interactionEntry.Record); err != nil {
			return mapInteractionReadError(err)
		}
		interaction, err := decodeInteractionPersistence(*interactionEntry.Data, interactionHash)
		if err != nil {
			return err
		}
		if interaction.Hash != interactionHash || !interaction.ExpiresAt.After(r.now()) || !interaction.RevokedAt.IsZero() || candidate.OperationKey != seriesinteraction.OperationKey(interaction) {
			return seriesinteraction.ErrInteractionNotFound
		}
		if interaction.LastCommandID != "" {
			commandEntry := newSeriesInteractionCommandEntry(storageCommandHash(interaction.LastCommandID))
			if err := tx.Get(ctx, commandEntry.Record); err != nil {
				return mapInteractionReadError(err)
			}
			command, err := decodeCommandPersistence(*commandEntry.Data, storageCommandHash(interaction.LastCommandID))
			if err != nil {
				return err
			}
			result = command
			return nil
		}
		if candidate.Hash != storageCommandHash(candidate.CommandID) {
			return seriesinteraction.ErrInvalidInteraction
		}
		operationEntry := newSeriesInteractionOperationEntry(candidate.OperationKey)
		if getErr := tx.Get(ctx, operationEntry.Record); getErr == nil {
			claim, claimErr := decodeOperationClaimPersistence(*operationEntry.Data, candidate.OperationKey)
			if claimErr != nil {
				return claimErr
			}
			claimedCommandEntry := newSeriesInteractionCommandEntry(claim.CommandHash)
			if commandErr := tx.Get(ctx, claimedCommandEntry.Record); commandErr != nil {
				return mapInteractionReadError(commandErr)
			}
			command, commandErr := decodeCommandPersistence(*claimedCommandEntry.Data, claim.CommandHash)
			if commandErr != nil || command.OperationKey != candidate.OperationKey {
				return seriesinteraction.ErrInvalidInteraction
			}
			interaction.LastCommandID = command.CommandID
			interactionStored, persistErr := newInteractionPersistence(interaction)
			if persistErr != nil {
				return persistErr
			}
			*interactionEntry.Data = interactionStored
			if persistErr := tx.Set(ctx, interactionEntry.Record); persistErr != nil {
				return persistErr
			}
			result = command
			return nil
		} else if !record.IsNotFound(getErr) {
			return getErr
		}
		claimStored, claimErr := newOperationClaimPersistence(persistedOperationClaim{OperationKey: candidate.OperationKey, CommandHash: candidate.Hash})
		if claimErr != nil {
			return claimErr
		}
		commandEntry := newSeriesInteractionCommandEntry(candidate.Hash)
		if getErr := tx.Get(ctx, commandEntry.Record); getErr == nil {
			command, err := decodeCommandPersistence(*commandEntry.Data, candidate.Hash)
			if err != nil {
				return err
			}
			if !seriesinteraction.SameCommandReservation(command, candidate) {
				return seriesinteraction.ErrInvalidInteraction
			}
			// A previous crash can leave a command document without the link.
			// Repair only an identical command in this same transaction.
			interaction.LastCommandID = candidate.CommandID
			interactionStored, persistErr := newInteractionPersistence(interaction)
			if persistErr != nil {
				return persistErr
			}
			*interactionEntry.Data = interactionStored
			if persistErr := tx.Set(ctx, interactionEntry.Record); persistErr != nil {
				return persistErr
			}
			*operationEntry.Data = claimStored
			if persistErr := tx.Insert(ctx, operationEntry.Record); persistErr != nil {
				return persistErr
			}
			result = command
			return nil
		} else if !record.IsNotFound(getErr) {
			return getErr
		}
		commandStored, err := newCommandPersistence(candidate)
		if err != nil {
			return err
		}
		if candidate.State != seriesinteraction.CommandInFlight {
			return seriesinteraction.ErrInvalidInteraction
		}
		interaction.LastCommandID = candidate.CommandID
		interactionStored, err := newInteractionPersistence(interaction)
		if err != nil {
			return err
		}
		*interactionEntry.Data = interactionStored
		*commandEntry.Data = commandStored
		*operationEntry.Data = claimStored
		if err := tx.Set(ctx, interactionEntry.Record); err != nil {
			return err
		}
		if err := tx.Insert(ctx, commandEntry.Record); err != nil {
			return err
		}
		if err := tx.Insert(ctx, operationEntry.Record); err != nil {
			return err
		}
		result, created = cloneStoredCommand(candidate), true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, created, err
}

func (r *SeriesInteractionRepository) UpdateCommand(ctx context.Context, hash string, update func(*seriesinteraction.StoredCommand) error) (seriesinteraction.StoredCommand, error) {
	if err := r.ready(); err != nil || !seriesinteraction.ValidStorageHash(hash) || update == nil {
		return seriesinteraction.StoredCommand{}, seriesinteraction.ErrInvalidInteraction
	}
	var result seriesinteraction.StoredCommand
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newSeriesInteractionCommandEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return mapInteractionReadError(err)
		}
		value, err := decodeCommandPersistence(*entry.Data, hash)
		original := cloneStoredCommand(value)
		if err != nil {
			return err
		}
		if err := update(&value); err != nil {
			return err
		}
		if !seriesinteraction.ValidateCommandUpdate(original, value) {
			return seriesinteraction.ErrInvalidInteraction
		}
		stored, err := newCommandPersistence(value)
		if err != nil {
			return err
		}
		*entry.Data = stored
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result = cloneStoredCommand(value)
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *SeriesInteractionRepository) ready() error {
	if r == nil || r.DB == nil || r.now == nil {
		return seriesinteraction.ErrInvalidInteraction
	}
	return nil
}

func (r *SeriesInteractionRepository) validateInteraction(value seriesinteraction.StoredInteraction) error {
	if !seriesinteraction.ValidStorageHash(value.Hash) || !seriesinteraction.ValidateStoredInteraction(value, r.now(), maxSeriesInteractionLifetime) {
		return seriesinteraction.ErrInvalidInteraction
	}
	return nil
}

func newInteractionPersistence(value seriesinteraction.StoredInteraction) (persistedSeriesInteraction, error) {
	payload, err := json.Marshal(cloneStoredInteraction(value))
	if err != nil || len(payload) == 0 || len(payload) > maxSeriesInteractionPayloadBytes {
		return persistedSeriesInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	sum := sha256.Sum256(payload)
	return persistedSeriesInteraction{SchemaVersion: seriesInteractionSchemaVersion, Payload: append([]byte(nil), payload...), PayloadSHA256: hex.EncodeToString(sum[:]), ExpiresAt: value.ExpiresAt.UTC()}, nil
}

func newCommandPersistence(value seriesinteraction.StoredCommand) (persistedSeriesInteraction, error) {
	payload, err := json.Marshal(cloneStoredCommand(value))
	if err != nil || len(payload) == 0 || len(payload) > maxSeriesInteractionPayloadBytes || !seriesinteraction.ValidateStoredCommand(value) {
		return persistedSeriesInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	sum := sha256.Sum256(payload)
	return persistedSeriesInteraction{SchemaVersion: seriesInteractionSchemaVersion, Payload: append([]byte(nil), payload...), PayloadSHA256: hex.EncodeToString(sum[:])}, nil
}

func newOperationClaimPersistence(value persistedOperationClaim) (persistedSeriesInteraction, error) {
	if !seriesinteraction.ValidStorageHash(value.OperationKey) || !seriesinteraction.ValidStorageHash(value.CommandHash) {
		return persistedSeriesInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	payload, err := json.Marshal(value)
	if err != nil || len(payload) == 0 || len(payload) > maxSeriesInteractionPayloadBytes {
		return persistedSeriesInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	sum := sha256.Sum256(payload)
	return persistedSeriesInteraction{SchemaVersion: seriesInteractionSchemaVersion, Payload: append([]byte(nil), payload...), PayloadSHA256: hex.EncodeToString(sum[:])}, nil
}

func decodeInteractionPersistence(value persistedSeriesInteraction, expectedHash string) (seriesinteraction.StoredInteraction, error) {
	var result seriesinteraction.StoredInteraction
	if err := validateInteractionPersistence(value, &result); err != nil {
		return seriesinteraction.StoredInteraction{}, err
	}
	if result.Hash != expectedHash || value.ExpiresAt.Location() != time.UTC || result.ExpiresAt.Location() != time.UTC || !value.ExpiresAt.Equal(result.ExpiresAt) {
		return seriesinteraction.StoredInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	if !seriesinteraction.ValidateStoredInteraction(result, time.Time{}, 0) {
		return seriesinteraction.StoredInteraction{}, seriesinteraction.ErrInvalidInteraction
	}
	return cloneStoredInteraction(result), nil
}

func decodeCommandPersistence(value persistedSeriesInteraction, expectedHash string) (seriesinteraction.StoredCommand, error) {
	var result seriesinteraction.StoredCommand
	if err := validateInteractionPersistence(value, &result); err != nil {
		return seriesinteraction.StoredCommand{}, err
	}
	if result.Hash != expectedHash || result.Hash != storageCommandHash(result.CommandID) || !seriesinteraction.ValidateStoredCommand(result) {
		return seriesinteraction.StoredCommand{}, seriesinteraction.ErrInvalidInteraction
	}
	return cloneStoredCommand(result), nil
}

func decodeOperationClaimPersistence(value persistedSeriesInteraction, expectedKey string) (persistedOperationClaim, error) {
	var result persistedOperationClaim
	if err := validateInteractionPersistence(value, &result); err != nil || result.OperationKey != expectedKey || !seriesinteraction.ValidStorageHash(result.OperationKey) || !seriesinteraction.ValidStorageHash(result.CommandHash) {
		return persistedOperationClaim{}, seriesinteraction.ErrInvalidInteraction
	}
	return result, nil
}

func validateInteractionPersistence(value persistedSeriesInteraction, target any) error {
	if value.SchemaVersion != seriesInteractionSchemaVersion || len(value.Payload) == 0 || len(value.Payload) > maxSeriesInteractionPayloadBytes || len(value.PayloadSHA256) != sha256.Size*2 {
		return seriesinteraction.ErrInvalidInteraction
	}
	sum := sha256.Sum256(value.Payload)
	if hex.EncodeToString(sum[:]) != value.PayloadSHA256 || json.Unmarshal(value.Payload, target) != nil {
		return seriesinteraction.ErrInvalidInteraction
	}
	return nil
}

func storageCommandHash(commandID string) string {
	sum := sha256.Sum256([]byte(commandID))
	return hex.EncodeToString(sum[:])
}

func mapInteractionReadError(err error) error {
	if record.IsNotFound(err) {
		return seriesinteraction.ErrInteractionNotFound
	}
	return fmt.Errorf("series interaction persistence: %w", err)
}

func cloneStoredInteraction(value seriesinteraction.StoredInteraction) seriesinteraction.StoredInteraction {
	value.AllowedActions = append([]contract4competios.InteractionAction(nil), value.AllowedActions...)
	return value
}

func cloneStoredCommand(value seriesinteraction.StoredCommand) seriesinteraction.StoredCommand {
	payload, _ := json.Marshal(value)
	_ = json.Unmarshal(payload, &value)
	return value
}
