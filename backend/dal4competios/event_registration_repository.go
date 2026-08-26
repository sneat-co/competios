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
	"github.com/sneat-co/competios/backend/competios"
)

const (
	eventRegistrationsCollection      = "eventRegistrations"
	registrationAccountsCollection    = "registrationAccounts"
	registrationAccountIndexCollectio = "accountRegistrations"
	paidParticipationCollection       = "paidParticipationAttempts"
	participationBookingsCollection   = "participationBookings"
	attendanceProjectionsCollection   = "attendanceProjections"
	attendanceEventsCollection        = "attendanceEvents"
	attendanceEventIndexCollection    = "eventAttendance"
	attendanceOutboxCollection        = "attendanceOutbox"

	registrationSchemaVersion = 1
	maxRegistrationJSONBytes  = 256 * 1024
)

var _ competios.EventRegistrationRepository = (*Repository)(nil)

// persistedRegistrationReceipt stores the umbrella receipt as one opaque
// payload with an integrity digest, exactly as the Event records do. The
// indexed fields exist only so the per-account list can scope without decoding
// every payload, and they are re-checked against the decoded receipt on load.
type persistedRegistrationReceipt struct {
	SchemaVersion int                 `json:"schemaVersion" firestore:"schemaVersion"`
	CommandID     string              `json:"commandID" firestore:"commandID"`
	EventID       competios.EventID   `json:"eventID" firestore:"eventID"`
	AccountID     competios.AccountID `json:"accountID" firestore:"accountID"`
	PayloadHash   string              `json:"payloadHash" firestore:"payloadHash"`
	Payload       []byte              `json:"payload" firestore:"payload"`
	SHA256        string              `json:"sha256" firestore:"sha256"`
}

// persistedRegistrationIndexEntry is one membership row under an account. It
// is what makes "my registrations for this Event" a scoped query rather than a
// scan another participant's receipt could fall into.
type persistedRegistrationIndexEntry struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	CommandID     string            `json:"commandID" firestore:"commandID"`
	EventID       competios.EventID `json:"eventID" firestore:"eventID"`
}

// persistedPaidAttempt holds the safe projection of a Bookius attempt. There
// is no checkout URL, session or provider token field to store one in.
type persistedPaidAttempt struct {
	SchemaVersion    int                                     `json:"schemaVersion" firestore:"schemaVersion"`
	AttemptID        competios.ParticipationPaymentAttemptID `json:"attemptID" firestore:"attemptID"`
	BookingReference competios.BookingReference              `json:"bookingReference" firestore:"bookingReference"`
	State            string                                  `json:"state" firestore:"state"`
	Payload          []byte                                  `json:"payload" firestore:"payload"`
	SHA256           string                                  `json:"sha256" firestore:"sha256"`
}

// persistedBookingIndex resolves the reference a cancellation arrives with. It
// is inserted, never updated, so two attempts cannot claim one booking.
type persistedBookingIndex struct {
	SchemaVersion    int                                     `json:"schemaVersion" firestore:"schemaVersion"`
	BookingReference competios.BookingReference              `json:"bookingReference" firestore:"bookingReference"`
	AttemptID        competios.ParticipationPaymentAttemptID `json:"attemptID" firestore:"attemptID"`
}

type persistedAttendanceProjection struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	EntryID       competios.EntryID `json:"entryID" firestore:"entryID"`
	EventID       competios.EventID `json:"eventID" firestore:"eventID"`
	State         string            `json:"state" firestore:"state"`
	EnqueuedAt    time.Time         `json:"enqueuedAt" firestore:"enqueuedAt"`
	Payload       []byte            `json:"payload" firestore:"payload"`
	SHA256        string            `json:"sha256" firestore:"sha256"`
}

// persistedAttendanceOutboxEntry is the drainable-work index. A row exists
// only while the intention is unsettled, so the worker's query reads pending
// work rather than filtering the whole projection collection.
type persistedAttendanceOutboxEntry struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	EntryID       competios.EntryID `json:"entryID" firestore:"entryID"`
	EnqueuedAt    time.Time         `json:"enqueuedAt" firestore:"enqueuedAt"`
}

type persistedAttendanceIndexEntry struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	EntryID       competios.EntryID `json:"entryID" firestore:"entryID"`
}

func eventRegistrationKey(commandID string) *record.Key {
	return referenceBootstrapKey(eventRegistrationsCollection, "event-registration", commandID)
}

func registrationAccountKey(account competios.AccountID) *record.Key {
	return referenceBootstrapKey(registrationAccountsCollection, "registration-account", string(account))
}

func registrationAccountIndexKey(account competios.AccountID, commandID string) *record.Key {
	return referenceBootstrapKeyWithParent(registrationAccountKey(account), registrationAccountIndexCollectio,
		"account-registration", commandID)
}

func paidParticipationKey(id competios.ParticipationPaymentAttemptID) *record.Key {
	return referenceBootstrapKey(paidParticipationCollection, "paid-participation", string(id))
}

func participationBookingKey(reference competios.BookingReference) *record.Key {
	return referenceBootstrapKey(participationBookingsCollection, "participation-booking", string(reference))
}

func attendanceProjectionKey(id competios.EntryID) *record.Key {
	return referenceBootstrapKey(attendanceProjectionsCollection, "attendance-projection", string(id))
}

func attendanceEventKey(id competios.EventID) *record.Key {
	return referenceBootstrapKey(attendanceEventsCollection, "attendance-event", string(id))
}

func attendanceEventIndexKey(eventID competios.EventID, entryID competios.EntryID) *record.Key {
	return referenceBootstrapKeyWithParent(attendanceEventKey(eventID), attendanceEventIndexCollection,
		"event-attendance", string(entryID))
}

func attendanceOutboxKey(id competios.EntryID) *record.Key {
	return referenceBootstrapKey(attendanceOutboxCollection, "attendance-outbox", string(id))
}

func newEventRegistrationEntry(commandID string) record.DataWithID[string, *persistedRegistrationReceipt] {
	key := eventRegistrationKey(commandID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedRegistrationReceipt))
}

func newRegistrationAccountIndexEntry(account competios.AccountID, commandID string) record.DataWithID[string, *persistedRegistrationIndexEntry] {
	key := registrationAccountIndexKey(account, commandID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedRegistrationIndexEntry))
}

func newPaidParticipationEntry(id competios.ParticipationPaymentAttemptID) record.DataWithID[string, *persistedPaidAttempt] {
	key := paidParticipationKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedPaidAttempt))
}

func newParticipationBookingEntry(reference competios.BookingReference) record.DataWithID[string, *persistedBookingIndex] {
	key := participationBookingKey(reference)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedBookingIndex))
}

func newAttendanceProjectionEntry(id competios.EntryID) record.DataWithID[string, *persistedAttendanceProjection] {
	key := attendanceProjectionKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedAttendanceProjection))
}

func newAttendanceOutboxEntry(id competios.EntryID) record.DataWithID[string, *persistedAttendanceOutboxEntry] {
	key := attendanceOutboxKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedAttendanceOutboxEntry))
}

func newAttendanceEventIndexEntry(eventID competios.EventID, entryID competios.EntryID) record.DataWithID[string, *persistedAttendanceIndexEntry] {
	key := attendanceEventIndexKey(eventID, entryID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedAttendanceIndexEntry))
}

func newRegistrationAccountQueryRecord(account competios.AccountID) record.Record {
	key := record.NewIncompleteKey(registrationAccountIndexCollectio, reflect.String, registrationAccountKey(account))
	return record.NewRecordWithData(key, new(persistedRegistrationIndexEntry))
}

func newAttendanceOutboxQueryRecord() record.Record {
	key := record.NewIncompleteKey(attendanceOutboxCollection, reflect.String, extensionKey())
	return record.NewRecordWithData(key, new(persistedAttendanceOutboxEntry))
}

func newAttendanceEventQueryRecord(eventID competios.EventID) record.Record {
	key := record.NewIncompleteKey(attendanceEventIndexCollection, reflect.String, attendanceEventKey(eventID))
	return record.NewRecordWithData(key, new(persistedAttendanceIndexEntry))
}

// EnsureEventRegistrationReceipt inserts the receipt and its account index row
// in one serialisable transaction. The read-then-insert is safe under that
// isolation level: two concurrent first submits of the same command cannot
// both observe the miss and commit.
func (r *Repository) EnsureEventRegistrationReceipt(
	ctx context.Context,
	receipt competios.EventRegistrationReceipt,
) (stored competios.EventRegistrationReceipt, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRegistrationReceipt{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventRegistrationReceipt(receipt); err != nil {
		return competios.EventRegistrationReceipt{}, false, err
	}
	persisted, err := encodeRegistrationReceipt(receipt)
	if err != nil {
		return competios.EventRegistrationReceipt{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created = competios.EventRegistrationReceipt{}, false
		entry := newEventRegistrationEntry(receipt.CommandID)
		switch getErr := tx.Get(txCtx, entry.Record); {
		case getErr == nil:
			existing, decodeErr := decodeRegistrationReceipt(*entry.Data, receipt.CommandID)
			if decodeErr != nil {
				return decodeErr
			}
			if !competios.SameRegistrationCommand(existing, receipt) {
				return competios.ErrCommandConflict
			}
			stored = existing
			return nil
		case !record.IsNotFound(getErr):
			return getErr
		}
		*entry.Data = persisted
		if insertErr := tx.Insert(txCtx, entry.Record); insertErr != nil {
			return insertErr
		}
		index := newRegistrationAccountIndexEntry(receipt.ApplicantAccountID, receipt.CommandID)
		*index.Data = persistedRegistrationIndexEntry{SchemaVersion: registrationSchemaVersion,
			CommandID: receipt.CommandID, EventID: receipt.EventID}
		if insertErr := tx.Insert(txCtx, index.Record); insertErr != nil {
			return insertErr
		}
		stored, created = competios.CloneEventRegistrationReceipt(receipt), true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRegistrationReceipt{}, false, err
	}
	return stored, created, nil
}

func (r *Repository) GetEventRegistrationReceipt(ctx context.Context, commandID string) (stored competios.EventRegistrationReceipt, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRegistrationReceipt{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		stored, loadErr = loadRegistrationReceiptInTransaction(txCtx, tx, commandID)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	return stored, nil
}

func (r *Repository) ListEventRegistrationReceipts(
	ctx context.Context,
	eventID competios.EventID,
	account competios.AccountID,
) (result []competios.EventRegistrationReceipt, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if competios.ValidateEventID(eventID) != nil || account == "" {
		return nil, competios.ErrInvalidRegistrationCommand
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(registrationAccountIndexCollectio, "", registrationAccountKey(account))).NewQuery().
			OrderBy(dal.AscendingField("commandID")).
			SelectIntoRecord(func() record.Record { return newRegistrationAccountQueryRecord(account) })
		records, queryErr := dal.ExecuteQueryAndReadAllToRecords(txCtx, query, tx)
		if queryErr != nil {
			return queryErr
		}
		result = make([]competios.EventRegistrationReceipt, 0, len(records))
		for _, item := range records {
			entry, ok := item.Data().(*persistedRegistrationIndexEntry)
			if !ok || entry == nil || entry.SchemaVersion != registrationSchemaVersion {
				return competios.ErrInvalidRegistrationCommand
			}
			if entry.EventID != eventID {
				continue
			}
			loaded, loadErr := loadRegistrationReceiptInTransaction(txCtx, tx, entry.CommandID)
			if loadErr != nil {
				return loadErr
			}
			// The index is a hint; the receipt itself is the authority on who
			// owns it, so a drifted row cannot widen what an account reads.
			if loaded.ApplicantAccountID != account || loaded.EventID != eventID {
				return competios.ErrInvalidRegistrationCommand
			}
			result = append(result, loaded)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// RecordRegistrationChildOutcome re-reads the receipt inside the transaction
// and advances one child under the monotonicity rule. Two workers settling two
// different children therefore cannot lose each other's write, and two racing
// to settle the same one converge on the first answer.
func (r *Repository) RecordRegistrationChildOutcome(
	ctx context.Context,
	commandID string,
	tournamentID competios.TournamentID,
	outcome competios.RegistrationChildOutcome,
) (stored competios.EventRegistrationReceipt, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRegistrationReceipt{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateRegistrationChildOutcome(outcome); err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored = competios.EventRegistrationReceipt{}
		entry := newEventRegistrationEntry(commandID)
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrRegistrationNotFound
			}
			return getErr
		}
		current, decodeErr := decodeRegistrationReceipt(*entry.Data, commandID)
		if decodeErr != nil {
			return decodeErr
		}
		updated, applyErr := competios.ApplyRegistrationChildOutcome(current, tournamentID, outcome)
		if applyErr != nil {
			return applyErr
		}
		persisted, encodeErr := encodeRegistrationReceipt(updated)
		if encodeErr != nil {
			return encodeErr
		}
		*entry.Data = persisted
		if setErr := tx.Set(txCtx, entry.Record); setErr != nil {
			return setErr
		}
		stored = updated
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	return stored, nil
}

func (r *Repository) PutPaidParticipationAttempt(
	ctx context.Context,
	attempt competios.PaidParticipationAttempt,
) (stored competios.PaidParticipationAttempt, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.PaidParticipationAttempt{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidatePaidParticipationAttemptProjection(attempt); err != nil {
		return competios.PaidParticipationAttempt{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created = competios.PaidParticipationAttempt{}, false

		// Collect: every read happens before any write, or dalgo2memory (and
		// real Firestore) reject the transaction with "read after write in
		// transaction".
		booking := newParticipationBookingEntry(attempt.BookingReference)
		bookingExists := false
		switch getErr := tx.Get(txCtx, booking.Record); {
		case getErr == nil:
			bookingExists = true
			if booking.Data.AttemptID != attempt.AttemptID {
				return competios.ErrCommandConflict
			}
		case !record.IsNotFound(getErr):
			return getErr
		}

		entry := newPaidParticipationEntry(attempt.AttemptID)
		var current competios.PaidParticipationAttempt
		entryExists := false
		switch getErr := tx.Get(txCtx, entry.Record); {
		case getErr == nil:
			entryExists = true
			var decodeErr error
			current, decodeErr = decodePaidAttempt(*entry.Data, attempt.AttemptID)
			if decodeErr != nil {
				return decodeErr
			}
		case !record.IsNotFound(getErr):
			return getErr
		default:
			created = true
		}
		if entryExists {
			if transitionErr := competios.ValidatePaidAttemptTransition(current, attempt); transitionErr != nil {
				return transitionErr
			}
		}

		persisted, encodeErr := encodePaidAttempt(attempt)
		if encodeErr != nil {
			return encodeErr
		}

		// Apply: every write happens after every read above.
		if !bookingExists {
			*booking.Data = persistedBookingIndex{SchemaVersion: registrationSchemaVersion,
				BookingReference: attempt.BookingReference, AttemptID: attempt.AttemptID}
			if insertErr := tx.Insert(txCtx, booking.Record); insertErr != nil {
				return insertErr
			}
		}
		*entry.Data = persisted
		if setErr := tx.Set(txCtx, entry.Record); setErr != nil {
			return setErr
		}
		stored = attempt
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.PaidParticipationAttempt{}, false, err
	}
	return stored, created, nil
}

func (r *Repository) GetPaidParticipationAttempt(
	ctx context.Context,
	id competios.ParticipationPaymentAttemptID,
) (stored competios.PaidParticipationAttempt, err error) {
	if r == nil || r.DB == nil {
		return competios.PaidParticipationAttempt{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		stored, loadErr = loadPaidAttemptInTransaction(txCtx, tx, id)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.PaidParticipationAttempt{}, err
	}
	return stored, nil
}

func (r *Repository) GetPaidParticipationAttemptByBooking(
	ctx context.Context,
	reference competios.BookingReference,
) (stored competios.PaidParticipationAttempt, err error) {
	if r == nil || r.DB == nil {
		return competios.PaidParticipationAttempt{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		booking := newParticipationBookingEntry(reference)
		if getErr := tx.Get(txCtx, booking.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrRegistrationAttemptNotFound
			}
			return getErr
		}
		if booking.Data.SchemaVersion != registrationSchemaVersion || booking.Data.BookingReference != reference {
			return competios.ErrRegistrationAttemptNotFound
		}
		loaded, loadErr := loadPaidAttemptInTransaction(txCtx, tx, booking.Data.AttemptID)
		if loadErr != nil {
			return loadErr
		}
		if loaded.BookingReference != reference {
			return competios.ErrRegistrationAttemptNotFound
		}
		stored = loaded
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.PaidParticipationAttempt{}, err
	}
	return stored, nil
}

// EnqueueAttendanceProjection writes the projection row, its Event index row
// and its outbox row together. An existing row is returned untouched whatever
// state it reached, so a registration retry repairs a lost intention without
// re-inviting an Entry whose invitation already went out.
func (r *Repository) EnqueueAttendanceProjection(
	ctx context.Context,
	value competios.AttendanceProjectionRecord,
) (stored competios.AttendanceProjectionRecord, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.AttendanceProjectionRecord{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateAttendanceProjectionRecord(value); err != nil {
		return competios.AttendanceProjectionRecord{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created = competios.AttendanceProjectionRecord{}, false
		entry := newAttendanceProjectionEntry(value.EntryID)
		switch getErr := tx.Get(txCtx, entry.Record); {
		case getErr == nil:
			existing, decodeErr := decodeAttendanceProjection(*entry.Data, value.EntryID)
			if decodeErr != nil {
				return decodeErr
			}
			if existing.EventID != value.EventID || existing.TournamentID != value.TournamentID ||
				existing.CompetitionID != value.CompetitionID ||
				existing.RegistrationCommandID != value.RegistrationCommandID {
				return competios.ErrCommandConflict
			}
			stored = existing
			return nil
		case !record.IsNotFound(getErr):
			return getErr
		}
		persisted, encodeErr := encodeAttendanceProjection(value)
		if encodeErr != nil {
			return encodeErr
		}
		*entry.Data = persisted
		if insertErr := tx.Insert(txCtx, entry.Record); insertErr != nil {
			return insertErr
		}
		index := newAttendanceEventIndexEntry(value.EventID, value.EntryID)
		*index.Data = persistedAttendanceIndexEntry{SchemaVersion: registrationSchemaVersion, EntryID: value.EntryID}
		if insertErr := tx.Insert(txCtx, index.Record); insertErr != nil {
			return insertErr
		}
		outbox := newAttendanceOutboxEntry(value.EntryID)
		*outbox.Data = persistedAttendanceOutboxEntry{SchemaVersion: registrationSchemaVersion,
			EntryID: value.EntryID, EnqueuedAt: value.EnqueuedAt.UTC()}
		if insertErr := tx.Insert(txCtx, outbox.Record); insertErr != nil {
			return insertErr
		}
		stored, created = competios.CloneAttendanceProjectionRecord(value), true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.AttendanceProjectionRecord{}, false, err
	}
	return stored, created, nil
}

func (r *Repository) ListPendingAttendanceProjections(ctx context.Context, limit int) (result []competios.AttendanceProjectionRecord, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if limit < 1 {
		limit = competios.MaxAttendanceProjectionBatch
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(attendanceOutboxCollection, "", extensionKey())).NewQuery().
			OrderBy(dal.AscendingField("enqueuedAt")).Limit(limit).
			SelectIntoRecord(newAttendanceOutboxQueryRecord)
		records, queryErr := dal.ExecuteQueryAndReadAllToRecords(txCtx, query, tx)
		if queryErr != nil {
			return queryErr
		}
		result = make([]competios.AttendanceProjectionRecord, 0, len(records))
		for _, item := range records {
			entry, ok := item.Data().(*persistedAttendanceOutboxEntry)
			if !ok || entry == nil || entry.SchemaVersion != registrationSchemaVersion {
				return competios.ErrInvalidAttendanceProjection
			}
			loaded, loadErr := loadAttendanceProjectionInTransaction(txCtx, tx, entry.EntryID)
			if loadErr != nil {
				return loadErr
			}
			// The outbox row is the work index; the projection is the
			// authority on whether the work is still outstanding.
			if loaded.State != competios.AttendanceProjectionPending &&
				loaded.State != competios.AttendanceProjectionRevokePending {
				continue
			}
			result = append(result, loaded)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// SettleAttendanceProjection advances one row and keeps the outbox index in
// step: a row that reached a settled state loses its drainable-work row, and
// one that went back to revoke-pending regains it.
func (r *Repository) SettleAttendanceProjection(
	ctx context.Context,
	entryID competios.EntryID,
	state competios.AttendanceProjectionState,
	projection competios.AttendanceProjection,
	at time.Time,
) (stored competios.AttendanceProjectionRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.AttendanceProjectionRecord{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored = competios.AttendanceProjectionRecord{}
		entry := newAttendanceProjectionEntry(entryID)
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrAttendanceProjectionMissing
			}
			return getErr
		}
		current, decodeErr := decodeAttendanceProjection(*entry.Data, entryID)
		if decodeErr != nil {
			return decodeErr
		}
		next := competios.CloneAttendanceProjectionRecord(current)
		next.State, next.Projection, next.UpdatedAt = state, projection, at.UTC()
		if next.UpdatedAt.Before(current.UpdatedAt) {
			next.UpdatedAt = current.UpdatedAt
		}
		if transitionErr := competios.ValidateAttendanceProjectionTransition(current, next); transitionErr != nil {
			return transitionErr
		}
		persisted, encodeErr := encodeAttendanceProjection(next)
		if encodeErr != nil {
			return encodeErr
		}
		*entry.Data = persisted
		if setErr := tx.Set(txCtx, entry.Record); setErr != nil {
			return setErr
		}
		outbox := newAttendanceOutboxEntry(entryID)
		if next.State == competios.AttendanceProjectionRevokePending {
			*outbox.Data = persistedAttendanceOutboxEntry{SchemaVersion: registrationSchemaVersion,
				EntryID: entryID, EnqueuedAt: next.EnqueuedAt.UTC()}
			if setErr := tx.Set(txCtx, outbox.Record); setErr != nil {
				return setErr
			}
		} else if deleteErr := tx.Delete(txCtx, outbox.Record.Key()); deleteErr != nil {
			return deleteErr
		}
		stored = next
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.AttendanceProjectionRecord{}, err
	}
	return stored, nil
}

func (r *Repository) GetAttendanceProjection(ctx context.Context, entryID competios.EntryID) (stored competios.AttendanceProjectionRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.AttendanceProjectionRecord{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		stored, loadErr = loadAttendanceProjectionInTransaction(txCtx, tx, entryID)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.AttendanceProjectionRecord{}, err
	}
	return stored, nil
}

func (r *Repository) ListEventAttendanceProjections(ctx context.Context, eventID competios.EventID) (result []competios.AttendanceProjectionRecord, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if competios.ValidateEventID(eventID) != nil {
		return nil, competios.ErrInvalidAttendanceProjection
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(attendanceEventIndexCollection, "", attendanceEventKey(eventID))).NewQuery().
			OrderBy(dal.AscendingField("entryID")).
			SelectIntoRecord(func() record.Record { return newAttendanceEventQueryRecord(eventID) })
		records, queryErr := dal.ExecuteQueryAndReadAllToRecords(txCtx, query, tx)
		if queryErr != nil {
			return queryErr
		}
		result = make([]competios.AttendanceProjectionRecord, 0, len(records))
		for _, item := range records {
			entry, ok := item.Data().(*persistedAttendanceIndexEntry)
			if !ok || entry == nil || entry.SchemaVersion != registrationSchemaVersion {
				return competios.ErrInvalidAttendanceProjection
			}
			loaded, loadErr := loadAttendanceProjectionInTransaction(txCtx, tx, entry.EntryID)
			if loadErr != nil {
				return loadErr
			}
			if loaded.EventID != eventID {
				return competios.ErrInvalidAttendanceProjection
			}
			result = append(result, loaded)
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func loadRegistrationReceiptInTransaction(ctx context.Context, tx dal.ReadSession, commandID string) (competios.EventRegistrationReceipt, error) {
	entry := newEventRegistrationEntry(commandID)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.EventRegistrationReceipt{}, competios.ErrRegistrationNotFound
		}
		return competios.EventRegistrationReceipt{}, err
	}
	return decodeRegistrationReceipt(*entry.Data, commandID)
}

func loadPaidAttemptInTransaction(ctx context.Context, tx dal.ReadSession, id competios.ParticipationPaymentAttemptID) (competios.PaidParticipationAttempt, error) {
	entry := newPaidParticipationEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.PaidParticipationAttempt{}, competios.ErrRegistrationAttemptNotFound
		}
		return competios.PaidParticipationAttempt{}, err
	}
	return decodePaidAttempt(*entry.Data, id)
}

func loadAttendanceProjectionInTransaction(ctx context.Context, tx dal.ReadSession, id competios.EntryID) (competios.AttendanceProjectionRecord, error) {
	entry := newAttendanceProjectionEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.AttendanceProjectionRecord{}, competios.ErrAttendanceProjectionMissing
		}
		return competios.AttendanceProjectionRecord{}, err
	}
	return decodeAttendanceProjection(*entry.Data, id)
}

func encodeRegistrationReceipt(value competios.EventRegistrationReceipt) (persistedRegistrationReceipt, error) {
	if competios.ValidateEventRegistrationReceipt(value) != nil {
		return persistedRegistrationReceipt{}, competios.ErrInvalidRegistrationCommand
	}
	payload, err := json.Marshal(competios.CloneEventRegistrationReceipt(value))
	if err != nil || len(payload) == 0 || len(payload) > maxRegistrationJSONBytes {
		return persistedRegistrationReceipt{}, competios.ErrInvalidRegistrationCommand
	}
	digest := sha256.Sum256(payload)
	return persistedRegistrationReceipt{SchemaVersion: registrationSchemaVersion, CommandID: value.CommandID,
		EventID: value.EventID, AccountID: value.ApplicantAccountID, PayloadHash: value.PayloadHash,
		Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodeRegistrationReceipt(value persistedRegistrationReceipt, commandID string) (competios.EventRegistrationReceipt, error) {
	if value.SchemaVersion != registrationSchemaVersion || value.CommandID != commandID ||
		len(value.Payload) == 0 || len(value.Payload) > maxRegistrationJSONBytes {
		return competios.EventRegistrationReceipt{}, competios.ErrInvalidRegistrationCommand
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.EventRegistrationReceipt{}, competios.ErrInvalidRegistrationCommand
	}
	var decoded competios.EventRegistrationReceipt
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.CommandID != commandID ||
		decoded.EventID != value.EventID || decoded.ApplicantAccountID != value.AccountID ||
		decoded.PayloadHash != value.PayloadHash ||
		competios.ValidateEventRegistrationReceipt(decoded) != nil {
		return competios.EventRegistrationReceipt{}, competios.ErrInvalidRegistrationCommand
	}
	return decoded, nil
}

func encodePaidAttempt(value competios.PaidParticipationAttempt) (persistedPaidAttempt, error) {
	if competios.ValidatePaidParticipationAttemptProjection(value) != nil {
		return persistedPaidAttempt{}, competios.ErrInvalidRegistrationCommand
	}
	payload, err := json.Marshal(value)
	if err != nil || len(payload) == 0 || len(payload) > maxRegistrationJSONBytes {
		return persistedPaidAttempt{}, competios.ErrInvalidRegistrationCommand
	}
	digest := sha256.Sum256(payload)
	return persistedPaidAttempt{SchemaVersion: registrationSchemaVersion, AttemptID: value.AttemptID,
		BookingReference: value.BookingReference, State: string(value.State), Payload: payload,
		SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodePaidAttempt(value persistedPaidAttempt, id competios.ParticipationPaymentAttemptID) (competios.PaidParticipationAttempt, error) {
	if value.SchemaVersion != registrationSchemaVersion || value.AttemptID != id ||
		len(value.Payload) == 0 || len(value.Payload) > maxRegistrationJSONBytes {
		return competios.PaidParticipationAttempt{}, competios.ErrRegistrationAttemptNotFound
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.PaidParticipationAttempt{}, competios.ErrInvalidRegistrationCommand
	}
	var decoded competios.PaidParticipationAttempt
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.AttemptID != id ||
		decoded.BookingReference != value.BookingReference || string(decoded.State) != value.State ||
		competios.ValidatePaidParticipationAttemptProjection(decoded) != nil {
		return competios.PaidParticipationAttempt{}, competios.ErrInvalidRegistrationCommand
	}
	return decoded, nil
}

func encodeAttendanceProjection(value competios.AttendanceProjectionRecord) (persistedAttendanceProjection, error) {
	if competios.ValidateAttendanceProjectionRecord(value) != nil {
		return persistedAttendanceProjection{}, competios.ErrInvalidAttendanceProjection
	}
	payload, err := json.Marshal(value)
	if err != nil || len(payload) == 0 || len(payload) > maxRegistrationJSONBytes {
		return persistedAttendanceProjection{}, competios.ErrInvalidAttendanceProjection
	}
	digest := sha256.Sum256(payload)
	return persistedAttendanceProjection{SchemaVersion: registrationSchemaVersion, EntryID: value.EntryID,
		EventID: value.EventID, State: string(value.State), EnqueuedAt: value.EnqueuedAt.UTC(),
		Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodeAttendanceProjection(value persistedAttendanceProjection, id competios.EntryID) (competios.AttendanceProjectionRecord, error) {
	if value.SchemaVersion != registrationSchemaVersion || value.EntryID != id ||
		len(value.Payload) == 0 || len(value.Payload) > maxRegistrationJSONBytes {
		return competios.AttendanceProjectionRecord{}, competios.ErrAttendanceProjectionMissing
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.AttendanceProjectionRecord{}, competios.ErrInvalidAttendanceProjection
	}
	var decoded competios.AttendanceProjectionRecord
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.EntryID != id ||
		decoded.EventID != value.EventID || string(decoded.State) != value.State ||
		competios.ValidateAttendanceProjectionRecord(decoded) != nil {
		return competios.AttendanceProjectionRecord{}, competios.ErrInvalidAttendanceProjection
	}
	return decoded, nil
}
