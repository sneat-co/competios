package memoryrepo

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

// recordedEventCommands keeps the accepted commands of a conformance run, so a
// test can repeat them against state it has corrupted.
type recordedEventCommands struct {
	*Repository
	creations    map[competios.EventID]func() error
	publications map[competios.EventID]func() error
	wrappers     map[competios.EventID]competios.LegacyCompetitionWrapper
}

func (r *recordedEventCommands) CreateEvent(ctx context.Context, creation competios.EventCreation, competition *competios.Competition, receipt competios.CompetitionCreationReceipt) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	event, tournament, stored, created, err := r.Repository.CreateEvent(ctx, creation, competition, receipt)
	if created {
		r.creations[creation.Event.ID] = func() error {
			_, _, _, _, err := r.Repository.CreateEvent(ctx, creation, competition, receipt)
			return err
		}
	}
	return event, tournament, stored, created, err
}

func (r *recordedEventCommands) PublishEvent(ctx context.Context, publication competios.EventPublication) (competios.EventRecord, []competios.TournamentRecord, bool, error) {
	event, tournaments, created, err := r.Repository.PublishEvent(ctx, publication)
	if created {
		r.publications[publication.Event.ID] = func() error {
			_, _, _, err := r.Repository.PublishEvent(ctx, publication)
			return err
		}
	}
	return event, tournaments, created, err
}

func (r *recordedEventCommands) EnsureLegacyCompetitionWrapper(ctx context.Context, wrapper competios.LegacyCompetitionWrapper) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
	event, tournament, competition, receipt, created, err := r.Repository.EnsureLegacyCompetitionWrapper(ctx, wrapper)
	if created {
		r.wrappers[wrapper.Event.ID] = wrapper
	}
	return event, tournament, competition, receipt, created, err
}

// eventStoreWith returns the store in which the event suite created the Event.
func eventStoreWith(t *testing.T, id competios.EventID) *recordedEventCommands {
	t.Helper()
	var stores []*recordedEventCommands
	competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
		stores = append(stores, &recordedEventCommands{New(), map[competios.EventID]func() error{}, map[competios.EventID]func() error{}, map[competios.EventID]competios.LegacyCompetitionWrapper{}})
		return stores[len(stores)-1]
	})
	for _, store := range stores {
		if _, exists := store.events.events[id]; exists {
			return store
		}
	}
	t.Fatalf("the event suite no longer creates %s", id)
	return nil
}

func TestEventReadsRefuseCorruptRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const refusals, published, legacy = "evt-refusals", "evt-publish", "evt-legacy"
	list := func(store *recordedEventCommands) error {
		_, err := store.ListEventTournaments(ctx, refusals)
		return err
	}
	for name, test := range map[string]struct {
		event   competios.EventID
		corrupt func(*recordedEventCommands)
		call    func(*recordedEventCommands) error
		want    error
	}{
		"tampered Event":      {refusals, func(store *recordedEventCommands) { store.events.events[refusals].Event.Name = "changed" }, list, competios.ErrInvalidEventRecord},
		"tampered Tournament": {refusals, func(store *recordedEventCommands) { store.events.tournaments["trn-main"].Tournament.Name = "changed" }, list, competios.ErrInvalidEventRecord},
		"Tournament of another Event": {refusals, func(store *recordedEventCommands) {
			store.events.tournaments["trn-main"] = eventStoreWith(t, published).events.tournaments["trn-publish"]
		}, list, competios.ErrEventMappingConflict},
		"unreadable Event in a list": {refusals, func(store *recordedEventCommands) { store.events.events[refusals].Event.Slug = "" }, func(store *recordedEventCommands) error {
			_, err := store.ListEventsByOwner(ctx, store.events.events[refusals].Event.OwnerSpaceID)
			return err
		}, competios.ErrInvalidEventRecord},
		"replay without its Event":       {refusals, func(store *recordedEventCommands) { delete(store.events.events, refusals) }, func(store *recordedEventCommands) error { return store.creations[refusals]() }, competios.ErrEventNotFound},
		"replay without its Tournament":  {refusals, func(store *recordedEventCommands) { delete(store.events.tournaments, "trn-main") }, func(store *recordedEventCommands) error { return store.creations[refusals]() }, competios.ErrTournamentNotFound},
		"replay without its Competition": {refusals, func(store *recordedEventCommands) { delete(store.state.competitions, "cmp-main") }, func(store *recordedEventCommands) error { return store.creations[refusals]() }, competios.ErrCompetitionNotFound},
		"publication without its Tournament": {published, func(store *recordedEventCommands) {
			clear(store.events.commands)
			delete(store.events.tournaments, "trn-publish")
			store.events.events[published].Event.Version--
			store.events.events[published].Event.Lifecycle = competios.EventLifecycleDraft
			store.events.events[published].Event.Visibility = competios.VisibilityUnlisted
		}, func(store *recordedEventCommands) error { return store.publications[published]() }, competios.ErrTournamentNotFound},
		"adoption replay without its Event": {legacy, func(store *recordedEventCommands) { delete(store.events.events, legacy) }, func(store *recordedEventCommands) error {
			_, _, _, _, _, err := store.Repository.EnsureLegacyCompetitionWrapper(ctx, store.wrappers[legacy])
			return err
		}, competios.ErrEventNotFound},
		"adoption of a Competition that moved on": {legacy, func(store *recordedEventCommands) {
			clear(store.events.legacyWrappers)
			store.state.competitions["cmp-legacy"].Version++
		}, func(store *recordedEventCommands) error {
			_, _, _, _, _, err := store.Repository.EnsureLegacyCompetitionWrapper(ctx, store.wrappers[legacy])
			return err
		}, competios.ErrCompetitionStaleVersion},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := eventStoreWith(t, test.event)
			test.corrupt(store)
			if err := test.call(store); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

// recordedSeriesCommands keeps the commands of a conformance run that attached
// an Event to the Series, in order.
type recordedSeriesCommands struct {
	*Repository
	attached []func() error
}

func (r *recordedSeriesCommands) CreateSeriesFromEvent(ctx context.Context, creation competios.SeriesCreationFromEvent) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	series, event, attachment, created, err := r.Repository.CreateSeriesFromEvent(ctx, creation)
	if created {
		r.attached = append(r.attached, func() error { _, _, _, _, err := r.Repository.CreateSeriesFromEvent(ctx, creation); return err })
	}
	return series, event, attachment, created, err
}

func (r *recordedSeriesCommands) AttachEventToSeries(ctx context.Context, addition competios.SeriesEditionAddition) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	before := r.events.events[addition.Event.ID]
	series, event, attachment, created, err := r.Repository.AttachEventToSeries(ctx, addition)
	if created {
		r.attached = append(r.attached, func() error { _, _, _, _, err := r.Repository.AttachEventToSeries(ctx, addition); return err }, func() error {
			// Attach again as if only the address reservation had survived.
			previous := r.series.series[addition.Series.SeriesSpaceID]
			previous.Series.Version = addition.ExpectedSeriesVersion
			previous.Series.EditionEventIDs = previous.Series.EditionEventIDs[:1]
			r.events.events[addition.Event.ID] = before
			delete(r.series.attachmentsByEvent, addition.Event.ID)
			delete(r.series.commands, seriesCommandKey(addition.Attachment))
			delete(r.series.editionsByPath, addition.Attachment.CanonicalPath)
			_, _, _, _, err := r.Repository.AttachEventToSeries(ctx, addition)
			return err
		})
	}
	return series, event, attachment, created, err
}

func TestSeriesReadsRefuseCorruptRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const space, first, historical = "srs-history", "evt-first", "evt-historical"
	for name, test := range map[string]struct {
		corrupt func(*recordedSeriesCommands)
		call    func(*recordedSeriesCommands) error
		want    error
	}{
		"path of an unattached Event": {func(store *recordedSeriesCommands) { delete(store.series.attachmentsByEvent, first) }, func(store *recordedSeriesCommands) error {
			_, err := store.GetEventSeriesEditionByPath(ctx, "/events/history-cup/2026")
			return err
		}, competios.ErrInvalidSeriesRecord},
		"edition that is not attached": {func(store *recordedSeriesCommands) { delete(store.series.attachmentsByEvent, first) }, func(store *recordedSeriesCommands) error {
			_, err := store.ListEventSeriesEditions(ctx, space)
			return err
		}, competios.ErrInvalidSeriesRecord},
		"tampered Series": {func(store *recordedSeriesCommands) { store.series.series[space].Series.Name = "changed" }, func(store *recordedSeriesCommands) error {
			_, err := store.GetEventSeries(ctx, space)
			return err
		}, competios.ErrInvalidSeriesRecord},
		"replay without its Series": {func(store *recordedSeriesCommands) { delete(store.series.series, space) },
			func(store *recordedSeriesCommands) error { return store.attached[0]() }, competios.ErrSeriesNotFound},
		"replay without its Event": {func(store *recordedSeriesCommands) { delete(store.events.events, historical) },
			func(store *recordedSeriesCommands) error { return store.attached[1]() }, competios.ErrEventNotFound},
		"edition route reserved without its path": {func(*recordedSeriesCommands) {},
			func(store *recordedSeriesCommands) error { return store.attached[2]() }, competios.ErrSeriesRouteConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var store *recordedSeriesCommands
			competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
				if store == nil || store.series.series[space].Series == nil {
					store = &recordedSeriesCommands{Repository: New()}
					return store
				}
				return New()
			})
			if store.series.series[space].Series == nil {
				t.Fatalf("the series suite no longer creates %s", space)
			}
			test.corrupt(store)
			if err := test.call(store); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestEventListsAreInSlugOrder(t *testing.T) {
	t.Parallel()
	store := eventStoreWith(t, "evt-refusals")
	events, err := store.ListEventsByOwner(context.Background(), store.events.events["evt-refusals"].Event.OwnerSpaceID)
	if err != nil || len(events) != 2 || events[0].Event.Slug != "legacy-wrap-first" || events[1].Event.Slug != "refusal-games" {
		t.Errorf("events = (%+v, %v)", events, err)
	}
}
