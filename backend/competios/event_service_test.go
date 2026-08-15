package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

type eventOrganiserAuthorizer struct {
	denied  bool
	spaces  []competios.SpaceID
	callers []string
}

func (a *eventOrganiserAuthorizer) AuthorizeEventOrganiser(_ context.Context, caller contract4competios.CallerContext, spaceID competios.SpaceID) error {
	a.spaces = append(a.spaces, spaceID)
	a.callers = append(a.callers, string(caller.Principal.ActorID))
	if a.denied {
		return contract4competios.ErrNotFound
	}
	return nil
}

// newEventDesk composes the Event desk the way production does. Its argument
// list is the point of this whole slice: there is no calendar provider to pass,
// so an installation with no Calendarius capability still creates Events.
func newEventDesk(t *testing.T, now time.Time) (*competios.EventService, *memoryrepo.Repository, *eventOrganiserAuthorizer) {
	t.Helper()
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	creation := newProtectedCompetitionCreationService(t, repository, &competitionCreationAuthority{now: now}, now)
	base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	authorizer := &eventOrganiserAuthorizer{}
	service, err := competios.NewEventService(repository, base, creation, authorizer, nil, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, authorizer
}

func eventDeskCaller() contract4competios.CallerContext {
	return contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("organiser"), SpaceID: "owner-space"}
}

func createEventCommand(commandID, slug string) competios.CreateEventCommand {
	return competios.CreateEventCommand{CommandID: commandID, OwnerSpaceID: "owner-space", Slug: slug, Name: "Summer Games",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		Primary: competios.EventTournamentInput{Name: "Singles", Slug: "singles", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantIndividual, Format: "single-elimination", Capacity: 8, Admission: "open",
			Price: competios.ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"}}}
}

// TestCreateEventNeedsNoCalendarCapability is the Task 2 floor: one command
// commits an Event, its primary Tournament and their Competition with nothing
// but Competios wired, and a retry of that command converges rather than
// creating a second Event.
func TestCreateEventNeedsNoCalendarCapability(t *testing.T) {
	now := serviceTestNow
	service, repository, authorizer := newEventDesk(t, now)
	command := createEventCommand("create-summer", "summer-games")
	outcome, err := service.CreateEvent(t.Context(), eventDeskCaller(), command)
	if err != nil || outcome.Replayed || len(outcome.Workspace.Tournaments) != 1 {
		t.Fatalf("create = (%+v, %v)", outcome, err)
	}
	event := outcome.Workspace.Event
	tournament := outcome.Workspace.Tournaments[0].Tournament
	if event.Lifecycle != competios.EventLifecycleDraft || event.Visibility != competios.VisibilityUnlisted ||
		event.PrimaryTournamentID != tournament.ID || event.Version != 1 {
		t.Fatalf("created Event = %+v", event)
	}
	// The three identities are allocated separately. Equal values across kinds
	// would be harmless but would also hide a derivation nobody intended.
	if string(event.ID) == string(tournament.ID) || string(tournament.ID) == string(tournament.CompetitionID) ||
		string(event.ID) == string(tournament.CompetitionID) {
		t.Fatalf("aggregate identities collide: event=%q tournament=%q competition=%q", event.ID, tournament.ID, tournament.CompetitionID)
	}
	// A positive price is fulfilled through Book Online, and the offer the
	// browser will see carries the server's own checksum.
	if tournament.Price.AmountMinor != 2500 || tournament.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline ||
		tournament.Price.OfferVersion != 1 {
		t.Fatalf("participation offer = %+v mode=%q", tournament.Price, tournament.FulfilmentMode)
	}
	checksum, err := competios.ParticipationOfferChecksum(tournament.Price)
	if err != nil || checksum != tournament.Price.OfferChecksum {
		t.Fatalf("offer checksum = (%q, %v), stored %q", checksum, err, tournament.Price.OfferChecksum)
	}
	if _, err = repository.Get(t.Context(), tournament.CompetitionID); err != nil {
		t.Fatalf("mapped Competition was not committed: %v", err)
	}
	replay, err := service.CreateEvent(t.Context(), eventDeskCaller(), command)
	if err != nil || !replay.Replayed || replay.Workspace.Event.ID != event.ID || replay.Workspace.Event.Version != 1 {
		t.Fatalf("replay = (%+v, %v)", replay, err)
	}
	// A draft is absent from the public projection, not redacted within it.
	if _, err = service.PublicEvent(t.Context(), "/events/summer-games"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("public read of a draft = %v", err)
	}
	if authorizer.spaces[0] != "owner-space" || authorizer.callers[0] != "organiser" {
		t.Fatalf("organiser authority was not checked for the owning Space: %+v", authorizer)
	}
}

// TestAddTournamentThenPublishMakesTheEventPubliclyAddressable walks the whole
// organiser flow and then reads it back the way a cold browser would.
func TestAddTournamentThenPublishMakesTheEventPubliclyAddressable(t *testing.T) {
	now := serviceTestNow
	service, _, _ := newEventDesk(t, now)
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	// A second Tournament under one Event carries its own participant kind and
	// its own offer, so a free doubles draw can sit beside a paid singles draw.
	added, err := service.AddTournament(t.Context(), eventDeskCaller(), competios.AddTournamentCommand{
		CommandID: "add-doubles", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 1,
		Tournament: competios.EventTournamentInput{Name: "Doubles", Slug: "doubles", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantPair, Format: "round-robin", Capacity: 6, Admission: "open",
			Price: competios.ParticipationOfferInput{Currency: "EUR"}},
	})
	if err != nil || added.Replayed || added.Workspace.Event.Version != 2 || len(added.Workspace.Tournaments) != 2 {
		t.Fatalf("add = (%+v, %v)", added, err)
	}
	expected := make(map[competios.TournamentID]int64, len(added.Workspace.Tournaments))
	var doubles competios.Tournament
	for _, workspace := range added.Workspace.Tournaments {
		expected[workspace.Tournament.ID] = workspace.Tournament.Version
		if workspace.Tournament.Slug == "doubles" {
			doubles = workspace.Tournament
		}
	}
	if doubles.ParticipantKind != contract4competios.ParticipantPair || !doubles.Price.IsFree() ||
		doubles.FulfilmentMode != contract4competios.RegistrationFulfilmentDirect {
		t.Fatalf("added Tournament = %+v mode=%q", doubles, doubles.FulfilmentMode)
	}
	// A stale Tournament fence refuses the publication rather than publishing
	// a revision the organiser never saw.
	stale := map[competios.TournamentID]int64{}
	for id, version := range expected {
		stale[id] = version + 3
	}
	if _, err = service.PublishEvent(t.Context(), eventDeskCaller(), competios.PublishEventCommand{
		CommandID: "publish-stale", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 2, ExpectedTournamentVersions: stale,
	}); !errors.Is(err, competios.ErrEventStaleVersion) {
		t.Fatalf("publish with stale Tournament fences = %v", err)
	}
	published, err := service.PublishEvent(t.Context(), eventDeskCaller(), competios.PublishEventCommand{
		CommandID: "publish-summer", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 2, ExpectedTournamentVersions: expected,
	})
	if err != nil || published.Replayed || published.Workspace.Event.Lifecycle != competios.EventLifecyclePublished ||
		published.Workspace.Event.Visibility != competios.VisibilityPublic || len(published.Workspace.Tournaments) != 2 {
		t.Fatalf("publish = (%+v, %v)", published, err)
	}
	for _, workspace := range published.Workspace.Tournaments {
		if workspace.Tournament.Lifecycle != competios.EventLifecyclePublished || workspace.EventSlug != "summer-games" {
			t.Fatalf("published Tournament = %+v", workspace.Tournament)
		}
	}
	public, err := service.PublicEvent(t.Context(), "/events/summer-games")
	if err != nil || public.Event.ID != created.Workspace.Event.ID || len(public.Tournaments) != 2 {
		t.Fatalf("public Event = (%+v, %v)", public.Event, err)
	}
	listed, err := service.PublicEvents(t.Context())
	if err != nil || len(listed) != 1 {
		t.Fatalf("public list = (%d, %v)", len(listed), err)
	}
	tournament, eventPath, err := service.PublicTournament(t.Context(), "/events/summer-games/tournaments/doubles")
	if err != nil || eventPath != "/events/summer-games" || tournament.Tournament.Slug != "doubles" {
		t.Fatalf("public Tournament = (%+v, %q, %v)", tournament.Tournament, eventPath, err)
	}
	// A cold link differing only in case or a trailing slash resolves to the
	// canonical spelling and says so, so the caller can redirect once.
	route, err := service.PublicEventRouteFor(t.Context(), "/Events/Summer-Games/")
	if err != nil || route.CanonicalPath != "/events/summer-games" || !route.Alias {
		t.Fatalf("cold alias route = (%+v, %v)", route, err)
	}
	route, err = service.PublicEventRouteFor(t.Context(), "/events/summer-games")
	if err != nil || route.Alias {
		t.Fatalf("canonical route reported as an alias = (%+v, %v)", route, err)
	}
	if _, err = service.PublicEventRouteFor(t.Context(), "/events/never-created"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("unknown cold route = %v", err)
	}
}

// TestCreateEventRefusesUnauthorisedOrIncoherentCommands keeps the refusals at
// the service boundary rather than leaving them to a repository to notice.
func TestCreateEventRefusesUnauthorisedOrIncoherentCommands(t *testing.T) {
	now := serviceTestNow
	for _, test := range []struct {
		name    string
		denied  bool
		mutate  func(*competios.CreateEventCommand)
		wantErr error
	}{
		{name: "space authority", denied: true, mutate: func(*competios.CreateEventCommand) {}, wantErr: contract4competios.ErrNotFound},
		{name: "sport with tags", mutate: func(command *competios.CreateEventCommand) {
			command.Classification.Tags = []string{"party"}
		}, wantErr: competios.ErrInvalidEventClassification},
		{name: "other sport without free text", mutate: func(command *competios.CreateEventCommand) {
			command.Classification.SportKey = "other"
		}, wantErr: competios.ErrInvalidEventClassification},
		{name: "non-sport with a sport key", mutate: func(command *competios.CreateEventCommand) {
			command.Classification.Kind = competios.EventClassificationNonSport
		}, wantErr: competios.ErrInvalidEventClassification},
		{name: "non-sport without tags", mutate: func(command *competios.CreateEventCommand) {
			command.Classification = competios.EventClassificationInput{Kind: competios.EventClassificationNonSport}
		}, wantErr: competios.ErrInvalidEventClassification},
		{name: "paid but fulfilled directly", mutate: func(command *competios.CreateEventCommand) {
			command.Primary.Price.FulfilmentMode = contract4competios.RegistrationFulfilmentDirect
		}, wantErr: competios.ErrInvalidParticipationOffer},
		{name: "reserved slug", mutate: func(command *competios.CreateEventCommand) {
			command.Slug = "new"
		}, wantErr: competios.ErrInvalidCommand},
		{name: "invented activity", mutate: func(command *competios.CreateEventCommand) {
			command.Primary.ActivityKey = "browser-invented"
		}, wantErr: competios.ErrInvalidEventRecord},
		{name: "unsupported format", mutate: func(command *competios.CreateEventCommand) {
			command.Primary.Format = "swiss"
		}, wantErr: competios.ErrInvalidEventRecord},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _, authorizer := newEventDesk(t, now)
			authorizer.denied = test.denied
			command := createEventCommand("create-refused", "summer-games")
			test.mutate(&command)
			if _, err := service.CreateEvent(t.Context(), eventDeskCaller(), command); !errors.Is(err, test.wantErr) {
				t.Fatalf("create = %v, want %v", err, test.wantErr)
			}
		})
	}
}

// TestRetriedDeskEnrolmentConvergesUnderAMovingClock covers the one field a
// retry cannot resend: the acceptance time the server itself generated. Without
// the desk's evidence prefix being recognised by the replay rule, a second
// click on a slow network would fail the command hash instead of converging.
func TestRetriedDeskEnrolmentConvergesUnderAMovingClock(t *testing.T) {
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	creation := newProtectedCompetitionCreationService(t, repository, &competitionCreationAuthority{now: now}, now)
	base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	// Every service clock reading advances, exactly as a real one does between
	// the first attempt and its retry.
	ticks := 0
	clock := func() time.Time {
		ticks++
		return now.Add(time.Duration(ticks) * time.Second)
	}
	service, err := competios.NewEventService(repository, base, creation, &eventOrganiserAuthorizer{}, nil, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	command := competios.EnrollTournamentCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("enroll-ada", created.Workspace.Event.ID,
			created.Workspace.Tournaments[0].Tournament.ID, created.Workspace.Tournaments[0].Competition.Version),
		EntryID: "entry-ada", ParticipantID: "participant-ada", DisplayName: "Ada", PublicDisplayName: true,
	}
	first, err := service.EnrollTournament(t.Context(), eventDeskCaller(), command)
	if err != nil || first.Replayed || len(first.Workspace.Competition.Entries) != 1 {
		t.Fatalf("first enrolment = (%+v, %v)", first, err)
	}
	replay, err := service.EnrollTournament(t.Context(), eventDeskCaller(), command)
	if err != nil || !replay.Replayed || len(replay.Workspace.Competition.Entries) != 1 {
		t.Fatalf("retried enrolment = (replayed=%v, entries=%d, %v)", replay.Replayed, len(replay.Workspace.Competition.Entries), err)
	}
	// Withholding the consent the first attempt carried is a different command,
	// not a resumption, so it must still fail closed.
	withoutConsent := command
	withoutConsent.PublicDisplayName = false
	if _, err = service.EnrollTournament(t.Context(), eventDeskCaller(), withoutConsent); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("retry dropping public-name consent = %v", err)
	}
}

// TestOtherSportCarriesFreeTextAndNonSportCarriesTags proves the two
// classification shapes are both reachable and stay mutually exclusive.
func TestOtherSportCarriesFreeTextAndNonSportCarriesTags(t *testing.T) {
	now := serviceTestNow
	service, _, _ := newEventDesk(t, now)
	other := createEventCommand("create-other-sport", "underwater-hockey")
	other.Classification = competios.EventClassificationInput{Kind: competios.EventClassificationSport,
		SportKey: "other", OtherSport: "Underwater hockey"}
	outcome, err := service.CreateEvent(t.Context(), eventDeskCaller(), other)
	if err != nil || outcome.Workspace.Event.Classification.Sport == nil ||
		outcome.Workspace.Event.Classification.Sport.OtherName != "Underwater hockey" ||
		len(outcome.Workspace.Event.Classification.Tags) != 0 {
		t.Fatalf("Other sport = (%+v, %v)", outcome.Workspace.Event.Classification, err)
	}
	nonSport := createEventCommand("create-non-sport", "book-club-final")
	nonSport.Classification = competios.EventClassificationInput{Kind: competios.EventClassificationNonSport,
		Tags: []string{"Quiz", "board-games"}}
	outcome, err = service.CreateEvent(t.Context(), eventDeskCaller(), nonSport)
	if err != nil || outcome.Workspace.Event.Classification.Sport != nil ||
		len(outcome.Workspace.Event.Classification.Tags) != 2 {
		t.Fatalf("non-sport = (%+v, %v)", outcome.Workspace.Event.Classification, err)
	}
}
