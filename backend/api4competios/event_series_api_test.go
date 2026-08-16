package api4competios

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type seriesTransportApplication struct {
	*eventTransportApplication
	publicSlug    string
	manageSeries  string
	createCommand CreateSeriesFromEventCommand
	addCommand    AddEventToSeriesCommand
}

func (*seriesTransportApplication) SeriesScoringPolicies(context.Context) ([]SeriesScoringPolicyDTO, error) {
	return []SeriesScoringPolicyDTO{{PolicyID: "none", Version: 1},
		{PolicyID: "placement-3-1", Version: 1, PlacementPoints: []int64{3, 1}}}, nil
}

func (a *seriesTransportApplication) PublicEventSeries(_ context.Context, slug string) (EventSeriesDTO, error) {
	a.publicSlug = slug
	manage := seriesTransportManage()
	return EventSeriesDTO{Slug: manage.Slug, CanonicalPath: manage.CanonicalPath, Name: manage.Name,
		Status: manage.Status, Version: manage.Version, ScoringPolicy: manage.ScoringPolicy,
		Editions: []SeriesEditionDTO{manage.Editions[0].SeriesEditionDTO}}, nil
}

func (a *seriesTransportApplication) OrganiserEventSeries(_ context.Context, _ Principal, seriesSpaceID string) (EventSeriesManageDTO, error) {
	a.manageSeries = seriesSpaceID
	return seriesTransportManage(), nil
}

func (a *seriesTransportApplication) CreateSeriesFromEvent(_ context.Context, _ Principal, command CreateSeriesFromEventCommand) (EventSeriesMutationDTO, error) {
	a.createCommand = command
	return EventSeriesMutationDTO{Series: seriesTransportManage(), Event: eventTransportManage(), Replayed: true}, nil
}

func (a *seriesTransportApplication) AddEventToSeries(_ context.Context, _ Principal, command AddEventToSeriesCommand) (EventSeriesMutationDTO, error) {
	a.addCommand = command
	return EventSeriesMutationDTO{Series: seriesTransportManage(), Event: eventTransportManage()}, nil
}

func seriesTransportManage() EventSeriesManageDTO {
	edition := SeriesEditionManageDTO{SeriesEditionDTO: SeriesEditionDTO{
		CanonicalPath: "/events/summer-cup/2026", SupersededPath: "/events/summer-games",
		SeasonKey: "2026", SeasonLabel: "2026", PathSegments: []string{"2026"},
		TotalsDisposition: "seeded-first-edition"}, EventID: "evt-summer"}
	return EventSeriesManageDTO{Slug: "summer-cup", CanonicalPath: "/events/summer-cup", Name: "Summer Cup",
		Status: "public", Version: 1, SeriesSpaceID: "srs-summer", SpaceID: "space-1",
		ScoringPolicy: SeriesScoringPolicyRefDTO{PolicyID: "placement-3-1", Version: 1},
		Editions:      []SeriesEditionManageDTO{edition},
		Standings:     []SeriesStandingDTO{{ParticipantID: "person-1", Points: 3}}}
}

func seriesTransportFixture() (*seriesTransportApplication, http.Handler) {
	application := &seriesTransportApplication{eventTransportApplication: &eventTransportApplication{fakeApplication: &fakeApplication{}}}
	handler := Handler(Config{Application: application, BearerVerifier: &fakeBearer{}, AppCheckMode: AppCheckRequired,
		AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: &fakeLimiter{}})
	return application, handler
}

// TestSeriesHTTPKeepsThePublicPageFreeOfIdentity proves the anonymous Series
// page answers its editions without the Series Space, the Event or the
// participant identities its organiser desk needs.
func TestSeriesHTTPKeepsThePublicPageFreeOfIdentity(t *testing.T) {
	application, handler := seriesTransportFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/event-series/summer-cup", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || application.publicSlug != "summer-cup" ||
		!strings.Contains(body, `"canonicalPath":"/events/summer-cup"`) ||
		!strings.Contains(body, `"supersededPath":"/events/summer-games"`) {
		t.Fatalf("public Series = %d %s slug=%q", w.Code, body, application.publicSlug)
	}
	if strings.Contains(body, "seriesSpaceID") || strings.Contains(body, "eventID") ||
		strings.Contains(body, "participantID") || strings.Contains(body, "spaceID") {
		t.Fatalf("public Series leaked internal identity: %s", body)
	}
	// The organiser desk is not reachable without authentication.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/organiser/series/"+base64.RawURLEncoding.EncodeToString([]byte("srs-summer")), nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous Series desk = %d %s", w.Code, w.Body.String())
	}
}

// TestSeriesHTTPMapsTheTwoConversionCommands proves both organiser commands
// reach the application with their version fences and their explicit
// season-or-segments choice intact, and that the Event desk still owns every
// other /organiser/events path.
func TestSeriesHTTPMapsTheTwoConversionCommands(t *testing.T) {
	application, handler := seriesTransportFixture()
	segment := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	request := func(method, path, key, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := protectedRequest(method, path, body)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := request(http.MethodGet, "/v1/organiser/series-scoring-policies", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"placementPoints":[3,1]`) {
		t.Fatalf("scoring catalogue = %d %s", w.Code, w.Body.String())
	}
	w = request(http.MethodPost, "/v1/organiser/events/"+segment("evt-summer")+"/series", "convert-001",
		`{"expectedEventVersion":2,"slug":"summer-cup","name":"Summer Cup","scoringPolicyID":"placement-3-1","scoringPolicyVersion":1,"edition":{"seasonKey":"2026","seasonLabel":"2026","pathSegments":["2026"]}}`)
	command := application.createCommand
	if w.Code != http.StatusCreated || w.Header().Get("Idempotency-Replayed") != "true" ||
		command.EventID != "evt-summer" || command.ExpectedEventVersion != 2 || command.Slug != "summer-cup" ||
		command.ScoringPolicyID != "placement-3-1" || command.ScoringPolicyVersion != 1 ||
		command.Edition.SeasonKey != "2026" || len(command.Edition.PathSegments) != 1 {
		t.Fatalf("create Series = %d %s command=%+v", w.Code, w.Body.String(), command)
	}
	if !strings.Contains(w.Body.String(), `"series":{`) || !strings.Contains(w.Body.String(), `"event":{`) {
		t.Fatalf("conversion answered without both aggregates: %s", w.Body.String())
	}
	w = request(http.MethodPost, "/v1/organiser/series/"+segment("srs-summer")+"/editions", "add-edition-001",
		`{"expectedSeriesVersion":1,"eventID":"evt-winter","expectedEventVersion":3,"edition":{"pathSegments":["2025"]}}`)
	addition := application.addCommand
	if w.Code != http.StatusCreated || addition.SeriesSpaceID != "srs-summer" || addition.ExpectedSeriesVersion != 1 ||
		addition.EventID != "evt-winter" || addition.ExpectedEventVersion != 3 ||
		addition.Edition.SeasonKey != "" || len(addition.Edition.PathSegments) != 1 {
		t.Fatalf("add edition = %d %s command=%+v", w.Code, w.Body.String(), addition)
	}
	// A conversion command carries the durable idempotency key or it does not
	// run at all: a retried organiser click may not convert twice.
	if unkeyed := request(http.MethodPost, "/v1/organiser/events/"+segment("evt-summer")+"/series", "",
		`{"expectedEventVersion":2,"slug":"summer-cup","name":"Summer Cup"}`); unkeyed.Code != http.StatusBadRequest {
		t.Fatalf("unkeyed conversion = %d %s", unkeyed.Code, unkeyed.Body.String())
	}
	// The Series router claims only the conversion paths.
	if publish := request(http.MethodPost, "/v1/organiser/events/"+segment("evt-summer")+"/publish", "publish-001",
		`{"expectedEventVersion":2,"expectedTournamentVersions":{"trn-main":2}}`); publish.Code != http.StatusOK {
		t.Fatalf("Event desk after Series routing = %d %s", publish.Code, publish.Body.String())
	}
	w = request(http.MethodGet, "/v1/organiser/series/"+segment("srs-summer"), "", "")
	if w.Code != http.StatusOK || application.manageSeries != "srs-summer" ||
		!strings.Contains(w.Body.String(), `"participantID":"person-1"`) {
		t.Fatalf("Series desk = %d %s id=%q", w.Code, w.Body.String(), application.manageSeries)
	}
}
