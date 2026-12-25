package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func (p *eventPorts) seriesDesk(t *testing.T, repository *memoryrepo.Repository, series competios.EventSeriesRepository, spaces competios.SeriesSpaceAllocator) *seriesDesk {
	t.Helper()
	desk := &seriesDesk{events: p.service(t, repository), store: repository}
	var err error
	if desk.series, err = competios.NewEventSeriesService(desk.events, series, spaces, p.now); err != nil {
		t.Fatal(err)
	}
	return desk
}

func addEditionCommand(event competios.EventWorkspace, series competios.EventSeries) competios.AddEventToSeriesCommand {
	return competios.AddEventToSeriesCommand{CommandID: "add-winter", SeriesSpaceID: series.SeriesSpaceID, ExpectedSeriesVersion: series.Version,
		EventID: event.Event.ID, ExpectedEventVersion: event.Event.Version, Edition: competios.SeriesEditionRouteInput{PathSegments: []string{"2025"}}}
}

type scriptedSpaces struct{ script *faulttest.Script }

func (s scriptedSpaces) AllocateSeriesSpace(ctx context.Context, commandID string) (competios.SeriesSpaceID, error) {
	id, err := competios.CommandDerivedSeriesSpaceAllocator{}.AllocateSeriesSpace(ctx, commandID)
	return id, s.script.Result("AllocateSeriesSpace", err)
}

// Whichever port fails, the organiser or the visitor hears of it.
func TestSeriesServiceReportsEveryPortFailure(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		ports, repository := newEventPorts()
		desk := ports.seriesDesk(t, repository, repository, nil)
		summer, winter := desk.completedEvent(t, "summer-games", "ada"), desk.completedEvent(t, "winter-games", "grace")
		ports.follow(repository, script)
		desk = ports.seriesDesk(t, repository, faultports.EventSeries{EventSeriesRepository: repository, Script: script}, scriptedSpaces{script})
		ctx, caller := t.Context(), eventDeskCaller()
		create := createSeriesCommand("convert-summer", summer, "summer-cup", "2026")
		var series competios.EventSeries
		for range 2 {
			outcome, err := desk.series.CreateSeriesFromEvent(ctx, caller, create)
			if err != nil {
				return err
			}
			series = outcome.Series
		}
		if _, err := desk.series.AddEventToSeries(ctx, caller, addEditionCommand(winter, series)); err != nil {
			return err
		}
		if _, err := desk.series.OrganiserSeries(ctx, caller, series.SeriesSpaceID); err != nil {
			return err
		}
		if _, err := desk.series.PublicSeries(ctx, "/events/summer-cup"); err != nil {
			return err
		}
		_, err := desk.events.PublicEvent(ctx, "/events/summer-cup/2026")
		return err
	})
}

func TestSeriesCommandsAreRefused(t *testing.T) {
	t.Parallel()
	if _, err := competios.NewEventSeriesService(nil, nil, nil, nil); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("a service without ports: %v", err)
	}
	ports, repository := newEventPorts()
	desk := ports.seriesDesk(t, repository, repository, nil)
	summer, winter := desk.completedEvent(t, "summer-games", "ada"), desk.completedEvent(t, "winter-games", "grace")
	open, err := desk.events.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-autumn", "autumn-games"))
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(*competios.CreateSeriesFromEventCommand)
		want   error
	}{
		"no command ID":  {func(c *competios.CreateSeriesFromEventCommand) { c.CommandID = "" }, competios.ErrInvalidSeriesCommand},
		"bad segment":    {func(c *competios.CreateSeriesFromEventCommand) { c.Edition.PathSegments[0] = "new" }, competios.ErrInvalidSeriesCommand},
		"unknown policy": {func(c *competios.CreateSeriesFromEventCommand) { c.ScoringPolicyVersion = 9 }, competios.ErrInvalidSeriesScoringPolicy},
		"stale Event":    {func(c *competios.CreateSeriesFromEventCommand) { c.ExpectedEventVersion-- }, competios.ErrEventStaleVersion},
	} {
		command := createSeriesCommand("convert-summer", summer, "summer-cup", "2026")
		test.change(&command)
		if _, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.want) {
			t.Errorf("create, %s: %v, want %v", name, err, test.want)
		}
	}
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), createSeriesCommand("convert-summer", summer, "summer-cup", "2026"))
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(*competios.AddEventToSeriesCommand)
		want   error
	}{
		"no command ID":  {func(c *competios.AddEventToSeriesCommand) { c.CommandID = "" }, competios.ErrInvalidSeriesCommand},
		"no route":       {func(c *competios.AddEventToSeriesCommand) { c.Edition.PathSegments = nil }, competios.ErrInvalidSeriesCommand},
		"unknown Event":  {func(c *competios.AddEventToSeriesCommand) { c.EventID = "evt-unknown" }, competios.ErrEventNotFound},
		"unknown Series": {func(c *competios.AddEventToSeriesCommand) { c.SeriesSpaceID = "srs-unknown" }, competios.ErrSeriesNotFound},
		"stale Event":    {func(c *competios.AddEventToSeriesCommand) { c.ExpectedEventVersion-- }, competios.ErrEventStaleVersion},
		"stale Series":   {func(c *competios.AddEventToSeriesCommand) { c.ExpectedSeriesVersion++ }, competios.ErrSeriesStaleVersion},
		"Event still open": {func(c *competios.AddEventToSeriesCommand) {
			c.EventID, c.ExpectedEventVersion = open.Workspace.Event.ID, 1
		}, competios.ErrSeriesEventNotTerminal},
	} {
		command := addEditionCommand(winter, created.Series)
		test.change(&command)
		if _, err := desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.want) {
			t.Errorf("add, %s: %v, want %v", name, err, test.want)
		}
	}
	signedOut := contract4competios.CallerContext{}
	if _, err := desk.series.AddEventToSeries(t.Context(), signedOut, addEditionCommand(winter, created.Series)); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Errorf("added by nobody: %v", err)
	}
	if _, err := desk.series.OrganiserSeries(t.Context(), signedOut, created.Series.SeriesSpaceID); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Errorf("read by nobody: %v", err)
	}
	// A clock behind that of the Event cannot attach it.
	ports.now = func() time.Time { return serviceTestNow.Add(-time.Hour) }
	late := ports.seriesDesk(t, repository, repository, nil)
	if _, err := late.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), createSeriesCommand("convert-winter", winter, "winter-cup", "2026")); !errors.Is(err, competios.ErrInvalidEventRecord) {
		t.Errorf("created before the Event: %v", err)
	}
	if _, err := late.series.AddEventToSeries(t.Context(), eventDeskCaller(), addEditionCommand(winter, created.Series)); !errors.Is(err, competios.ErrInvalidEventRecord) {
		t.Errorf("added before the Event: %v", err)
	}
	// Without a clock the service uses the time of the system.
	before := time.Now()
	ports.now = nil
	added, err := ports.seriesDesk(t, repository, repository, nil).series.AddEventToSeries(t.Context(), eventDeskCaller(), addEditionCommand(winter, created.Series))
	if err != nil || added.Series.UpdatedAt.Before(before) {
		t.Errorf("added at %v, %v", added.Series.UpdatedAt, err)
	}
}

// damagedSeries returns stored records changed.
type damagedSeries struct {
	competios.EventSeriesRepository
	series   func(*competios.EventSeriesRecord)
	editions func([]competios.SeriesEditionAttachment) []competios.SeriesEditionAttachment
}

func (d damagedSeries) GetEventSeries(ctx context.Context, id competios.SeriesSpaceID) (competios.EventSeriesRecord, error) {
	record, err := d.EventSeriesRepository.GetEventSeries(ctx, id)
	if d.series != nil {
		d.series(&record)
	}
	return record, err
}

func (d damagedSeries) ListEventSeriesEditions(ctx context.Context, id competios.SeriesSpaceID) ([]competios.SeriesEditionAttachment, error) {
	editions, err := d.EventSeriesRepository.ListEventSeriesEditions(ctx, id)
	if d.editions != nil {
		editions = d.editions(editions)
	}
	return editions, err
}

func TestDamagedSeriesAreNotServed(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	desk := ports.seriesDesk(t, repository, repository, nil)
	summer, winter := desk.completedEvent(t, "summer-games", "ada"), desk.completedEvent(t, "winter-games", "grace")
	create := createSeriesCommand("convert-summer", summer, "summer-cup", "2026")
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), create)
	if err != nil {
		t.Fatal(err)
	}
	for name, damaged := range map[string]damagedSeries{
		"renamed": {series: func(record *competios.EventSeriesRecord) { record.Series.Name = "Winter Cup" }},
		"no editions": {editions: func([]competios.SeriesEditionAttachment) []competios.SeriesEditionAttachment {
			return nil
		}},
		"edition of another Series": {editions: func(editions []competios.SeriesEditionAttachment) []competios.SeriesEditionAttachment {
			editions[0].SeriesSpaceID = "srs-other"
			return editions
		}},
	} {
		damaged.EventSeriesRepository = repository
		if _, err := ports.seriesDesk(t, repository, damaged, nil).series.OrganiserSeries(t.Context(), eventDeskCaller(), created.Series.SeriesSpaceID); !errors.Is(err, competios.ErrInvalidSeriesRecord) {
			t.Errorf("%s: %v, want %v", name, err, competios.ErrInvalidSeriesRecord)
		}
	}
	renamed := damagedSeries{EventSeriesRepository: repository, series: func(record *competios.EventSeriesRecord) { record.Series.Name = "Winter Cup" }}
	if _, err := ports.seriesDesk(t, repository, renamed, nil).series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), create); !errors.Is(err, competios.ErrInvalidSeriesRecord) {
		t.Errorf("replay of a damaged Series: %v", err)
	}
	redefined := damagedSeries{EventSeriesRepository: repository, series: func(record *competios.EventSeriesRecord) { record.Series.ScoringPolicy.Checksum = "" }}
	if _, err := ports.seriesDesk(t, repository, redefined, nil).series.AddEventToSeries(t.Context(), eventDeskCaller(), addEditionCommand(winter, created.Series)); !errors.Is(err, competios.ErrInvalidSeriesScoringPolicy) {
		t.Errorf("edition under a redefined policy: %v", err)
	}
}

// recordedCommits is a store that remembers what it was asked to commit.
type recordedCommits struct {
	*memoryrepo.Repository
	creation       competios.EventCreation
	addition       competios.TournamentAddition
	publication    competios.EventPublication
	wrapper        competios.LegacyCompetitionWrapper
	seriesCreation competios.SeriesCreationFromEvent
	seriesAddition competios.SeriesEditionAddition
}

func (r *recordedCommits) CreateEvent(ctx context.Context, creation competios.EventCreation, competition *competios.Competition, receipt competios.CompetitionCreationReceipt) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	r.creation = creation
	return r.Repository.CreateEvent(ctx, creation, competition, receipt)
}

func (r *recordedCommits) AddTournament(ctx context.Context, addition competios.TournamentAddition, competition *competios.Competition, receipt competios.CompetitionCreationReceipt) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	r.addition = addition
	return r.Repository.AddTournament(ctx, addition, competition, receipt)
}

func (r *recordedCommits) PublishEvent(ctx context.Context, publication competios.EventPublication) (competios.EventRecord, []competios.TournamentRecord, bool, error) {
	r.publication = publication
	return r.Repository.PublishEvent(ctx, publication)
}

func (r *recordedCommits) EnsureLegacyCompetitionWrapper(ctx context.Context, wrapper competios.LegacyCompetitionWrapper) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
	r.wrapper = wrapper
	return r.Repository.EnsureLegacyCompetitionWrapper(ctx, wrapper)
}

func (r *recordedCommits) CreateSeriesFromEvent(ctx context.Context, creation competios.SeriesCreationFromEvent) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	r.seriesCreation = creation
	return r.Repository.CreateSeriesFromEvent(ctx, creation)
}

func (r *recordedCommits) AttachEventToSeries(ctx context.Context, addition competios.SeriesEditionAddition) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	r.seriesAddition = addition
	return r.Repository.AttachEventToSeries(ctx, addition)
}

// copies returns a function that makes independent copies of value.
func copies[T any](t *testing.T, value T) func() *T {
	return func() *T {
		payload, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		result := new(T)
		if err = json.Unmarshal(payload, result); err != nil {
			t.Fatal(err)
		}
		return result
	}
}

func TestEventCommitsAreRefused(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	store := &recordedCommits{Repository: repository}
	migrate := legacyCup(t, ports, repository)
	ports.events = store
	service := ports.service(t, repository)
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := service.AddTournament(t.Context(), eventDeskCaller(), addDoublesCommand(created.Workspace.Event))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publishCommand(added.Workspace)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), migrate); err != nil {
		t.Fatal(err)
	}
	invalid := competios.ErrInvalidEventRecord
	competios.CheckRefusedChanges(t, copies(t, store.creation), func(value *competios.EventCreation) error {
		return competios.ValidateEventCreation(*value)
	}, invalid, map[string]func(*competios.EventCreation){
		"renamed after its receipt":    func(value *competios.EventCreation) { value.Event.Name = "Winter Games" },
		"receipt of nobody":            func(value *competios.EventCreation) { value.EventReceipt.CommandID = "" },
		"receipt of an unknown kind":   func(value *competios.EventCreation) { value.EventReceipt.Kind = "guess" },
		"Tournament renamed":           func(value *competios.EventCreation) { value.PrimaryTournament.Name = "Doubles" },
		"Tournament receipt undated":   func(value *competios.EventCreation) { value.TournamentReceipt.CommittedAt = time.Time{} },
		"receipts of another command":  func(value *competios.EventCreation) { value.TournamentReceipt.CommandID = "create-winter" },
		"Competition already advanced": func(value *competios.EventCreation) { value.TournamentReceipt.CompetitionVersion = 2 },
	})
	competios.CheckRefusedChanges(t, copies(t, store.addition), func(value *competios.TournamentAddition) error {
		return competios.ValidateTournamentAddition(*value)
	}, invalid, map[string]func(*competios.TournamentAddition){
		"skipped version": func(value *competios.TournamentAddition) { value.ExpectedEventVersion-- },
	})
	competios.CheckRefusedChanges(t, copies(t, store.publication), func(value *competios.EventPublication) error {
		return competios.ValidateEventPublication(*value)
	}, invalid, map[string]func(*competios.EventPublication){
		"Tournament left out":     func(value *competios.EventPublication) { value.Tournaments = value.Tournaments[1:] },
		"Tournament listed twice": func(value *competios.EventPublication) { value.Tournaments[1] = value.Tournaments[0] },
		"unfenced Tournament":     func(value *competios.EventPublication) { value.Tournaments[0].ExpectedVersion = 0 },
	})
	competios.CheckRefusedChanges(t, copies(t, store.wrapper), func(value *competios.LegacyCompetitionWrapper) error {
		return competios.ValidateLegacyCompetitionWrapper(*value)
	}, invalid, map[string]func(*competios.LegacyCompetitionWrapper){
		"no Competition":       func(value *competios.LegacyCompetitionWrapper) { value.Competition = nil },
		"Competition moved on": func(value *competios.LegacyCompetitionWrapper) { value.Competition.Name = "Another Cup" },
		"other visibility": func(value *competios.LegacyCompetitionWrapper) {
			value.Receipt.TargetVisibility = competios.VisibilityUnlisted
		},
		"other payload": func(value *competios.LegacyCompetitionWrapper) {
			value.Receipt.PayloadHash = value.Receipt.EventChecksum
		},
		"other checksum": func(value *competios.LegacyCompetitionWrapper) {
			value.Receipt.CompetitionChecksum = value.Receipt.EventChecksum
		},
		"other command": func(value *competios.LegacyCompetitionWrapper) { value.Receipt.CommandID = "migrate-other" },
		"undated":       func(value *competios.LegacyCompetitionWrapper) { value.Receipt.MigratedAt = time.Time{} },
		"alias of another path": func(value *competios.LegacyCompetitionWrapper) {
			value.Receipt.LegacyAliases[0].CanonicalPath = "/events/other"
		},
		"alias with a gap":      func(value *competios.LegacyCompetitionWrapper) { value.Receipt.LegacyAliases[0].Path = "/legacy//main" },
		"alias without a slash": func(value *competios.LegacyCompetitionWrapper) { value.Receipt.LegacyAliases[0].Path = "legacy/main" },
		"alias too deep": func(value *competios.LegacyCompetitionWrapper) {
			value.Receipt.LegacyAliases[0].Path = "/a/b/c/d/e/f/g/h/i"
		},
		"alias of the root": func(value *competios.LegacyCompetitionWrapper) { value.Receipt.LegacyAliases[0].Path = "/" },
	})

	// A revision may change nothing but what its command is for.
	before, extended, published := store.creation.Event, store.addition.Event, store.publication.Event
	conflict := competios.ErrEventMappingConflict
	appends := func(event *competios.Event) error {
		return competios.ValidateEventAppendsOnly(before, event, store.addition.Tournament.ID)
	}
	publishes := func(event *competios.Event) error {
		return competios.ValidateEventPublicationPreservesIdentity(extended, event)
	}
	tournament := store.publication.Tournaments[0].Tournament
	tournamentBefore := store.addition.Tournament
	if tournament.ID != tournamentBefore.ID {
		tournament = store.publication.Tournaments[1].Tournament
	}
	keepsOffer := func(value *competios.Tournament) error {
		return competios.ValidateTournamentPublicationPreservesIdentity(tournamentBefore, value)
	}
	competios.CheckRefusedChanges(t, copies(t, *extended), appends, conflict, map[string]func(*competios.Event){
		"renamed": func(event *competios.Event) { event.Name = "Winter Games" },
		"nothing appended": func(event *competios.Event) {
			event.TournamentIDs = before.TournamentIDs
		},
	})
	competios.CheckRefusedChanges(t, copies(t, *published), publishes, conflict, map[string]func(*competios.Event){
		"renamed": func(event *competios.Event) { event.Name = "Winter Games" },
	})
	competios.CheckRefusedChanges(t, copies(t, *tournament), keepsOffer, conflict, map[string]func(*competios.Tournament){
		"renamed": func(value *competios.Tournament) { value.Name = "Triples" },
	})
	competios.CheckRefusedChanges(t, copies(t, *extended), appends, invalid, map[string]func(*competios.Event){"no name": func(event *competios.Event) { event.Name = "" }})
	competios.CheckRefusedChanges(t, copies(t, *published), publishes, invalid, map[string]func(*competios.Event){"no name": func(event *competios.Event) { event.Name = "" }})
	competios.CheckRefusedChanges(t, copies(t, *tournament), keepsOffer, invalid, map[string]func(*competios.Tournament){"no name": func(value *competios.Tournament) { value.Name = "" }})
	if record, err := competios.CloneEventRecord(competios.EventRecord{}); !errors.Is(err, invalid) || record.Event != nil {
		t.Errorf("clone of an empty Event record = %+v, %v", record, err)
	}
	if record, err := competios.CloneTournamentRecord(competios.TournamentRecord{}); !errors.Is(err, invalid) || record.Tournament != nil {
		t.Errorf("clone of an empty Tournament record = %+v, %v", record, err)
	}
}

func TestSeriesCommitsAreRefused(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	store := &recordedCommits{Repository: repository}
	desk := ports.seriesDesk(t, repository, store, nil)
	summer, winter := desk.completedEvent(t, "summer-games", "ada"), desk.completedEvent(t, "winter-games", "grace")
	create := createSeriesCommand("convert-summer", summer, "summer-cup")
	create.Edition = competios.SeriesEditionRouteInput{Season: &competios.EventSeason{Key: "s-2026", Label: "Season 2026", PathSegments: []string{"2026"}}}
	created, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), create)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = desk.series.AddEventToSeries(t.Context(), eventDeskCaller(), addEditionCommand(winter, created.Series)); err != nil {
		t.Fatal(err)
	}
	reseal := func(value *competios.SeriesCreationFromEvent) {
		value.SeriesReceipt, err = competios.NewEventSeriesReceipt(value.SeriesReceipt.Kind, value.SeriesReceipt.CommandID, value.SeriesReceipt.PayloadHash, value.Series, value.SeriesReceipt.CommittedAt)
		if err != nil {
			t.Fatal(err)
		}
	}
	invalid := competios.ErrInvalidSeriesRecord
	validateCreation := func(value *competios.SeriesCreationFromEvent) error {
		return competios.ValidateSeriesCreationFromEvent(*value)
	}
	competios.CheckRefusedChanges(t, copies(t, store.seriesCreation), validateCreation, invalid, map[string]func(*competios.SeriesCreationFromEvent){
		"renamed after its receipt": func(value *competios.SeriesCreationFromEvent) { value.Series.Name = "Winter Cup" },
		"receipt of nobody":         func(value *competios.SeriesCreationFromEvent) { value.SeriesReceipt.CommandID = "" },
		"unfenced Event":            func(value *competios.SeriesCreationFromEvent) { value.ExpectedEventVersion = 0 },
		"undated attachment":        func(value *competios.SeriesCreationFromEvent) { value.Attachment.AttachedAt = time.Time{} },
		"attachment of another revision": func(value *competios.SeriesCreationFromEvent) {
			value.Attachment.EventChecksum = value.SeriesReceipt.SeriesChecksum
		},
		"attachment at another path": func(value *competios.SeriesCreationFromEvent) { value.Attachment.CanonicalPath = "/events/other" },
		"attachment to another season": func(value *competios.SeriesCreationFromEvent) {
			value.Attachment.Season.Label = "Season 2027"
		},
		"attachment without its season": func(value *competios.SeriesCreationFromEvent) { value.Attachment.Season = nil },
		"contribution of another Event": func(value *competios.SeriesCreationFromEvent) {
			value.Attachment.Contribution.EventID = winter.Event.ID
		},
		"contribution without checksum": func(value *competios.SeriesCreationFromEvent) { value.Attachment.Contribution.Checksum = "" },
		"contribution changed":          func(value *competios.SeriesCreationFromEvent) { value.Attachment.Contribution.Delta[0].Points++ },
		"contribution of no points":     func(value *competios.SeriesCreationFromEvent) { value.Attachment.Contribution.Delta[0].Points = 0 },
		"invented totals":               func(value *competios.SeriesCreationFromEvent) { value.Series.Totals[0].Points++; reseal(value) },
	})
	competios.CheckRefusedChanges(t, copies(t, store.seriesCreation), validateCreation, competios.ErrInvalidSeriesScoringPolicy, map[string]func(*competios.SeriesCreationFromEvent){
		"unknown policy": func(value *competios.SeriesCreationFromEvent) {
			value.Attachment.Contribution.Policy.PolicyID = "lottery"
		},
	})
	competios.CheckRefusedChanges(t, copies(t, store.seriesAddition), func(value *competios.SeriesEditionAddition) error {
		return competios.ValidateSeriesEditionAddition(*value)
	}, invalid, map[string]func(*competios.SeriesEditionAddition){
		"skipped Series version": func(value *competios.SeriesEditionAddition) { value.ExpectedSeriesVersion-- },
	})

	before := store.seriesCreation.Series
	appends := func(series *competios.EventSeries) error {
		return competios.ValidateSeriesAppendsEditionOnly(before, series, winter.Event.ID)
	}
	competios.CheckRefusedChanges(t, copies(t, *store.seriesAddition.Series), appends, invalid, map[string]func(*competios.EventSeries){
		"no name":          func(series *competios.EventSeries) { series.Name = "" },
		"renamed":          func(series *competios.EventSeries) { series.Name = "Winter Cup" },
		"totals moved":     func(series *competios.EventSeries) { series.Totals[0].Points++ },
		"nothing appended": func(series *competios.EventSeries) { series.EditionEventIDs = before.EditionEventIDs },
		"no editions":      func(series *competios.EventSeries) { series.EditionEventIDs = nil },
		"edition twice": func(series *competios.EventSeries) {
			series.EditionEventIDs[1] = series.EditionEventIDs[0]
		},
		"total of nobody": func(series *competios.EventSeries) { series.Totals[0].ParticipantID = "" },
	})
	competios.CheckRefusedChanges(t, copies(t, *before), competios.ValidateEventSeries, competios.ErrInvalidSeriesScoringPolicy, map[string]func(*competios.EventSeries){
		"redefined policy": func(series *competios.EventSeries) { series.ScoringPolicy.Checksum = "" },
	})
	if record, err := competios.CloneEventSeriesRecord(competios.EventSeriesRecord{}); !errors.Is(err, invalid) || record.Series != nil {
		t.Errorf("clone of an empty Series record = %+v, %v", record, err)
	}
	creation := store.seriesCreation
	for name, change := range map[string]func(*competios.EventSeries, *competios.Event){
		"Series without a name":  func(series *competios.EventSeries, _ *competios.Event) { series.Name = "" },
		"Event of another slug":  func(_ *competios.EventSeries, event *competios.Event) { event.SeriesSlug = "winter-cup" },
		"Event without a Series": func(_ *competios.EventSeries, event *competios.Event) { *event = summer.Event },
	} {
		series, event := copies(t, *creation.Series)(), copies(t, *creation.Event)()
		change(series, event)
		attachment, err := competios.NewSeriesEditionAttachment(creation.Attachment.Kind, "convert-summer", creation.Attachment.PayloadHash, series, event, creation.Attachment.Contribution, serviceTestNow)
		if !errors.Is(err, invalid) || attachment.CommandID != "" {
			t.Errorf("%s: %+v, %v", name, attachment, err)
		}
	}
	if receipt, err := competios.NewEventSeriesReceipt("guess", "convert-summer", creation.Attachment.PayloadHash, creation.Series, serviceTestNow); !errors.Is(err, invalid) || receipt.CommandID != "" {
		t.Errorf("receipt of an unknown command = %+v, %v", receipt, err)
	}

	// The assignment itself is written once and changes nothing else.
	attach := func(event *competios.Event) error {
		return competios.ValidateEventSeriesAttachmentAppliesOnce(&summer.Event, event)
	}
	competios.CheckRefusedChanges(t, copies(t, *creation.Event), attach, competios.ErrInvalidEventRecord, map[string]func(*competios.Event){
		"not attached":        func(event *competios.Event) { *event = summer.Event },
		"season and segments": func(event *competios.Event) { event.EditionPathSegments = []string{"2026"} },
		"no disposition":      func(event *competios.Event) { event.SeriesTotalsDisposition = "" },
	})
	competios.CheckRefusedChanges(t, copies(t, *creation.Event), attach, competios.ErrEventMappingConflict, map[string]func(*competios.Event){
		"renamed": func(event *competios.Event) { event.Name = "Winter Games" },
	})
	if err := competios.ValidateEventSeriesAttachmentAppliesOnce(creation.Event, creation.Event); !errors.Is(err, competios.ErrSeriesAssignmentFinal) {
		t.Errorf("attached twice: %v", err)
	}
	unattached := summer.Event
	unattached.SeriesSlug = "summer-cup"
	if err := competios.ValidateEvent(&unattached); !errors.Is(err, competios.ErrInvalidEventRecord) {
		t.Errorf("a one-off Event with a Series slug: %v", err)
	}
}
