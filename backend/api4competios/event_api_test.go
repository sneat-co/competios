package api4competios

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type eventTransportApplication struct {
	*fakeApplication
	publicPath    string
	routePath     string
	managePath    string
	manageEventID string
	create        CreateEventCommand
	add           AddTournamentCommand
	publish       PublishEventCommand
	enroll        EnrollTournamentCommand
	lock          LockTournamentEnrollmentCommand
	schedule      ScheduleTournamentContestCommand
	confirm       ConfirmTournamentScheduleCommand
	result        RecordTournamentResultCommand
}

func (*eventTransportApplication) PublicEvents(context.Context) ([]EventDTO, error) {
	return []EventDTO{eventTransportPublic()}, nil
}
func (a *eventTransportApplication) PublicEventRoute(_ context.Context, path string) (EventRouteDTO, error) {
	a.routePath = path
	return EventRouteDTO{CanonicalPath: "/events/summer-games", Alias: path != "/events/summer-games"}, nil
}
func (a *eventTransportApplication) PublicEvent(_ context.Context, path string) (EventDTO, error) {
	a.publicPath = path
	return eventTransportPublic(), nil
}
func (a *eventTransportApplication) PublicTournament(_ context.Context, path string) (TournamentDetailDTO, error) {
	a.publicPath = path
	advanced, eliminated := true, false
	return TournamentDetailDTO{
		EventCanonicalPath: "/events/summer-games",
		Tournament:         eventTransportPublic().Tournaments[0],
		Matches: []TournamentMatchDTO{{Round: 3, RoundName: "Final", Position: 1, Status: "completed", SchedulingStatus: "confirmed", ScheduledAt: "2026-08-15T19:30:00Z", Participants: []TournamentMatchParticipantDTO{
			{DisplayName: "Contestant 1", Rank: 1, Result: "finished", Advanced: &advanced},
			{DisplayName: "Contestant 2", Rank: 2, Result: "finished", Advanced: &eliminated},
		}}},
		Champion: "Contestant 1",
	}, nil
}
func (*eventTransportApplication) SportDescriptors(context.Context) ([]SportDescriptorDTO, error) {
	return []SportDescriptorDTO{{Key: "other", LabelKey: "sportius.sport.other", AllowsOther: true}}, nil
}
func (*eventTransportApplication) TournamentActivityDescriptors(context.Context) ([]TournamentActivityDescriptorDTO, error) {
	return []TournamentActivityDescriptorDTO{{Key: "organiser-scored", Label: "Organiser-scored", Description: "Offline play", SupportedEntryKinds: []string{"individual", "pair", "team"}, SupportedFormats: []string{"single-elimination", "round-robin"}}}, nil
}
func (*eventTransportApplication) OrganiserEvents(context.Context, Principal, string) ([]EventManageDTO, error) {
	return []EventManageDTO{eventTransportManage()}, nil
}
func (a *eventTransportApplication) OrganiserEvent(_ context.Context, _ Principal, eventID string) (EventManageDTO, error) {
	a.manageEventID = eventID
	return eventTransportManage(), nil
}
func (a *eventTransportApplication) OrganiserEventAtPath(_ context.Context, _ Principal, path string) (EventManageDTO, error) {
	a.managePath = path
	return eventTransportManage(), nil
}
func (*eventTransportApplication) EventOwnerSpaces(context.Context, Principal) ([]EventOwnerSpaceDTO, error) {
	return []EventOwnerSpaceDTO{{SpaceID: "space-1", Title: "Games Room", SpaceType: "team"}}, nil
}
func (a *eventTransportApplication) CreateEvent(_ context.Context, _ Principal, command CreateEventCommand) (EventMutationDTO, error) {
	a.create = command
	return EventMutationDTO{EventManageDTO: eventTransportManage(), Replayed: true}, nil
}
func (a *eventTransportApplication) AddTournament(_ context.Context, _ Principal, command AddTournamentCommand) (EventMutationDTO, error) {
	a.add = command
	return EventMutationDTO{EventManageDTO: eventTransportManage()}, nil
}
func (a *eventTransportApplication) PublishEvent(_ context.Context, _ Principal, command PublishEventCommand) (EventMutationDTO, error) {
	a.publish = command
	return EventMutationDTO{EventManageDTO: eventTransportManage()}, nil
}
func (a *eventTransportApplication) EnrollTournament(_ context.Context, _ Principal, command EnrollTournamentCommand) (TournamentMutationDTO, error) {
	a.enroll = command
	return TournamentMutationDTO{TournamentManageDTO: eventTransportManage().Tournaments[0], Replayed: true}, nil
}
func (a *eventTransportApplication) LockTournamentEnrollment(_ context.Context, _ Principal, command LockTournamentEnrollmentCommand) (TournamentMutationDTO, error) {
	a.lock = command
	return TournamentMutationDTO{TournamentManageDTO: eventTransportManage().Tournaments[0]}, nil
}
func (a *eventTransportApplication) ScheduleTournamentContest(_ context.Context, _ Principal, command ScheduleTournamentContestCommand) (TournamentMutationDTO, error) {
	a.schedule = command
	return TournamentMutationDTO{TournamentManageDTO: eventTransportManage().Tournaments[0]}, nil
}
func (a *eventTransportApplication) ConfirmTournamentSchedule(_ context.Context, _ Principal, command ConfirmTournamentScheduleCommand) (TournamentMutationDTO, error) {
	a.confirm = command
	return TournamentMutationDTO{TournamentManageDTO: eventTransportManage().Tournaments[0]}, nil
}
func (a *eventTransportApplication) RecordTournamentResult(_ context.Context, _ Principal, command RecordTournamentResultCommand) (TournamentMutationDTO, error) {
	a.result = command
	return TournamentMutationDTO{TournamentManageDTO: eventTransportManage().Tournaments[0]}, nil
}

func eventTransportPublic() EventDTO {
	tournament := TournamentDTO{Slug: "main", CanonicalPath: "/events/summer-games/tournaments/main", Name: "Main",
		ActivityKey: "organiser-scored", EntryKind: "individual", Format: "single-elimination", Capacity: 8,
		Admission: "open", Lifecycle: "published", Status: "enrolling", Version: 2, CompetitionVersion: 3,
		Price: ParticipationPriceDTO{OfferID: "offer-1", OfferVersion: 1, AmountMinor: 2500, Currency: "EUR",
			ChargeBasis: "per_entry", OfferChecksum: "sha256:abc", FulfilmentMode: "book-online"}}
	return EventDTO{Slug: "summer-games", CanonicalPath: "/events/summer-games", Name: "Summer Games", Kind: "sport", Sport: "tennis", Status: "published", Version: 2, Tournaments: []TournamentDTO{tournament}}
}

func eventTransportManage() EventManageDTO {
	public := eventTransportPublic()
	tournament := TournamentManageDTO{TournamentDTO: public.Tournaments[0], TournamentID: "trn-main",
		CompetitionID: "competition-1", Entries: []EntryDeskDTO{}, Waitlist: []EntryDeskDTO{}, Contests: []ContestDeskDTO{}}
	return EventManageDTO{Slug: public.Slug, CanonicalPath: public.CanonicalPath, Name: public.Name, Kind: public.Kind,
		Sport: public.Sport, Status: public.Status, Version: public.Version, SpaceID: "space-1",
		EventID: "evt-summer", PrimaryTournamentID: "trn-main", Tournaments: []TournamentManageDTO{tournament}}
}

func eventTransportFixture() (*eventTransportApplication, http.Handler) {
	application := &eventTransportApplication{fakeApplication: &fakeApplication{}}
	handler := Handler(Config{Application: application, BearerVerifier: &fakeBearer{}, AppCheckMode: AppCheckRequired, AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: &fakeLimiter{}})
	return application, handler
}

func TestEventHTTPKeepsPublicProjectionRedactedAndColdManageProtected(t *testing.T) {
	application, handler := eventTransportFixture()
	routeToken := base64.RawURLEncoding.EncodeToString([]byte("/competitions/summer-games"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/event-routes/"+routeToken, nil))
	if w.Code != http.StatusOK || application.routePath != "/competitions/summer-games" || w.Body.String() != "{\"canonicalPath\":\"/events/summer-games\",\"alias\":true}\n" || strings.Contains(w.Body.String(), "happeningID") || strings.Contains(w.Body.String(), "competitionID") {
		t.Fatalf("public Event route = %d %s path=%q", w.Code, w.Body.String(), application.routePath)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/event-routes/"+base64.URLEncoding.EncodeToString([]byte("/competitions/summer-games")), nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("padded public Event route token = %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/events/summer-games", nil))
	if w.Code != http.StatusOK || application.publicPath != "/events/summer-games" || strings.Contains(w.Body.String(), "happeningID") || strings.Contains(w.Body.String(), "competitionID") {
		t.Fatalf("public event = %d %s path=%q", w.Code, w.Body.String(), application.publicPath)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/events/summer-games/tournaments/main", nil))
	if w.Code != http.StatusOK || application.publicPath != "/events/summer-games/tournaments/main" || !strings.Contains(w.Body.String(), `"eventCanonicalPath":"/events/summer-games"`) || !strings.Contains(w.Body.String(), `"roundName":"Final"`) || !strings.Contains(w.Body.String(), `"advanced":false`) || !strings.Contains(w.Body.String(), `"champion":"Contestant 1"`) {
		t.Fatalf("public tournament = %d %s path=%q", w.Code, w.Body.String(), application.publicPath)
	}
	if strings.Contains(w.Body.String(), "entryID") || strings.Contains(w.Body.String(), "contestID") || strings.Contains(w.Body.String(), "competitionID") || strings.Contains(w.Body.String(), "happeningID") || strings.Contains(w.Body.String(), "publicDisplayName") {
		t.Fatalf("public tournament leaked internal authority: %s", w.Body.String())
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte("/events/summer-games"))
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/organiser/event-paths/"+encoded, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous cold manage = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/event-paths/"+encoded, ""))
	if w.Code != http.StatusOK || application.managePath != "/events/summer-games" || !strings.Contains(w.Body.String(), `"competitionID":"competition-1"`) || w.Header().Get("Cache-Control") != privateCache {
		t.Fatalf("protected cold manage = %d %s path=%q", w.Code, w.Body.String(), application.managePath)
	}
}

func TestEventHTTPMapsCreateAndVersionFencedDeskCommands(t *testing.T) {
	application, handler := eventTransportFixture()
	request := func(path, key, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := protectedRequest(http.MethodPost, path, body)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := request("/v1/organiser/events", "create-event-001", `{"expectedVersion":0,"ownerSpaceID":"space-1","slug":"summer-games","name":"Summer Games","kind":"sport","sportKey":"tennis","primaryTournament":{"name":"Main","slug":"main","activityKey":"organiser-scored","entryKind":"individual","format":"single-elimination","capacity":8,"admission":"open"}}`)
	if w.Code != http.StatusCreated || w.Header().Get("Idempotency-Replayed") != "true" || application.create.OwnerSpaceID != "space-1" {
		t.Fatalf("create = %d %s command=%+v", w.Code, w.Body.String(), application.create)
	}
	segment := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	w = request("/v1/organiser/events/"+segment("evt-summer")+"/tournaments", "add-tournament-001", `{"expectedEventVersion":2,"name":"Doubles","slug":"doubles","activityKey":"organiser-scored","entryKind":"pair","format":"round-robin","capacity":8,"admission":"open","price":{"amountMinor":2500,"currency":"EUR","fulfilmentMode":"book-online"}}`)
	if w.Code != http.StatusCreated || application.add.EventID != "evt-summer" || application.add.ExpectedEventVersion != 2 || application.add.Tournament.EntryKind != "pair" || application.add.Tournament.Price.AmountMinor != 2500 {
		t.Fatalf("add tournament = %d %s command=%+v", w.Code, w.Body.String(), application.add)
	}
	w = request("/v1/organiser/events/"+segment("evt-summer")+"/publish", "publish-001", `{"expectedEventVersion":2,"expectedTournamentVersions":{"trn-main":2}}`)
	if w.Code != http.StatusOK || application.publish.EventID != "evt-summer" || application.publish.ExpectedEventVersion != 2 || application.publish.ExpectedTournamentVersions["trn-main"] != 2 {
		t.Fatalf("publish = %d %s command=%+v", w.Code, w.Body.String(), application.publish)
	}
	base := "/v1/organiser/events/" + segment("evt-summer") + "/tournaments/" + segment("trn-main")
	w = request(base+"/entries", "enroll-001", `{"expectedCompetitionVersion":3,"entryID":"player-1","participantID":"person-1","displayName":"Ada","publicDisplayName":true}`)
	if w.Code != http.StatusCreated || w.Header().Get("Idempotency-Replayed") != "true" || application.enroll.ExpectedCompetitionVersion != 3 || application.enroll.EventID != "evt-summer" || application.enroll.TournamentID != "trn-main" || !application.enroll.PublicDisplayName {
		t.Fatalf("enroll = %d %s command=%+v", w.Code, w.Body.String(), application.enroll)
	}
	w = request(base+"/lock", "lock-001", `{"expectedCompetitionVersion":4,"policy":"admin","adminOrder":["player-1"]}`)
	if w.Code != http.StatusOK || application.lock.ExpectedCompetitionVersion != 4 || len(application.lock.AdminOrder) != 1 {
		t.Fatalf("lock = %d %s command=%+v", w.Code, w.Body.String(), application.lock)
	}
	w = request(base+"/contests/"+segment("contest-1")+"/schedule", "schedule-001", `{"expectedCompetitionVersion":5,"windowStartsAt":"2026-08-16T18:00:00Z","windowEndsAt":"2026-08-16T20:00:00Z","deadlineAt":"2026-08-16T19:00:00Z"}`)
	if w.Code != http.StatusOK || application.schedule.ContestID != "contest-1" || application.schedule.ExpectedCompetitionVersion != 5 {
		t.Fatalf("schedule = %d %s command=%+v", w.Code, w.Body.String(), application.schedule)
	}
	w = request(base+"/contests/"+segment("contest-1")+"/schedule-confirmation", "confirm-001", `{"expectedCompetitionVersion":7,"startsAt":"2026-08-16T18:30:00Z"}`)
	if w.Code != http.StatusOK || application.confirm.ExpectedCompetitionVersion != 7 {
		t.Fatalf("confirm = %d %s command=%+v", w.Code, w.Body.String(), application.confirm)
	}
	w = request(base+"/contests/"+segment("contest-1")+"/result", "result-001", `{"expectedCompetitionVersion":8,"resultID":"result-1","placements":[{"entryID":"player-1","rank":1,"status":"finished"},{"entryID":"player-2","rank":2,"status":"finished"}]}`)
	if w.Code != http.StatusOK || application.result.ResultID != "result-1" || len(application.result.Placements) != 2 {
		t.Fatalf("result = %d %s command=%+v", w.Code, w.Body.String(), application.result)
	}
	bad := request(base+"/lock", "lock-002", `{"expectedCompetitionVersion":4,"policy":"admin","authority":"browser"}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("browser authority field accepted = %d %s", bad.Code, bad.Body.String())
	}
	padded := request("/v1/organiser/events/"+base64.URLEncoding.EncodeToString([]byte("evt/summer"))+"/tournaments", "add-001", `{"expectedEventVersion":1}`)
	if padded.Code != http.StatusNotFound {
		t.Fatalf("non-canonical padded opaque ID accepted = %d %s", padded.Code, padded.Body.String())
	}
}
