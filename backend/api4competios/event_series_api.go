package api4competios

import "net/http"

// servePublicEventSeries answers the anonymous Series page. The frontend route
// is the Series canonical path /events/:seriesSlug; this endpoint is addressed
// by the slug alone so it can never be confused with the Event at a path of the
// same shape.
func servePublicEventSeries(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) != 2 || p[0] != "event-series" || !validSlug(p[1]) {
		return false
	}
	application, ok := c.Application.(EventSeriesApplication)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	value, err := application.PublicEventSeries(r.Context(), p[1])
	if err != nil {
		writeApplicationError(w, err, false)
		return true
	}
	writePublicJSON(w, r, value, "")
	return true
}

// serveOrganiserSeries routes the two Series conversion commands and the
// organiser Series desk. A Series is named by its own Series Space ID in one
// opaque segment; an Event by its own Event ID. Neither is derived from the
// other, and the scoring catalogue is a read of Competios-owned definitions.
func serveOrganiserSeries(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if !organiserSeriesRoute(p) {
		return false
	}
	application, ok := c.Application.(EventSeriesApplication)
	if !ok || c.BearerVerifier == nil || c.ClientKeyResolver == nil || c.RateLimiter == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	principal, _, authenticated := authenticate(c, w, r, "organiser.series")
	if !authenticated {
		return true
	}
	var value any
	var err error
	status := http.StatusOK
	switch {
	case r.Method == http.MethodGet && len(p) == 2 && p[1] == "series-scoring-policies" && r.URL.RawQuery == "":
		value, err = application.SeriesScoringPolicies(r.Context())
	case r.Method == http.MethodGet && len(p) == 3 && p[1] == "series" && validOpaquePathSegment(p[2]) && r.URL.RawQuery == "":
		value, err = application.OrganiserEventSeries(r.Context(), principal, decodeOpaquePathSegment(p[2]))
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "series" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body createSeriesFromEventBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.CreateSeriesFromEvent(r.Context(), principal, CreateSeriesFromEventCommand{
			IdempotencyKey: r.Header.Get("Idempotency-Key"), EventID: decodeOpaquePathSegment(p[2]),
			ExpectedEventVersion: body.ExpectedEventVersion, Slug: body.Slug, Name: body.Name,
			ScoringPolicyID: body.ScoringPolicyID, ScoringPolicyVersion: body.ScoringPolicyVersion,
			Edition: body.Edition})
		status = http.StatusCreated
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "series" && validOpaquePathSegment(p[2]) && p[3] == "editions" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body addEventToSeriesBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.AddEventToSeries(r.Context(), principal, AddEventToSeriesCommand{
			IdempotencyKey: r.Header.Get("Idempotency-Key"), SeriesSpaceID: decodeOpaquePathSegment(p[2]),
			ExpectedSeriesVersion: body.ExpectedSeriesVersion, EventID: body.EventID,
			ExpectedEventVersion: body.ExpectedEventVersion, Edition: body.Edition})
		status = http.StatusCreated
	default:
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		} else {
			writeError(w, http.StatusNotFound, "not_found")
		}
		return true
	}
	if err != nil {
		writeApplicationError(w, err, true)
		return true
	}
	writePrivateJSON(w, status, value)
	return true
}

// organiserSeriesRoute claims only the conversion routes. The Event desk owns
// every other /organiser/events path, so the two routers cannot both answer one
// request.
func organiserSeriesRoute(p []string) bool {
	if len(p) < 2 || p[0] != "organiser" {
		return false
	}
	switch {
	case len(p) == 2 && p[1] == "series-scoring-policies":
		return true
	case p[1] == "series":
		return true
	case len(p) == 4 && p[1] == "events" && p[3] == "series":
		return true
	default:
		return false
	}
}
