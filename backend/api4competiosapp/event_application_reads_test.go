package api4competiosapp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type stubEventOwnerSpaces []EventOwnerSpace

func (s stubEventOwnerSpaces) ListEventOwnerSpaces(context.Context, api4competios.Principal) ([]EventOwnerSpace, error) {
	return append([]EventOwnerSpace(nil), s...), nil
}

type allowEventOrganiser struct{}

func (allowEventOrganiser) AuthorizeEventOrganiser(context.Context, contract4competios.CallerContext, competios.SpaceID) error {
	return nil
}

type appEnrollment struct{}

func (appEnrollment) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}

type appAdjudication struct{}

func (appAdjudication) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}

type appRulesets struct{}

func (appRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error { return nil }
func (appRulesets) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (appRulesets) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (appRulesets) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}

type appScheduling struct{}

func (appScheduling) CreateSchedulingRequest(_ context.Context, commandID string, _ competios.CompetitionID, _ competios.Contest, _ time.Time, _ time.Time, _ time.Time) (string, error) {
	return "schedule-" + commandID, nil
}
func (appScheduling) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}

type appExecutionProvider struct{}

func (appExecutionProvider) ProviderID() contract4competios.ProviderID { return "test-provider" }
func (appExecutionProvider) AdapterID() contract4competios.AdapterID   { return "test-adapter" }
func (appExecutionProvider) GameID() string                            { return "competios-offline" }
func (appExecutionProvider) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
func (appExecutionProvider) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "token", Method: "POST", Resource: "/game", ContentType: "application/json", RawBody: raw}, nil
}
func (appExecutionProvider) LaunchRawExecution(context.Context, contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	return contract4competios.ExecutionReceipt{}, nil
}

type appCreationAuthority struct{ now time.Time }

func (a appCreationAuthority) ReserveCompetitionCreation(
	_ context.Context,
	caller contract4competios.CallerContext,
	request competios.CompetitionCreationAuthorityRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	reservedAt := a.now.Add(-time.Second)
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: competios.CompetitionOrganiserIdentity{
			UserID: string(caller.Principal.ActorID), SpaceID: request.OwnerSpaceID, Role: "organiser", EvidenceID: "authority-evidence"},
		Reservation: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "create-" + request.CommandID, CommandID: request.CommandID,
			SubjectUserID: string(caller.Principal.ActorID), ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "space-revision", EvidenceID: "authority-evidence",
			ReservedAt: reservedAt, ExpiresAt: reservedAt.Add(time.Minute),
		},
	}, nil
}

func newApplicationEventHost(t *testing.T) *Application {
	t.Helper()
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return now })
	base, err := competios.NewService(repository, appEnrollment{}, nil, appAdjudication{}, appRulesets{}, appScheduling{}, &appExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := competios.NewCompetitionCreationService(base, appCreationAuthority{now: now}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	events, err := competios.NewEventService(repository, base, creation, allowEventOrganiser{}, nil, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	registrations, err := competios.NewEventRegistrationService(repository, repository, base, nil, allowEventOrganiser{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	attendance, err := competios.NewEventAttendanceService(repository, repository, base, nil, allowEventOrganiser{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	series, err := competios.NewEventSeriesService(events, repository, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return &Application{
		events: events, registrations: registrations, attendance: attendance, eventSeries: series,
		eventOwnerSpaces: stubEventOwnerSpaces{{SpaceID: "owner-space", Title: "Owner", SpaceType: "community"}},
	}
}

func TestApplicationCreatesPublishesAndRegistersThroughFacade(t *testing.T) {
	app := newApplicationEventHost(t)
	principal := api4competios.Principal{Subject: "organiser"}
	created, err := app.CreateEvent(t.Context(), principal, api4competios.CreateEventCommand{
		IdempotencyKey: "create-facade", OwnerSpaceID: "owner-space", Slug: "facade-games", Name: "Facade Games",
		Kind: "sport", SportKey: "tennis",
		PrimaryTournament: api4competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: string(competios.OrganiserScoredActivityKey), EntryKind: string(contract4competios.ParticipantIndividual),
			Format: "single-elimination", Capacity: 2, Admission: "open",
			Price: api4competios.ParticipationPriceInput{Currency: "EUR"}},
	})
	if err != nil || created.EventID == "" || created.Replayed {
		t.Fatalf("create = (%+v, %v)", created, err)
	}
	versions := map[string]int64{}
	for _, tournament := range created.Tournaments {
		versions[tournament.TournamentID] = tournament.Version
	}
	published, err := app.PublishEvent(t.Context(), principal, api4competios.PublishEventCommand{
		IdempotencyKey: "publish-facade", EventID: created.EventID, ExpectedEventVersion: created.Version,
		ExpectedTournamentVersions: versions})
	if err != nil || published.Status != "published" {
		t.Fatalf("publish = (%+v, %v)", published, err)
	}
	tournament := published.Tournaments[0]
	var last api4competios.TournamentMutationDTO
	for _, name := range []string{"Ada", "Bea"} {
		last, err = app.EnrollTournament(t.Context(), principal, api4competios.EnrollTournamentCommand{
			TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "enrol-" + name, EventID: published.EventID,
				TournamentID: tournament.TournamentID},
			ExpectedCompetitionVersion: tournament.CompetitionVersion,
			EntryID:                    "entry-" + name, ParticipantID: "participant-" + name,
			DisplayName: name, PublicDisplayName: true,
		})
		if err != nil {
			t.Fatalf("enrol %s = %v", name, err)
		}
		tournament = last.TournamentManageDTO
	}
	locked, err := app.LockTournamentEnrollment(t.Context(), principal, api4competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "lock-facade", EventID: published.EventID,
			TournamentID: tournament.TournamentID},
		ExpectedCompetitionVersion: tournament.CompetitionVersion,
		Policy:                     "admin",
		AdminOrder:                 []string{"entry-Ada", "entry-Bea"},
	})
	if err != nil {
		t.Fatalf("lock = (%+v, %v)", locked, err)
	}
	contestID := ""
	if len(locked.Contests) > 0 {
		contestID = locked.Contests[0].ContestID
	}
	if contestID == "" {
		t.Fatalf("locked draw missing contest: %+v", locked)
	}
	recorded, err := app.RecordTournamentResult(t.Context(), principal, api4competios.RecordTournamentResultCommand{
		TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "result-facade", EventID: published.EventID,
			TournamentID: tournament.TournamentID},
		ExpectedCompetitionVersion: locked.CompetitionVersion,
		ResultID:                   "res-facade", ContestID: contestID,
		Placements: []api4competios.PlacementInput{
			{EntryID: "entry-Ada", Rank: 1, Status: "finished"},
			{EntryID: "entry-Bea", Rank: 2, Status: "finished"},
		},
	})
	if err != nil {
		t.Fatalf("result = (%+v, %v)", recorded, err)
	}
	policies, err := app.SeriesScoringPolicies(t.Context())
	if err != nil || len(policies) == 0 {
		t.Fatalf("policies = (%d, %v)", len(policies), err)
	}
	if _, err = app.SportDescriptors(t.Context()); err != nil {
		t.Fatalf("sports = %v", err)
	}
	if _, err = app.EventOwnerSpaces(t.Context(), principal); err != nil {
		t.Fatalf("owner spaces = %v", err)
	}
	if _, err = app.PublicEvents(t.Context()); err != nil {
		t.Fatalf("public events = %v", err)
	}
	manageEvent, err := app.OrganiserEvent(t.Context(), principal, published.EventID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.OrganiserEventAtPath(t.Context(), principal, manageEvent.CanonicalPath); err != nil {
		t.Fatalf("organiser at path = %v", err)
	}
	series, err := app.CreateSeriesFromEvent(t.Context(), principal, api4competios.CreateSeriesFromEventCommand{
		IdempotencyKey: "convert-facade", EventID: manageEvent.EventID, ExpectedEventVersion: manageEvent.Version,
		Slug: "facade-cup", Name: "Facade Cup", ScoringPolicyID: policies[0].PolicyID, ScoringPolicyVersion: policies[0].Version,
		Edition: api4competios.SeriesEditionRouteInput{PathSegments: []string{"2026"}},
	})
	if err != nil || series.Series.Slug == "" {
		t.Fatalf("series = (%+v, %v)", series, err)
	}
	publicSeries, err := app.PublicEventSeries(t.Context(), series.Series.Slug)
	if err != nil || publicSeries.Slug != series.Series.Slug {
		t.Fatalf("public series = (%+v, %v)", publicSeries, err)
	}
	organiserSeries, err := app.OrganiserEventSeries(t.Context(), principal, series.Series.SeriesSpaceID)
	if err != nil || organiserSeries.SeriesSpaceID != series.Series.SeriesSpaceID {
		t.Fatalf("organiser series = (%+v, %v)", organiserSeries, err)
	}
	// A second completed Event on the same store attaches under the Series.
	created2, err := app.CreateEvent(t.Context(), principal, api4competios.CreateEventCommand{
		IdempotencyKey: "create-facade-2", OwnerSpaceID: "owner-space", Slug: "facade-winter", Name: "Facade Winter",
		Kind: "sport", SportKey: "tennis",
		PrimaryTournament: api4competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: string(competios.OrganiserScoredActivityKey), EntryKind: string(contract4competios.ParticipantIndividual),
			Format: "single-elimination", Capacity: 2, Admission: "open",
			Price: api4competios.ParticipationPriceInput{Currency: "EUR"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	versions2 := map[string]int64{}
	for _, row := range created2.Tournaments {
		versions2[row.TournamentID] = row.Version
	}
	published2, err := app.PublishEvent(t.Context(), principal, api4competios.PublishEventCommand{
		IdempotencyKey: "publish-facade-2", EventID: created2.EventID, ExpectedEventVersion: created2.Version,
		ExpectedTournamentVersions: versions2})
	if err != nil {
		t.Fatal(err)
	}
	t2 := published2.Tournaments[0]
	for _, name := range []string{"Ada", "Bea"} {
		enrolled, enrolErr := app.EnrollTournament(t.Context(), principal, api4competios.EnrollTournamentCommand{
			TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "enrol2-" + name, EventID: published2.EventID,
				TournamentID: t2.TournamentID},
			ExpectedCompetitionVersion: t2.CompetitionVersion, EntryID: "entry2-" + name, ParticipantID: "participant2-" + name,
			DisplayName: name, PublicDisplayName: true,
		})
		if enrolErr != nil {
			t.Fatal(enrolErr)
		}
		t2 = enrolled.TournamentManageDTO
	}
	locked2, err := app.LockTournamentEnrollment(t.Context(), principal, api4competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "lock-facade-2", EventID: published2.EventID,
			TournamentID: t2.TournamentID},
		ExpectedCompetitionVersion: t2.CompetitionVersion, Policy: "admin",
		AdminOrder: []string{"entry2-Ada", "entry2-Bea"},
	})
	if err != nil || len(locked2.Contests) == 0 {
		t.Fatalf("lock2 = (%+v, %v)", locked2, err)
	}
	if _, err = app.RecordTournamentResult(t.Context(), principal, api4competios.RecordTournamentResultCommand{
		TournamentDeskRef: api4competios.TournamentDeskRef{IdempotencyKey: "result-facade-2", EventID: published2.EventID,
			TournamentID: t2.TournamentID},
		ExpectedCompetitionVersion: locked2.CompetitionVersion, ResultID: "res-facade-2",
		ContestID: locked2.Contests[0].ContestID,
		Placements: []api4competios.PlacementInput{
			{EntryID: "entry2-Ada", Rank: 1, Status: "finished"},
			{EntryID: "entry2-Bea", Rank: 2, Status: "finished"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	manage2, err := app.OrganiserEvent(t.Context(), principal, published2.EventID)
	if err != nil {
		t.Fatal(err)
	}
	attached, err := app.AddEventToSeries(t.Context(), principal, api4competios.AddEventToSeriesCommand{
		IdempotencyKey: "attach-winter", SeriesSpaceID: series.Series.SeriesSpaceID,
		ExpectedSeriesVersion: series.Series.Version, EventID: manage2.EventID, ExpectedEventVersion: manage2.Version,
		Edition: api4competios.SeriesEditionRouteInput{PathSegments: []string{"winter"}},
	})
	if err != nil || len(attached.Series.Editions) < 2 {
		t.Fatalf("attach = (%+v, %v)", attached, err)
	}
	activities, err := app.TournamentActivityDescriptors(t.Context())
	if err != nil || len(activities) == 0 {
		t.Fatalf("activities = (%d, %v)", len(activities), err)
	}
	if len(series.Series.Editions) == 0 {
		t.Fatalf("series editions empty: %+v", series)
	}
	if _, err = app.PublicEventRoute(t.Context(), series.Series.Editions[0].CanonicalPath); err != nil {
		t.Fatalf("route = %v", err)
	}
	if eventDTO, err := app.PublicEvent(t.Context(), series.Series.Editions[0].CanonicalPath); err != nil || eventDTO.Slug == "" {
		t.Fatalf("public event = (%+v, %v)", eventDTO, err)
	}
	listed, err := app.OrganiserEvents(t.Context(), principal, "owner-space")
	if err != nil || len(listed) == 0 {
		t.Fatalf("organiser events = (%+v, %v)", listed, err)
	}
	if _, err = app.ScheduleTournamentContest(t.Context(), principal, api4competios.ScheduleTournamentContestCommand{}); err == nil {
		t.Fatal("empty schedule must fail")
	}
	if _, err = app.ConfirmTournamentSchedule(t.Context(), principal, api4competios.ConfirmTournamentScheduleCommand{}); err == nil {
		t.Fatal("empty confirm must fail")
	}
}

func TestSeriesApplicationFailsClosedWithoutCapability(t *testing.T) {
	app := &Application{}
	if _, err := app.SeriesScoringPolicies(t.Context()); err != api4competios.ErrInvalid {
		t.Fatalf("policies = %v", err)
	}
	if _, err := app.PublicEventSeries(t.Context(), "slug"); err != api4competios.ErrInvalid {
		t.Fatalf("public series = %v", err)
	}
	if _, err := app.OrganiserEventSeries(t.Context(), api4competios.Principal{Subject: "x"}, "space"); err != api4competios.ErrInvalid {
		t.Fatalf("organiser series = %v", err)
	}
	if _, err := app.CreateSeriesFromEvent(t.Context(), api4competios.Principal{Subject: "x"}, api4competios.CreateSeriesFromEventCommand{}); err != api4competios.ErrInvalid {
		t.Fatalf("create series = %v", err)
	}
	if _, err := app.AddEventToSeries(t.Context(), api4competios.Principal{Subject: "x"}, api4competios.AddEventToSeriesCommand{}); err != api4competios.ErrInvalid {
		t.Fatalf("add series = %v", err)
	}
}

func TestMapEventTournamentInputRejectsUnknownKinds(t *testing.T) {
	if _, err := mapEventTournamentInput(api4competios.EventTournamentInput{EntryKind: "squad"}); !errorsIsInvalid(err) {
		t.Fatalf("unknown entry kind = %v", err)
	}
	if _, err := mapEventTournamentInput(api4competios.EventTournamentInput{
		EntryKind: string(contract4competios.ParticipantIndividual),
		Price:     api4competios.ParticipationPriceInput{FulfilmentMode: "courier"},
	}); !errorsIsInvalid(err) {
		t.Fatalf("unknown fulfilment = %v", err)
	}
}

func errorsIsInvalid(err error) bool {
	return err != nil && err == api4competios.ErrInvalid
}

func TestApplicationAddTournamentBeforePublish(t *testing.T) {
	app := newApplicationEventHost(t)
	principal := api4competios.Principal{Subject: "organiser"}
	created, err := app.CreateEvent(t.Context(), principal, api4competios.CreateEventCommand{
		IdempotencyKey: "create-add", OwnerSpaceID: "owner-space", Slug: "add-games", Name: "Add Games",
		Kind: "sport", SportKey: "tennis",
		PrimaryTournament: api4competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: string(competios.OrganiserScoredActivityKey), EntryKind: string(contract4competios.ParticipantIndividual),
			Format: "single-elimination", Capacity: 8, Admission: "open",
			Price: api4competios.ParticipationPriceInput{Currency: "EUR"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	added, err := app.AddTournament(t.Context(), principal, api4competios.AddTournamentCommand{
		IdempotencyKey: "add-doubles", EventID: created.EventID, ExpectedEventVersion: created.Version,
		Tournament: api4competios.EventTournamentInput{Name: "Doubles", Slug: "doubles",
			ActivityKey: string(competios.OrganiserScoredActivityKey), EntryKind: string(contract4competios.ParticipantPair),
			Format: "single-elimination", Capacity: 8, Admission: "open",
			Price: api4competios.ParticipationPriceInput{Currency: "EUR"}},
	})
	if err != nil || len(added.Tournaments) != 2 {
		t.Fatalf("add = (%+v, %v)", added, err)
	}
}

func newCreateEventCommand(idempotencyKey, ownerSpaceID, slug, name string) api4competios.CreateEventCommand {
	return api4competios.CreateEventCommand{
		IdempotencyKey: idempotencyKey, OwnerSpaceID: ownerSpaceID, Slug: slug, Name: name,
		Kind: "sport", SportKey: "tennis",
		PrimaryTournament: api4competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: string(competios.OrganiserScoredActivityKey), EntryKind: string(contract4competios.ParticipantIndividual),
			Format: "single-elimination", Capacity: 2, Admission: "open",
			Price: api4competios.ParticipationPriceInput{Currency: "EUR"}},
	}
}

// TestApplicationCreateEventGatedByOwnerSpaceMembership drives CreateEvent
// through the real ManagedEventOwnerSpaceDirectory adapter (not the plain
// stub used elsewhere in this file), to exercise the founder ruling
// end-to-end within this repo's boundary: content management on a venue
// Space requires only "member", and a caller with no membership at all still
// fails closed. See
// spec/decisions/0009-venue-content-management-requires-member-role.md.
//
// The actual role-vs-caller matching is performed by the external spaceus
// module (contract4spaceus.ManagedSpaceDirectory), outside this repo; this
// test simulates its two relevant outcomes via the fake directory: it either
// returns the Space (any caller whose role passed the "member" filter — an
// employee holding plain "member", or a creator who also holds "member"
// alongside creator/owner/contributor) or returns nothing (a caller holding
// none of the requested roles, i.e. no membership).
func TestApplicationCreateEventGatedByOwnerSpaceMembership(t *testing.T) {
	// A caller who holds only "member" (any venue employee) gets the Space
	// listed and can create an Event against it.
	memberOnly := &managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{
		{SpaceID: "owner-space", Title: "Owner", SpaceType: "community"},
	}}
	memberDirectory, err := NewManagedEventOwnerSpaceDirectory(memberOnly)
	if err != nil {
		t.Fatal(err)
	}
	app := newApplicationEventHost(t)
	app.eventOwnerSpaces = memberDirectory
	member := api4competios.Principal{Subject: "member-employee"}

	spaces, err := app.EventOwnerSpaces(t.Context(), member)
	if err != nil || len(spaces) != 1 || spaces[0].SpaceID != "owner-space" {
		t.Fatalf("member-only listing = (%+v, %v)", spaces, err)
	}
	if !reflect.DeepEqual(memberOnly.roles, []string{"member"}) {
		t.Fatalf("member-only role filter = %+v, want [member]", memberOnly.roles)
	}
	if created, err := app.CreateEvent(t.Context(), member,
		newCreateEventCommand("create-member-only", "owner-space", "member-only-games", "Member Only Games"),
	); err != nil || created.EventID == "" {
		t.Fatalf("member-only create = (%+v, %v)", created, err)
	}

	// A Space creator, who holds member/creator/owner/contributor per
	// facade4spaceus.CreateSpace, is unaffected: still listed, still able to
	// create Events. Same directory response as the plain-member case above
	// because both hold "member" — the point under test is that creators keep
	// working, not that the adapter can tell the two apart (it cannot, and
	// must not: it forwards the caller's own listing, not their full role set).
	creatorOnly := &managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{
		{SpaceID: "owner-space", Title: "Owner", SpaceType: "community"},
	}}
	creatorDirectory, err := NewManagedEventOwnerSpaceDirectory(creatorOnly)
	if err != nil {
		t.Fatal(err)
	}
	app.eventOwnerSpaces = creatorDirectory
	creator := api4competios.Principal{Subject: "space-creator"}
	if created, err := app.CreateEvent(t.Context(), creator,
		newCreateEventCommand("create-creator", "owner-space", "creator-games", "Creator Games"),
	); err != nil || created.EventID == "" {
		t.Fatalf("creator create = (%+v, %v)", created, err)
	}

	// A caller with no membership of the Space at all gets nothing back, and
	// event creation fails closed rather than trusting the request body's
	// OwnerSpaceID.
	noMembership := &managedEventSpaceDirectoryFake{}
	outsiderDirectory, err := NewManagedEventOwnerSpaceDirectory(noMembership)
	if err != nil {
		t.Fatal(err)
	}
	app.eventOwnerSpaces = outsiderDirectory
	outsider := api4competios.Principal{Subject: "outsider"}
	if spaces, err := app.EventOwnerSpaces(t.Context(), outsider); err != nil || len(spaces) != 0 {
		t.Fatalf("no-membership listing = (%+v, %v)", spaces, err)
	}
	if _, err := app.CreateEvent(t.Context(), outsider,
		newCreateEventCommand("create-outsider", "owner-space", "outsider-games", "Outsider Games"),
	); !errors.Is(err, api4competios.ErrNotFound) {
		t.Fatalf("no-membership create = %v, want not found", err)
	}
}
