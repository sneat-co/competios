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
	publicPath string
	routePath  string
	managePath string
	create     CreateEventCommand
	enroll     EnrollTournamentCommand
	lock       LockTournamentEnrollmentCommand
	schedule   ScheduleTournamentContestCommand
	confirm    ConfirmTournamentScheduleCommand
	result     RecordTournamentResultCommand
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
func (*eventTransportApplication) OrganiserEvent(context.Context, Principal, string, string) (EventManageDTO, error) {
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
func (*eventTransportApplication) AddTournament(context.Context, Principal, AddTournamentCommand) (EventMutationDTO, error) {
	return EventMutationDTO{EventManageDTO: eventTransportManage()}, nil
}
func (*eventTransportApplication) PublishEvent(context.Context, Principal, PublishEventCommand) (EventMutationDTO, error) {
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
	tournament := TournamentDTO{Slug: "main", CanonicalPath: "/events/summer-games/tournaments/main", Name: "Main", ActivityKey: "organiser-scored", EntryKind: "individual", Format: "single-elimination", Capacity: 8, Admission: "open", Lifecycle: "published", Status: "enrolling", Version: 2, CompetitionVersion: 3}
	return EventDTO{Slug: "summer-games", CanonicalPath: "/events/summer-games", Name: "Summer Games", Kind: "sport", Sport: "tennis", Status: "published", Version: 2, Tournaments: []TournamentDTO{tournament}}
}

func eventTransportManage() EventManageDTO {
	public := eventTransportPublic()
	tournament := TournamentManageDTO{TournamentDTO: public.Tournaments[0], HappeningID: "tournament-1", CompetitionID: "competition-1", Entries: []EntryDeskDTO{}, Waitlist: []EntryDeskDTO{}, Contests: []ContestDeskDTO{}}
	return EventManageDTO{Slug: public.Slug, CanonicalPath: public.CanonicalPath, Name: public.Name, Kind: public.Kind, Sport: public.Sport, Status: public.Status, Version: public.Version, SpaceID: "space-1", HappeningID: "edition-1", Tournaments: []TournamentManageDTO{tournament}}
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
	base := "/v1/organiser/events/" + segment("space/1") + "/" + segment("edition/1") + "/tournaments/" + segment("tournament/1")
	w = request(base+"/entries", "enroll-001", `{"expectedCompetitionVersion":3,"entryID":"player-1","participantID":"person-1","displayName":"Ada","publicDisplayName":true}`)
	if w.Code != http.StatusCreated || w.Header().Get("Idempotency-Replayed") != "true" || application.enroll.ExpectedCompetitionVersion != 3 || application.enroll.SpaceID != "space/1" || application.enroll.EditionHappeningID != "edition/1" || application.enroll.TournamentHappeningID != "tournament/1" || !application.enroll.PublicDisplayName {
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
	padded := request("/v1/organiser/events/"+base64.URLEncoding.EncodeToString([]byte("space/1"))+"/"+segment("edition/1")+"/tournaments", "add-001", `{"expectedEditionVersion":1}`)
	if padded.Code != http.StatusNotFound {
		t.Fatalf("non-canonical padded opaque ID accepted = %d %s", padded.Code, padded.Body.String())
	}
}
