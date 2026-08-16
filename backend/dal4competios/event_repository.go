package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
)

const (
	eventsCollection                    = "events"
	eventSlugsCollection                = "eventSlugs"
	eventTournamentsCollection          = "eventTournaments"
	tournamentCompetitionsCollection    = "tournamentCompetitions"
	tournamentSlugsCollection           = "tournamentSlugs"
	eventCommandsCollection             = "eventCommands"
	legacyCompetitionWrappersCollection = "legacyCompetitionWrappers"
	eventOwnerSpacesCollection          = "eventOwnerSpaces"
	eventOwnerIndexCollection           = "ownedEvents"
	publishedEventsCollection           = "publishedEvents"

	eventSchemaVersion = 1
	maxEventJSONBytes  = 256 * 1024
)

var _ competios.EventRepository = (*Repository)(nil)

// persistedEventRecord stores the Event and its coordination receipt as one
// opaque payload with an integrity digest. The indexed fields exist only so a
// list query can order and scope without decoding every payload; they are
// re-checked against the decoded aggregate on load, so a hand-edited index
// field cannot change what the repository returns.
type persistedEventRecord struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	EventID       competios.EventID `json:"eventID" firestore:"eventID"`
	OwnerSpaceID  competios.SpaceID `json:"ownerSpaceID" firestore:"ownerSpaceID"`
	Slug          string            `json:"slug" firestore:"slug"`
	Lifecycle     string            `json:"lifecycle" firestore:"lifecycle"`
	Version       int64             `json:"version" firestore:"version"`
	Payload       []byte            `json:"payload" firestore:"payload"`
	SHA256        string            `json:"sha256" firestore:"sha256"`
}

type persistedTournamentRecord struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	TournamentID  competios.TournamentID  `json:"tournamentID" firestore:"tournamentID"`
	EventID       competios.EventID       `json:"eventID" firestore:"eventID"`
	CompetitionID competios.CompetitionID `json:"competitionID" firestore:"competitionID"`
	Slug          string                  `json:"slug" firestore:"slug"`
	Version       int64                   `json:"version" firestore:"version"`
	Payload       []byte                  `json:"payload" firestore:"payload"`
	SHA256        string                  `json:"sha256" firestore:"sha256"`
}

// persistedEventSlug reserves one public slug. Its presence is what makes a
// second claim on that slug impossible. Exactly one of EventID and
// SeriesSpaceID names the claimant: Events and Series share this one
// collection because they share the /events/ URL space, and a slug claimed by
// a Series must not also be claimable by a one-off Event.
type persistedEventSlug struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	Slug          string                  `json:"slug" firestore:"slug"`
	EventID       competios.EventID       `json:"eventID,omitempty" firestore:"eventID,omitempty"`
	SeriesSpaceID competios.SeriesSpaceID `json:"seriesSpaceID,omitempty" firestore:"seriesSpaceID,omitempty"`
}

// persistedTournamentMapping is the reverse half of the immutable 1:1
// Tournament↔Competition mapping. It is inserted, never updated, so a remap has
// to insert over an existing document and fails.
type persistedTournamentMapping struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	CompetitionID competios.CompetitionID `json:"competitionID" firestore:"competitionID"`
	TournamentID  competios.TournamentID  `json:"tournamentID" firestore:"tournamentID"`
	EventID       competios.EventID       `json:"eventID" firestore:"eventID"`
}

type persistedTournamentSlug struct {
	SchemaVersion int                    `json:"schemaVersion" firestore:"schemaVersion"`
	EventID       competios.EventID      `json:"eventID" firestore:"eventID"`
	Slug          string                 `json:"slug" firestore:"slug"`
	TournamentID  competios.TournamentID `json:"tournamentID" firestore:"tournamentID"`
}

// persistedEventCommand is the durable command index. It binds the command
// shape, its payload fingerprint and the records it committed, so a replay
// resumes and a reused ID carrying different content is refused.
type persistedEventCommand struct {
	SchemaVersion int                    `json:"schemaVersion" firestore:"schemaVersion"`
	Kind          string                 `json:"kind" firestore:"kind"`
	CommandID     string                 `json:"commandID" firestore:"commandID"`
	PayloadHash   string                 `json:"payloadHash" firestore:"payloadHash"`
	EventID       competios.EventID      `json:"eventID" firestore:"eventID"`
	TournamentID  competios.TournamentID `json:"tournamentID,omitempty" firestore:"tournamentID,omitempty"`
}

type persistedLegacyCompetitionWrapper struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	CompetitionID competios.CompetitionID `json:"competitionID" firestore:"competitionID"`
	Payload       []byte                  `json:"payload" firestore:"payload"`
	SHA256        string                  `json:"sha256" firestore:"sha256"`
}

// persistedEventIndexEntry is one membership row in an owner or public index.
// The public index is the redaction boundary: a draft Event has no row, so an
// anonymous list cannot learn that it exists.
type persistedEventIndexEntry struct {
	SchemaVersion int               `json:"schemaVersion" firestore:"schemaVersion"`
	EventID       competios.EventID `json:"eventID" firestore:"eventID"`
	Slug          string            `json:"slug" firestore:"slug"`
}

func eventKey(id competios.EventID) *record.Key {
	return referenceBootstrapKey(eventsCollection, "event", string(id))
}

func eventSlugKey(slug string) *record.Key {
	return referenceBootstrapKey(eventSlugsCollection, "event-slug", slug)
}

func eventTournamentKey(id competios.TournamentID) *record.Key {
	return referenceBootstrapKey(eventTournamentsCollection, "tournament", string(id))
}

func tournamentCompetitionKey(id competios.CompetitionID) *record.Key {
	return referenceBootstrapKey(tournamentCompetitionsCollection, "tournament-competition", string(id))
}

func tournamentSlugKey(eventID competios.EventID, slug string) *record.Key {
	return referenceBootstrapKey(tournamentSlugsCollection, "tournament-slug", string(eventID), slug)
}

func eventCommandKey(kind competios.EventCommandKind, commandID string) *record.Key {
	return referenceBootstrapKey(eventCommandsCollection, "event-command", string(kind), commandID)
}

func legacyCompetitionWrapperKey(id competios.CompetitionID) *record.Key {
	return referenceBootstrapKey(legacyCompetitionWrappersCollection, "legacy-wrapper", string(id))
}

func eventOwnerSpaceKey(spaceID competios.SpaceID) *record.Key {
	return referenceBootstrapKey(eventOwnerSpacesCollection, "event-owner-space", string(spaceID))
}

func eventOwnerIndexKey(spaceID competios.SpaceID, id competios.EventID) *record.Key {
	return referenceBootstrapKeyWithParent(eventOwnerSpaceKey(spaceID), eventOwnerIndexCollection, "owned-event", string(id))
}

func publishedEventKey(id competios.EventID) *record.Key {
	return referenceBootstrapKey(publishedEventsCollection, "published-event", string(id))
}

func newEventEntry(id competios.EventID) record.DataWithID[string, *persistedEventRecord] {
	key := eventKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventRecord))
}

func newEventTournamentEntry(id competios.TournamentID) record.DataWithID[string, *persistedTournamentRecord] {
	key := eventTournamentKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedTournamentRecord))
}

func newEventSlugEntry(slug string) record.DataWithID[string, *persistedEventSlug] {
	key := eventSlugKey(slug)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventSlug))
}

func newTournamentMappingEntry(id competios.CompetitionID) record.DataWithID[string, *persistedTournamentMapping] {
	key := tournamentCompetitionKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedTournamentMapping))
}

func newTournamentSlugEntry(eventID competios.EventID, slug string) record.DataWithID[string, *persistedTournamentSlug] {
	key := tournamentSlugKey(eventID, slug)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedTournamentSlug))
}

func newEventCommandEntry(kind competios.EventCommandKind, commandID string) record.DataWithID[string, *persistedEventCommand] {
	key := eventCommandKey(kind, commandID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventCommand))
}

func newLegacyCompetitionWrapperEntry(id competios.CompetitionID) record.DataWithID[string, *persistedLegacyCompetitionWrapper] {
	key := legacyCompetitionWrapperKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedLegacyCompetitionWrapper))
}

func newEventOwnerIndexEntry(spaceID competios.SpaceID, id competios.EventID) record.DataWithID[string, *persistedEventIndexEntry] {
	key := eventOwnerIndexKey(spaceID, id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventIndexEntry))
}

func newPublishedEventEntry(id competios.EventID) record.DataWithID[string, *persistedEventIndexEntry] {
	key := publishedEventKey(id)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedEventIndexEntry))
}

func newEventOwnerIndexQueryRecord(spaceID competios.SpaceID) record.Record {
	key := record.NewIncompleteKey(eventOwnerIndexCollection, reflect.String, eventOwnerSpaceKey(spaceID))
	return record.NewRecordWithData(key, new(persistedEventIndexEntry))
}

func newPublishedEventQueryRecord() record.Record {
	key := record.NewIncompleteKey(publishedEventsCollection, reflect.String, extensionKey())
	return record.NewRecordWithData(key, new(persistedEventIndexEntry))
}

func (r *Repository) CreateEvent(
	ctx context.Context,
	creation competios.EventCreation,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (event competios.EventRecord, tournament competios.TournamentRecord, stored *competios.Competition, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventCreation(creation); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	candidate, persistedCompetition, chunks, err := eventCompetitionGenesis(competition, receipt, creation.PrimaryTournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		event, tournament, stored, created = competios.EventRecord{}, competios.TournamentRecord{}, nil, false
		command := newEventCommandEntry(competios.EventCommandCreateEvent, creation.EventReceipt.CommandID)
		switch getErr := tx.Get(txCtx, command.Record); {
		case getErr == nil:
			replayed, replayErr := replayEventCommand(txCtx, tx, *command.Data, creation.EventReceipt.PayloadHash)
			if replayErr != nil {
				return replayErr
			}
			event, tournament = replayed.Event, replayed.Tournament
			stored, replayErr = loadEventCompetition(txCtx, tx, replayed.Tournament.Tournament.CompetitionID)
			return replayErr
		case !record.IsNotFound(getErr):
			return getErr
		}
		// Firestore forbids reading after writing in one transaction: every Get
		// below — the reservation checks and the Competition genesis checks —
		// happens before the first Insert/Set.
		eventClaim, claimErr := readEventReservationInTransaction(txCtx, tx, creation.Event)
		if claimErr != nil {
			return claimErr
		}
		tournamentClaim, claimErr := readTournamentReservationInTransaction(txCtx, tx, creation.PrimaryTournament)
		if claimErr != nil {
			return claimErr
		}
		competitionClaim, competitionErr := r.readCompetitionCreationInTransaction(txCtx, tx, candidate, persistedCompetition, chunks, receipt)
		if competitionErr != nil {
			return competitionErr
		}
		// Write phase — no further Gets.
		if writeErr := writeEventReservationInTransaction(txCtx, tx, eventClaim); writeErr != nil {
			return writeErr
		}
		if writeErr := writeTournamentReservationInTransaction(txCtx, tx, tournamentClaim); writeErr != nil {
			return writeErr
		}
		if writeErr := r.writeCompetitionCreationInTransaction(txCtx, tx, candidate.ID, competitionClaim); writeErr != nil {
			return writeErr
		}
		stored, _ = competitionCreationClaimResult(competitionClaim)
		var commitErr error
		event, tournament, commitErr = commitEventInTransaction(txCtx, tx, command, creation.EventReceipt.PayloadHash,
			competios.EventRecord{Event: creation.Event, Receipt: creation.EventReceipt},
			competios.TournamentRecord{Tournament: creation.PrimaryTournament, Receipt: creation.TournamentReceipt})
		created = commitErr == nil
		return commitErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	return event, tournament, stored, created, nil
}

func (r *Repository) AddTournament(
	ctx context.Context,
	addition competios.TournamentAddition,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (event competios.EventRecord, tournament competios.TournamentRecord, stored *competios.Competition, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateTournamentAddition(addition); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	candidate, persistedCompetition, chunks, err := eventCompetitionGenesis(competition, receipt, addition.Tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		event, tournament, stored, created = competios.EventRecord{}, competios.TournamentRecord{}, nil, false
		command := newEventCommandEntry(competios.EventCommandAddTournament, addition.EventReceipt.CommandID)
		switch getErr := tx.Get(txCtx, command.Record); {
		case getErr == nil:
			replayed, replayErr := replayEventCommand(txCtx, tx, *command.Data, addition.EventReceipt.PayloadHash)
			if replayErr != nil {
				return replayErr
			}
			event, tournament = replayed.Event, replayed.Tournament
			stored, replayErr = loadEventCompetition(txCtx, tx, replayed.Tournament.Tournament.CompetitionID)
			return replayErr
		case !record.IsNotFound(getErr):
			return getErr
		}
		current, loadErr := loadEventInTransaction(txCtx, tx, addition.Event.ID)
		if loadErr != nil {
			return loadErr
		}
		if current.Event.Version != addition.ExpectedEventVersion {
			return competios.ErrEventStaleVersion
		}
		if appendErr := competios.ValidateEventAppendsOnly(current.Event, addition.Event, addition.Tournament.ID); appendErr != nil {
			return appendErr
		}
		// Firestore forbids reading after writing in one transaction: every Get
		// below — the reservation check and the Competition genesis checks —
		// happens before the first Insert/Set.
		tournamentClaim, claimErr := readTournamentReservationInTransaction(txCtx, tx, addition.Tournament)
		if claimErr != nil {
			return claimErr
		}
		competitionClaim, competitionErr := r.readCompetitionCreationInTransaction(txCtx, tx, candidate, persistedCompetition, chunks, receipt)
		if competitionErr != nil {
			return competitionErr
		}
		// Write phase — no further Gets.
		if writeErr := writeTournamentReservationInTransaction(txCtx, tx, tournamentClaim); writeErr != nil {
			return writeErr
		}
		if writeErr := r.writeCompetitionCreationInTransaction(txCtx, tx, candidate.ID, competitionClaim); writeErr != nil {
			return writeErr
		}
		stored, _ = competitionCreationClaimResult(competitionClaim)
		var commitErr error
		event, tournament, commitErr = commitEventInTransaction(txCtx, tx, command, addition.EventReceipt.PayloadHash,
			competios.EventRecord{Event: addition.Event, Receipt: addition.EventReceipt},
			competios.TournamentRecord{Tournament: addition.Tournament, Receipt: addition.TournamentReceipt})
		created = commitErr == nil
		return commitErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	return event, tournament, stored, created, nil
}

// PublishEvent flips the Event and every Tournament under it to the published
// revision and inserts the single public index row. It is the only write that
// makes an Event anonymously discoverable.
func (r *Repository) PublishEvent(
	ctx context.Context,
	publication competios.EventPublication,
) (event competios.EventRecord, tournaments []competios.TournamentRecord, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, nil, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventPublication(publication); err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		event, tournaments, created = competios.EventRecord{}, nil, false
		command := newEventCommandEntry(competios.EventCommandPublishEvent, publication.EventReceipt.CommandID)
		switch getErr := tx.Get(txCtx, command.Record); {
		case getErr == nil:
			if command.Data.PayloadHash != publication.EventReceipt.PayloadHash {
				return competios.ErrCommandConflict
			}
			var loadErr error
			event, tournaments, loadErr = loadEventClosureInTransaction(txCtx, tx, command.Data.EventID)
			return loadErr
		case !record.IsNotFound(getErr):
			return getErr
		}
		current, loadErr := loadEventInTransaction(txCtx, tx, publication.Event.ID)
		if loadErr != nil {
			return loadErr
		}
		if current.Event.Version != publication.ExpectedEventVersion {
			return competios.ErrEventStaleVersion
		}
		if identityErr := competios.ValidateEventPublicationPreservesIdentity(current.Event, publication.Event); identityErr != nil {
			return identityErr
		}
		for _, transition := range publication.Tournaments {
			storedTournament, tournamentErr := loadTournamentInTransaction(txCtx, tx, transition.Tournament.ID)
			if tournamentErr != nil {
				return tournamentErr
			}
			if storedTournament.Tournament.Version != transition.ExpectedVersion {
				return competios.ErrEventStaleVersion
			}
			if identityErr := competios.ValidateTournamentPublicationPreservesIdentity(storedTournament.Tournament, transition.Tournament); identityErr != nil {
				return identityErr
			}
		}
		entry, encodeErr := encodeEventRecord(competios.EventRecord{Event: publication.Event, Receipt: publication.EventReceipt})
		if encodeErr != nil {
			return encodeErr
		}
		// Firestore forbids reading after writing in a transaction, so the
		// committed closure is cloned from the publication arguments now,
		// before the write phase below, rather than reloaded afterward.
		committedEvent, cloneErr := competios.CloneEventRecord(competios.EventRecord{Event: publication.Event, Receipt: publication.EventReceipt})
		if cloneErr != nil {
			return cloneErr
		}
		committedTournaments := make([]competios.TournamentRecord, 0, len(publication.Tournaments))
		for _, transition := range publication.Tournaments {
			committedTournament, tournamentCloneErr := competios.CloneTournamentRecord(competios.TournamentRecord{
				Tournament: transition.Tournament, Receipt: transition.Receipt})
			if tournamentCloneErr != nil {
				return tournamentCloneErr
			}
			committedTournaments = append(committedTournaments, committedTournament)
		}
		// Write phase — no further Gets.
		eventEntry := newEventEntry(publication.Event.ID)
		*eventEntry.Data = entry
		if setErr := tx.Set(txCtx, eventEntry.Record); setErr != nil {
			return setErr
		}
		for _, transition := range publication.Tournaments {
			tournamentEntry := newEventTournamentEntry(transition.Tournament.ID)
			persisted, encodeTournamentErr := encodeTournamentRecord(competios.TournamentRecord{
				Tournament: transition.Tournament, Receipt: transition.Receipt})
			if encodeTournamentErr != nil {
				return encodeTournamentErr
			}
			*tournamentEntry.Data = persisted
			if setErr := tx.Set(txCtx, tournamentEntry.Record); setErr != nil {
				return setErr
			}
		}
		published := newPublishedEventEntry(publication.Event.ID)
		*published.Data = persistedEventIndexEntry{SchemaVersion: eventSchemaVersion,
			EventID: publication.Event.ID, Slug: publication.Event.Slug}
		if setErr := tx.Set(txCtx, published.Record); setErr != nil {
			return setErr
		}
		*command.Data = persistedEventCommand{SchemaVersion: eventSchemaVersion,
			Kind: string(competios.EventCommandPublishEvent), CommandID: publication.EventReceipt.CommandID,
			PayloadHash: publication.EventReceipt.PayloadHash, EventID: publication.Event.ID}
		if insertErr := tx.Insert(txCtx, command.Record); insertErr != nil {
			return insertErr
		}
		event, tournaments, created = committedEvent, committedTournaments, true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	return event, tournaments, created, nil
}

// EnsureLegacyCompetitionWrapper adopts one unchanged Competition. It writes
// only the wrapper records, the mapping and the migration receipt; the
// Competition, its Entries, results and audit history are read for version
// agreement and never rewritten.
func (r *Repository) EnsureLegacyCompetitionWrapper(
	ctx context.Context,
	wrapper competios.LegacyCompetitionWrapper,
) (event competios.EventRecord, tournament competios.TournamentRecord, competition *competios.Competition,
	stored competios.LegacyCompetitionWrapperReceipt, created bool, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateLegacyCompetitionWrapper(wrapper); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	err = r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		event, tournament, competition, stored, created = competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false
		wrapperEntry := newLegacyCompetitionWrapperEntry(wrapper.Competition.ID)
		switch getErr := tx.Get(txCtx, wrapperEntry.Record); {
		case getErr == nil:
			persisted, decodeErr := decodeLegacyCompetitionWrapper(*wrapperEntry.Data, wrapper.Competition.ID)
			if decodeErr != nil {
				return decodeErr
			}
			if persisted.CommandID != wrapper.Receipt.CommandID || persisted.PayloadHash != wrapper.Receipt.PayloadHash {
				return competios.ErrCommandConflict
			}
			var loadErr error
			if event, loadErr = loadEventInTransaction(txCtx, tx, persisted.EventID); loadErr != nil {
				return loadErr
			}
			if tournament, loadErr = loadTournamentInTransaction(txCtx, tx, persisted.TournamentID); loadErr != nil {
				return loadErr
			}
			if competition, loadErr = loadEventCompetition(txCtx, tx, persisted.CompetitionID); loadErr != nil {
				return loadErr
			}
			stored = competios.CloneLegacyCompetitionWrapperReceipt(persisted)
			return nil
		case !record.IsNotFound(getErr):
			return getErr
		}
		existing, loadErr := loadEventCompetition(txCtx, tx, wrapper.Competition.ID)
		if loadErr != nil {
			return loadErr
		}
		if existing.Version != wrapper.Receipt.CompetitionVersion {
			return competios.ErrCompetitionStaleVersion
		}
		command := newEventCommandEntry(competios.EventCommandLegacyWrapper, wrapper.Receipt.CommandID)
		switch getErr := tx.Get(txCtx, command.Record); {
		case getErr == nil:
			// One command ID may not adopt two different Competitions.
			return competios.ErrCommandConflict
		case !record.IsNotFound(getErr):
			return getErr
		}
		// Firestore forbids reading after writing in one transaction: every Get
		// below happens before the first Insert/Set.
		eventClaim, claimErr := readEventReservationInTransaction(txCtx, tx, wrapper.Event)
		if claimErr != nil {
			return claimErr
		}
		tournamentClaim, claimErr := readTournamentReservationInTransaction(txCtx, tx, wrapper.Tournament)
		if claimErr != nil {
			return claimErr
		}
		persisted, encodeErr := encodeLegacyCompetitionWrapper(wrapper.Receipt)
		if encodeErr != nil {
			return encodeErr
		}
		// Write phase — no further Gets.
		if writeErr := writeEventReservationInTransaction(txCtx, tx, eventClaim); writeErr != nil {
			return writeErr
		}
		if writeErr := writeTournamentReservationInTransaction(txCtx, tx, tournamentClaim); writeErr != nil {
			return writeErr
		}
		*wrapperEntry.Data = persisted
		if insertErr := tx.Insert(txCtx, wrapperEntry.Record); insertErr != nil {
			return insertErr
		}
		var commitErr error
		event, tournament, commitErr = commitEventInTransaction(txCtx, tx, command, wrapper.Receipt.PayloadHash,
			competios.EventRecord{Event: wrapper.Event, Receipt: wrapper.EventReceipt},
			competios.TournamentRecord{Tournament: wrapper.Tournament, Receipt: wrapper.TournamentReceipt})
		if commitErr != nil {
			return commitErr
		}
		competition, stored, created = existing, competios.CloneLegacyCompetitionWrapperReceipt(wrapper.Receipt), true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	return event, tournament, competition, stored, created, nil
}

func (r *Repository) GetLegacyCompetitionWrapper(
	ctx context.Context,
	competitionID competios.CompetitionID,
) (result competios.LegacyCompetitionWrapperReceipt, err error) {
	if r == nil || r.DB == nil {
		return competios.LegacyCompetitionWrapperReceipt{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateCompetitionID(competitionID); err != nil {
		return competios.LegacyCompetitionWrapperReceipt{}, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		entry := newLegacyCompetitionWrapperEntry(competitionID)
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrEventNotFound
			}
			return getErr
		}
		var decodeErr error
		result, decodeErr = decodeLegacyCompetitionWrapper(*entry.Data, competitionID)
		return decodeErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.LegacyCompetitionWrapperReceipt{}, err
	}
	return result, nil
}

func (r *Repository) GetEvent(ctx context.Context, id competios.EventID) (result competios.EventRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventID(id); err != nil {
		return competios.EventRecord{}, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		result, loadErr = loadEventInTransaction(txCtx, tx, id)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, err
	}
	return result, nil
}

func (r *Repository) GetEventBySlug(ctx context.Context, slug string) (result competios.EventRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.EventRecord{}, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		entry := newEventSlugEntry(slug)
		if getErr := tx.Get(txCtx, entry.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrEventNotFound
			}
			return getErr
		}
		if entry.Data.SchemaVersion != eventSchemaVersion || entry.Data.Slug != slug {
			return competios.ErrInvalidEventRecord
		}
		// A slug claimed by a Series is not an Event, and saying so is what
		// keeps /series/summer-cup from resolving as /events/summer-cup.
		if entry.Data.EventID == "" {
			return competios.ErrEventNotFound
		}
		loaded, loadErr := loadEventInTransaction(txCtx, tx, entry.Data.EventID)
		if loadErr != nil {
			return loadErr
		}
		// A slug reservation is an index, never authority: the loaded Event has
		// to agree that it owns this slug.
		if loaded.Event.Slug != slug {
			return competios.ErrEventMappingConflict
		}
		result = loaded
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.EventRecord{}, err
	}
	return result, nil
}

func (r *Repository) GetTournament(ctx context.Context, id competios.TournamentID) (result competios.TournamentRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.TournamentRecord{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateTournamentID(id); err != nil {
		return competios.TournamentRecord{}, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		result, loadErr = loadTournamentInTransaction(txCtx, tx, id)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.TournamentRecord{}, err
	}
	return result, nil
}

func (r *Repository) GetTournamentByCompetition(ctx context.Context, id competios.CompetitionID) (result competios.TournamentRecord, err error) {
	if r == nil || r.DB == nil {
		return competios.TournamentRecord{}, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateCompetitionID(id); err != nil {
		return competios.TournamentRecord{}, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		mapping := newTournamentMappingEntry(id)
		if getErr := tx.Get(txCtx, mapping.Record); getErr != nil {
			if record.IsNotFound(getErr) {
				return competios.ErrTournamentNotFound
			}
			return getErr
		}
		if mapping.Data.SchemaVersion != eventSchemaVersion || mapping.Data.CompetitionID != id {
			return competios.ErrInvalidEventRecord
		}
		loaded, loadErr := loadTournamentInTransaction(txCtx, tx, mapping.Data.TournamentID)
		if loadErr != nil {
			return loadErr
		}
		if loaded.Tournament.CompetitionID != id {
			return competios.ErrEventMappingConflict
		}
		result = loaded
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return competios.TournamentRecord{}, err
	}
	return result, nil
}

func (r *Repository) ListEventTournaments(ctx context.Context, id competios.EventID) (result []competios.TournamentRecord, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if err = competios.ValidateEventID(id); err != nil {
		return nil, err
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		_, tournaments, loadErr := loadEventClosureInTransaction(txCtx, tx, id)
		result = tournaments
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) ListEventsByOwner(ctx context.Context, spaceID competios.SpaceID) (result []competios.EventRecord, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if spaceID == "" {
		return nil, competios.ErrInvalidCommand
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(eventOwnerIndexCollection, "", eventOwnerSpaceKey(spaceID))).NewQuery().
			OrderBy(dal.AscendingField("slug")).
			SelectIntoRecord(func() record.Record { return newEventOwnerIndexQueryRecord(spaceID) })
		loaded, loadErr := loadIndexedEvents(txCtx, tx, query, func(event *competios.Event) error {
			if event.OwnerSpaceID != spaceID {
				return competios.ErrEventMappingConflict
			}
			return nil
		})
		result = loaded
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ListPublishedEvents reads only the public index. A draft Event has no row
// there, so it is absent rather than redacted and an anonymous caller cannot
// distinguish it from an Event that does not exist.
func (r *Repository) ListPublishedEvents(ctx context.Context) (result []competios.EventRecord, err error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(publishedEventsCollection, "", extensionKey())).NewQuery().
			OrderBy(dal.AscendingField("slug")).
			SelectIntoRecord(newPublishedEventQueryRecord)
		loaded, loadErr := loadIndexedEvents(txCtx, tx, query, func(event *competios.Event) error {
			if event.Lifecycle != competios.EventLifecyclePublished || event.Visibility != competios.VisibilityPublic {
				return competios.ErrEventMappingConflict
			}
			return nil
		})
		result = loaded
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func loadIndexedEvents(
	ctx context.Context,
	tx dal.ReadSession,
	query dal.Query,
	verify func(*competios.Event) error,
) ([]competios.EventRecord, error) {
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx)
	if err != nil {
		return nil, err
	}
	result := make([]competios.EventRecord, 0, len(records))
	for _, item := range records {
		entry, ok := item.Data().(*persistedEventIndexEntry)
		if !ok || entry == nil || entry.SchemaVersion != eventSchemaVersion {
			return nil, competios.ErrInvalidEventRecord
		}
		loaded, loadErr := loadEventInTransaction(ctx, tx, entry.EventID)
		if loadErr != nil {
			return nil, loadErr
		}
		if loaded.Event.Slug != entry.Slug {
			return nil, competios.ErrEventMappingConflict
		}
		if verifyErr := verify(loaded.Event); verifyErr != nil {
			return nil, verifyErr
		}
		result = append(result, loaded)
	}
	return result, nil
}

// eventReservationClaim is the outcome of the read phase of an Event
// reservation: the Event's public slug and its owner index row, both proven
// free and ready to insert.
type eventReservationClaim struct {
	slug  record.DataWithID[string, *persistedEventSlug]
	owner record.DataWithID[string, *persistedEventIndexEntry]
}

// tournamentReservationClaim is the outcome of the read phase of a Tournament
// reservation: the reverse Competition mapping and the parent-scoped slug,
// both proven free and ready to insert.
type tournamentReservationClaim struct {
	mapping record.DataWithID[string, *persistedTournamentMapping]
	slug    record.DataWithID[string, *persistedTournamentSlug]
}

// readEventReservationInTransaction verifies the Event's public slug and its
// owner index row are both free and returns a claim ready to insert.
// Firestore forbids reading after writing in a transaction, so callers must
// finish every other Get before calling writeEventReservationInTransaction.
func readEventReservationInTransaction(ctx context.Context, tx dal.ReadSession, event *competios.Event) (eventReservationClaim, error) {
	existing := newEventEntry(event.ID)
	switch getErr := tx.Get(ctx, existing.Record); {
	case getErr == nil:
		return eventReservationClaim{}, competios.ErrEventMappingConflict
	case !record.IsNotFound(getErr):
		return eventReservationClaim{}, getErr
	}
	slug := newEventSlugEntry(event.Slug)
	switch getErr := tx.Get(ctx, slug.Record); {
	case getErr == nil:
		return eventReservationClaim{}, competios.ErrEventMappingConflict
	case !record.IsNotFound(getErr):
		return eventReservationClaim{}, getErr
	}
	*slug.Data = persistedEventSlug{SchemaVersion: eventSchemaVersion, Slug: event.Slug, EventID: event.ID}
	owner := newEventOwnerIndexEntry(event.OwnerSpaceID, event.ID)
	*owner.Data = persistedEventIndexEntry{SchemaVersion: eventSchemaVersion, EventID: event.ID, Slug: event.Slug}
	return eventReservationClaim{slug: slug, owner: owner}, nil
}

// writeEventReservationInTransaction inserts the claim gathered by
// readEventReservationInTransaction. Insert, not set: a colliding slug fails
// the transaction.
func writeEventReservationInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, claim eventReservationClaim) error {
	if err := tx.Insert(ctx, claim.slug.Record); err != nil {
		return err
	}
	return tx.Insert(ctx, claim.owner.Record)
}

// readTournamentReservationInTransaction verifies the reverse Competition
// mapping and the parent-scoped slug reservation are both free and returns a
// claim ready to insert. The mapping is what makes the 1:1 Tournament↔
// Competition relation immutable: adopting an already-wrapped Competition, or
// remapping one, collides here and the transaction fails. Firestore forbids
// reading after writing in a transaction, so callers must finish every other
// Get before calling writeTournamentReservationInTransaction.
func readTournamentReservationInTransaction(ctx context.Context, tx dal.ReadSession, tournament *competios.Tournament) (tournamentReservationClaim, error) {
	existing := newEventTournamentEntry(tournament.ID)
	switch getErr := tx.Get(ctx, existing.Record); {
	case getErr == nil:
		return tournamentReservationClaim{}, competios.ErrEventMappingConflict
	case !record.IsNotFound(getErr):
		return tournamentReservationClaim{}, getErr
	}
	mapping := newTournamentMappingEntry(tournament.CompetitionID)
	switch getErr := tx.Get(ctx, mapping.Record); {
	case getErr == nil:
		return tournamentReservationClaim{}, competios.ErrEventMappingConflict
	case !record.IsNotFound(getErr):
		return tournamentReservationClaim{}, getErr
	}
	slug := newTournamentSlugEntry(tournament.EventID, tournament.Slug)
	switch getErr := tx.Get(ctx, slug.Record); {
	case getErr == nil:
		return tournamentReservationClaim{}, competios.ErrEventMappingConflict
	case !record.IsNotFound(getErr):
		return tournamentReservationClaim{}, getErr
	}
	*mapping.Data = persistedTournamentMapping{SchemaVersion: eventSchemaVersion,
		CompetitionID: tournament.CompetitionID, TournamentID: tournament.ID, EventID: tournament.EventID}
	*slug.Data = persistedTournamentSlug{SchemaVersion: eventSchemaVersion, EventID: tournament.EventID,
		Slug: tournament.Slug, TournamentID: tournament.ID}
	return tournamentReservationClaim{mapping: mapping, slug: slug}, nil
}

// writeTournamentReservationInTransaction inserts the claim gathered by
// readTournamentReservationInTransaction.
func writeTournamentReservationInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, claim tournamentReservationClaim) error {
	if err := tx.Insert(ctx, claim.mapping.Record); err != nil {
		return err
	}
	return tx.Insert(ctx, claim.slug.Record)
}

// commitEventInTransaction writes the Event, its Tournament and the command
// receipt together, in Insert/Set order. Firestore forbids reading after
// writing in a transaction, so the committed values are returned from the
// caller's own arguments — cloned, never reloaded from the store.
func commitEventInTransaction(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	command record.DataWithID[string, *persistedEventCommand],
	payloadHash string,
	event competios.EventRecord,
	tournament competios.TournamentRecord,
) (competios.EventRecord, competios.TournamentRecord, error) {
	persistedEvent, err := encodeEventRecord(event)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	persistedTournament, err := encodeTournamentRecord(tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	committedEvent, err := competios.CloneEventRecord(event)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	committedTournament, err := competios.CloneTournamentRecord(tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	eventEntry := newEventEntry(event.Event.ID)
	*eventEntry.Data = persistedEvent
	if err = tx.Set(ctx, eventEntry.Record); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	tournamentEntry := newEventTournamentEntry(tournament.Tournament.ID)
	*tournamentEntry.Data = persistedTournament
	if err = tx.Insert(ctx, tournamentEntry.Record); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	*command.Data = persistedEventCommand{SchemaVersion: eventSchemaVersion, Kind: string(event.Receipt.Kind),
		CommandID: event.Receipt.CommandID, PayloadHash: payloadHash, EventID: event.Event.ID,
		TournamentID: tournament.Tournament.ID}
	if err = tx.Insert(ctx, command.Record); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	return committedEvent, committedTournament, nil
}

func replayEventCommand(
	ctx context.Context,
	tx dal.ReadSession,
	command persistedEventCommand,
	payloadHash string,
) (struct {
	Event      competios.EventRecord
	Tournament competios.TournamentRecord
}, error) {
	var result struct {
		Event      competios.EventRecord
		Tournament competios.TournamentRecord
	}
	if command.SchemaVersion != eventSchemaVersion {
		return result, competios.ErrInvalidEventRecord
	}
	if command.PayloadHash != payloadHash {
		return result, competios.ErrCommandConflict
	}
	event, err := loadEventInTransaction(ctx, tx, command.EventID)
	if err != nil {
		return result, err
	}
	tournament, err := loadTournamentInTransaction(ctx, tx, command.TournamentID)
	if err != nil {
		return result, err
	}
	result.Event, result.Tournament = event, tournament
	return result, nil
}

func loadEventInTransaction(ctx context.Context, tx dal.ReadSession, id competios.EventID) (competios.EventRecord, error) {
	entry := newEventEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.EventRecord{}, competios.ErrEventNotFound
		}
		return competios.EventRecord{}, err
	}
	return decodeEventRecord(*entry.Data, id)
}

func loadTournamentInTransaction(ctx context.Context, tx dal.ReadSession, id competios.TournamentID) (competios.TournamentRecord, error) {
	entry := newEventTournamentEntry(id)
	if err := tx.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return competios.TournamentRecord{}, competios.ErrTournamentNotFound
		}
		return competios.TournamentRecord{}, err
	}
	return decodeTournamentRecord(*entry.Data, id)
}

func loadEventClosureInTransaction(ctx context.Context, tx dal.ReadSession, id competios.EventID) (competios.EventRecord, []competios.TournamentRecord, error) {
	event, err := loadEventInTransaction(ctx, tx, id)
	if err != nil {
		return competios.EventRecord{}, nil, err
	}
	tournaments := make([]competios.TournamentRecord, 0, len(event.Event.TournamentIDs))
	for _, tournamentID := range event.Event.TournamentIDs {
		loaded, loadErr := loadTournamentInTransaction(ctx, tx, tournamentID)
		if loadErr != nil {
			return competios.EventRecord{}, nil, loadErr
		}
		if loaded.Tournament.EventID != id {
			return competios.EventRecord{}, nil, competios.ErrEventMappingConflict
		}
		tournaments = append(tournaments, loaded)
	}
	return event, tournaments, nil
}

// loadEventCompetition reads the mapped Competition through the same
// source-integrity check every other Competition read uses, so a Tournament can
// never hand back a Competition the repository would otherwise refuse.
func loadEventCompetition(ctx context.Context, tx dal.ReadSession, id competios.CompetitionID) (*competios.Competition, error) {
	loaded, persisted, err := loadCompetition(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if _, err = loadAndValidateCompetitionSource(ctx, tx, id, loaded, persisted); err != nil {
		return nil, err
	}
	return loaded, nil
}

func eventCompetitionGenesis(
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
	tournament *competios.Tournament,
) (*competios.Competition, persistedCompetitionRecord, [][]byte, error) {
	if competition == nil || tournament == nil || competition.ID != tournament.CompetitionID ||
		competition.OwnerSpaceID != tournament.OwnerSpaceID || competition.ID != receipt.Request.CompetitionID ||
		competition.OwnerSpaceID != receipt.Request.OwnerSpaceID || competios.IsDraftCompetitionID(competition.ID) ||
		competios.ValidateCompetitionID(competition.ID) != nil {
		return nil, persistedCompetitionRecord{}, nil, competios.ErrEventMappingConflict
	}
	candidate, err := competios.CloneCompetition(competition)
	if err != nil || !competios.ValidCompetitionGenesisCandidate(candidate, receipt) {
		return nil, persistedCompetitionRecord{}, nil, competios.ErrInvalidCompetition
	}
	persisted, chunks, err := encodeCompetition(candidate)
	if err != nil {
		return nil, persistedCompetitionRecord{}, nil, err
	}
	return candidate, persisted, chunks, nil
}

func encodeEventRecord(value competios.EventRecord) (persistedEventRecord, error) {
	if competios.ValidateEventReceipt(value.Receipt, value.Event) != nil {
		return persistedEventRecord{}, competios.ErrInvalidEventRecord
	}
	clone, err := competios.CloneEventRecord(value)
	if err != nil {
		return persistedEventRecord{}, err
	}
	payload, err := json.Marshal(clone)
	if err != nil || len(payload) == 0 || len(payload) > maxEventJSONBytes {
		return persistedEventRecord{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(payload)
	return persistedEventRecord{SchemaVersion: eventSchemaVersion, EventID: clone.Event.ID,
		OwnerSpaceID: clone.Event.OwnerSpaceID, Slug: clone.Event.Slug, Lifecycle: string(clone.Event.Lifecycle),
		Version: clone.Event.Version, Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

// decodeEventRecord re-derives every indexed field from the payload. A record
// whose index disagrees with its own payload is refused rather than trusted,
// so an out-of-band edit to an index field cannot change a read.
func decodeEventRecord(value persistedEventRecord, id competios.EventID) (competios.EventRecord, error) {
	if value.SchemaVersion != eventSchemaVersion || value.EventID != id || len(value.Payload) == 0 ||
		len(value.Payload) > maxEventJSONBytes {
		return competios.EventRecord{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.EventRecord{}, competios.ErrInvalidEventRecord
	}
	var decoded competios.EventRecord
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.Event == nil || decoded.Event.ID != id ||
		decoded.Event.OwnerSpaceID != value.OwnerSpaceID || decoded.Event.Slug != value.Slug ||
		string(decoded.Event.Lifecycle) != value.Lifecycle || decoded.Event.Version != value.Version ||
		competios.ValidateEventReceipt(decoded.Receipt, decoded.Event) != nil {
		return competios.EventRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneEventRecord(decoded)
}

func encodeTournamentRecord(value competios.TournamentRecord) (persistedTournamentRecord, error) {
	if competios.ValidateTournamentReceipt(value.Receipt, value.Tournament) != nil {
		return persistedTournamentRecord{}, competios.ErrInvalidEventRecord
	}
	clone, err := competios.CloneTournamentRecord(value)
	if err != nil {
		return persistedTournamentRecord{}, err
	}
	payload, err := json.Marshal(clone)
	if err != nil || len(payload) == 0 || len(payload) > maxEventJSONBytes {
		return persistedTournamentRecord{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(payload)
	return persistedTournamentRecord{SchemaVersion: eventSchemaVersion, TournamentID: clone.Tournament.ID,
		EventID: clone.Tournament.EventID, CompetitionID: clone.Tournament.CompetitionID, Slug: clone.Tournament.Slug,
		Version: clone.Tournament.Version, Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodeTournamentRecord(value persistedTournamentRecord, id competios.TournamentID) (competios.TournamentRecord, error) {
	if value.SchemaVersion != eventSchemaVersion || value.TournamentID != id || len(value.Payload) == 0 ||
		len(value.Payload) > maxEventJSONBytes {
		return competios.TournamentRecord{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.TournamentRecord{}, competios.ErrInvalidEventRecord
	}
	var decoded competios.TournamentRecord
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.Tournament == nil || decoded.Tournament.ID != id ||
		decoded.Tournament.EventID != value.EventID || decoded.Tournament.CompetitionID != value.CompetitionID ||
		decoded.Tournament.Slug != value.Slug || decoded.Tournament.Version != value.Version ||
		competios.ValidateTournamentReceipt(decoded.Receipt, decoded.Tournament) != nil {
		return competios.TournamentRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneTournamentRecord(decoded)
}

func encodeLegacyCompetitionWrapper(value competios.LegacyCompetitionWrapperReceipt) (persistedLegacyCompetitionWrapper, error) {
	if competios.ValidateLegacyCompetitionWrapperReceipt(value) != nil {
		return persistedLegacyCompetitionWrapper{}, competios.ErrInvalidEventRecord
	}
	payload, err := json.Marshal(competios.CloneLegacyCompetitionWrapperReceipt(value))
	if err != nil || len(payload) == 0 || len(payload) > maxEventJSONBytes {
		return persistedLegacyCompetitionWrapper{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(payload)
	return persistedLegacyCompetitionWrapper{SchemaVersion: eventSchemaVersion, CompetitionID: value.CompetitionID,
		Payload: payload, SHA256: hex.EncodeToString(digest[:])}, nil
}

func decodeLegacyCompetitionWrapper(value persistedLegacyCompetitionWrapper, id competios.CompetitionID) (competios.LegacyCompetitionWrapperReceipt, error) {
	if value.SchemaVersion != eventSchemaVersion || value.CompetitionID != id || len(value.Payload) == 0 ||
		len(value.Payload) > maxEventJSONBytes {
		return competios.LegacyCompetitionWrapperReceipt{}, competios.ErrInvalidEventRecord
	}
	digest := sha256.Sum256(value.Payload)
	if value.SHA256 != hex.EncodeToString(digest[:]) {
		return competios.LegacyCompetitionWrapperReceipt{}, competios.ErrInvalidEventRecord
	}
	var decoded competios.LegacyCompetitionWrapperReceipt
	if json.Unmarshal(value.Payload, &decoded) != nil || decoded.CompetitionID != id ||
		competios.ValidateLegacyCompetitionWrapperReceipt(decoded) != nil {
		return competios.LegacyCompetitionWrapperReceipt{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneLegacyCompetitionWrapperReceipt(decoded), nil
}
