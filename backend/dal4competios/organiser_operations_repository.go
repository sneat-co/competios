package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
)

const (
	organiserOperationsCollection = "organiserOperations"
	organiserOperationSchema      = 1
	maxOrganiserOperationBytes    = 64 * 1024
	organiserOperationLease       = 30 * time.Second
)

// OrganiserOperationsRepository is the durable, hash-addressed selection
// handle repository. The random ops1 handle is never a document ID or stored
// value; only its SHA-256 digest reaches Firestore.
type OrganiserOperationsRepository struct{ DB dal.DB }

func NewOrganiserOperationsRepository(db dal.DB) *OrganiserOperationsRepository {
	return &OrganiserOperationsRepository{DB: db}
}

var _ api4competiosapp.OrganiserOperationHandleRepository = (*OrganiserOperationsRepository)(nil)

type persistedOrganiserOperation struct {
	Schema    int       `firestore:"schema" json:"schema"`
	Payload   []byte    `firestore:"payload" json:"payload"`
	SHA256    string    `firestore:"sha256" json:"sha256"`
	ExpiresAt time.Time `firestore:"expiresAt" json:"expiresAt"`
	RetireAt  time.Time `firestore:"retireAt" json:"retireAt"`
}
type persistedOrganiserOperationEntry = record.DataWithID[string, *persistedOrganiserOperation]

func organiserOperationKey(hash string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), organiserOperationsCollection, hash)
}
func newOrganiserOperationEntry(hash string) persistedOrganiserOperationEntry {
	return record.NewDataWithID(hash, organiserOperationKey(hash), new(persistedOrganiserOperation))
}
func newOrganiserOperationQueryRecord() record.Record {
	return record.NewRecordWithData(record.NewIncompleteKey(organiserOperationsCollection, reflect.String, extensionKey()), new(persistedOrganiserOperation))
}

func (r *OrganiserOperationsRepository) CreateOrganiserOperation(ctx context.Context, value api4competiosapp.OrganiserOperationRecord) error {
	if r == nil || r.DB == nil || !validOrganiserOperationRecord(value) {
		return api4competios.ErrInvalid
	}
	persisted, err := encodeOrganiserOperation(value)
	if err != nil {
		return err
	}
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newOrganiserOperationEntry(value.Hash)
		if err := tx.Get(ctx, entry.Record); err == nil {
			return api4competios.ErrConflict
		} else if !record.IsNotFound(err) {
			return err
		}
		*entry.Data = persisted
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func (r *OrganiserOperationsRepository) GetOrganiserOperation(ctx context.Context, hash string) (api4competiosapp.OrganiserOperationRecord, error) {
	if r == nil || r.DB == nil || !validHash(hash) {
		return api4competiosapp.OrganiserOperationRecord{}, api4competios.ErrNotFound
	}
	var result api4competiosapp.OrganiserOperationRecord
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newOrganiserOperationEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return api4competios.ErrNotFound
			}
			return err
		}
		value, err := decodeOrganiserOperation(*entry.Data, hash)
		if err != nil {
			return err
		}
		result = value
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

// Reserve is one serializable transition. An expired lease can be reclaimed
// only by the same command digest, so recovery after a crash invokes the same
// underlying Competios command ID and remains idempotent.
func (r *OrganiserOperationsRepository) ReserveOrganiserOperation(ctx context.Context, hash, commandDigest string, observed, lease time.Time) (api4competiosapp.OrganiserOperationRecord, bool, error) {
	if r == nil || r.DB == nil || !validHash(hash) || !validHash(commandDigest) || observed.IsZero() || !lease.After(observed) || lease.Sub(observed) > organiserOperationLease {
		return api4competiosapp.OrganiserOperationRecord{}, false, api4competios.ErrInvalid
	}
	var result api4competiosapp.OrganiserOperationRecord
	execute := false
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// The datastore SDK can rerun this callback on a retryable conflict
		// (e.g. Firestore ABORTED); reset per-attempt state so a stale
		// "should execute" flag from a prior aborted attempt never survives
		// into an attempt that takes a different, non-executing path.
		execute = false
		entry := newOrganiserOperationEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return api4competios.ErrNotFound
			}
			return err
		}
		value, err := decodeOrganiserOperation(*entry.Data, hash)
		if err != nil {
			return err
		}
		if !value.ReplayExpiresAt.After(observed) {
			return api4competios.ErrNotFound
		}
		if value.Outcome == nil && !value.PrivatePayloadExpiresAt.After(observed) {
			return api4competios.ErrInvalid
		}
		if value.CommandDigest == "" {
			if !value.ExpiresAt.After(observed) {
				return api4competios.ErrNotFound
			}
			value.CommandDigest = commandDigest
			value.RedeemedAt = observed.UTC()
		} else if value.CommandDigest != commandDigest {
			return api4competios.ErrConflict
		}
		if value.Outcome != nil {
			result = value
			return nil
		}
		if value.Selection == nil || value.RedeemedAt.IsZero() || !value.ExpiresAt.After(value.RedeemedAt) {
			return api4competios.ErrInvalid
		}
		if value.LeaseUntil.After(observed) {
			result = value
			return nil
		}
		value.RedemptionGeneration++
		value.LeaseIssuedAt = observed.UTC()
		value.LeaseUntil = lease.UTC()
		stored, err := encodeOrganiserOperation(value)
		if err != nil {
			return err
		}
		*entry.Data = stored
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result, execute = value, true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, execute, err
}

func (r *OrganiserOperationsRepository) CompleteOrganiserOperation(ctx context.Context, hash, commandDigest string, generation int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	if r == nil || r.DB == nil || !validHash(hash) || !validHash(commandDigest) || generation < 1 || observed.IsZero() || outcome.Action == "" || outcome.CompetitionVersion < 1 {
		return api4competios.ErrInvalid
	}
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newOrganiserOperationEntry(hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return api4competios.ErrNotFound
			}
			return err
		}
		value, err := decodeOrganiserOperation(*entry.Data, hash)
		if err != nil {
			return err
		}
		if !value.ReplayExpiresAt.After(observed) {
			return api4competios.ErrNotFound
		}
		if value.CommandDigest != commandDigest || value.RedemptionGeneration != generation || value.RedeemedAt.IsZero() || !value.ExpiresAt.After(value.RedeemedAt) {
			return api4competios.ErrConflict
		}
		candidate := value
		candidate.Outcome = &outcome
		candidate.LeaseIssuedAt = time.Time{}
		candidate.LeaseUntil = time.Time{}
		if !api4competiosapp.ValidateOrganiserOperationRecord(candidate) {
			return api4competios.ErrInvalid
		}
		if value.Outcome != nil {
			if *value.Outcome != outcome {
				return api4competios.ErrConflict
			}
			return nil
		}
		value.Outcome = &outcome
		value.LeaseIssuedAt = time.Time{}
		value.LeaseUntil = time.Time{}
		stored, err := encodeOrganiserOperation(value)
		if err != nil {
			return err
		}
		*entry.Data = stored
		return tx.Set(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func (r *OrganiserOperationsRepository) CompactOrganiserOperations(ctx context.Context, observed time.Time, limit int) (api4competiosapp.OrganiserOperationCompactionOutcome, error) {
	if r == nil || r.DB == nil || observed.IsZero() || limit < 1 || limit > 100 {
		return api4competiosapp.OrganiserOperationCompactionOutcome{}, api4competios.ErrInvalid
	}
	result := api4competiosapp.OrganiserOperationCompactionOutcome{}
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// The datastore SDK can rerun this callback on a retryable conflict
		// (e.g. Firestore ABORTED); reset the accumulator so a retried
		// attempt re-derives the count fresh instead of double-counting on
		// top of a prior aborted attempt's tally.
		result = api4competiosapp.OrganiserOperationCompactionOutcome{}
		query := dal.From(dal.NewCollectionRef(organiserOperationsCollection, "", extensionKey())).NewQuery().
			WhereField("retireAt", dal.LessOrEqual, observed.UTC()).OrderBy(dal.AscendingField("retireAt")).Limit(limit + 1).
			SelectIntoRecord(func() record.Record { return newOrganiserOperationQueryRecord() })
		records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx, dal.WithLimit(limit+1))
		if err != nil {
			return err
		}
		result.More = len(records) > limit
		for index, item := range records {
			if index == limit {
				break
			}
			persisted, ok := item.Data().(*persistedOrganiserOperation)
			if !ok || persisted == nil {
				return api4competios.ErrInvalid
			}
			hash := fmt.Sprint(item.Key().ID)
			value, err := decodeOrganiserOperation(*persisted, hash)
			if err != nil || !item.Key().Equal(organiserOperationKey(hash)) {
				return api4competios.ErrInvalid
			}
			if value.LeaseUntil.After(observed) {
				continue
			}
			if value.Outcome == nil || value.Selection == nil {
				if err := tx.Delete(ctx, item.Key()); err != nil {
					return err
				}
			} else {
				value.Selection = nil
				value.SeriesSpace, value.EditionID, value.Deployment = "", "", ""
				value.CompactedAt = observed.UTC()
				stored, err := encodeOrganiserOperation(value)
				if err != nil {
					return err
				}
				entry := newOrganiserOperationEntry(hash)
				*entry.Data = stored
				if err := tx.Set(ctx, entry.Record); err != nil {
					return err
				}
			}
			result.Processed++
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func encodeOrganiserOperation(value api4competiosapp.OrganiserOperationRecord) (persistedOrganiserOperation, error) {
	if !validOrganiserOperationRecord(value) {
		return persistedOrganiserOperation{}, api4competios.ErrInvalid
	}
	payload, err := json.Marshal(value)
	if err != nil || len(payload) == 0 || len(payload) > maxOrganiserOperationBytes {
		return persistedOrganiserOperation{}, api4competios.ErrInvalid
	}
	sum := sha256.Sum256(payload)
	return persistedOrganiserOperation{Schema: organiserOperationSchema, Payload: append([]byte(nil), payload...), SHA256: hex.EncodeToString(sum[:]), ExpiresAt: value.ExpiresAt.UTC(), RetireAt: organiserOperationRetireAt(value)}, nil
}
func decodeOrganiserOperation(value persistedOrganiserOperation, expected string) (api4competiosapp.OrganiserOperationRecord, error) {
	var result api4competiosapp.OrganiserOperationRecord
	if value.Schema != organiserOperationSchema || len(value.Payload) == 0 || len(value.Payload) > maxOrganiserOperationBytes || !validHash(value.SHA256) {
		return result, api4competios.ErrInvalid
	}
	sum := sha256.Sum256(value.Payload)
	if json.Unmarshal(value.Payload, &result) != nil || hex.EncodeToString(sum[:]) != value.SHA256 || result.Hash != expected || !validOrganiserOperationRecord(result) || !value.ExpiresAt.Equal(result.ExpiresAt) || !value.RetireAt.Equal(organiserOperationRetireAt(result)) {
		return api4competiosapp.OrganiserOperationRecord{}, api4competios.ErrInvalid
	}
	return result, nil
}
func validHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
func validOrganiserOperationRecord(value api4competiosapp.OrganiserOperationRecord) bool {
	return api4competiosapp.ValidateOrganiserOperationRecord(value)
}

func organiserOperationRetireAt(value api4competiosapp.OrganiserOperationRecord) time.Time {
	if value.Outcome != nil && value.Selection == nil {
		return value.ReplayExpiresAt.UTC()
	}
	retire := value.PrivatePayloadExpiresAt.UTC()
	if value.LeaseUntil.After(retire) {
		return value.LeaseUntil.UTC()
	}
	return retire
}
