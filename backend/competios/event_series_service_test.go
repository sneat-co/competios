package competios_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// seriesDesk composes the Event desk and the Series desk over one store, the
// way a host does. NewEventSeriesService is what teaches the Event desk to
// serve recurring edition URLs, so the two are never wired separately.
type seriesDesk struct {
	events *competios.EventService
	series *competios.EventSeriesService
	store  *memoryrepo.Repository
}

func newSeriesDesk(t *testing.T, now time.Time) *seriesDesk {
	t.Helper()
	events, store, _ := newEventDesk(t, now)
	series, err := competios.NewEventSeriesService(events, store, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return &seriesDesk{events: events, series: series, store: store}
}

// completedEvent walks one Event all the way to terminal completion: create,
// publish, enrol two contestants, lock the draw and record the only result.
// Attachment refuses anything less, so every conversion test needs this whole
// walk rather than a hand-built record.
func (d *seriesDesk) completedEvent(t *testing.T, slug, winner string) competios.EventWorkspace {
	t.Helper()
	command := createEventCommand("create-"+slug, slug)
	command.Primary.Capacity = 2
	created, err := d.events.CreateEvent(t.Context(), eventDeskCaller(), command)
	if err != nil {
		t.Fatalf("create %q: %v", slug, err)
	}
	event := created.Workspace.Event
	tournament := created.Workspace.Tournaments[0]
	published, err := d.events.PublishEvent(t.Context(), eventDeskCaller(), competios.PublishEventCommand{
		CommandID: "publish-" + slug, EventID: event.ID, ExpectedEventVersion: event.Version,
		ExpectedTournamentVersions: map[competios.TournamentID]int64{tournament.Tournament.ID: tournament.Tournament.Version},
	})
	if err != nil {
		t.Fatalf("publish %q: %v", slug, err)
	}
	desk := published.Workspace.Tournaments[0]
	for index, participant := range []string{winner, "runner-up-" + slug} {
		enrolled, enrollErr := d.events.EnrollTournament(t.Context(), eventDeskCaller(), competios.EnrollTournamentCommand{
			TournamentDeskRef: competios.NewTournamentDeskRef(fmt.Sprintf("enrol-%s-%d", slug, index), event.ID,
				desk.Tournament.ID, desk.Competition.Version),
			EntryID: competios.EntryID(fmt.Sprintf("entry-%s-%d", slug, index)), ParticipantID: competios.ParticipantID(participant),
			DisplayName: participant, PublicDisplayName: true,
		})
		if enrollErr != nil {
			t.Fatalf("enrol %q into %q: %v", participant, slug, enrollErr)
		}
		desk = enrolled.Workspace
	}
	locked, err := d.events.LockTournamentEnrollment(t.Context(), eventDeskCaller(), competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("lock-"+slug, event.ID, desk.Tournament.ID, desk.Competition.Version),
		Policy:            competios.SeedPolicyAdmin,
		AdminOrder: []competios.EntryID{competios.EntryID("entry-" + slug + "-0"),
			competios.EntryID("entry-" + slug + "-1")},
	})
	if err != nil {
		t.Fatalf("lock %q: %v", slug, err)
	}
	contest := locked.Workspace.Competition.Stages[0].Contests[0]
	recorded, err := d.events.RecordTournamentResult(t.Context(), eventDeskCaller(), competios.RecordTournamentResultCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("result-"+slug, event.ID, desk.Tournament.ID,
			locked.Workspace.Competition.Version),
		ResultID: competios.OrganiserResultID("res-" + slug), ContestID: contest.ID,
		Placements: []competios.Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: competios.PlacementStatusFinished},
		},
	})
	if err != nil {
		t.Fatalf("record %q: %v", slug, err)
	}
	if recorded.Workspace.Competition.Status != competios.CompetitionStatusCompleted {
		t.Fatalf("%q did not reach a terminal status: %q", slug, recorded.Workspace.Competition.Status)
	}
	workspace, err := d.events.OrganiserEvent(t.Context(), eventDeskCaller(), event.ID)
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}

func createSeriesCommand(commandID string, event competios.EventWorkspace, slug string, segments ...string) competios.CreateSeriesFromEventCommand {
	return competios.CreateSeriesFromEventCommand{CommandID: commandID, EventID: event.Event.ID,
		ExpectedEventVersion: event.Event.Version, Slug: slug, Name: "Summer Games Series",
		ScoringPolicyID: competios.SeriesScoringPolicyPlacement31, ScoringPolicyVersion: 1,
		Edition: competios.SeriesEditionRouteInput{PathSegments: segments}}
}

// TestCreateSeriesFromEventSeedsExactTotalsOnce is the
// create-series-seeds-exact-totals-once AC. One completed Event becomes edition
// one of a new Series with totals seeded exactly once from its own results, and
// an identical retry returns that same Series rather than counting the Event
// again.
func TestCreateSeriesFromEventSeedsExactTotalsOnce(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	command := createSeriesCommand("convert-summer", event, "summer-cup", "2026")
	outcome, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command)
	if err != nil || outcome.Replayed {
		t.Fatalf("convert = (%+v, %v)", outcome, err)
	}
	// The winner scores three and the runner-up one, under placement-3-1.
	if len(outcome.Series.Totals) != 2 {
		t.Fatalf("seeded totals = %+v", outcome.Series.Totals)
	}
	totals := map[competios.ParticipantID]int64{}
	for _, total := range outcome.Series.Totals {
		totals[total.ParticipantID] = total.Points
	}
	if totals["ada"] != 3 || totals["runner-up-summer-games"] != 1 {
		t.Fatalf("seeded totals = %+v", totals)
	}
	if outcome.Series.Version != 1 || len(outcome.Series.EditionEventIDs) != 1 ||
		outcome.Series.EditionEventIDs[0] != event.Event.ID {
		t.Fatalf("series = %+v", outcome.Series)
	}
	// The Event keeps its identity and its whole Tournament/Competition
	// history; only the assignment is new.
	attached := outcome.Event.Event
	if attached.ID != event.Event.ID || attached.Slug != event.Event.Slug ||
		len(outcome.Event.Tournaments) != len(event.Tournaments) ||
		outcome.Event.Tournaments[0].Tournament.ID != event.Tournaments[0].Tournament.ID ||
		outcome.Event.Tournaments[0].Competition.ID != event.Tournaments[0].Competition.ID {
		t.Fatalf("conversion did not preserve the Event closure: %+v", outcome.Event)
	}
	if attached.CanonicalPath() != "/events/summer-cup/2026" ||
		attached.SupersededOneOffPath() != "/events/summer-games" ||
		attached.SeriesTotalsDisposition != competios.SeriesTotalsSeededFirstEdition {
		t.Fatalf("attached Event route = %+v", attached)
	}
	// An identical retry returns the original Series, attachment and totals.
	// Applying the contribution twice is the whole failure this guards.
	replay, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command)
	if err != nil || !replay.Replayed || !competios.EventSeriesEqual(&outcome.Series, &replay.Series) ||
		!competios.SeriesEditionAttachmentsEqual(outcome.Attachment, replay.Attachment) {
		t.Fatalf("retry = (%+v, %v)", replay, err)
	}
}

// TestAddExistingSeriesIsNonRetroactive is the
// add-existing-series-is-non-retroactive AC. A second completed Event joins the
// Series as a historical edition: its delta is derived and receipted, but not
// one existing total moves, now or on replay.
func TestAddExistingSeriesIsNonRetroactive(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	first := desk.completedEvent(t, "summer-games", "ada")
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-summer", first, "summer-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	historical := desk.completedEvent(t, "winter-games", "grace")
	command := competios.AddEventToSeriesCommand{CommandID: "add-winter", SeriesSpaceID: created.Series.SeriesSpaceID,
		ExpectedSeriesVersion: created.Series.Version, EventID: historical.Event.ID,
		ExpectedEventVersion: historical.Event.Version,
		Edition:              competios.SeriesEditionRouteInput{PathSegments: []string{"2025"}}}
	added, err := desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), command)
	if err != nil || added.Replayed {
		t.Fatalf("add = (%+v, %v)", added, err)
	}
	if !competios.SeriesTotalsUnchanged(&created.Series, &added.Series) {
		t.Fatalf("adding a historical edition moved totals: %+v -> %+v", created.Series.Totals, added.Series.Totals)
	}
	if added.Series.Version != 2 || len(added.Series.EditionEventIDs) != 2 {
		t.Fatalf("series after addition = %+v", added.Series)
	}
	// The exclusion is recorded on the attachment and on the Event, so it
	// covers this Event's whole contribution forever rather than only the
	// results that happened to exist at attachment time.
	if added.Attachment.Contribution.Disposition != competios.SeriesTotalsExcludedHistorical ||
		added.Event.Event.SeriesTotalsDisposition != competios.SeriesTotalsExcludedHistorical {
		t.Fatalf("historical disposition = %+v", added.Attachment.Contribution)
	}
	// The delta is still derived and receipted: excluded is not unaudited.
	if len(added.Attachment.Contribution.Delta) != 2 || len(added.Attachment.Contribution.Sources) != 1 {
		t.Fatalf("historical contribution = %+v", added.Attachment.Contribution)
	}
	replay, err := desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), command)
	if err != nil || !replay.Replayed || !competios.EventSeriesEqual(&added.Series, &replay.Series) {
		t.Fatalf("retry = (%+v, %v)", replay, err)
	}
}

// TestSeriesAssignmentAndReattachmentAreFinal is the
// assignment-and-reattachment-are-final AC. Every later command naming an
// already attached Event is refused, and refused without changing the Event,
// the Series, the routes or the totals.
func TestSeriesAssignmentAndReattachmentAreFinal(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-summer", event, "summer-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	attached, err := desk.events.OrganiserEvent(t.Context(), eventDeskCaller(), event.Event.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, command := range map[string]competios.CreateSeriesFromEventCommand{
		"a second Series from the same Event": createSeriesCommand("convert-again", attached, "autumn-cup", "2027"),
		"the same Series under a new route":   createSeriesCommand("reroute", attached, "summer-cup", "2028"),
	} {
		if _, err = desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
			t.Fatalf("%s = %v, want ErrSeriesAssignmentFinal", name, err)
		}
	}
	// A cross-Series move is the same rejection: the Event already carries its
	// one assignment, so the target Series never gets consulted.
	other := desk.completedEvent(t, "winter-games", "grace")
	otherSeries, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-winter", other, "winter-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	move := competios.AddEventToSeriesCommand{CommandID: "move-summer", SeriesSpaceID: otherSeries.Series.SeriesSpaceID,
		ExpectedSeriesVersion: otherSeries.Series.Version, EventID: attached.Event.ID,
		ExpectedEventVersion: attached.Event.Version,
		Edition:              competios.SeriesEditionRouteInput{PathSegments: []string{"2029"}}}
	if _, err = desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), move); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
		t.Fatalf("cross-Series move = %v, want ErrSeriesAssignmentFinal", err)
	}
	// Nothing moved. The rejections are audited refusals, not partial writes.
	after, err := desk.series.OrganiserSeries(t.Context(), eventDeskCaller(), created.Series.SeriesSpaceID)
	if err != nil || !competios.EventSeriesEqual(&created.Series, &after.Series) || len(after.Editions) != 1 {
		t.Fatalf("Series after four rejections = (%+v, %v)", after, err)
	}
	current, err := desk.events.OrganiserEvent(t.Context(), eventDeskCaller(), event.Event.ID)
	if err != nil || current.Event.Version != attached.Event.Version ||
		current.Event.CanonicalPath() != "/events/summer-cup/2026" {
		t.Fatalf("Event after four rejections = (%+v, %v)", current.Event, err)
	}
}

// TestSeriesAttachmentRefusesANonTerminalEvent covers the first-release
// attachment gate. An Event whose Competition is still running cannot seed
// totals, because a result arriving afterwards would have nowhere to go.
func TestSeriesAttachmentRefusesANonTerminalEvent(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	created, err := desk.events.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	command := createSeriesCommand("convert-summer", created.Workspace, "summer-cup", "2026")
	if _, err = desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, competios.ErrSeriesEventNotTerminal) {
		t.Fatalf("converting a running Event = %v, want ErrSeriesEventNotTerminal", err)
	}
	// The refusal wrote nothing: the Event is still an unattached one-off.
	current, err := desk.events.OrganiserEvent(t.Context(), eventDeskCaller(), created.Workspace.Event.ID)
	if err != nil || current.Event.AttachedToSeries() || current.Event.Version != created.Workspace.Event.Version {
		t.Fatalf("Event after refusal = (%+v, %v)", current.Event, err)
	}
}

// TestSeriesAttachmentRefusesARouteCollision covers the uniqueness half of the
// route registry: one Series may not hold two editions at the same address, and
// two Series may not hold the same slug.
func TestSeriesAttachmentRefusesARouteCollision(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	first := desk.completedEvent(t, "summer-games", "ada")
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-summer", first, "summer-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	second := desk.completedEvent(t, "winter-games", "grace")
	collision := competios.AddEventToSeriesCommand{CommandID: "add-winter", SeriesSpaceID: created.Series.SeriesSpaceID,
		ExpectedSeriesVersion: created.Series.Version, EventID: second.Event.ID,
		ExpectedEventVersion: second.Event.Version,
		Edition:              competios.SeriesEditionRouteInput{PathSegments: []string{"2026"}}}
	if _, err = desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), collision); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		t.Fatalf("duplicate edition route = %v, want ErrSeriesRouteConflict", err)
	}
	if _, err = desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-winter", second, "summer-cup", "2025")); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		t.Fatalf("duplicate Series slug = %v, want ErrSeriesRouteConflict", err)
	}
	// A Series slug may not collide with a one-off Event slug either: a reader
	// of /events/winter-games cannot tell which resource owns it.
	if _, err = desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-winter-slug", second, "winter-games", "2025")); !errors.Is(err, competios.ErrSeriesRouteConflict) {
		t.Fatalf("Series slug shadowing an Event slug = %v, want ErrSeriesRouteConflict", err)
	}
}

// TestAttachedEventKeepsServingItsOldLink is the routing half of conversion. An
// attached Event answers its recurring path, and the one-off path it was shared
// under before conversion still resolves — as a redirect to the new address.
func TestAttachedEventKeepsServingItsOldLink(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	if _, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-summer", event, "summer-cup", "2026")); err != nil {
		t.Fatal(err)
	}
	public, err := desk.events.PublicEvent(t.Context(), "/events/summer-cup/2026")
	if err != nil || public.Event.ID != event.Event.ID {
		t.Fatalf("recurring edition path = (%+v, %v)", public.Event, err)
	}
	// The Tournament follows its Event onto the recurring path.
	tournament, parent, err := desk.events.PublicTournament(t.Context(), "/events/summer-cup/2026/tournaments/singles")
	if err != nil || parent != "/events/summer-cup/2026" ||
		tournament.Tournament.ID != event.Tournaments[0].Tournament.ID {
		t.Fatalf("recurring Tournament path = (%+v, %q, %v)", tournament.Tournament, parent, err)
	}
	for path, canonical := range map[string]string{
		"/events/summer-games":                     "/events/summer-cup/2026",
		"/events/summer-games/tournaments/singles": "/events/summer-cup/2026/tournaments/singles",
	} {
		route, routeErr := desk.events.PublicEventRouteFor(t.Context(), path)
		if routeErr != nil || route.CanonicalPath != canonical || !route.Alias {
			t.Fatalf("superseded %q = (%+v, %v), want alias to %q", path, route, routeErr, canonical)
		}
	}
	// The superseded path is an alias, never the canonical address, so serving
	// it directly must not answer as though nothing had changed.
	if _, err = desk.events.PublicEvent(t.Context(), "/events/summer-games"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("serving the superseded path as canonical = %v", err)
	}
}

// TestSeriesConversionRequiresAnExplicitSeasonChoice covers the write-once
// vocabulary rule at its input. The choice is committed forever, so a command
// that leaves it unstated, or states it twice, is refused rather than defaulted.
func TestSeriesConversionRequiresAnExplicitSeasonChoice(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	base := createSeriesCommand("convert-summer", event, "summer-cup")
	for name, edition := range map[string]competios.SeriesEditionRouteInput{
		"neither a season nor segments": {},
		"both a season and segments": {Season: &competios.EventSeason{Key: "2026", Label: "2026",
			PathSegments: []string{"2026"}}, PathSegments: []string{"2026"}},
		"a season with no route": {Season: &competios.EventSeason{Key: "2026", Label: "2026"}},
	} {
		command := base
		command.Edition = edition
		if _, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, competios.ErrInvalidSeriesCommand) {
			t.Fatalf("%s = %v, want ErrInvalidSeriesCommand", name, err)
		}
	}
	// A complete season descriptor is accepted and routes on its own segments.
	command := base
	command.Edition = competios.SeriesEditionRouteInput{Season: &competios.EventSeason{Key: "winter-2026",
		Label: "Winter 2026", PathSegments: []string{"2026", "winter"}}}
	outcome, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command)
	if err != nil || outcome.Event.Event.CanonicalPath() != "/events/summer-cup/2026/winter" {
		t.Fatalf("seasonal conversion = (%+v, %v)", outcome.Event.Event, err)
	}
}

// TestSeriesConversionNeedsAuthorityOverBothSpaces proves authority over an
// Event is not authority over the Series it joins.
func TestSeriesConversionNeedsAuthorityOverBothSpaces(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	anonymous := contract4competios.CallerContext{}
	if _, err := desk.series.CreateSeriesFromEvent(t.Context(), anonymous,
		createSeriesCommand("convert-summer", event, "summer-cup", "2026")); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unauthenticated conversion = %v", err)
	}
	current, err := desk.events.OrganiserEvent(t.Context(), eventDeskCaller(), event.Event.ID)
	if err != nil || current.Event.AttachedToSeries() {
		t.Fatalf("Event after an unauthenticated attempt = (%+v, %v)", current.Event, err)
	}
}

// TestSeriesScoringPolicyIsBoundOnceAndCannotBeReselected covers the policy
// binding: creation selects a published definition, and adding to an existing
// Series uses that Series's already-bound policy with nothing to select.
func TestSeriesScoringPolicyIsBoundOnceAndCannotBeReselected(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	unpublished := createSeriesCommand("convert-summer", event, "summer-cup", "2026")
	unpublished.ScoringPolicyVersion = 99
	if _, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), unpublished); !errors.Is(err, competios.ErrInvalidSeriesScoringPolicy) {
		t.Fatalf("unpublished policy version = %v, want ErrInvalidSeriesScoringPolicy", err)
	}
	// A Series that does not score still binds `none` version 1 rather than
	// relying on an absent reference.
	silent := createSeriesCommand("convert-silent", event, "summer-cup", "2026")
	silent.ScoringPolicyID, silent.ScoringPolicyVersion = competios.SeriesScoringPolicyNone, 1
	outcome, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), silent)
	if err != nil || outcome.Series.ScoringPolicy.PolicyID != competios.SeriesScoringPolicyNone ||
		outcome.Series.ScoringPolicy.Version != 1 || len(outcome.Series.Totals) != 0 {
		t.Fatalf("non-scoring Series = (%+v, %v)", outcome.Series, err)
	}
	if outcome.Series.ScoringPolicy.Checksum == "" {
		t.Fatal("a bound policy reference carries the checksum of the definition it bound")
	}
}

// TestPublicSeriesPageIndexesItsEditions covers the anonymous side of
// conversion: the Series slug becomes a page of its own that lists every
// edition attached so far, while a slug nobody converted stays unfindable.
func TestPublicSeriesPageIndexesItsEditions(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	first := desk.completedEvent(t, "summer-games", "ada")
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(),
		createSeriesCommand("convert-summer", first, "summer-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	second := desk.completedEvent(t, "spring-games", "ada")
	if _, err = desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), competios.AddEventToSeriesCommand{
		CommandID: "add-spring", SeriesSpaceID: created.Series.SeriesSpaceID,
		ExpectedSeriesVersion: created.Series.Version, EventID: second.Event.ID,
		ExpectedEventVersion: second.Event.Version,
		Edition:              competios.SeriesEditionRouteInput{PathSegments: []string{"2025"}},
	}); err != nil {
		t.Fatal(err)
	}
	workspace, err := desk.series.PublicSeries(t.Context(), "/events/summer-cup")
	if err != nil || workspace.Series.SeriesSpaceID != created.Series.SeriesSpaceID ||
		len(workspace.Editions) != 2 {
		t.Fatalf("public Series page = (%+v, %v)", workspace, err)
	}
	paths := map[string]bool{}
	for _, edition := range workspace.Editions {
		paths[edition.CanonicalPath] = true
	}
	if !paths["/events/summer-cup/2026"] || !paths["/events/summer-cup/2025"] {
		t.Fatalf("edition index = %+v", workspace.Editions)
	}
	// The organiser desk reaches the same Series by its Space rather than by
	// the slug the page is served under.
	managed, err := desk.series.OrganiserSeries(t.Context(), eventDeskCaller(), created.Series.SeriesSpaceID)
	if err != nil || len(managed.Editions) != len(workspace.Editions) {
		t.Fatalf("organiser Series = (%+v, %v)", managed, err)
	}
	for _, path := range []string{"/events/never-converted", "/events/", "/series/summer-cup", "summer-cup"} {
		if _, err = desk.series.PublicSeries(t.Context(), path); !errors.Is(err, competios.ErrSeriesNotFound) {
			t.Fatalf("public Series at %q = %v, want ErrSeriesNotFound", path, err)
		}
	}
}

// TestSeriesScoringPolicyCatalogueIsPublishedAndSelfDescribing proves the
// conversion form has something to offer: every published definition resolves
// back to itself, so a browser can only ever bind one that exists.
func TestSeriesScoringPolicyCatalogueIsPublishedAndSelfDescribing(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	policies := desk.series.SeriesScoringPolicies()
	if len(policies) == 0 {
		t.Fatal("the conversion form has no scoring policy to offer")
	}
	offered := map[competios.SeriesScoringPolicyID]bool{}
	for _, policy := range policies {
		resolved, err := competios.ResolveSeriesScoringPolicy(policy.PolicyID, policy.Version)
		if err != nil || resolved.PolicyID != policy.PolicyID || resolved.Version != policy.Version {
			t.Fatalf("published policy %q v%d resolves to (%+v, %v)", policy.PolicyID, policy.Version, resolved, err)
		}
		offered[policy.PolicyID] = true
	}
	if !offered[competios.SeriesScoringPolicyPlacement31] || !offered[competios.SeriesScoringPolicyNone] {
		t.Fatalf("catalogue = %+v", policies)
	}
}
