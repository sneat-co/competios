package api4competios

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// organiserRoutingApplication is a routing-focused EventApplication fake
// local to this file. It layers call recording on top of fakeApplication
// (reused, not redefined) so serveEventOwnerSpaces and serveOrganiserEvents
// dispatch can be observed directly. It intentionally does not touch
// eventTransportApplication in event_api_test.go — a sibling task owns
// protected_routing_test.go in this same package/directory.
type organiserRoutingApplication struct {
	*fakeApplication

	ownerSpacesCalls int

	organiserEventsCalls   int
	organiserEventsSpaceID string

	organiserEventCalls int
	organiserEventID    string

	organiserAtPathCalls int
	organiserAtPathPath  string

	// notFound, when set, makes OrganiserEvent report ErrNotFound for every
	// eventID -- used to prove the transport cannot distinguish "exists but
	// caller does not own its Space" from "does not exist at all".
	notFound bool
}

func (*organiserRoutingApplication) PublicEvents(context.Context) ([]EventDTO, error) {
	return nil, nil
}
func (*organiserRoutingApplication) PublicEventRoute(context.Context, string) (EventRouteDTO, error) {
	return EventRouteDTO{}, nil
}
func (*organiserRoutingApplication) PublicEvent(context.Context, string) (EventDTO, error) {
	return EventDTO{}, nil
}
func (*organiserRoutingApplication) PublicTournament(context.Context, string) (TournamentDetailDTO, error) {
	return TournamentDetailDTO{}, nil
}
func (*organiserRoutingApplication) SportDescriptors(context.Context) ([]SportDescriptorDTO, error) {
	return nil, nil
}
func (*organiserRoutingApplication) TournamentActivityDescriptors(context.Context) ([]TournamentActivityDescriptorDTO, error) {
	return nil, nil
}
func (a *organiserRoutingApplication) OrganiserEvents(_ context.Context, _ Principal, spaceID string) ([]EventManageDTO, error) {
	a.organiserEventsCalls++
	a.organiserEventsSpaceID = spaceID
	return []EventManageDTO{{EventID: "evt-1", SpaceID: spaceID, Slug: "summer-games", Name: "Summer Games", Kind: "sport", Status: "published"}}, nil
}
func (a *organiserRoutingApplication) OrganiserEvent(_ context.Context, _ Principal, eventID string) (EventManageDTO, error) {
	a.organiserEventCalls++
	a.organiserEventID = eventID
	if a.notFound {
		return EventManageDTO{}, ErrNotFound
	}
	return EventManageDTO{EventID: eventID, Slug: "summer-games", Name: "Summer Games", Kind: "sport", Status: "published"}, nil
}
func (a *organiserRoutingApplication) OrganiserEventAtPath(_ context.Context, _ Principal, path string) (EventManageDTO, error) {
	a.organiserAtPathCalls++
	a.organiserAtPathPath = path
	return EventManageDTO{}, nil
}
func (a *organiserRoutingApplication) EventOwnerSpaces(context.Context, Principal) ([]EventOwnerSpaceDTO, error) {
	a.ownerSpacesCalls++
	return []EventOwnerSpaceDTO{{SpaceID: "space-1", Title: "Games Room", SpaceType: "team"}}, nil
}
func (*organiserRoutingApplication) CreateEvent(context.Context, Principal, CreateEventCommand) (EventMutationDTO, error) {
	return EventMutationDTO{}, nil
}
func (*organiserRoutingApplication) AddTournament(context.Context, Principal, AddTournamentCommand) (EventMutationDTO, error) {
	return EventMutationDTO{}, nil
}
func (*organiserRoutingApplication) PublishEvent(context.Context, Principal, PublishEventCommand) (EventMutationDTO, error) {
	return EventMutationDTO{}, nil
}
func (*organiserRoutingApplication) EnrollTournament(context.Context, Principal, EnrollTournamentCommand) (TournamentMutationDTO, error) {
	return TournamentMutationDTO{}, nil
}
func (*organiserRoutingApplication) LockTournamentEnrollment(context.Context, Principal, LockTournamentEnrollmentCommand) (TournamentMutationDTO, error) {
	return TournamentMutationDTO{}, nil
}
func (*organiserRoutingApplication) ScheduleTournamentContest(context.Context, Principal, ScheduleTournamentContestCommand) (TournamentMutationDTO, error) {
	return TournamentMutationDTO{}, nil
}
func (*organiserRoutingApplication) ConfirmTournamentSchedule(context.Context, Principal, ConfirmTournamentScheduleCommand) (TournamentMutationDTO, error) {
	return TournamentMutationDTO{}, nil
}
func (*organiserRoutingApplication) RecordTournamentResult(context.Context, Principal, RecordTournamentResultCommand) (TournamentMutationDTO, error) {
	return TournamentMutationDTO{}, nil
}

// organiserRoutingFixture builds a Handler wired to organiserRoutingApplication
// with its own fakeLimiter, so tests can assert exactly which rate-limit
// route a request recorded.
func organiserRoutingFixture() (*organiserRoutingApplication, *fakeLimiter, http.Handler) {
	application := &organiserRoutingApplication{fakeApplication: &fakeApplication{}}
	limiter := &fakeLimiter{}
	handler := Handler(Config{Application: application, BearerVerifier: &fakeBearer{}, AppCheckMode: AppCheckRequired, AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: limiter})
	return application, limiter, handler
}

// Regression: serveEventOwnerSpaces (event_api.go) must resolve the caller's
// owning Spaces on GET /v1/organiser/event-spaces, return them privately
// cached, and record the route under its own closed rate-limit template. If
// this regresses, an organiser could be locked out of their own event list
// (wrong status/empty body) or the rate limiter could start bucketing on a
// caller-controlled path (leaking/aliasing quota across organisers).
func TestServeEventOwnerSpacesHappyPath(t *testing.T) {
	application, limiter, handler := organiserRoutingFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/event-spaces", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if application.ownerSpacesCalls != 1 {
		t.Fatalf("EventOwnerSpaces calls=%d", application.ownerSpacesCalls)
	}
	if w.Header().Get("Cache-Control") != privateCache {
		t.Fatalf("cache-control=%q", w.Header().Get("Cache-Control"))
	}
	want := `[{"spaceID":"space-1","title":"Games Room","spaceType":"team"}]` + "\n"
	if w.Body.String() != want {
		t.Fatalf("body=%s", w.Body.String())
	}
	if len(limiter.requests) != 1 || limiter.requests[0].Route != "organiser.event-spaces" {
		t.Fatalf("limiter requests=%+v", limiter.requests)
	}
}

// Regression: an unauthenticated caller must never reach EventOwnerSpaces --
// authenticate() has to fail closed before any application lookup, or a
// missing/forged bearer would leak which Spaces a caller does not actually
// own.
func TestServeEventOwnerSpacesAuthFailure(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/organiser/event-spaces", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if application.ownerSpacesCalls != 0 {
		t.Fatalf("EventOwnerSpaces called on unauthenticated request: calls=%d", application.ownerSpacesCalls)
	}
}

// Regression: only GET is accepted on /v1/organiser/event-spaces. A method
// guard regression here would let a POST slip through to the application
// layer, which has no handler contract for a write on this route.
func TestServeEventOwnerSpacesWrongMethod(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodPost, "/v1/organiser/event-spaces", ""))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"method_not_allowed"`) {
		t.Fatalf("body=%s", w.Body.String())
	}
	if application.ownerSpacesCalls != 0 {
		t.Fatalf("EventOwnerSpaces called on rejected method: calls=%d", application.ownerSpacesCalls)
	}
}

// Regression: GET /v1/organiser/events?spaceID=... (serveOrganiserEvents,
// event_api.go) must pass the caller-supplied spaceID straight through to
// OrganiserEvents, and must reject any query shape other than exactly one
// valid spaceID value. A validation regression here is exactly how cross-
// tenant leakage through organiser paging would happen: an extra or missing
// query parameter silently ignored, or an empty/invalid spaceID reaching the
// application layer instead of being rejected at the transport.
func TestServeOrganiserEventsSpaceScopedList(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/events?spaceID=space-1", ""))
	if w.Code != http.StatusOK || application.organiserEventsSpaceID != "space-1" || application.organiserEventsCalls != 1 {
		t.Fatalf("status=%d spaceID=%q calls=%d body=%s", w.Code, application.organiserEventsSpaceID, application.organiserEventsCalls, w.Body.String())
	}

	for _, query := range []string{
		"?spaceID=space-1&extra=1", // too many params
		"?spaceID=",                // empty value fails validOpaqueTransportValue
		"?extra=1",                 // missing spaceID entirely
	} {
		before := application.organiserEventsCalls
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/events"+query, ""))
		if w.Code != http.StatusBadRequest || application.organiserEventsCalls != before {
			t.Fatalf("query=%q status=%d calls=%d", query, w.Code, application.organiserEventsCalls)
		}
	}
}

// Regression: GET /v1/organiser/events/{opaqueID} must decode the opaque
// Event ID and dispatch to OrganiserEvent (the single-Event-by-ID route,
// distinct from OrganiserEvents the list and OrganiserEventAtPath the public
// path lookup). A dispatch regression here would either call the wrong
// application method or leak the raw base64 segment instead of the decoded
// Event ID.
func TestServeOrganiserEventsSingleByOpaqueID(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	token := base64.RawURLEncoding.EncodeToString([]byte("evt-summer"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/events/"+token, ""))
	if w.Code != http.StatusOK || application.organiserEventID != "evt-summer" || application.organiserEventCalls != 1 {
		t.Fatalf("status=%d eventID=%q calls=%d body=%s", w.Code, application.organiserEventID, application.organiserEventCalls, w.Body.String())
	}
	if application.organiserAtPathCalls != 0 {
		t.Fatalf("OrganiserEventAtPath unexpectedly called: calls=%d", application.organiserAtPathCalls)
	}
}

// Regression: an Event ID segment that is not canonical base64.RawURLEncoding
// (e.g. padded / alphabet-shifted base64.URLEncoding output) must be rejected
// as not_found before any application dispatch. Accepting non-canonical
// encodings would open a second, unaudited path to the same aggregate ID and
// undermine the "one canonical opaque segment" invariant validOpaquePathSegment
// exists to enforce.
func TestServeOrganiserEventsRejectsNonCanonicalOpaqueID(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	padded := base64.URLEncoding.EncodeToString([]byte("evt/summer"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/events/"+padded, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"not_found"`) {
		t.Fatalf("body=%s", w.Body.String())
	}
	if application.organiserEventCalls != 0 || application.organiserAtPathCalls != 0 {
		t.Fatalf("application dispatched on non-canonical ID: eventCalls=%d atPathCalls=%d", application.organiserEventCalls, application.organiserAtPathCalls)
	}
}

// Regression: this is the leak the plan calls out by name -- a caller who
// owns no Space must not learn whether an Event exists. From the transport's
// perspective OrganiserEvent returning ErrNotFound is the ONLY signal
// available for both "the Event exists but the caller does not own its
// Space" and "the Event does not exist at all". This test proves
// serveOrganiserEvents/writeApplicationError produce byte-identical
// status+body for two different opaque IDs under that condition. If someone
// later "improves" one of those cases (e.g. adds detail for an existing-but-
// unowned Event), this test fails and catches the leak.
func TestServeOrganiserEventNotFoundResponseIsIndistinguishable(t *testing.T) {
	application, _, handler := organiserRoutingFixture()
	application.notFound = true

	existsButUnowned := base64.RawURLEncoding.EncodeToString([]byte("evt-owned-by-someone-else"))
	doesNotExist := base64.RawURLEncoding.EncodeToString([]byte("evt-does-not-exist"))

	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, protectedRequest(http.MethodGet, "/v1/organiser/events/"+existsButUnowned, ""))
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, protectedRequest(http.MethodGet, "/v1/organiser/events/"+doesNotExist, ""))

	if w1.Code != http.StatusNotFound || w2.Code != http.StatusNotFound {
		t.Fatalf("status1=%d status2=%d", w1.Code, w2.Code)
	}
	if w1.Body.String() != w2.Body.String() {
		t.Fatalf("bodies diverge: %q vs %q", w1.Body.String(), w2.Body.String())
	}
	if application.organiserEventCalls != 2 {
		t.Fatalf("OrganiserEvent calls=%d", application.organiserEventCalls)
	}
}

// Regression: when c.Application does not implement EventApplication, both
// serveEventOwnerSpaces and serveOrganiserEvents must fail closed with 503
// rather than falling through to a nil-interface panic or a misleading
// not_found. Guards against a wiring regression that would surface as a
// crash or a wrong-shaped error in production instead of an obvious
// "unavailable".
func TestServeOrganiserRoutesUnavailableWithoutEventApplication(t *testing.T) {
	handler := Handler(Config{Application: &fakeApplication{}, BearerVerifier: &fakeBearer{}, AppCheckMode: AppCheckRequired, AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: &fakeLimiter{}})

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/event-spaces", ""))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("event-spaces status=%d body=%s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/organiser/events?spaceID=space-1", ""))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("events status=%d body=%s", w.Code, w.Body.String())
	}
}
