package api4competios

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// answerTo sends one request with a valid credential and a valid key, and
// returns the status and the closed error code, if any.
func answerTo(t *testing.T, handler http.Handler, method, target, body string, edits ...func(*http.Request)) (int, string) {
	t.Helper()
	r := protectedRequest(method, target, body)
	r.Header.Set("Idempotency-Key", "refusal-key-0001")
	for _, edit := range edits {
		edit(r)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var refusal struct {
		Error struct{ Code string }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refusal) // a list answer has no error code
	return w.Code, refusal.Error.Code
}

func dropKey(r *http.Request)     { r.Header.Del("Idempotency-Key") }
func plainText(r *http.Request)   { r.Header.Set("Content-Type", "text/plain") }
func opaque(value string) string  { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
func emptyPath(r *http.Request)   { r.URL = &url.URL{} }
func percentPath(r *http.Request) { r.URL.Path = "/v1/public/%" }

func TestTransportRefusals(t *testing.T) {
	t.Parallel()
	const applications = "/v1/series/crcc/creator-applications"
	const offline = "/v1/series/crcc/editions/season-1/offline"
	event := "/v1/organiser/events/" + opaque("evt-1")
	desk := event + "/tournaments/" + opaque("trn-1")
	contest := desk + "/contests/" + opaque("contest-1")
	for name, test := range map[string]struct {
		method, target, body string
		edit                 func(*http.Request)
		status               int
		code                 string
	}{
		"options":                         {method: http.MethodOptions, target: "/v1/public/catalogue", status: 405, code: "method_not_allowed"},
		"other version":                   {target: "/v2/public/catalogue", status: 404, code: "not_found"},
		"too short":                       {target: "/v1/public", status: 404, code: "not_found"},
		"no path":                         {target: "/", edit: emptyPath, status: 404, code: "not_found"},
		"empty segment":                   {target: "/v1//catalogue", status: 404, code: "not_found"},
		"double-escaped segment":          {target: "/", edit: percentPath, status: 404, code: "not_found"},
		"workspace query":                 {target: "/v1/series/crcc/editions/season-1/organiser-operations?x=1", status: 400, code: "invalid_request"},
		"unknown operation":               {method: http.MethodPost, target: "/v1/series/crcc/editions/season-1/organiser-operations/erase", body: `{}`, status: 404, code: "not_found"},
		"unknown commitment":              {method: http.MethodPost, target: applications + "/creator-1/commitments/season-1/forget", body: `{}`, status: 404, code: "not_found"},
		"unparsable queue query":          {target: applications + "?cursor=%zz", status: 400, code: "invalid_request"},
		"two audience metrics":            {method: http.MethodPost, target: applications, body: strings.Replace(validSubmitJSON(), "monthly-views", "followers", 1), status: 400, code: "invalid_request"},
		"command query":                   {method: http.MethodPost, target: applications + "?x=1", body: validSubmitJSON(), status: 400, code: "invalid_request"},
		"body is not JSON":                {method: http.MethodPost, target: applications, body: validSubmitJSON(), edit: plainText, status: 415, code: "unsupported_media_type"},
		"two JSON values":                 {method: http.MethodPost, target: applications, body: validSubmitJSON() + `{}`, status: 400, code: "invalid_request"},
		"unknown offline route":           {method: http.MethodPost, target: offline + "/contests/contest-1/erase", body: `{}`, status: 404, code: "not_found"},
		"unknown public event":            {target: "/v1/public/events/a/b/c/d/e/f", status: 404, code: "not_found"},
		"reserved tournament":             {target: "/v1/public/events/summer/tournaments/tournaments", status: 404, code: "not_found"},
		"short event route":               {target: "/v1/public/event-routes/" + opaque("/"), status: 404, code: "not_found"},
		"event route with query":          {target: "/v1/public/event-routes/" + opaque("/events?x"), status: 404, code: "not_found"},
		"registration of a non-slug":      {target: "/v1/public/events/summer/registration-draft/Main", status: 404, code: "not_found"},
		"organiser path is not absolute":  {target: "/v1/organiser/event-paths/" + opaque("events"), status: 404, code: "not_found"},
		"organiser path is not base64":    {target: "/v1/organiser/event-paths/!!", status: 404, code: "not_found"},
		"organiser path query":            {target: "/v1/organiser/event-paths/" + opaque("/events/summer") + "?x=1", status: 404, code: "not_found"},
		"unknown desk route":              {method: http.MethodPost, target: event + "/erase", body: `{}`, status: 404, code: "not_found"},
		"create without key":              {method: http.MethodPost, target: "/v1/organiser/events", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"tournament without key":          {method: http.MethodPost, target: event + "/tournaments", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"publish without key":             {method: http.MethodPost, target: event + "/publish", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"entry without key":               {method: http.MethodPost, target: desk + "/entries", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"lock without key":                {method: http.MethodPost, target: desk + "/lock", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"schedule without key":            {method: http.MethodPost, target: contest + "/schedule", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"confirmation without key":        {method: http.MethodPost, target: contest + "/schedule-confirmation", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"result without key":              {method: http.MethodPost, target: contest + "/result", body: `{}`, edit: dropKey, status: 400, code: "invalid_request"},
		"desk body with an unknown field": {method: http.MethodPost, target: event + "/publish", body: `{"spaceID":"s"}`, status: 400, code: "invalid_request"},
	} {
		application, _, handler := organiserRoutingFixture()
		status, code := answerTo(t, handler, cmp.Or(test.method, http.MethodGet), test.target, test.body, func(r *http.Request) {
			if test.edit != nil {
				test.edit(r)
			}
		})
		if status != test.status || code != test.code {
			t.Errorf("%s: answered %d %q, want %d %q", name, status, code, test.status, test.code)
		}
		if len(application.calls)+application.organiserEventCalls+application.organiserAtPathCalls+application.organiserEventsCalls != 0 {
			t.Errorf("%s: a refused request reached the application: %v", name, application.calls)
		}
	}
}

func TestSeriesAndRegistrationRefusals(t *testing.T) {
	t.Parallel()
	registrations, registrationHandler := registrationTransportFixture()
	series, seriesHandler := seriesTransportFixture()
	for name, test := range map[string]struct {
		handler              http.Handler
		method, target, body string
		edit                 func(*http.Request)
		status               int
	}{
		"registrations of no event":   {registrationHandler, http.MethodGet, "/v1/participant/registrations", "", plainText, 400},
		"unknown registration route":  {registrationHandler, http.MethodGet, "/v1/participant/registrations/a/b", "", plainText, 404},
		"registration without key":    {registrationHandler, http.MethodPost, "/v1/participant/registrations", `{}`, dropKey, 400},
		"registration of a non-slug":  {registrationHandler, http.MethodGet, "/v1/public/events/summer/registration-draft/Main", "", plainText, 404},
		"conversion without key":      {seriesHandler, http.MethodPost, "/v1/organiser/events/" + opaque("evt-1") + "/series", `{}`, dropKey, 400},
		"added edition without key":   {seriesHandler, http.MethodPost, "/v1/organiser/series/" + opaque("series-1") + "/editions", `{}`, dropKey, 400},
		"unknown series route":        {seriesHandler, http.MethodGet, "/v1/organiser/series/" + opaque("series-1") + "/erase", "", plainText, 404},
		"scoring policies with query": {seriesHandler, http.MethodGet, "/v1/organiser/series-scoring-policies?x=1", "", plainText, 404},
	} {
		if status, code := answerTo(t, test.handler, test.method, test.target, test.body, test.edit); status != test.status || code == "" {
			t.Errorf("%s: answered %d %q, want %d", name, status, code, test.status)
		}
	}
	if registrations.draftPath != "" || registrations.listedEventID != "" || registrations.submitted.EventID != "" {
		t.Errorf("a refused request reached the registration application: %+v", registrations)
	}
	if series.manageSeries != "" || series.createCommand.IdempotencyKey != "" || series.addCommand.IdempotencyKey != "" {
		t.Errorf("a refused request reached the Series application: %+v", series)
	}
}

func TestRoutesAreUnavailableWithoutTheirCapability(t *testing.T) {
	t.Parallel()
	_, _, _, _, _, bare := fixture()
	_, _, events := organiserRoutingFixture()
	for _, test := range []struct {
		handler        http.Handler
		method, target string
	}{
		{Handler(Config{}), http.MethodGet, "/v1/public/catalogue"},
		{Handler(Config{Application: &fakeApplication{}}), http.MethodGet, "/v1/series/crcc/creator-applications"},
		{bare, http.MethodGet, "/v1/public/events"},
		{bare, http.MethodGet, "/v1/public/event-routes/" + opaque("/events/summer")},
		{bare, http.MethodGet, "/v1/public/event-series/summer"},
		{bare, http.MethodGet, "/v1/public/events/summer/registration-draft/main"},
		{bare, http.MethodGet, "/v1/participant/registrations?eventID=evt-1"},
		{bare, http.MethodGet, "/v1/organiser/series-scoring-policies"},
		{events, http.MethodGet, "/v1/organiser/events/" + opaque("evt-1") + "/attendance"},
	} {
		if status, code := answerTo(t, test.handler, test.method, test.target, ""); status != http.StatusServiceUnavailable || code != "unavailable" {
			t.Errorf("%s: answered %d %q", test.target, status, code)
		}
	}
}

type listingEventApplication struct{ *organiserRoutingApplication }

func (listingEventApplication) PublicEvents(context.Context) ([]EventDTO, error) {
	return []EventDTO{{Slug: "listed-event"}}, nil
}
func (listingEventApplication) SportDescriptors(context.Context) ([]SportDescriptorDTO, error) {
	return []SportDescriptorDTO{{Key: "listed-sport"}}, nil
}
func (listingEventApplication) TournamentActivityDescriptors(context.Context) ([]TournamentActivityDescriptorDTO, error) {
	return nil, ErrInvalid
}

func TestPublicEventCollections(t *testing.T) {
	t.Parallel()
	handler := Handler(Config{Application: listingEventApplication{}})
	for target, want := range map[string]string{
		"/v1/public/events":                      "listed-event",
		"/v1/public/events/sport-descriptors":    "listed-sport",
		"/v1/public/events/activity-descriptors": "invalid_request",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: answered %d %s, want %s", target, w.Code, w.Body, want)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/v1/public/events", nil))
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != publicCache {
		t.Errorf("HEAD answered %d %q %v", w.Code, w.Body, w.Header())
	}
}

func TestAuthenticationPortFailures(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		breakPort func(*fakeClientKey, *fakeLimiter)
		status    int
		code      string
	}{
		"unknown client": {func(c *fakeClientKey, _ *fakeLimiter) { c.err = errors.New("no client") }, 403, "forbidden"},
		"broken limiter": {func(_ *fakeClientKey, l *fakeLimiter) { l.err = errors.New("limiter down") }, 503, "unavailable"},
		"over the limit": {func(_ *fakeClientKey, l *fakeLimiter) { l.err = ErrRateLimited }, 429, "rate_limited"},
	} {
		app, _, _, client, limiter, handler := fixture()
		test.breakPort(client, limiter)
		status, code := answerTo(t, handler, http.MethodGet, "/v1/series/crcc/creator-applications/me", "")
		if status != test.status || code != test.code || len(app.calls) != 0 {
			t.Errorf("%s: answered %d %q calls=%v", name, status, code, app.calls)
		}
	}
}

func TestApplicationErrorsMapToClosedCodes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		err               error
		protected, public int
		code, publicCode  string
	}{
		{ErrNotFound, 404, 404, "not_found", "not_found"},
		{ErrUnauthorized, 401, 404, "unauthorized", "not_found"},
		{ErrForbidden, 403, 404, "forbidden", "not_found"},
		{ErrConflict, 409, 409, "conflict", "conflict"},
		{ErrStale, 412, 412, "stale_version", "stale_version"},
		{ErrInvalid, 400, 400, "invalid_request", "invalid_request"},
		{errors.New("secret detail"), 500, 500, "unavailable", "unavailable"},
	} {
		for _, protected := range []bool{true, false} {
			status, code := test.public, test.publicCode
			if protected {
				status, code = test.protected, test.code
			}
			w := httptest.NewRecorder()
			writeApplicationError(w, test.err, protected)
			if w.Code != status || strings.TrimSpace(w.Body.String()) != `{"error":{"code":"`+code+`"}}` {
				t.Errorf("%v protected=%t: answered %d %s", test.err, protected, w.Code, w.Body)
			}
		}
	}
}

func TestProductionRejectsAnUnknownAppCheckMode(t *testing.T) {
	t.Parallel()
	_, err := ProductionHandler(Config{Application: productionReadyApplication{&fakeApplication{}}, BearerVerifier: &fakeBearer{},
		AppCheckMode: "sometimes", AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: &fakeLimiter{}})
	if err == nil || err.Error() != "api4competios: invalid app check mode" {
		t.Errorf("err=%v", err)
	}
}

func TestPublicDatesJSON(t *testing.T) {
	t.Parallel()
	for want, dates := range map[string]PublicDatesDTO{
		`"not-announced"`:                                 {NotAnnounced: true, StartsAt: "2027-01-01"},
		`{"startsAt":"2027-01-01"}`:                       {StartsAt: "2027-01-01"},
		`{"startsAt":"2027-01-01","endsAt":"2027-02-01"}`: {StartsAt: "2027-01-01", EndsAt: "2027-02-01"},
	} {
		if got, err := json.Marshal(dates); err != nil || string(got) != want {
			t.Errorf("got %s err=%v, want %s", got, err, want)
		}
	}
}
