package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// filledStore returns a database with everything that a store suite writes.
func filledStore(suites ...string) dal.DB {
	db := sneatcoretesting.NewInMemoryTestDB()
	for _, suite := range suites {
		// The checks of a suite share the database, so some of them fail.
		_ = storeSuites[suite](func() dal.DB { return db })
	}
	return db
}

// storedRecords reads the content of a collection in the order of its keys.
func storedRecords[T any](t *testing.T, db dal.DB, collection string) []T {
	t.Helper()
	var result []T
	err := db.RunReadonlyTransaction(context.Background(), func(ctx context.Context, tx dal.ReadTransaction) error {
		query := dal.From(dal.NewCollectionRef(collection, "", extensionKey())).NewQuery().SelectIntoRecord(func() record.Record {
			return record.NewRecordWithData(record.NewIncompleteKey(collection, reflect.String, extensionKey()), new(T))
		})
		records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx)
		slices.SortFunc(records, func(a, b record.Record) int {
			return strings.Compare(a.Key().String(), b.Key().String())
		})
		for _, item := range records {
			result = append(result, *item.Data().(*T))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) == 0 {
		t.Fatalf("the suite left no %s", collection)
	}
	return result
}

// plant writes records behind the back of the repositories.
func plant(t testing.TB, db dal.DB, records ...record.Record) {
	t.Helper()
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		for _, value := range records {
			if err := tx.Set(ctx, value); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// row fills an entry.
func row[T any](entry record.DataWithID[string, *T], value T) record.Record {
	*entry.Data = value
	return entry.Record
}

func TestEventIndexesAreOnlyHints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("events", "event series")
	repository := New(db)
	var events []competios.EventRecord
	for _, persisted := range storedRecords[persistedEventRecord](t, db, eventsCollection) {
		event, err := decodeEventRecord(persisted, persisted.EventID)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	pick := func(description string, match func(competios.EventRecord) bool) competios.EventRecord {
		index := slices.IndexFunc(events, match)
		if index < 0 {
			t.Fatalf("no %s", description)
		}
		return events[index]
	}

	any := events[0].Event
	plant(t, db, row(newEventOwnerIndexEntry("foreign-space", any.ID), persistedEventIndexEntry{SchemaVersion: eventSchemaVersion, EventID: any.ID, Slug: any.Slug}))
	if owned, err := repository.ListEventsByOwner(ctx, "foreign-space"); !errors.Is(err, competios.ErrEventMappingConflict) || owned != nil {
		t.Errorf("Events of a space that owns none = %+v, %v", owned, err)
	}

	hidden := pick("draft Event", func(event competios.EventRecord) bool {
		return event.Event.Lifecycle != competios.EventLifecyclePublished
	}).Event
	plant(t, db, row(newPublishedEventEntry(hidden.ID), persistedEventIndexEntry{SchemaVersion: eventSchemaVersion, EventID: hidden.ID, Slug: hidden.Slug}))
	if published, err := repository.ListPublishedEvents(ctx); !errors.Is(err, competios.ErrEventMappingConflict) || published != nil {
		t.Errorf("published Events with a draft in the index = %+v, %v", published, err)
	}

	attachments := storedRecords[persistedSeriesEditionAttachment](t, db, eventSeriesAttachmentsCollection)
	attachment := attachments[0]
	plant(t, db, row(newSeriesReservationEntry(eventSeriesEditionPathKey("/events/elsewhere")), persistedSeriesReservation{
		SchemaVersion: eventSchemaVersion, SeriesSpaceID: attachment.SeriesSpaceID, Value: "/events/elsewhere", EventID: attachment.EventID,
	}))
	if _, err := repository.GetEventSeriesEditionByPath(ctx, "/events/elsewhere"); !errors.Is(err, competios.ErrInvalidSeriesRecord) {
		t.Errorf("Edition on a foreign path error = %v", err)
	}
	moved, err := decodeSeriesEditionAttachment(attachment, attachment.EventID)
	if err != nil {
		t.Fatal(err)
	}
	if editions, err := repository.ListEventSeriesEditions(ctx, moved.SeriesSpaceID); err != nil || len(editions) == 0 {
		t.Fatalf("Editions = %+v, %v", editions, err)
	}
	moved.SeriesSpaceID = "foreign-series"
	foreign, err := encodeSeriesEditionAttachment(moved)
	if err != nil {
		t.Fatal(err)
	}
	plant(t, db, row(newEventSeriesAttachmentEntry(moved.EventID), foreign))
	if editions, err := repository.ListEventSeriesEditions(ctx, attachment.SeriesSpaceID); !errors.Is(err, competios.ErrInvalidSeriesRecord) || editions != nil {
		t.Errorf("Editions with an Event of another Series = %+v, %v", editions, err)
	}
}

func TestRegistrationIndexesAreOnlyHints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("registrations")
	repository := New(db)

	receipt := storedRecords[persistedRegistrationReceipt](t, db, eventRegistrationsCollection)[0]
	plant(t, db, row(newRegistrationAccountIndexEntry("stranger", receipt.CommandID), persistedRegistrationIndexEntry{
		SchemaVersion: registrationSchemaVersion, CommandID: receipt.CommandID, EventID: receipt.EventID,
	}))
	if receipts, err := repository.ListEventRegistrationReceipts(ctx, receipt.EventID, "stranger"); !errors.Is(err, competios.ErrInvalidRegistrationCommand) || receipts != nil {
		t.Errorf("receipts of a stranger = %+v, %v", receipts, err)
	}

	attempt := storedRecords[persistedPaidAttempt](t, db, paidParticipationCollection)[0]
	booking := func(reference, value competios.BookingReference, id competios.ParticipationPaymentAttemptID) record.Record {
		return row(newParticipationBookingEntry(reference), persistedBookingIndex{SchemaVersion: registrationSchemaVersion, BookingReference: value, AttemptID: id})
	}
	plant(t, db, booking("copied", "original", attempt.AttemptID), booking("lost", "lost", "lost"), booking("foreign", "foreign", attempt.AttemptID))
	for _, reference := range []competios.BookingReference{"copied", "lost", "foreign"} {
		if found, err := repository.GetPaidParticipationAttemptByBooking(ctx, reference); !errors.Is(err, competios.ErrRegistrationAttemptNotFound) || found.BookingReference != "" {
			t.Errorf("attempt of the %s booking = %+v, %v", reference, found, err)
		}
	}
}

func TestAttendanceIndexesAreOnlyHints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("registrations")
	repository := New(db)
	settled := -1
	projections := storedRecords[persistedAttendanceProjection](t, db, attendanceProjectionsCollection)
	for index, projection := range projections {
		if projection.State != string(competios.AttendanceProjectionPending) && projection.State != string(competios.AttendanceProjectionRevokePending) {
			settled = index
		}
	}
	if settled < 0 {
		t.Fatal("no settled projection")
	}
	projection := projections[settled]
	plant(t, db, row(newAttendanceOutboxEntry(projection.EntryID), persistedAttendanceOutboxEntry{
		SchemaVersion: registrationSchemaVersion, EntryID: projection.EntryID, EnqueuedAt: projection.EnqueuedAt,
	}))
	pending, err := repository.ListPendingAttendanceProjections(ctx, 100)
	if err != nil || slices.ContainsFunc(pending, func(value competios.AttendanceProjectionRecord) bool { return value.EntryID == projection.EntryID }) {
		t.Errorf("pending projections = %+v, %v; %s is settled", pending, err, projection.EntryID)
	}
	plant(t, db, row(newAttendanceEventIndexEntry("foreign-event", projection.EntryID), persistedAttendanceIndexEntry{SchemaVersion: registrationSchemaVersion, EntryID: projection.EntryID}))
	if listed, err := repository.ListEventAttendanceProjections(ctx, "foreign-event"); !errors.Is(err, competios.ErrInvalidAttendanceProjection) || listed != nil {
		t.Errorf("projections of another Event = %+v, %v", listed, err)
	}
}

func TestAttendanceNeverMovesBackInTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("registrations")
	repository := New(db)
	pending, err := repository.ListPendingAttendanceProjections(ctx, 1)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	before := pending[0]
	settled, err := repository.SettleAttendanceProjection(ctx, before.EntryID, before.State, before.Projection, before.UpdatedAt.Add(-time.Hour))
	if err != nil || !settled.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("settled at %v, %v; the record is of %v", settled.UpdatedAt, err, before.UpdatedAt)
	}
}

// wrapperRecorder keeps the first legacy wrapper that a suite adopts.
type wrapperRecorder struct {
	*Repository
	wrapper *competios.LegacyCompetitionWrapper
}

func (r wrapperRecorder) EnsureLegacyCompetitionWrapper(ctx context.Context, wrapper competios.LegacyCompetitionWrapper) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
	if r.wrapper.Competition == nil {
		*r.wrapper = wrapper
	}
	return r.Repository.EnsureLegacyCompetitionWrapper(ctx, wrapper)
}

func TestLegacyWrapperOfAChangedCompetition(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var wrapper competios.LegacyCompetitionWrapper
	if err := errors.Join(competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
		return wrapperRecorder{New(sneatcoretesting.NewInMemoryTestDB()), &wrapper}
	})...); err != nil {
		t.Fatal(err)
	}
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	if err := repository.Create(ctx, wrapper.Competition); err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewService(repository, byeRoundTripPorts{}, permissiveTeamAuthority{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Enroll(ctx, wrapper.Competition.ID, "enrol", competios.Entry{
		ID: "entry", ParticipantID: "participant", Kind: competios.ParticipantKindPerson,
		Acceptance: competios.EntryAcceptance{ActorUserID: "player", ActorRole: "self", EvidenceID: "acceptance", AcceptedAt: storeSuiteTime},
	}, storeSuiteTime); err != nil {
		t.Fatal(err)
	}
	if _, _, competition, _, created, err := repository.EnsureLegacyCompetitionWrapper(ctx, wrapper); err != competios.ErrCompetitionStaleVersion || created || competition != nil {
		t.Errorf("adoption = %+v, %t, %v", competition, created, err)
	}
}

func TestEventWithATournamentOfAnotherEvent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("events")
	persisted := storedRecords[persistedTournamentRecord](t, db, eventTournamentsCollection)[0]
	tournament, err := decodeTournamentRecord(persisted, persisted.TournamentID)
	if err != nil {
		t.Fatal(err)
	}
	event := tournament.Tournament.EventID
	tournament.Tournament.EventID, tournament.Receipt.EventID = "other-event", "other-event"
	payload, err := json.Marshal(tournament.Tournament)
	if err != nil {
		t.Fatal(err)
	}
	tournament.Receipt.TournamentChecksum = "sha256:" + sha256Hex(payload)
	foreign, err := encodeTournamentRecord(tournament)
	if err != nil {
		t.Fatal(err)
	}
	plant(t, db, row(newEventTournamentEntry(persisted.TournamentID), foreign))
	if tournaments, err := New(db).ListEventTournaments(ctx, event); err != competios.ErrEventMappingConflict || tournaments != nil {
		t.Errorf("tournaments = %+v, %v", tournaments, err)
	}
}
