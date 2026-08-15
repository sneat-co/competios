package api4competios

import (
	"net/http"
	"strings"
)

// servePublicRegistrationDraft answers the signed-out register screen. The
// selection lives in the path rather than a body because this is a GET that
// writes nothing: it is anonymously cacheable, and there is no state behind it
// for a caller to discover.
func servePublicRegistrationDraft(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	marker := registrationDraftMarker(p)
	if marker < 0 {
		return false
	}
	application, ok := c.Application.(EventRegistrationApplication)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	value, err := application.PublicRegistrationDraft(r.Context(), "/"+strings.Join(p[:marker], "/"), p[marker+1:])
	if err != nil {
		writeApplicationError(w, err, false)
		return true
	}
	writePublicJSON(w, r, value, "")
	return true
}

// registrationDraftMarker locates the segment separating the Event path from
// the chosen Tournament slugs, and refuses more slugs than one umbrella
// registration may ever carry.
func registrationDraftMarker(path []string) int {
	for index, segment := range path {
		if segment != registrationDraftSegment {
			continue
		}
		slugs := path[index+1:]
		if len(slugs) < 1 || len(slugs) > maxRegistrationDraftSlugs || !publicEventPathSegments(path[:index]) {
			return -1
		}
		for _, slug := range slugs {
			if !validSlug(slug) {
				return -1
			}
		}
		return index
	}
	return -1
}

// maxRegistrationDraftSlugs mirrors the domain's cap on one umbrella command.
// Bounding the route as well keeps an oversized selection from reaching the
// service at all.
const maxRegistrationDraftSlugs = 2

// registrationDraftSegment is reserved: reservedEventPathSegment refuses it as
// an Event slug, so this route can never shadow a real Event.
const registrationDraftSegment = "registration-draft"

// serveParticipantRegistrations routes the authenticated half. A registration
// is addressed by its own umbrella idempotency key, which is what makes the
// resume request identical to the submit that created it.
func serveParticipantRegistrations(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) < 2 || p[0] != "participant" || p[1] != "registrations" {
		return false
	}
	application, ok := c.Application.(EventRegistrationApplication)
	if !ok || c.BearerVerifier == nil || c.ClientKeyResolver == nil || c.RateLimiter == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	principal, _, authenticated := authenticate(c, w, r, "participant.registrations")
	if !authenticated {
		return true
	}
	var value any
	var err error
	switch {
	case r.Method == http.MethodPost && len(p) == 2 && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body SubmitRegistrationCommand
		if !decodeBody(w, r, &body) {
			return true
		}
		body.IdempotencyKey = r.Header.Get("Idempotency-Key")
		value, err = application.SubmitEventRegistration(r.Context(), principal, body)
	case r.Method == http.MethodGet && len(p) == 2:
		eventID := r.URL.Query().Get("eventID")
		if len(r.URL.Query()) != 1 || !validOpaqueTransportValue(eventID) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		value, err = application.ParticipantRegistrations(r.Context(), principal, eventID)
	case r.Method == http.MethodGet && len(p) == 3 && validOpaquePathSegment(p[2]) && r.URL.RawQuery == "":
		value, err = application.ParticipantRegistration(r.Context(), principal, decodeOpaquePathSegment(p[2]))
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
	writePrivateJSON(w, http.StatusOK, value)
	return true
}
