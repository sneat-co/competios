package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
)

const (
	eventSeriesCollection             = "eventSeries"
	eventSeriesAttachmentsCollection  = "eventSeriesAttachments"
	eventSeriesEditionPathsCollection = "eventSeriesEditionPaths"
	eventSeriesSeasonKeysCollection   = "eventSeriesSeasonKeys"
	eventSeriesEditionRoutesCollecton = "eventSeriesEditionRoutes"
)

var _ competios.EventSeriesRepository = (*Repository)(nil)

// persistedEventSeriesRecord stores the Series and its coordination receipt as
// one opaque payload with an integrity digest, exactly like an Event. The
// indexed fields are re-derived from the payload on load, so a hand-edited
// index cannot change what a read returns.
type persistedEventSeriesRecord struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	SeriesSpaceID competios.SeriesSpaceID `json:"seriesSpaceID" firestore:"seriesSpaceID"`
	OwnerSpaceID  competios.SpaceID       `json:"ownerSpaceID" firestore:"ownerSpaceID"`
	Slug          string                  `json:"slug" firestore:"slug"`
	Version       int64                   `json:"version" firestore:"version"`
	Payload       []byte                  `json:"payload" firestore:"payload"`
	SHA256        string                  `json:"sha256" firestore:"sha256"`
}

// persistedSeriesEditionAttachment is the durable (Event → attachment) answer.
// It is keyed by Event, which is what makes reattachment a rejection decided
// before any command runs rather than a race between two of them.
type persistedSeriesEditionAttachment struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	EventID       competios.EventID       `json:"eventID" firestore:"eventID"`
	SeriesSpaceID competios.SeriesSpaceID `json:"seriesSpaceID" firestore:"seriesSpaceID"`
	CanonicalPath string                  `json:"canonicalPath" firestore:"canonicalPath"`
	Payload       []byte                  `json:"payload" firestore:"payload"`
	SHA256        string                  `json:"sha256" firestore:"sha256"`
}

// persistedSeriesReservation is one uniqueness claim: an edition's canonical
// path, its route vocabulary inside its Series, or its season key. Inserted,
// never updated, so a colliding claim fails its transaction.
type persistedSeriesReservation struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	SeriesSpaceID competios.SeriesSpaceID `json:"seriesSpaceID" firestore:"seriesSpaceID"`
	Value         string                  `json:"value" firestore:"value"`
	EventID       competios.EventID       `json:"eventID" firestore:"eventID"`
}

func eventSeriesKey(id competios.SeriesSpaceID) *record.Key {
	return referenceBootstrapKey(eventSeriesCollection, "event-series", string(id))
}

func eventSeriesAttachmentKey(id competios.EventID) *record.Key {
	return referenceBootstrapKey(eventSeriesAttachmentsCollection, "event-series-attachment", string(id))
}

func eventSeriesEditionPathKey(path string) *record.Key {
	return referenceBootstrapKey(eventSeriesEditionPathsCollection, "event-series-edition-path", path)
}

func eventSeriesSeasonKeyKey(id competios.SeriesSpaceID, key string) *record.Key {
	return referenceBootstrapKey(eventSeriesSeasonKeysCollection, "event-series-season-key", string(id), key)
}

func eventSeriesEditionRouteKey(id competios.SeriesSpaceID, route string) *record.Key {
	return referenceBootstrapKey(eventSeriesEditionRoutesCollecton, "event-series-edition-route", string(id), route)
}

func newEventSeriesEntry(id competios.SeriesSpaceID) record.DataWithID[string, *persistedEventSeriesRecord] {
	key := eventSeriesKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventSeriesRecord))
}

func newEventSeriesAttachmentEntry(id competios.EventID) record.DataWithID[string, *persistedSeriesEditionAttachment] {
	key := eventSeriesAttachmentKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesEditionAttachment))
}

func newSeriesReservationEntry(key *record.Key) record.DataWithID[string, *persistedSeriesReservation] {
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesReservation))
}

func (r *Repository) CreateSeriesFromEvent(
	ctx context.Context,
	creation competios.SeriesCreationFromEvent,
) (series competios.EventSeriesRecord, event competios.EventRecord, attachment competios.SeriesEditionAttachment, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateSeriesCreationFromEvent(creation); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		series, event, attachment, created = competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false
		replayedSeries, replayedEvent, replayedAttachment, replayed, replayErr := replaySeriesAttachment(txCtx, tx, creation.Attachment)
		if replayed || replayErr != nil {
			series, event, attachment = replayedSeries, replayedEvent, replayedAttachment
			return replayErr
		}
		// A Series Space is created once. A second creation naming the same
		// Space is a conflict, never an update of the Series keyed by it.
		existing := newEventSeriesEntry(creation.Series.SeriesSpaceID)
		switch getErr := tx.Get(txCtx, existing.Record); {
		case getErr == nil:
			return competios.ErrSeriesAlreadyExists
		case !record.IsNotFound(getErr):
			return getErr
		}
		var commitErr error
		// Slug reservation is part of the same write phase as the attachment
		// commit so Firestore never sees a read after an earlier write.
		series, event, attachment, commitErr = commitSeriesAttachmentInTransaction(txCtx, tx, creation.Series,
			creation.SeriesReceipt, creation.Event, creation.EventReceipt, creation.Attachment, creation.ExpectedEventVersion, true)
		created = commitErr == nil
		return commitErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	return series, event, attachment, created, nil
}

func (r *Repository) AttachEventToSeries(
	ctx context.Context,
	addition competios.SeriesEditionAddition,
) (series competios.EventSeriesRecord, event competios.EventRecord, attachment competios.SeriesEditionAttachment, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateSeriesEditionAddition(addition); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		series, event, attachment, created = competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false
		replayedSeries, replayedEvent, replayedAttachment, replayed, replayErr := replaySeriesAttachment(txCtx, tx, addition.Attachment)
		if replayed || replayErr != nil {
			series, event, attachment = replayedSeries, replayedEvent, replayedAttachment
			return replayErr
		}
		current, loadErr := loadEventSeriesInTransaction(txCtx, tx, addition.Series.SeriesSpaceID)
		if loadErr != nil {
			return loadErr
		}
		if current.Series.Version != addition.ExpectedSeriesVersion {
			return competios.ErrSeriesStaleVersion
		}
		// Adding a historical edition appends exactly that edition. It may not
		// move a total, nor smuggle a rename, a visibility change or a rebound
		// scoring policy past the version fence.
		if appendErr := competios.ValidateSeriesAppendsEditionOnly(current.Series, addition.Series, addition.Event.ID); appendErr != nil {
			return appendErr
		}
		var commitErr error
		series, event, attachment, commitErr = commitSeriesAttachmentInTransaction(txCtx, tx, addition.Series,
			addition.SeriesReceipt, addition.Event, addition.EventReceipt, addition.Attachment, addition.ExpectedEventVersion, false)
		created = commitErr == nil
		return commitErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	return series, event, attachment, created, nil
}

func (r *Repository) GetEventSeries(ctx context.Context, id competios.SeriesSpaceID) (result competios.EventSeriesRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.EventSeriesRecord{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		result, loadErr = loadEventSeriesInTransaction(txCtx, tx, id)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventSeriesRecord{}, err
	}
	return result, nil
}

func (r *Repository) GetEventSeriesBySlug(ctx context.Context, slug string) (result competios.EventSeriesRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.EventSeriesRecord{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		entry := newEventSlugEntry(slug)
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrSeriesNotFound
			}
			return getErr
		}
		if entry.Data.SchemaVersion != eventSchemaVersion || entry.Data.Slug != slug || entry.Data.SeriesSpaceID == "" {
			return competios.ErrSeriesNotFound
		}
		loaded, loadErr := loadEventSeriesInTransaction(txCtx, tx, entry.Data.SeriesSpaceID)
		if loadErr != nil {
			return loadErr
		}
		// A slug reservation is an index, never authority: the loaded Series
		// has to agree that it owns this slug.
		if loaded.Series.Slug != slug {
			return competios.ErrInvalidSeriesRecord
		}
		result = loaded
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventSeriesRecord{}, err
	}
	return result, nil
}

func (r *Repository) GetEventSeriesAttachment(ctx context.Context, id competios.EventID) (result competios.SeriesEditionAttachment, err error) {
	if r == nil || r.DB == nil {
		return competios.SeriesEditionAttachment{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventID(id); err != nil {
		return competios.SeriesEditionAttachment{}, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		result, loadErr = loadSeriesAttachmentInTransaction(txCtx, tx, id)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.SeriesEditionAttachment{}, err
	}
	return result, nil
}

func (r *Repository) GetEventSeriesEditionByPath(ctx context.Context, path string) (result competios.SeriesEditionAttachment, err error) {
	if r == nil || r.DB == nil {
		return competios.SeriesEditionAttachment{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		entry := newSeriesReservationEntry(eventSeriesEditionPathKey(path))
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrSeriesNotFound
			}
			return getErr
		}
		if entry.Data.SchemaVersion != eventSchemaVersion || entry.Data.Value != path {
			return competios.ErrInvalidSeriesRecord
		}
		loaded, loadErr := loadSeriesAttachmentInTransaction(txCtx, tx, entry.Data.EventID)
		if loadErr != nil {
			return loadErr
		}
		if loaded.CanonicalPath != path {
			return competios.ErrInvalidSeriesRecord
		}
		result = loaded
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.SeriesEditionAttachment{}, err
	}
	return result, nil
}

func (r *Repository) ListEventSeriesEditions(ctx context.Context, id competios.SeriesSpaceID) (result []competios.SeriesEditionAttachment, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		series, loadErr := loadEventSeriesInTransaction(txCtx, tx, id)
		if loadErr != nil {
			return loadErr
		}
		// The Series's own edition list is the membership authority; a separate
		// index could disagree with it, so there is not one.
		editions := make([]competios.SeriesEditionAttachment, 0, len(series.Series.EditionEventIDs))
		for _, eventID := range series.Series.EditionEventIDs {
			attachment, attachErr := loadSeriesAttachmentInTransaction(txCtx, tx, eventID)
			if attachErr != nil {
				return attachErr
			}
			if attachment.SeriesSpaceID != id {
				return competios.ErrInvalidSeriesRecord
			}
			editions = append(editions, attachment)
		}
		sort.Slice(editions, func(i, j int) bool { return editions[i].CanonicalPath < editions[j].CanonicalPath })
		result = editions
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// replaySeriesAttachment answers an already-attached Event. An identical retry
// of the command that attached it returns the committed outcome; every other
// command naming that Event is refused as final. A reused command ID that has
// not attached this Event is a conflict rather than a second attachment.
func replaySeriesAttachment(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	candidate competios.SeriesEditionAttachment,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	entry := newEventSeriesAttachmentEntry(candidate.EventID)
	switch getErr := tx.Get(ctx, entry.Record); {
	case record.IsNotFound(getErr):
		command := newEventCommandEntry(candidate.Kind, candidate.CommandID)
		switch commandErr := tx.Get(ctx, command.Record); {
		case commandErr == nil:
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, competios.ErrCommandConflict
		case !record.IsNotFound(commandErr):
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, commandErr
		}
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, nil
	case getErr != nil:
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, getErr
	}
	stored, err := decodeSeriesEditionAttachment(*entry.Data, candidate.EventID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, err
	}
	if stored.Kind != candidate.Kind || stored.CommandID != candidate.CommandID || stored.PayloadHash != candidate.PayloadHash {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, competios.ErrSeriesAssignmentFinal
	}
	series, err := loadEventSeriesInTransaction(ctx, tx, stored.SeriesSpaceID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, err
	}
	event, err := loadEventInTransaction(ctx, tx, stored.EventID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, err
	}
	return series, event, stored, true, nil
}

// reserveSeriesSlugInTransaction claims the Series slug in the same reservation
// collection one-off Event slugs use. They address different resources, but a
// reader of /events/spring-open beside /events/spring-open/2026 cannot tell
// which resource owns which, so one registry refuses the collision outright.
func reserveSeriesSlugInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, series *competios.EventSeries) error {
	slug := newEventSlugEntry(series.Slug)
	switch getErr := tx.Get(ctx, slug.Record); {
	case getErr == nil:
		return competios.ErrSeriesRouteConflict
	case !record.IsNotFound(getErr):
		return getErr
	}
	*slug.Data = persistedEventSlug{SchemaVersion: eventSchemaVersion, Slug: series.Slug, SeriesSpaceID: series.SeriesSpaceID}
	return tx.Insert(ctx, slug.Record)
}

// commitSeriesAttachmentInTransaction writes the Series revision, the attached
// Event revision, the attachment and every uniqueness reservation together. It
// is the only writer, so the create and add commands cannot disagree about
// which invariants an attachment must satisfy.
//
// Firestore forbids reading after writing in one transaction, so every Get
// happens before the first Insert/Set, and the committed values are returned
// from memory rather than reloaded.
func commitSeriesAttachmentInTransaction(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	series *competios.EventSeries,
	seriesReceipt competios.EventSeriesReceipt,
	event *competios.Event,
	eventReceipt competios.EventReceipt,
	attachment competios.SeriesEditionAttachment,
	expectedEventVersion int64,
	reserveSeriesSlug bool,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, error) {
	current, err := loadEventInTransaction(ctx, tx, event.ID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	if current.Event.Version != expectedEventVersion {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, competios.ErrEventStaleVersion
	}
	// The attachment is the only change the Event may carry. Anything else
	// riding along is detected here rather than silently committed.
	if err = competios.ValidateEventSeriesAttachmentAppliesOnce(current.Event, event); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	routeClaims, err := readEditionRouteClaimsInTransaction(ctx, tx, attachment)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	var slugEntry record.DataWithID[string, *persistedEventSlug]
	if reserveSeriesSlug {
		slugEntry = newEventSlugEntry(series.Slug)
		switch getErr := tx.Get(ctx, slugEntry.Record); {
		case getErr == nil:
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, competios.ErrSeriesRouteConflict
		case !record.IsNotFound(getErr):
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, getErr
		}
		*slugEntry.Data = persistedEventSlug{SchemaVersion: eventSchemaVersion, Slug: series.Slug, SeriesSpaceID: series.SeriesSpaceID}
	}
	persistedSeries, err := encodeEventSeriesRecord(competios.EventSeriesRecord{Series: series, Receipt: seriesReceipt})
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	persistedEvent, err := encodeEventRecord(competios.EventRecord{Event: event, Receipt: eventReceipt})
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	persistedAttachment, err := encodeSeriesEditionAttachment(attachment)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	// Write phase — no further Gets.
	if reserveSeriesSlug {
		if err = tx.Insert(ctx, slugEntry.Record); err != nil {
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
		}
	}
	for _, claim := range routeClaims {
		if err = tx.Insert(ctx, claim.Record); err != nil {
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
		}
	}
	seriesEntry := newEventSeriesEntry(series.SeriesSpaceID)
	*seriesEntry.Data = persistedSeries
	if err = tx.Set(ctx, seriesEntry.Record); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	eventEntry := newEventEntry(event.ID)
	*eventEntry.Data = persistedEvent
	if err = tx.Set(ctx, eventEntry.Record); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	attachmentEntry := newEventSeriesAttachmentEntry(attachment.EventID)
	*attachmentEntry.Data = persistedAttachment
	if err = tx.Insert(ctx, attachmentEntry.Record); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	command := newEventCommandEntry(attachment.Kind, attachment.CommandID)
	*command.Data = persistedEventCommand{SchemaVersion: eventSchemaVersion, Kind: string(attachment.Kind),
		CommandID: attachment.CommandID, PayloadHash: attachment.PayloadHash, EventID: attachment.EventID}
	if err = tx.Insert(ctx, command.Record); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	return competios.EventSeriesRecord{Series: series, Receipt: seriesReceipt},
		competios.EventRecord{Event: event, Receipt: eventReceipt},
		attachment, nil
}

// readEditionRouteClaimsInTransaction verifies that every uniqueness claim is
// free and returns ready-to-insert records. Callers must insert them only after
// finishing every other Get in the transaction.
func readEditionRouteClaimsInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, attachment competios.SeriesEditionAttachment) ([]record.DataWithID[string, *persistedSeriesReservation], error) {
	claims := []struct {
		key   *record.Key
		value string
	}{
		{eventSeriesEditionPathKey(attachment.CanonicalPath), attachment.CanonicalPath},
		{eventSeriesEditionRouteKey(attachment.SeriesSpaceID, attachment.RouteKey()), attachment.RouteKey()},
	}
	if season := attachment.SeasonKey(); season != "" {
		claims = append(claims, struct {
			key   *record.Key
			value string
		}{eventSeriesSeasonKeyKey(attachment.SeriesSpaceID, season), season})
	}
	entries := make([]record.DataWithID[string, *persistedSeriesReservation], 0, len(claims))
	for _, claim := range claims {
		entry := newSeriesReservationEntry(claim.key)
		switch getErr := tx.Get(ctx, entry.Record); {
		case getErr == nil:
			return nil, competios.ErrSeriesRouteConflict
		case !record.IsNotFound(getErr):
			return nil, getErr
		}
		*entry.Data = persistedSeriesReservation{SchemaVersion: eventSchemaVersion,
			SeriesSpaceID: attachment.SeriesSpaceID, Value: claim.value, EventID: attachment.EventID}
		entries = append(entries, entry)
	}
	return entries, nil
}

func loadEventSeriesInTransaction(ctx context.Context, tx dal.ReadSession, id competios.SeriesSpaceID) (competios.EventSeriesRecord, error) {
	entry := newEventSeriesEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.EventSeriesRecord{}, competios.ErrSeriesNotFound
		}
		return competios.EventSeriesRecord{}, err
	}
	return decodeEventSeriesRecord(*entry.Data, id)
}

func loadSeriesAttachmentInTransaction(ctx context.Context, tx dal.ReadSession, id competios.EventID) (competios.SeriesEditionAttachment, error) {
	entry := newEventSeriesAttachmentEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.SeriesEditionAttachment{}, competios.ErrSeriesNotFound
		}
		return competios.SeriesEditionAttachment{}, err
	}
	return decodeSeriesEditionAttachment(*entry.Data, id)
}

func encodeEventSeriesRecord(value competios.EventSeriesRecord) (persistedEventSeriesRecord, error) {
	if competios.ValidateEventSeriesReceipt(value.Receipt, value.Series) != nil {
		return persistedEventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	clone, err := competios.CloneEventSeriesRecord(value)
	if err != nil {
		return persistedEventSeriesRecord{}, err
	}
	payload, err := json.Marshal(clone)
	if err != nil || len(payload) == 0 || len(payload) > maxEventJSONBytes {
		return persistedEventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	digest := sha256.Sum256(payload)
	return persistedEventSeriesRecord{SchemaVersion: eventSchemaVersion, SeriesSpaceID: clone.Series.SeriesSpaceID,
		OwnerSpaceID: clone.Series.OwnerSpaceID, Slug: clone.Series.Slug, Version: clone.Series.Version,
		Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

// decodeEventSeriesRecord re-derives every indexed field from the payload, so
// an out-of-band edit to an index field cannot change what a read returns.
func decodeEventSeriesRecord(value persistedEventSeriesRecord, id competios.SeriesSpaceID) (competios.EventSeriesRecord, error) {
	if value.SchemaVersion != eventSchemaVersion || value.SeriesSpaceID != id || len(value.Payload) == 0 ||
		len(value.Payload) > maxEventJSONBytes {
		return competios.EventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.EventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	var decoded competios.EventSeriesRecord
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.Series == nil || decoded.Series.SeriesSpaceID != id ||
		decoded.Series.OwnerSpaceID != value.OwnerSpaceID || decoded.Series.Slug != value.Slug ||
		decoded.Series.Version != value.Version ||
		competios.ValidateEventSeriesReceipt(decoded.Receipt, decoded.Series) != nil {
		return competios.EventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	return competios.CloneEventSeriesRecord(decoded)
}

func encodeSeriesEditionAttachment(value competios.SeriesEditionAttachment) (persistedSeriesEditionAttachment, error) {
	payload, err := json.Marshal(competios.CloneSeriesEditionAttachment(value))
	if err != nil || len(payload) == 0 || len(payload) > maxEventJSONBytes {
		return persistedSeriesEditionAttachment{}, competios.ErrInvalidSeriesRecord
	}
	digest := sha256.Sum256(payload)
	return persistedSeriesEditionAttachment{SchemaVersion: eventSchemaVersion, EventID: value.EventID,
		SeriesSpaceID: value.SeriesSpaceID, CanonicalPath: value.CanonicalPath, Payload: payload,
		SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodeSeriesEditionAttachment(value persistedSeriesEditionAttachment, id competios.EventID) (competios.SeriesEditionAttachment, error) {
	if value.SchemaVersion != eventSchemaVersion || value.EventID != id || len(value.Payload) == 0 ||
		len(value.Payload) > maxEventJSONBytes {
		return competios.SeriesEditionAttachment{}, competios.ErrInvalidSeriesRecord
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.SeriesEditionAttachment{}, competios.ErrInvalidSeriesRecord
	}
	var decoded competios.SeriesEditionAttachment
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.EventID != id ||
		decoded.SeriesSpaceID != value.SeriesSpaceID || decoded.CanonicalPath != value.CanonicalPath ||
		competios.ValidateSeriesContribution(decoded.Contribution) != nil {
		return competios.SeriesEditionAttachment{}, competios.ErrInvalidSeriesRecord
	}
	return competios.CloneSeriesEditionAttachment(decoded), nil
}
