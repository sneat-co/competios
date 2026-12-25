package competios_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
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
	t.Parallel()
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
	t.Parallel()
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
		if workspace.Tournament.Lifecycle != competios.EventLifecyclePublished || workspace.EventCanonicalPath != "/events/summer-games" {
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

// TestOneEventMixesAFreeAndAPaidTournamentOffer is the offer-boundary AC in the
// shape it is written: a free individual draw beside a paid team draw under one
// Event. The prices belong to the Tournaments, so there is nothing to aggregate
// at the Event and each draw carries its own offer identity.
func TestOneEventMixesAFreeAndAPaidTournamentOffer(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	service, _, _ := newEventDesk(t, now)
	free := createEventCommand("create-mixed", "club-open")
	free.Primary.Price = competios.ParticipationOfferInput{Currency: "EUR"}
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), free)
	if err != nil {
		t.Fatal(err)
	}
	added, err := service.AddTournament(t.Context(), eventDeskCaller(), competios.AddTournamentCommand{
		CommandID: "add-team", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 1,
		Tournament: competios.EventTournamentInput{Name: "Team", Slug: "team", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantTeam, Format: "round-robin", Capacity: 4, Admission: "open",
			Price: competios.ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	offers := map[string]competios.Tournament{}
	for _, workspace := range added.Workspace.Tournaments {
		offers[workspace.Tournament.Slug] = workspace.Tournament
	}
	singles, team := offers["singles"], offers["team"]
	if !singles.Price.IsFree() || singles.FulfilmentMode != contract4competios.RegistrationFulfilmentDirect {
		t.Fatalf("free draw = %+v mode=%q", singles.Price, singles.FulfilmentMode)
	}
	if team.Price.AmountMinor != 2500 || team.Price.Currency != "EUR" ||
		team.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline {
		t.Fatalf("paid draw = %+v mode=%q", team.Price, team.FulfilmentMode)
	}
	// Separate offer identities, so accepting one draw's offer can never be
	// matched against the other's.
	if singles.Price.OfferID == team.Price.OfferID || singles.Price.OfferChecksum == team.Price.OfferChecksum {
		t.Fatalf("offer identities collide: free=%+v paid=%+v", singles.Price, team.Price)
	}
	// Per Entry is what makes the team price charged once whatever the roster
	// size: a team enrols as one Entry.
	if team.Price.ChargeBasis != contract4competios.ChargeBasisPerEntry ||
		team.ParticipantKind != contract4competios.ParticipantTeam {
		t.Fatalf("team offer basis = %q kind=%q", team.Price.ChargeBasis, team.ParticipantKind)
	}
	// The Event itself must carry no price at all. Serialising it is the only
	// check that stays honest if somebody later adds an aggregate field.
	encoded, err := json.Marshal(added.Workspace.Event)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"price", "amountMinor", "currency", "offerID"} {
		if bytes.Contains(bytes.ToLower(encoded), bytes.ToLower([]byte(banned))) {
			t.Fatalf("the Event aggregate carries %q: %s", banned, encoded)
		}
	}
}

// TestCreateEventRefusesUnauthorisedOrIncoherentCommands keeps the refusals at
// the service boundary rather than leaving them to a repository to notice.
func TestCreateEventRefusesUnauthorisedOrIncoherentCommands(t *testing.T) {
	t.Parallel()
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
		// The public register screen lives at this segment of the Event path,
		// so an Event named for it would shadow every draft below it.
		{name: "slug reserved by the register route", mutate: func(command *competios.CreateEventCommand) {
			command.Slug = "registration-draft"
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
	t.Parallel()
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

// TestMigrateLegacyCompetitionWrapsWithoutTouchingHistory covers the migration
// AC. A Competition that already carries entries, a seeded bracket and its own
// audit trail gains Event and Tournament wrappers over the very same record:
// nothing is copied, re-keyed or replayed, and the legacy public path becomes an
// alias that preserves the visibility it already had.
func TestMigrateLegacyCompetitionWrapsWithoutTouchingHistory(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	creation := newProtectedCompetitionCreationService(t, repository, &competitionCreationAuthority{now: now}, now)
	base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewEventService(repository, base, creation, &eventOrganiserAuthorizer{}, nil, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	// The legacy record is built through the pre-Event API, exactly as the
	// deployed data was.
	_, legacy, err := base.CreateCompetition(t.Context(), "create-legacy", competios.NewCompetitionInput{
		ID: "legacy-cup", Name: "Legacy Cup", OwnerSpaceID: "owner-space", GameID: "competios-offline",
		RulesetVersion: "organiser-scored-v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = base.Enroll(t.Context(), legacy.ID, "enrol-"+string(id), competios.Entry{ID: id,
			ParticipantID: competios.ParticipantID("player-" + string(id)), Kind: competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{ActorUserID: "player-" + string(id), ActorRole: "self",
				EvidenceID: string(id), AcceptedAt: now}}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = base.LockEnrollment(t.Context(), legacy.ID, "lock-legacy", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, now); err != nil {
		t.Fatal(err)
	}
	before, err := base.GetCompetition(t.Context(), legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	command := competios.MigrateLegacyCompetitionCommand{CommandID: "migrate-legacy-cup",
		ExpectedCompetitionVersion: before.Version, CompetitionID: legacy.ID, EventSlug: "legacy-cup",
		EventName: "Legacy Cup", TournamentSlug: "main", TournamentName: "Main Draw",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		LegacyAliases: []competios.LegacyRouteAlias{{Path: "/competitions/legacy-cup",
			CanonicalPath: "/events/legacy-cup", Visibility: competios.VisibilityPublic}},
	}
	migrated, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command)
	if err != nil || migrated.Replayed || len(migrated.Workspace.Tournaments) != 1 {
		t.Fatalf("migrate = (%+v, %v)", migrated, err)
	}
	wrapper := migrated.Workspace.Tournaments[0].Tournament
	// The wrapper points at the original Competition rather than a copy, and
	// the Event adopts that Tournament as its primary.
	if wrapper.CompetitionID != legacy.ID || migrated.Workspace.Event.PrimaryTournamentID != wrapper.ID {
		t.Fatalf("wrapper mapping = competition=%q primary=%q", wrapper.CompetitionID, migrated.Workspace.Event.PrimaryTournamentID)
	}
	// History is the point of the AC: same version, same entries, same audit
	// trail after the migration as before it.
	after, err := base.GetCompetition(t.Context(), legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version || len(after.Entries) != len(before.Entries) ||
		len(after.ProcessedCommands) != len(before.ProcessedCommands) || len(after.Stages) != len(before.Stages) {
		t.Fatalf("migration mutated the Competition: before=%+v after=%+v", before, after)
	}
	if migrated.Receipt.TargetVisibility != competios.VisibilityPublic ||
		len(migrated.Receipt.LegacyAliases) != 1 || migrated.Receipt.LegacyAliases[0].Path != "/competitions/legacy-cup" {
		t.Fatalf("migration receipt = %+v", migrated.Receipt)
	}
	// The wrapper is born a draft, so the legacy record is not republished
	// under its new route until an organiser says so.
	if migrated.Workspace.Event.Lifecycle != competios.EventLifecycleDraft {
		t.Fatalf("migrated Event lifecycle = %q", migrated.Workspace.Event.Lifecycle)
	}
	if _, err = service.PublicEvent(t.Context(), "/events/legacy-cup"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("public read of a migrated draft = %v", err)
	}
	replay, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command)
	if err != nil || !replay.Replayed || replay.Workspace.Event.ID != migrated.Workspace.Event.ID {
		t.Fatalf("migration replay = (%+v, %v)", replay, err)
	}
	// A second, differently-named wrapper over the same Competition would break
	// the 1:1 mapping, so it is refused rather than remapped.
	second := command
	second.CommandID = "migrate-legacy-cup-again"
	second.EventSlug = "legacy-cup-two"
	second.LegacyAliases = []competios.LegacyRouteAlias{{Path: "/competitions/legacy-cup",
		CanonicalPath: "/events/legacy-cup-two", Visibility: competios.VisibilityPublic}}
	if _, err = service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), second); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("second wrapper over one Competition = %v", err)
	}
}

// TestOtherSportCarriesFreeTextAndNonSportCarriesTags proves the two
// classification shapes are both reachable and stay mutually exclusive.
func TestOtherSportCarriesFreeTextAndNonSportCarriesTags(t *testing.T) {
	t.Parallel()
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
