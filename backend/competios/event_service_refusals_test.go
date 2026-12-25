package competios_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// eventPorts are the ports of an Event desk that a test may replace.
type eventPorts struct {
	events     competios.EventRepository
	store      competios.Repository
	authorizer competios.EventOrganiserAuthorizer
	identities competios.EventIdentityIssuer
	now        func() time.Time
}

func newEventPorts() (*eventPorts, *memoryrepo.Repository) {
	now := func() time.Time { return serviceTestNow }
	repository := memoryrepo.NewWithCompetitionCreationClock(now)
	return &eventPorts{events: repository, store: repository, authorizer: &eventOrganiserAuthorizer{},
		identities: competios.CommandDerivedIdentityIssuer{}, now: now}, repository
}

func (p *eventPorts) service(t *testing.T, repository *memoryrepo.Repository) *competios.EventService {
	t.Helper()
	creation := newProtectedCompetitionCreationService(t, repository, &competitionCreationAuthority{now: serviceTestNow}, serviceTestNow)
	competitions, err := competios.NewService(p.store, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewEventService(p.events, competitions, creation, p.authorizer, p.identities, nil, p.now)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// follow makes every port follow script.
func (p *eventPorts) follow(repository *memoryrepo.Repository, script *faulttest.Script) {
	p.events = faultports.Events{EventStore: repository, Script: script}
	p.store = faultports.Competitions{Repository: repository, Script: script}
	p.authorizer = scriptedOrganisers{script}
	p.identities = scriptedIdentities{script: script}
}

type scriptedOrganisers struct{ script *faulttest.Script }

func (a scriptedOrganisers) AuthorizeEventOrganiser(context.Context, contract4competios.CallerContext, competios.SpaceID) error {
	return a.script.Result("AuthorizeEventOrganiser", nil)
}

type scriptedIdentities struct {
	competios.CommandDerivedIdentityIssuer
	script *faulttest.Script
}

func (i scriptedIdentities) IssueEventID(ctx context.Context, commandID string) (competios.EventID, error) {
	id, err := i.CommandDerivedIdentityIssuer.IssueEventID(ctx, commandID)
	return id, i.script.Result("IssueEventID", err)
}

func (i scriptedIdentities) IssueTournamentID(ctx context.Context, commandID string) (competios.TournamentID, error) {
	id, err := i.CommandDerivedIdentityIssuer.IssueTournamentID(ctx, commandID)
	return id, i.script.Result("IssueTournamentID", err)
}

func (i scriptedIdentities) IssueCompetitionID(ctx context.Context, commandID string) (competios.CompetitionID, error) {
	id, err := i.CommandDerivedIdentityIssuer.IssueCompetitionID(ctx, commandID)
	return id, i.script.Result("IssueCompetitionID", err)
}

func (i scriptedIdentities) IssueParticipationOfferID(ctx context.Context, commandID string) (competios.ParticipationPriceOfferID, error) {
	id, err := i.CommandDerivedIdentityIssuer.IssueParticipationOfferID(ctx, commandID)
	return id, i.script.Result("IssueParticipationOfferID", err)
}

func addDoublesCommand(event competios.Event) competios.AddTournamentCommand {
	return competios.AddTournamentCommand{CommandID: "add-doubles", EventID: event.ID, ExpectedEventVersion: event.Version,
		Tournament: competios.EventTournamentInput{Name: "Doubles", Slug: "doubles", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantPair, Format: "round-robin", Capacity: 6, Admission: "invite-only",
			Price: competios.ParticipationOfferInput{Currency: "EUR"}}}
}

func publishCommand(workspace competios.EventWorkspace) competios.PublishEventCommand {
	command := competios.PublishEventCommand{CommandID: "publish-summer", EventID: workspace.Event.ID, ExpectedEventVersion: workspace.Event.Version,
		ExpectedTournamentVersions: map[competios.TournamentID]int64{}}
	for _, tournament := range workspace.Tournaments {
		command.ExpectedTournamentVersions[tournament.Tournament.ID] = tournament.Tournament.Version
	}
	return command
}

// Whichever port fails, the organiser or the visitor hears of it.
func TestEventServiceReportsEveryPortFailure(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		ports, repository := newEventPorts()
		ports.follow(repository, script)
		service, ctx, caller := ports.service(t, repository), t.Context(), eventDeskCaller()
		created, err := service.CreateEvent(ctx, caller, createEventCommand("create-summer", "summer-games"))
		if err != nil {
			return err
		}
		added, err := service.AddTournament(ctx, caller, addDoublesCommand(created.Workspace.Event))
		if err != nil {
			return err
		}
		published, err := service.PublishEvent(ctx, caller, publishCommand(added.Workspace))
		if err != nil {
			return err
		}
		singles := published.Workspace.Tournaments[1]
		enrolled, err := service.EnrollTournament(ctx, caller, competios.EnrollTournamentCommand{
			TournamentDeskRef: competios.NewTournamentDeskRef("enrol-1", created.Workspace.Event.ID, singles.Tournament.ID, singles.Competition.Version),
			EntryID:           "ent-1", ParticipantID: "ada", DisplayName: "Ada"})
		if err != nil || len(enrolled.Workspace.Competition.Entries) != 1 {
			return errors.Join(err, errors.New("the Entry is missing"))
		}
		if _, err = service.OrganiserTournament(ctx, caller, created.Workspace.Event.ID, singles.Tournament.ID); err != nil {
			return err
		}
		if _, err = service.OrganiserEvent(ctx, caller, created.Workspace.Event.ID); err != nil {
			return err
		}
		if _, err = service.OrganiserEventAtPath(ctx, caller, "/events/summer-games"); err != nil {
			return err
		}
		if owned, err := service.OrganiserEvents(ctx, caller, "owner-space"); err != nil || len(owned) != 1 {
			return errors.Join(err, errors.New("the Event is not owned"))
		}
		if public, err := service.PublicEvents(ctx); err != nil || len(public) != 1 {
			return errors.Join(err, errors.New("the Event is not public"))
		}
		route, err := service.PublicEventRouteFor(ctx, "/events/summer-games/tournaments/singles/")
		if err != nil || route != (competios.PublicEventRoute{CanonicalPath: "/events/summer-games/tournaments/singles", Alias: true}) {
			return errors.Join(err, fmt.Errorf("route %+v", route))
		}
		return nil
	})
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		ports, repository := newEventPorts()
		command := legacyCup(t, ports, repository)
		ports.follow(repository, script)
		service := ports.service(t, repository)
		for range 2 {
			if _, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command); err != nil {
				return err
			}
		}
		return nil
	})
}

// legacyCup stores a Competition without an Event and returns the command that
// migrates it.
func legacyCup(t *testing.T, ports *eventPorts, repository *memoryrepo.Repository) competios.MigrateLegacyCompetitionCommand {
	t.Helper()
	competitions, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	_, legacy, err := competitions.CreateCompetition(t.Context(), "create-legacy", competios.NewCompetitionInput{
		ID: "legacy-cup", Name: "Legacy Cup", OwnerSpaceID: "owner-space", GameID: "competios-offline",
		RulesetVersion: "organiser-scored-v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: ports.now()})
	if err != nil {
		t.Fatal(err)
	}
	return competios.MigrateLegacyCompetitionCommand{CommandID: "migrate-legacy-cup", ExpectedCompetitionVersion: legacy.Version,
		CompetitionID: legacy.ID, EventSlug: "legacy-cup", EventName: "Legacy Cup", TournamentSlug: "main", TournamentName: "Main Draw",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		LegacyAliases: []competios.LegacyRouteAlias{
			{Path: "/legacy/main", CanonicalPath: "/events/legacy-cup/tournaments/main", Visibility: competios.VisibilityPublic},
			{Path: "/competitions/legacy-cup", CanonicalPath: "/events/legacy-cup", Visibility: competios.VisibilityPublic}}}
}

// A client whose connection drops sends the same command again. It must learn
// that the command succeeded, not that its view of the Event is stale.
func TestRepeatedEventCommandsAreReplays(t *testing.T) {
	t.Parallel()
	service, _, _ := newEventDesk(t, serviceTestNow)
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	add := addDoublesCommand(created.Workspace.Event)
	var publish competios.PublishEventCommand
	for version, repeat := range []func() (competios.EventMutationOutcome, error){
		func() (competios.EventMutationOutcome, error) {
			return service.AddTournament(t.Context(), eventDeskCaller(), add)
		},
		func() (competios.EventMutationOutcome, error) {
			return service.PublishEvent(t.Context(), eventDeskCaller(), publish)
		},
	} {
		for _, replayed := range []bool{false, true} {
			outcome, err := repeat()
			if err != nil || outcome.Replayed != replayed || outcome.Workspace.Event.Version != int64(version)+2 || len(outcome.Workspace.Tournaments) != 2 {
				t.Fatalf("command %d, replayed %v = %+v, %v", version, replayed, outcome, err)
			}
			publish = publishCommand(outcome.Workspace)
			if version == 1 {
				publish = competios.PublishEventCommand{CommandID: "publish-summer", EventID: add.EventID, ExpectedEventVersion: 2, ExpectedTournamentVersions: map[competios.TournamentID]int64{}}
				for _, tournament := range outcome.Workspace.Tournaments {
					publish.ExpectedTournamentVersions[tournament.Tournament.ID] = 1
				}
			}
		}
	}
	publish.ExpectedEventVersion++
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publish); !errors.Is(err, competios.ErrCommandConflict) {
		t.Errorf("a changed repetition: %v, want %v", err, competios.ErrCommandConflict)
	}
	if _, err = service.AddTournament(t.Context(), eventDeskCaller(), add); !errors.Is(err, competios.ErrEventStaleVersion) {
		t.Errorf("a repetition after another change: %v, want %v", err, competios.ErrEventStaleVersion)
	}
}

func TestEventServiceNeedsItsPorts(t *testing.T) {
	t.Parallel()
	if _, err := competios.NewEventService(nil, nil, nil, nil, nil, nil, nil); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("a service without ports: %v", err)
	}
	ports, repository := newEventPorts()
	ports.now = nil // the time of the system
	before := time.Now()
	created, err := ports.service(t, repository).CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil || created.Workspace.Event.CreatedAt.Before(before) {
		t.Errorf("created at %v, %v", created.Workspace.Event.CreatedAt, err)
	}
}

func TestEventCommandsAreRefused(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	service := ports.service(t, repository)
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	event, tournament := created.Workspace.Event, created.Workspace.Tournaments[0]
	signedOut := contract4competios.CallerContext{}

	for name, test := range map[string]struct {
		change func(*competios.AddTournamentCommand)
		want   error
	}{
		"no command ID":      {func(c *competios.AddTournamentCommand) { c.CommandID = "" }, competios.ErrInvalidCommand},
		"unknown Event":      {func(c *competios.AddTournamentCommand) { c.EventID = "evt-unknown" }, competios.ErrEventNotFound},
		"stale Event":        {func(c *competios.AddTournamentCommand) { c.ExpectedEventVersion++ }, competios.ErrEventStaleVersion},
		"no name":            {func(c *competios.AddTournamentCommand) { c.Tournament.Name = " " }, competios.ErrInvalidEventRecord},
		"unknown entrants":   {func(c *competios.AddTournamentCommand) { c.Tournament.EntryKind = "robot" }, competios.ErrInvalidEventRecord},
		"one place":          {func(c *competios.AddTournamentCommand) { c.Tournament.Capacity = 1 }, competios.ErrInvalidEventRecord},
		"unknown admission":  {func(c *competios.AddTournamentCommand) { c.Tournament.Admission = "lottery" }, competios.ErrInvalidEventRecord},
		"no currency":        {func(c *competios.AddTournamentCommand) { c.Tournament.Price.Currency = "" }, competios.ErrInvalidParticipationOffer},
		"endless command ID": {func(c *competios.AddTournamentCommand) { c.CommandID = strings.Repeat("a", 128) }, competios.ErrInvalidEventRecord},
	} {
		command := addDoublesCommand(event)
		test.change(&command)
		if _, err := service.AddTournament(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.want) {
			t.Errorf("add, %s: %v, want %v", name, err, test.want)
		}
	}
	for name, test := range map[string]struct {
		change func(*competios.PublishEventCommand)
		want   error
	}{
		"no Tournament":      {func(c *competios.PublishEventCommand) { c.ExpectedTournamentVersions = nil }, competios.ErrInvalidCommand},
		"unknown Tournament": {func(c *competios.PublishEventCommand) { c.ExpectedTournamentVersions["trn-unknown"] = 1 }, competios.ErrEventStaleVersion},
	} {
		command := publishCommand(created.Workspace)
		test.change(&command)
		if _, err := service.PublishEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.want) {
			t.Errorf("publish, %s: %v, want %v", name, err, test.want)
		}
	}
	ref := competios.NewTournamentDeskRef("desk-1", event.ID, tournament.Tournament.ID, tournament.Competition.Version)
	if _, err = service.EnrollTournament(t.Context(), eventDeskCaller(), competios.EnrollTournamentCommand{TournamentDeskRef: ref}); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Errorf("enrolment of nobody: %v", err)
	}
	for name, err := range map[string]error{
		"add":     second(service.AddTournament(t.Context(), signedOut, addDoublesCommand(event))),
		"publish": second(service.PublishEvent(t.Context(), signedOut, publishCommand(created.Workspace))),
		"desk":    second(service.OrganiserTournament(t.Context(), signedOut, event.ID, tournament.Tournament.ID)),
		"event":   second(service.OrganiserEvent(t.Context(), signedOut, event.ID)),
		"path":    second(service.OrganiserEventAtPath(t.Context(), signedOut, "/events/summer-games")),
		"events":  second(service.OrganiserEvents(t.Context(), signedOut, event.OwnerSpaceID)),
		"nowhere": second(service.OrganiserEvents(t.Context(), eventDeskCaller(), "")),
		"migrate": second(service.MigrateLegacyCompetition(t.Context(), signedOut, competios.MigrateLegacyCompetitionCommand{})),
	} {
		if !errors.Is(err, contract4competios.ErrNotFound) {
			t.Errorf("%s: %v, want %v", name, err, contract4competios.ErrNotFound)
		}
	}
	for _, path := range []string{"/events/summer-games", "/events/new", "/events/cup/2026", "/events/summer-games/tournaments/singles", "", "/elsewhere", "/events/summer-games?draft"} {
		if _, err := service.PublicEvent(t.Context(), path); !errors.Is(err, competios.ErrEventNotFound) {
			t.Errorf("%q is a public Event: %v", path, err)
		}
		if _, _, err := service.PublicTournament(t.Context(), path); !errors.Is(err, competios.ErrEventNotFound) {
			t.Errorf("%q is a public Tournament: %v", path, err)
		}
		if route, err := service.PublicEventRouteFor(t.Context(), path); !errors.Is(err, competios.ErrEventNotFound) || route.CanonicalPath != "" {
			t.Errorf("%q is a public route: %+v, %v", path, route, err)
		}
	}
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publishCommand(created.Workspace)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.PublicTournament(t.Context(), "/events/summer-games/tournaments/doubles"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Errorf("a Tournament that does not exist: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// fixedIdentities issues the same IDs for every command.
type fixedIdentities struct {
	competios.CommandDerivedIdentityIssuer
	event       competios.EventID
	competition competios.CompetitionID
}

func (i fixedIdentities) IssueEventID(ctx context.Context, commandID string) (competios.EventID, error) {
	return i.event, nil
}

func (i fixedIdentities) IssueCompetitionID(ctx context.Context, commandID string) (competios.CompetitionID, error) {
	return i.competition, nil
}

func TestEventsNeedValidIdentitiesAndTimes(t *testing.T) {
	t.Parallel()
	for name, identities := range map[string]fixedIdentities{
		"no Event ID":        {competition: "cmp-1"},
		"no Competition ID":  {event: "evt-1"},
		"draft Competition":  {event: "evt-1", competition: "draft:cmp-1"},
		"Competition by URL": {event: "evt-1", competition: "https://cmp"},
	} {
		ports, repository := newEventPorts()
		created, err := ports.service(t, repository).CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
		if err != nil {
			t.Fatal(err)
		}
		ports.identities = identities
		service := ports.service(t, repository)
		if _, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-winter", "winter-games")); err == nil {
			t.Errorf("%s: the Event is created", name)
		}
		if _, err := service.AddTournament(t.Context(), eventDeskCaller(), addDoublesCommand(created.Workspace.Event)); (err == nil) != (identities.competition == "cmp-1") {
			t.Errorf("%s: the Tournament is added: %v", name, err)
		}
	}
	// A clock that runs behind that of the creator refuses to publish.
	ports, repository := newEventPorts()
	created, err := ports.service(t, repository).CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	ports.now = func() time.Time { return serviceTestNow.Add(-time.Hour) }
	service := ports.service(t, repository)
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publishCommand(created.Workspace)); !errors.Is(err, competios.ErrInvalidEventRecord) {
		t.Errorf("published before it was created: %v", err)
	}
	if _, err = service.AddTournament(t.Context(), eventDeskCaller(), addDoublesCommand(created.Workspace.Event)); !errors.Is(err, competios.ErrInvalidEventRecord) {
		t.Errorf("extended before it was created: %v", err)
	}
}

func TestMigrationsAreRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(*competios.MigrateLegacyCompetitionCommand)
		want   error
	}{
		"no command ID":       {func(c *competios.MigrateLegacyCompetitionCommand) { c.CommandID = "" }, competios.ErrInvalidCommand},
		"unknown Competition": {func(c *competios.MigrateLegacyCompetitionCommand) { c.CompetitionID = "cmp-unknown" }, competios.ErrCompetitionNotFound},
		"stale Competition":   {func(c *competios.MigrateLegacyCompetitionCommand) { c.ExpectedCompetitionVersion++ }, competios.ErrCompetitionStaleVersion},
		"no classification": {func(c *competios.MigrateLegacyCompetitionCommand) {
			c.Classification = competios.EventClassificationInput{}
		}, competios.ErrInvalidEventClassification},
		"no aliases":      {func(c *competios.MigrateLegacyCompetitionCommand) { c.LegacyAliases = nil }, competios.ErrInvalidEventRecord},
		"alias elsewhere": {func(c *competios.MigrateLegacyCompetitionCommand) { c.LegacyAliases[0].CanonicalPath = "/events/other" }, competios.ErrInvalidEventRecord},
	} {
		ports, repository := newEventPorts()
		command := legacyCup(t, ports, repository)
		test.change(&command)
		if _, err := ports.service(t, repository).MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	for name, change := range map[string]func(*competios.Competition){
		"unknown ruleset": func(competition *competios.Competition) { competition.RulesetVersion = "chess-v9" },
		"damaged":         func(competition *competios.Competition) { competition.Entries = []competios.Entry{{}} },
	} {
		ports, repository := newEventPorts()
		command := legacyCup(t, ports, repository)
		ports.store = &staleReadRepository{Repository: repository, read: change}
		if _, err := ports.service(t, repository).MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command); !errors.Is(err, competios.ErrInvalidEventRecord) {
			t.Errorf("%s: %v, want %v", name, err, competios.ErrInvalidEventRecord)
		}
	}
}

// damagedEvents returns stored records changed.
type damagedEvents struct {
	*memoryrepo.Repository
	event       func(*competios.EventRecord)
	tournaments func([]competios.TournamentRecord) []competios.TournamentRecord
	created     func(*competios.TournamentRecord)
}

func (d damagedEvents) events(records []competios.EventRecord, err error) ([]competios.EventRecord, error) {
	for index := range records {
		if d.event != nil {
			d.event(&records[index])
		}
	}
	return records, err
}

func (d damagedEvents) ListEventsByOwner(ctx context.Context, owner competios.SpaceID) ([]competios.EventRecord, error) {
	return d.events(d.Repository.ListEventsByOwner(ctx, owner))
}

func (d damagedEvents) ListPublishedEvents(ctx context.Context) ([]competios.EventRecord, error) {
	return d.events(d.Repository.ListPublishedEvents(ctx))
}

func (d damagedEvents) ListEventTournaments(ctx context.Context, id competios.EventID) ([]competios.TournamentRecord, error) {
	records, err := d.Repository.ListEventTournaments(ctx, id)
	if d.tournaments != nil {
		records = d.tournaments(records)
	}
	return records, err
}

func (d damagedEvents) GetTournament(ctx context.Context, id competios.TournamentID) (competios.TournamentRecord, error) {
	record, err := d.Repository.GetTournament(ctx, id)
	if d.tournaments != nil {
		record = d.tournaments([]competios.TournamentRecord{record})[0]
	}
	return record, err
}

func (d damagedEvents) CreateEvent(ctx context.Context, creation competios.EventCreation, competition *competios.Competition, receipt competios.CompetitionCreationReceipt) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	event, tournament, stored, created, err := d.Repository.CreateEvent(ctx, creation, competition, receipt)
	if d.created != nil {
		d.created(&tournament)
	}
	return event, tournament, stored, created, err
}

func TestInconsistentEventsAreNotServed(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	service := ports.service(t, repository)
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publishCommand(created.Workspace)); err != nil {
		t.Fatal(err)
	}
	hidden := func(records []competios.TournamentRecord) []competios.TournamentRecord {
		for index := range records {
			tournament := records[index].Tournament
			tournament.Lifecycle, tournament.Visibility = competios.EventLifecycleDraft, competios.VisibilityUnlisted
			competition, err := repository.Get(t.Context(), tournament.CompetitionID)
			if err != nil {
				t.Fatal(err)
			}
			records[index].Receipt, err = competios.NewTournamentReceipt(competios.EventCommandCreateEvent, "create-summer", strings.Repeat("a", 64), tournament, competition, serviceTestNow)
			if err != nil {
				t.Fatal(err)
			}
		}
		return records
	}
	moved := func(records []competios.TournamentRecord) []competios.TournamentRecord {
		records[0].Tournament.EventID = "evt-other"
		return records
	}
	for name, test := range map[string]struct {
		damage damagedEvents
		public error // what a visitor is told
		owner  error // and the organiser
	}{
		"sound":              {},
		"foreign owner":      {damagedEvents{event: func(record *competios.EventRecord) { record.Event.OwnerSpaceID = "other" }}, competios.ErrInvalidEventRecord, competios.ErrEventMappingConflict},
		"unpublished Event":  {damagedEvents{event: func(record *competios.EventRecord) { record.Event.Visibility = competios.VisibilityUnlisted }}, competios.ErrEventMappingConflict, competios.ErrInvalidEventRecord},
		"missing Tournament": {damagedEvents{tournaments: func([]competios.TournamentRecord) []competios.TournamentRecord { return nil }}, competios.ErrEventMappingConflict, competios.ErrEventMappingConflict},
		"moved Tournament":   {damagedEvents{tournaments: moved}, competios.ErrEventMappingConflict, competios.ErrEventMappingConflict},
		"hidden Tournament":  {damagedEvents{tournaments: hidden}, competios.ErrEventNotFound, nil},
	} {
		test.damage.Repository = repository
		ports.events = test.damage
		service := ports.service(t, repository)
		if events, err := service.PublicEvents(t.Context()); !errors.Is(err, test.public) || (err == nil) != (len(events) == 1) {
			t.Errorf("%s, public: %+v, %v, want %v", name, events, err, test.public)
		}
		if events, err := service.OrganiserEvents(t.Context(), eventDeskCaller(), "owner-space"); !errors.Is(err, test.owner) || (err == nil) != (len(events) == 1) {
			t.Errorf("%s, organiser: %+v, %v, want %v", name, events, err, test.owner)
		}
	}
	ports.events = damagedEvents{Repository: repository, tournaments: moved}
	if _, err = ports.service(t, repository).OrganiserTournament(t.Context(), eventDeskCaller(), created.Workspace.Event.ID, created.Workspace.Event.PrimaryTournamentID); !errors.Is(err, competios.ErrEventMappingConflict) {
		t.Errorf("a Tournament of another Event: %v", err)
	}
	ports, repository = newEventPorts()
	ports.events = damagedEvents{Repository: repository, created: func(record *competios.TournamentRecord) { record.Tournament.CompetitionID = "cmp-other" }}
	if _, err = ports.service(t, repository).CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games")); !errors.Is(err, competios.ErrEventMappingConflict) {
		t.Errorf("a Tournament mapped elsewhere: %v", err)
	}
}

func TestEventListsAreSortedBySlug(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	service := ports.service(t, repository)
	for _, slug := range []string{"b-games", "a-games"} {
		created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-"+slug, slug))
		if err != nil {
			t.Fatal(err)
		}
		publish := publishCommand(created.Workspace)
		publish.CommandID += slug
		if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), publish); err != nil {
			t.Fatal(err)
		}
	}
	owned, err := service.OrganiserEvents(t.Context(), eventDeskCaller(), "owner-space")
	if err != nil {
		t.Fatal(err)
	}
	public, err := service.PublicEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, events := range [][]competios.EventWorkspace{owned, public} {
		var slugs []string
		for _, event := range events {
			slugs = append(slugs, event.Event.Slug)
		}
		if !slices.Equal(slugs, []string{"a-games", "b-games"}) {
			t.Errorf("listed %q", slugs)
		}
	}
}

func TestTournamentReceiptsNameTheirCompetition(t *testing.T) {
	t.Parallel()
	ports, repository := newEventPorts()
	created, err := ports.service(t, repository).CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	tournament := created.Workspace.Tournaments[0]
	tournament.Competition.ID = "cmp-other"
	for _, competition := range []*competios.Competition{nil, tournament.Competition} {
		if receipt, err := competios.NewTournamentReceipt(competios.EventCommandCreateEvent, "create-summer", strings.Repeat("a", 64),
			&tournament.Tournament, competition, serviceTestNow); !errors.Is(err, competios.ErrEventMappingConflict) || receipt.CommandID != "" {
			t.Errorf("receipt = %+v, %v", receipt, err)
		}
	}
}

func TestEditionPathsWithoutAnEditionAreNotFound(t *testing.T) {
	t.Parallel()
	desk := newSeriesDesk(t, serviceTestNow)
	event := desk.completedEvent(t, "summer-games", "ada")
	if _, err := desk.series.CreateSeriesFromEvent(t.Context(), eventDeskCaller(), createSeriesCommand("convert-summer", event, "summer-cup", "2026")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/events/summer-cup/2027", "/events/summer-games/tournaments/doubles", "/events/summer-cup/2026/tournaments/doubles"} {
		if route, err := desk.events.PublicEventRouteFor(t.Context(), path); !errors.Is(err, competios.ErrEventNotFound) {
			t.Errorf("%s = %+v, %v", path, route, err)
		}
	}
}
