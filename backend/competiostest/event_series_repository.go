package competiostest

import (
	"context"
	"errors"
	"fmt"

	"github.com/sneat-co/competios/backend/competios"
)

// EventSeriesRepositoryHarness is one store that owns Events and the Series
// they convert into. Conversion commits the Series revision and the attached
// Event revision in a single transaction, so a conformance run cannot
// substitute a separate Event store without weakening the invariant under test.
type EventSeriesRepositoryHarness interface {
	competios.EventRepository
	competios.CompetitionCreationRepository
	competios.EventSeriesRepository
}

type EventSeriesRepositoryFactory func() EventSeriesRepositoryHarness

// CheckEventSeriesRepository runs every Series conversion persistence invariant
// against one implementation and reports each violation. Memory and Firestore
// run the identical suite, so a rule enforced by only one of them is a reported
// failure rather than a difference nobody notices.
func CheckEventSeriesRepository(factory EventSeriesRepositoryFactory) []error {
	if factory == nil {
		return []error{fmt.Errorf("event series repository factory is nil")}
	}
	var violations []error
	for _, check := range []func(EventSeriesRepositoryHarness) []error{
		checkSeriesCreationClosure,
		checkSeriesCreationIdempotency,
		checkSeriesEditionAdditionIsNonRetroactive,
		checkSeriesAssignmentFinality,
		checkSeriesRouteUniqueness,
		checkSeriesSharedSlugNamespace,
		checkSeriesLookupMisses,
	} {
		violations = append(violations, check(factory())...)
	}
	return violations
}

// checkSeriesCreationClosure proves one command commits the Series, the Event
// revision that carries its write-once assignment, the attachment and every
// route index, and that each read path agrees about the result.
func checkSeriesCreationClosure(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	source, err := fixture.seedScoredEvent(ctx, repository, "create-summer", "summer-games",
		eventIdentities{EventID: "evt-summer", TournamentID: "trn-summer", CompetitionID: "cmp-summer",
			TournamentSlug: "main", PayloadSeed: "s1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("closure fixture: %w", err)}
	}
	edition := seriesEdition{CommandID: "convert-summer", PayloadSeed: "s2", SeriesSpaceID: "srs-summer",
		SeriesSlug: "summer-cup", SeriesName: "Summer Cup", Segments: []string{"2026"}}
	creation, err := fixture.creationFromEvent(edition, source)
	if err != nil {
		return []error{fmt.Errorf("closure creation: %w", err)}
	}
	series, event, attachment, created, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil || !created {
		return []error{fmt.Errorf("create Series = (created=%v, %v)", created, err)}
	}
	var violations []error
	// Totals are seeded exactly once from this Event's own results: three
	// points to the winner and one to the runner-up under placement-3-1.
	totals := participantPointsByID(series.Series.Totals)
	if series.Series.Version != 1 || len(series.Series.Totals) != 2 || totals[source.Winner] != 3 ||
		totals[source.RunnerUp] != 1 || len(series.Series.EditionEventIDs) != 1 ||
		series.Series.EditionEventIDs[0] != source.Record.Event.ID {
		violations = append(violations, fmt.Errorf("created Series = %+v", series.Series))
	}
	// The Event keeps its identity; only the assignment is new.
	if event.Event == nil || event.Event.ID != source.Record.Event.ID ||
		event.Event.Slug != source.Record.Event.Slug ||
		event.Event.Version != source.Record.Event.Version+1 ||
		event.Event.CanonicalPath() != "/events/summer-cup/2026" ||
		event.Event.SupersededOneOffPath() != "/events/summer-games" ||
		event.Event.SeriesTotalsDisposition != competios.SeriesTotalsSeededFirstEdition {
		violations = append(violations, fmt.Errorf("attached Event = %+v", event.Event))
	}
	if attachment.EventID != source.Record.Event.ID || attachment.SeriesSpaceID != edition.SeriesSpaceID ||
		attachment.CanonicalPath != "/events/summer-cup/2026" || attachment.SeriesVersion != 1 {
		violations = append(violations, fmt.Errorf("attachment = %+v", attachment))
	}
	// A returned record may not alias storage: a caller mutating what it was
	// handed must not be able to edit a Series nobody re-validated.
	series.Series.Name = "caller-mutation"
	series.Series.Totals[0].Points = 999
	stored, err := repository.GetEventSeries(ctx, edition.SeriesSpaceID)
	if err != nil || stored.Series.Name != edition.SeriesName ||
		participantPointsByID(stored.Series.Totals)[source.Winner] != 3 {
		violations = append(violations, fmt.Errorf("read after caller mutation = (%+v, %v)", stored.Series, err))
	}
	bySlug, err := repository.GetEventSeriesBySlug(ctx, edition.SeriesSlug)
	if err != nil || bySlug.Series == nil || bySlug.Series.SeriesSpaceID != edition.SeriesSpaceID {
		violations = append(violations, fmt.Errorf("Series slug lookup = (%+v, %v)", bySlug.Series, err))
	}
	byEvent, err := repository.GetEventSeriesAttachment(ctx, source.Record.Event.ID)
	if err != nil || !competios.SeriesEditionAttachmentsEqual(byEvent, attachment) {
		violations = append(violations, fmt.Errorf("attachment lookup = (%+v, %v)", byEvent, err))
	}
	byPath, err := repository.GetEventSeriesEditionByPath(ctx, "/events/summer-cup/2026")
	if err != nil || byPath.EventID != source.Record.Event.ID {
		violations = append(violations, fmt.Errorf("edition path lookup = (%+v, %v)", byPath, err))
	}
	editions, err := repository.ListEventSeriesEditions(ctx, edition.SeriesSpaceID)
	if err != nil || len(editions) != 1 || editions[0].EventID != source.Record.Event.ID {
		violations = append(violations, fmt.Errorf("editions = (%d, %v)", len(editions), err))
	}
	// The Event revision was committed by the same transaction, and the Event's
	// own slug reservation survives so its superseded link still resolves.
	reloaded, err := repository.GetEvent(ctx, source.Record.Event.ID)
	if err != nil || !reloaded.Event.AttachedToSeries() || reloaded.Event.Version != event.Event.Version {
		violations = append(violations, fmt.Errorf("Event after conversion = (%+v, %v)", reloaded.Event, err))
	}
	if byOldSlug, slugErr := repository.GetEventBySlug(ctx, "summer-games"); slugErr != nil ||
		byOldSlug.Event.ID != source.Record.Event.ID {
		violations = append(violations, fmt.Errorf("Event slug after conversion = (%+v, %v)", byOldSlug.Event, slugErr))
	}
	return violations
}

// checkSeriesCreationIdempotency proves a replayed conversion converges on the
// one committed Series rather than seeding its totals a second time, that a
// different payload under the same command ID is refused as final, and that
// reusing a command ID for another Event is a conflict.
func checkSeriesCreationIdempotency(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	source, err := fixture.seedScoredEvent(ctx, repository, "create-replay", "replay-games",
		eventIdentities{EventID: "evt-replay", TournamentID: "trn-replay", CompetitionID: "cmp-replay",
			TournamentSlug: "main", PayloadSeed: "t1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("replay fixture: %w", err)}
	}
	edition := seriesEdition{CommandID: "convert-replay", PayloadSeed: "t2", SeriesSpaceID: "srs-replay",
		SeriesSlug: "replay-cup", SeriesName: "Replay Cup", Segments: []string{"2026"}}
	creation, err := fixture.creationFromEvent(edition, source)
	if err != nil {
		return []error{fmt.Errorf("replay creation: %w", err)}
	}
	committed, _, attachment, created, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil || !created {
		return []error{fmt.Errorf("first conversion = (created=%v, %v)", created, err)}
	}
	var violations []error
	series, _, replayedAttachment, created, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil || created || !competios.EventSeriesEqual(committed.Series, series.Series) ||
		!competios.SeriesEditionAttachmentsEqual(attachment, replayedAttachment) {
		violations = append(violations, fmt.Errorf("replay = (created=%v, %+v, %v)", created, series.Series, err))
	}
	// A different payload under the same command ID is a different conversion
	// wearing a resumed command's name, and this Event is already assigned.
	diverged := edition
	diverged.PayloadSeed, diverged.Segments = "t3", []string{"2027"}
	divergedCreation, err := fixture.creationFromEvent(diverged, source)
	if err != nil {
		return append(violations, fmt.Errorf("divergent creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, divergedCreation); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
		violations = append(violations, fmt.Errorf("reused command ID with a different payload = %v", err))
	}
	// One durable command ID converts one Event. Reusing it for a second Event
	// is a conflict, not a resumption of the first conversion.
	second, err := fixture.seedScoredEvent(ctx, repository, "create-rival", "rival-games",
		eventIdentities{EventID: "evt-rival", TournamentID: "trn-rival", CompetitionID: "cmp-rival",
			TournamentSlug: "main", PayloadSeed: "t4"}, "grace")
	if err != nil {
		return append(violations, fmt.Errorf("rival fixture: %w", err))
	}
	rival := seriesEdition{CommandID: edition.CommandID, PayloadSeed: "t5", SeriesSpaceID: "srs-rival",
		SeriesSlug: "rival-cup", SeriesName: "Rival Cup", Segments: []string{"2026"}}
	rivalCreation, err := fixture.creationFromEvent(rival, second)
	if err != nil {
		return append(violations, fmt.Errorf("rival creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, rivalCreation); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("one command ID converting two Events = %v", err))
	}
	return violations
}

// checkSeriesEditionAdditionIsNonRetroactive proves a historical edition joins
// an existing Series without moving one total, that both aggregate version
// fences hold, and that an addition naming an absent Series is refused.
func checkSeriesEditionAdditionIsNonRetroactive(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	first, err := fixture.seedScoredEvent(ctx, repository, "create-first", "first-games",
		eventIdentities{EventID: "evt-first", TournamentID: "trn-first", CompetitionID: "cmp-first",
			TournamentSlug: "main", PayloadSeed: "u1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("addition fixture: %w", err)}
	}
	edition := seriesEdition{CommandID: "convert-first", PayloadSeed: "u2", SeriesSpaceID: "srs-history",
		SeriesSlug: "history-cup", SeriesName: "History Cup", Segments: []string{"2026"}}
	creation, err := fixture.creationFromEvent(edition, first)
	if err != nil {
		return []error{fmt.Errorf("addition seed creation: %w", err)}
	}
	seeded, _, _, _, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil {
		return []error{fmt.Errorf("addition seed: %w", err)}
	}
	historical, err := fixture.seedScoredEvent(ctx, repository, "create-historical", "historical-games",
		eventIdentities{EventID: "evt-historical", TournamentID: "trn-historical", CompetitionID: "cmp-historical",
			TournamentSlug: "main", PayloadSeed: "u3"}, "grace")
	if err != nil {
		return []error{fmt.Errorf("historical fixture: %w", err)}
	}
	joining := seriesEdition{CommandID: "add-historical", PayloadSeed: "u4", SeriesSpaceID: edition.SeriesSpaceID,
		SeriesSlug: edition.SeriesSlug, SeriesName: edition.SeriesName, Segments: []string{"2025"}}
	addition, err := fixture.additionToSeries(joining, seeded.Series, historical)
	if err != nil {
		return []error{fmt.Errorf("addition value: %w", err)}
	}
	var violations []error
	series, event, attachment, created, err := repository.AttachEventToSeries(ctx, addition)
	if err != nil || !created {
		return append(violations, fmt.Errorf("attach = (created=%v, %v)", created, err))
	}
	if !competios.SeriesTotalsUnchanged(seeded.Series, series.Series) {
		violations = append(violations, fmt.Errorf("historical addition moved totals: %+v -> %+v",
			seeded.Series.Totals, series.Series.Totals))
	}
	if series.Series.Version != 2 || len(series.Series.EditionEventIDs) != 2 ||
		!series.Series.HasEdition(historical.Record.Event.ID) {
		violations = append(violations, fmt.Errorf("Series after addition = %+v", series.Series))
	}
	// The exclusion is recorded on both the attachment and the Event, and the
	// delta is still derived: excluded is not unaudited.
	if attachment.Contribution.Disposition != competios.SeriesTotalsExcludedHistorical ||
		event.Event.SeriesTotalsDisposition != competios.SeriesTotalsExcludedHistorical ||
		len(attachment.Contribution.Delta) != 2 {
		violations = append(violations, fmt.Errorf("historical contribution = %+v", attachment.Contribution))
	}
	replayed, _, _, created, err := repository.AttachEventToSeries(ctx, addition)
	if err != nil || created || !competios.EventSeriesEqual(series.Series, replayed.Series) {
		violations = append(violations, fmt.Errorf("addition replay = (created=%v, %+v, %v)", created, replayed.Series, err))
	}
	// An addition built against the Series revision that has just been
	// superseded is stale, whatever else it carries.
	stale, err := fixture.seedScoredEvent(ctx, repository, "create-stale", "stale-games",
		eventIdentities{EventID: "evt-stale", TournamentID: "trn-stale", CompetitionID: "cmp-stale",
			TournamentSlug: "main", PayloadSeed: "u5"}, "hedy")
	if err != nil {
		return append(violations, fmt.Errorf("stale fixture: %w", err))
	}
	staleEdition := joining
	staleEdition.CommandID, staleEdition.PayloadSeed, staleEdition.Segments = "add-stale", "u6", []string{"2024"}
	staleAddition, err := fixture.additionToSeries(staleEdition, seeded.Series, stale)
	if err != nil {
		return append(violations, fmt.Errorf("stale addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, staleAddition); !errors.Is(err, competios.ErrSeriesStaleVersion) {
		violations = append(violations, fmt.Errorf("addition against a superseded Series revision = %v", err))
	}
	// A Series nobody created cannot gain an edition, however well-formed the
	// command that names it is.
	phantom, err := competios.CloneEventSeries(series.Series)
	if err != nil {
		return append(violations, fmt.Errorf("phantom Series: %w", err))
	}
	phantom.SeriesSpaceID, phantom.Slug = "srs-phantom", "phantom-cup"
	phantomEdition := seriesEdition{CommandID: "add-phantom", PayloadSeed: "u9", SeriesSpaceID: phantom.SeriesSpaceID,
		SeriesSlug: phantom.Slug, SeriesName: phantom.Name, Segments: []string{"2023"}}
	phantomAddition, err := fixture.additionToSeries(phantomEdition, phantom, stale)
	if err != nil {
		return append(violations, fmt.Errorf("phantom addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, phantomAddition); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("addition to an absent Series = %v", err))
	}
	// An Event that moved after the conversion form was rendered is fenced on
	// its own version, not only on the Series's.
	if err = fixture.moveEventOn(ctx, repository, "add-stale-tournament", stale,
		eventIdentities{EventID: stale.Record.Event.ID, TournamentID: "trn-stale-beta",
			CompetitionID: "cmp-stale-beta", TournamentSlug: "beta", PayloadSeed: "u7"}); err != nil {
		return append(violations, fmt.Errorf("moving the stale Event on: %w", err))
	}
	staleEventEdition := staleEdition
	staleEventEdition.CommandID, staleEventEdition.PayloadSeed = "add-stale-event", "u8"
	staleEventAddition, err := fixture.additionToSeries(staleEventEdition, series.Series, stale)
	if err != nil {
		return append(violations, fmt.Errorf("stale Event addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, staleEventAddition); !errors.Is(err, competios.ErrEventStaleVersion) {
		violations = append(violations, fmt.Errorf("addition against a superseded Event revision = %v", err))
	}
	// Every refusal above left the Series and the refused Event alone.
	after, err := repository.GetEventSeries(ctx, edition.SeriesSpaceID)
	if err != nil || !competios.EventSeriesEqual(series.Series, after.Series) {
		violations = append(violations, fmt.Errorf("Series after refusals = (%+v, %v)", after.Series, err))
	}
	if refused, refusedErr := repository.GetEvent(ctx, stale.Record.Event.ID); refusedErr != nil ||
		refused.Event.AttachedToSeries() {
		violations = append(violations, fmt.Errorf("refused Event = (%+v, %v)", refused.Event, refusedErr))
	}
	return violations
}

// checkSeriesAssignmentFinality proves the write-once assignment: once an Event
// is an edition, no later command may convert it again, move it to another
// Series or re-address it, and every refusal leaves the store untouched.
func checkSeriesAssignmentFinality(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	source, err := fixture.seedScoredEvent(ctx, repository, "create-final", "final-games",
		eventIdentities{EventID: "evt-final", TournamentID: "trn-final", CompetitionID: "cmp-final",
			TournamentSlug: "main", PayloadSeed: "v1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("finality fixture: %w", err)}
	}
	edition := seriesEdition{CommandID: "convert-final", PayloadSeed: "v2", SeriesSpaceID: "srs-final",
		SeriesSlug: "final-cup", SeriesName: "Final Cup", Segments: []string{"2026"}}
	creation, err := fixture.creationFromEvent(edition, source)
	if err != nil {
		return []error{fmt.Errorf("finality creation: %w", err)}
	}
	committed, attached, _, _, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil {
		return []error{fmt.Errorf("finality seed: %w", err)}
	}
	var violations []error
	converted := source
	converted.Record = attached
	// A second Series from an Event that already has one is refused, and so is
	// the same Series under a new address.
	for name, next := range map[string]seriesEdition{
		"a second Series from the same Event": {CommandID: "convert-again", PayloadSeed: "v3",
			SeriesSpaceID: "srs-again", SeriesSlug: "again-cup", SeriesName: "Again Cup", Segments: []string{"2027"}},
		"the same Series under a new route": {CommandID: "reroute", PayloadSeed: "v4",
			SeriesSpaceID: edition.SeriesSpaceID, SeriesSlug: edition.SeriesSlug, SeriesName: edition.SeriesName,
			Segments: []string{"2028"}},
	} {
		repeat, buildErr := fixture.creationFromEvent(next, converted)
		if buildErr != nil {
			return append(violations, fmt.Errorf("%s fixture: %w", name, buildErr))
		}
		if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, repeat); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
			violations = append(violations, fmt.Errorf("%s = %v, want ErrSeriesAssignmentFinal", name, err))
		}
	}
	// A cross-Series move is the same refusal: the Event already carries its
	// one assignment, so the target Series never gets to accept it.
	other, err := fixture.seedScoredEvent(ctx, repository, "create-other", "other-games",
		eventIdentities{EventID: "evt-other", TournamentID: "trn-other", CompetitionID: "cmp-other",
			TournamentSlug: "main", PayloadSeed: "v5"}, "grace")
	if err != nil {
		return append(violations, fmt.Errorf("other fixture: %w", err))
	}
	otherEdition := seriesEdition{CommandID: "convert-other", PayloadSeed: "v6", SeriesSpaceID: "srs-other",
		SeriesSlug: "other-cup", SeriesName: "Other Cup", Segments: []string{"2026"}}
	otherCreation, err := fixture.creationFromEvent(otherEdition, other)
	if err != nil {
		return append(violations, fmt.Errorf("other creation: %w", err))
	}
	otherSeries, _, _, _, err := repository.CreateSeriesFromEvent(ctx, otherCreation)
	if err != nil {
		return append(violations, fmt.Errorf("other conversion: %w", err))
	}
	move := otherEdition
	move.CommandID, move.PayloadSeed, move.Segments = "move-final", "v7", []string{"2029"}
	moveAddition, err := fixture.additionToSeries(move, otherSeries.Series, converted)
	if err != nil {
		return append(violations, fmt.Errorf("move addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, moveAddition); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
		violations = append(violations, fmt.Errorf("cross-Series move = %v, want ErrSeriesAssignmentFinal", err))
	}
	// Nothing moved. The refusals are audited rejections, not partial writes.
	after, err := repository.GetEventSeries(ctx, edition.SeriesSpaceID)
	if err != nil || !competios.EventSeriesEqual(committed.Series, after.Series) {
		violations = append(violations, fmt.Errorf("Series after refusals = (%+v, %v)", after.Series, err))
	}
	editions, err := repository.ListEventSeriesEditions(ctx, otherEdition.SeriesSpaceID)
	if err != nil || len(editions) != 1 {
		violations = append(violations, fmt.Errorf("target Series editions after a refused move = (%d, %v)", len(editions), err))
	}
	current, err := repository.GetEvent(ctx, source.Record.Event.ID)
	if err != nil || current.Event.Version != attached.Event.Version ||
		current.Event.CanonicalPath() != "/events/final-cup/2026" {
		violations = append(violations, fmt.Errorf("Event after refusals = (%+v, %v)", current.Event, err))
	}
	return violations
}

// checkSeriesRouteUniqueness proves the route registry: one Series may not hold
// two editions at one address or two editions in one season, one Series Space
// is created once, and a slug is claimed once — while two different Series may
// each hold their own season of the same name.
func checkSeriesRouteUniqueness(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	first, err := fixture.seedScoredEvent(ctx, repository, "create-route", "route-games",
		eventIdentities{EventID: "evt-route", TournamentID: "trn-route", CompetitionID: "cmp-route",
			TournamentSlug: "main", PayloadSeed: "w1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("route fixture: %w", err)}
	}
	season := &competios.EventSeason{Key: "2026", Label: "2026", PathSegments: []string{"2026"}}
	edition := seriesEdition{CommandID: "convert-route", PayloadSeed: "w2", SeriesSpaceID: "srs-route",
		SeriesSlug: "route-cup", SeriesName: "Route Cup", Season: season}
	creation, err := fixture.creationFromEvent(edition, first)
	if err != nil {
		return []error{fmt.Errorf("route creation: %w", err)}
	}
	committed, _, _, _, err := repository.CreateSeriesFromEvent(ctx, creation)
	if err != nil {
		return []error{fmt.Errorf("route seed: %w", err)}
	}
	rival, err := fixture.seedScoredEvent(ctx, repository, "create-collision", "collision-games",
		eventIdentities{EventID: "evt-collision", TournamentID: "trn-collision", CompetitionID: "cmp-collision",
			TournamentSlug: "main", PayloadSeed: "w3"}, "grace")
	if err != nil {
		return []error{fmt.Errorf("collision fixture: %w", err)}
	}
	var violations []error
	// One Series may not hold a second edition in a season it already has,
	// even when that edition would answer a different address.
	duplicateSeason := edition
	duplicateSeason.CommandID, duplicateSeason.PayloadSeed = "add-duplicate-season", "w4"
	duplicateSeason.Season = &competios.EventSeason{Key: "2026", Label: "2026 Autumn",
		PathSegments: []string{"2026", "autumn"}}
	duplicateSeasonAddition, err := fixture.additionToSeries(duplicateSeason, committed.Series, rival)
	if err != nil {
		return append(violations, fmt.Errorf("duplicate season addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, duplicateSeasonAddition); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		violations = append(violations, fmt.Errorf("a second edition in one season = %v", err))
	}
	// Nor two editions at one address.
	duplicateRoute := edition
	duplicateRoute.CommandID, duplicateRoute.PayloadSeed = "add-duplicate-route", "w5"
	duplicateRoute.Season, duplicateRoute.Segments = nil, []string{"2026"}
	duplicateRouteAddition, err := fixture.additionToSeries(duplicateRoute, committed.Series, rival)
	if err != nil {
		return append(violations, fmt.Errorf("duplicate route addition: %w", err))
	}
	if _, _, _, _, err = repository.AttachEventToSeries(ctx, duplicateRouteAddition); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		violations = append(violations, fmt.Errorf("a second edition at one address = %v", err))
	}
	// A second Series may not take a slug another Series already owns.
	duplicateSlug := seriesEdition{CommandID: "convert-duplicate-slug", PayloadSeed: "w6",
		SeriesSpaceID: "srs-duplicate", SeriesSlug: edition.SeriesSlug, SeriesName: "Duplicate Cup",
		Segments: []string{"2025"}}
	duplicateSlugCreation, err := fixture.creationFromEvent(duplicateSlug, rival)
	if err != nil {
		return append(violations, fmt.Errorf("duplicate slug creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, duplicateSlugCreation); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		violations = append(violations, fmt.Errorf("duplicate Series slug = %v", err))
	}
	// A Series Space is created once: a second creation naming it is a
	// conflict, never an update of the Series already keyed by it.
	duplicateSpace := seriesEdition{CommandID: "convert-duplicate-space", PayloadSeed: "w7",
		SeriesSpaceID: edition.SeriesSpaceID, SeriesSlug: "duplicate-space-cup", SeriesName: "Duplicate Space Cup",
		Segments: []string{"2025"}}
	duplicateSpaceCreation, err := fixture.creationFromEvent(duplicateSpace, rival)
	if err != nil {
		return append(violations, fmt.Errorf("duplicate Space creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, duplicateSpaceCreation); !errors.Is(err, competios.ErrSeriesAlreadyExists) {
		violations = append(violations, fmt.Errorf("a second Series keyed by one Space = %v", err))
	}
	// Two Series may each hold their own 2026: the season key is scoped to its
	// Series, and the addresses differ by the Series slug.
	neighbour := seriesEdition{CommandID: "convert-neighbour", PayloadSeed: "w8", SeriesSpaceID: "srs-neighbour",
		SeriesSlug: "neighbour-cup", SeriesName: "Neighbour Cup", Season: season}
	neighbourCreation, err := fixture.creationFromEvent(neighbour, rival)
	if err != nil {
		return append(violations, fmt.Errorf("neighbour creation: %w", err))
	}
	neighbourSeries, neighbourEvent, _, created, err := repository.CreateSeriesFromEvent(ctx, neighbourCreation)
	if err != nil || !created || neighbourEvent.Event.CanonicalPath() != "/events/neighbour-cup/2026" {
		violations = append(violations, fmt.Errorf("one season name in two Series = (created=%v, %+v, %v)",
			created, neighbourEvent.Event, err))
	}
	// The refused attachments left the first Series with its one edition.
	editions, err := repository.ListEventSeriesEditions(ctx, edition.SeriesSpaceID)
	if err != nil || len(editions) != 1 {
		violations = append(violations, fmt.Errorf("editions after refused collisions = (%d, %v)", len(editions), err))
	}
	if neighbourSeries.Series != nil && neighbourSeries.Series.SeriesSpaceID == committed.Series.SeriesSpaceID {
		violations = append(violations, errors.New("two Series answered to one Space"))
	}
	return violations
}

// checkSeriesSharedSlugNamespace proves Events and Series claim one namespace.
// They address different resources, but a reader of /events/spring-open beside
// /events/spring-open/2026 cannot tell which resource owns which, so a Series
// may not take a slug an Event holds, and neither lookup answers the other's.
func checkSeriesSharedSlugNamespace(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newSeriesFixture()
	occupant, err := fixture.seedScoredEvent(ctx, repository, "create-occupant", "spring-open",
		eventIdentities{EventID: "evt-occupant", TournamentID: "trn-occupant", CompetitionID: "cmp-occupant",
			TournamentSlug: "main", PayloadSeed: "x1"}, "ada")
	if err != nil {
		return []error{fmt.Errorf("namespace fixture: %w", err)}
	}
	convert, err := fixture.seedScoredEvent(ctx, repository, "create-convert", "convert-games",
		eventIdentities{EventID: "evt-convert", TournamentID: "trn-convert", CompetitionID: "cmp-convert",
			TournamentSlug: "main", PayloadSeed: "x2"}, "grace")
	if err != nil {
		return []error{fmt.Errorf("namespace conversion fixture: %w", err)}
	}
	var violations []error
	shadow := seriesEdition{CommandID: "convert-shadow", PayloadSeed: "x3", SeriesSpaceID: "srs-shadow",
		SeriesSlug: occupant.Record.Event.Slug, SeriesName: "Shadow Cup", Segments: []string{"2026"}}
	shadowCreation, err := fixture.creationFromEvent(shadow, convert)
	if err != nil {
		return append(violations, fmt.Errorf("shadow creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, shadowCreation); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		violations = append(violations, fmt.Errorf("a Series slug shadowing an Event slug = %v", err))
	}
	edition := seriesEdition{CommandID: "convert-namespace", PayloadSeed: "x4", SeriesSpaceID: "srs-namespace",
		SeriesSlug: "namespace-cup", SeriesName: "Namespace Cup", Segments: []string{"2026"}}
	creation, err := fixture.creationFromEvent(edition, convert)
	if err != nil {
		return append(violations, fmt.Errorf("namespace creation: %w", err))
	}
	if _, _, _, _, err = repository.CreateSeriesFromEvent(ctx, creation); err != nil {
		return append(violations, fmt.Errorf("namespace conversion: %w", err))
	}
	// One claimed slug answers exactly one kind of lookup.
	if _, err = repository.GetEventBySlug(ctx, edition.SeriesSlug); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("Event lookup of a Series slug = %v", err))
	}
	if _, err = repository.GetEventSeriesBySlug(ctx, occupant.Record.Event.Slug); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("Series lookup of an Event slug = %v", err))
	}
	// The Event that lost the shadow attempt is still an unattached one-off.
	if _, err = repository.GetEventSeries(ctx, shadow.SeriesSpaceID); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("refused shadow Series left a record = %v", err))
	}
	return violations
}

// checkSeriesLookupMisses proves an absent Series, attachment or edition path
// answers with the domain's own not-found error rather than a zero value a
// caller might trust.
func checkSeriesLookupMisses(repository EventSeriesRepositoryHarness) []error {
	ctx := context.Background()
	var violations []error
	if _, err := repository.GetEventSeries(ctx, "srs-absent"); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("absent Series = %v", err))
	}
	if _, err := repository.GetEventSeriesBySlug(ctx, "absent-cup"); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("absent Series slug = %v", err))
	}
	if _, err := repository.GetEventSeriesAttachment(ctx, "evt-absent"); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("absent attachment = %v", err))
	}
	if _, err := repository.GetEventSeriesEditionByPath(ctx, "/events/absent-cup/2026"); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("absent edition path = %v", err))
	}
	if _, err := repository.ListEventSeriesEditions(ctx, "srs-absent"); !errors.Is(err, competios.ErrSeriesNotFound) {
		violations = append(violations, fmt.Errorf("editions of an absent Series = %v", err))
	}
	return violations
}
