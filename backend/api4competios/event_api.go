package api4competios

import (
	"encoding/base64"
	"net/http"
	"strings"
	"unicode/utf8"
)

func servePublicEvents(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) == 0 || p[0] != "events" {
		return false
	}
	application, ok := c.Application.(EventApplication)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	var value any
	var err error
	switch {
	case len(p) == 1:
		value, err = application.PublicEvents(r.Context())
	case len(p) == 2 && p[1] == "sport-descriptors":
		value, err = application.SportDescriptors(r.Context())
	case len(p) == 2 && p[1] == "activity-descriptors":
		value, err = application.TournamentActivityDescriptors(r.Context())
	case publicTournamentPathSegments(p):
		value, err = application.PublicTournament(r.Context(), "/"+strings.Join(p, "/"))
	case publicEventPathSegments(p):
		value, err = application.PublicEvent(r.Context(), "/"+strings.Join(p, "/"))
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return true
	}
	if err != nil {
		writeApplicationError(w, err, false)
		return true
	}
	writePublicJSON(w, r, value, "")
	return true
}

func publicEventPathSegments(path []string) bool {
	if len(path) < 2 || len(path) > 5 || path[0] != "events" {
		return false
	}
	for _, segment := range path[1:] {
		if !validSlug(segment) || reservedEventPathSegment(segment) {
			return false
		}
	}
	return true
}

func publicTournamentPathSegments(path []string) bool {
	if len(path) < 4 || len(path) > 7 || path[0] != "events" || path[len(path)-2] != "tournaments" {
		return false
	}
	if slug := path[len(path)-1]; !validSlug(slug) || reservedEventPathSegment(slug) {
		return false
	}
	return publicEventPathSegments(path[:len(path)-2])
}

// reservedEventPathSegment mirrors the domain rule of the same name: these
// words address nested resources, so no Event or Tournament may be named one.
// The transport repeats it rather than importing the domain because this
// package is deliberately free of Competios business types.
func reservedEventPathSegment(segment string) bool {
	switch segment {
	case "tournaments", registrationDraftSegment:
		return true
	default:
		return false
	}
}

func servePublicEventRoute(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) != 2 || p[0] != "event-routes" {
		return false
	}
	application, ok := c.Application.(EventApplication)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	decoded, err := base64.RawURLEncoding.DecodeString(p[1])
	if err != nil || base64.RawURLEncoding.EncodeToString(decoded) != p[1] || !validPublicEventRouteLookup(string(decoded)) {
		writeError(w, http.StatusNotFound, "not_found")
		return true
	}
	value, err := application.PublicEventRoute(r.Context(), string(decoded))
	if err != nil {
		writeApplicationError(w, err, false)
		return true
	}
	writePublicJSON(w, r, value, "")
	return true
}

func serveEventOwnerSpaces(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) != 2 || p[0] != "organiser" || p[1] != "event-spaces" {
		return false
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return true
	}
	application, ok := c.Application.(EventApplication)
	if !ok || c.BearerVerifier == nil || c.ClientKeyResolver == nil || c.RateLimiter == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	principal, _, authenticated := authenticate(c, w, r, "organiser.event-spaces")
	if !authenticated {
		return true
	}
	value, err := application.EventOwnerSpaces(r.Context(), principal)
	if err != nil {
		writeApplicationError(w, err, true)
		return true
	}
	writePrivateJSON(w, http.StatusOK, value)
	return true
}

// serveOrganiserEvents routes the protected organiser desk. An Event is named
// by its own opaque Event ID in one path segment; a Tournament by its own. No
// Space or calendar identity appears in the route, and a Competition ID is
// never accepted from a caller.
func serveOrganiserEvents(c Config, w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) < 2 || p[0] != "organiser" || (p[1] != "events" && p[1] != "event-paths") {
		return false
	}
	application, ok := c.Application.(EventApplication)
	if !ok || c.BearerVerifier == nil || c.ClientKeyResolver == nil || c.RateLimiter == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return true
	}
	principal, _, authenticated := authenticate(c, w, r, "organiser.events")
	if !authenticated {
		return true
	}
	var value any
	var err error
	status := http.StatusOK
	switch {
	case r.Method == http.MethodGet && len(p) == 2 && p[1] == "events":
		spaceID := r.URL.Query().Get("spaceID")
		if len(r.URL.Query()) != 1 || !validOpaqueTransportValue(spaceID) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		value, err = application.OrganiserEvents(r.Context(), principal, spaceID)
	case r.Method == http.MethodGet && len(p) == 3 && p[1] == "event-paths":
		decoded, decodeErr := base64.RawURLEncoding.DecodeString(p[2])
		if decodeErr != nil || base64.RawURLEncoding.EncodeToString(decoded) != p[2] || !validPublicEventRouteLookup(string(decoded)) || r.URL.RawQuery != "" {
			writeError(w, http.StatusNotFound, "not_found")
			return true
		}
		value, err = application.OrganiserEventAtPath(r.Context(), principal, string(decoded))
	case r.Method == http.MethodGet && len(p) == 3 && p[1] == "events" && validOpaquePathSegment(p[2]) && r.URL.RawQuery == "":
		value, err = application.OrganiserEvent(r.Context(), principal, decodeOpaquePathSegment(p[2]))
	case r.Method == http.MethodGet && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "attendance" && r.URL.RawQuery == "":
		// Attendance is read-only here on purpose. Eventius owns the RSVP, so
		// there is no organiser route that could reply to one, and none that
		// could let a reply move a place, a payment or a result.
		attendance, supported := c.Application.(EventRegistrationApplication)
		if !supported {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return true
		}
		value, err = attendance.OrganiserEventAttendance(r.Context(), principal, decodeOpaquePathSegment(p[2]))
	case r.Method == http.MethodPost && len(p) == 2 && p[1] == "events" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body createEventBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.CreateEvent(r.Context(), principal, CreateEventCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"),
			ExpectedVersion: body.ExpectedVersion, OwnerSpaceID: body.OwnerSpaceID, Slug: body.Slug, Name: body.Name,
			Description: body.Description, Kind: body.Kind, SportKey: body.SportKey, OtherSport: body.OtherSport,
			Tags: body.Tags, PrimaryTournament: body.PrimaryTournament})
		status = http.StatusCreated
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "tournaments" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body addTournamentBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.AddTournament(r.Context(), principal, AddTournamentCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"),
			EventID: decodeOpaquePathSegment(p[2]), ExpectedEventVersion: body.ExpectedEventVersion, Tournament: body.EventTournamentInput})
		status = http.StatusCreated
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "publish" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body publishEventBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.PublishEvent(r.Context(), principal, PublishEventCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"),
			EventID: decodeOpaquePathSegment(p[2]), ExpectedEventVersion: body.ExpectedEventVersion, ExpectedTournamentVersions: body.ExpectedTournamentVersions})
	case r.Method == http.MethodPost && validTournamentDeskPrefix(p) && len(p) == 6 && p[5] == "entries" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body enrollTournamentBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.EnrollTournament(r.Context(), principal, EnrollTournamentCommand{TournamentDeskRef: deskRefFromPath(p, r),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, EntryID: body.EntryID, ParticipantID: body.ParticipantID,
			DisplayName: body.DisplayName, PublicDisplayName: body.PublicDisplayName, RosterUserIDs: body.RosterUserIDs})
		status = http.StatusCreated
	case r.Method == http.MethodPost && validTournamentDeskPrefix(p) && len(p) == 6 && p[5] == "lock" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body lockTournamentBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.LockTournamentEnrollment(r.Context(), principal, LockTournamentEnrollmentCommand{TournamentDeskRef: deskRefFromPath(p, r),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, Policy: body.Policy, RandomSeed: body.RandomSeed,
			AdminOrder: body.AdminOrder, RankingSnapshotID: body.RankingSnapshotID})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "schedule" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body scheduleTournamentBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.ScheduleTournamentContest(r.Context(), principal, ScheduleTournamentContestCommand{TournamentDeskRef: deskRefFromPath(p, r),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ContestID: decodeOpaquePathSegment(p[6]),
			WindowStartsAt: body.WindowStartsAt, WindowEndsAt: body.WindowEndsAt, DeadlineAt: body.DeadlineAt})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "schedule-confirmation" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body confirmTournamentScheduleBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.ConfirmTournamentSchedule(r.Context(), principal, ConfirmTournamentScheduleCommand{TournamentDeskRef: deskRefFromPath(p, r),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ContestID: decodeOpaquePathSegment(p[6]), StartsAt: body.StartsAt})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "result" && r.URL.RawQuery == "":
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return true
		}
		var body recordTournamentResultBody
		if !decodeBody(w, r, &body) {
			return true
		}
		value, err = application.RecordTournamentResult(r.Context(), principal, RecordTournamentResultCommand{TournamentDeskRef: deskRefFromPath(p, r),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ResultID: body.ResultID, ContestID: decodeOpaquePathSegment(p[6]), Placements: body.Placements})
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

func validTournamentDeskPrefix(path []string) bool {
	return len(path) >= 6 && path[0] == "organiser" && path[1] == "events" && validOpaquePathSegment(path[2]) &&
		path[3] == "tournaments" && validOpaquePathSegment(path[4])
}

func validTournamentContestDeskPath(path []string) bool {
	return len(path) == 8 && validTournamentDeskPrefix(path) && path[5] == "contests" && validOpaquePathSegment(path[6])
}

func deskRefFromPath(path []string, r *http.Request) TournamentDeskRef {
	return TournamentDeskRef{EventID: decodeOpaquePathSegment(path[2]), TournamentID: decodeOpaquePathSegment(path[4]),
		IdempotencyKey: r.Header.Get("Idempotency-Key")}
}

// Opaque aggregate identifiers use one canonical base64url segment. This keeps
// bytes that are valid in an identity but not in a URL path out of the route
// shape without deriving or narrowing the underlying identity.
func validOpaquePathSegment(value string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && base64.RawURLEncoding.EncodeToString(decoded) == value && validOpaqueTransportValue(string(decoded))
}

func decodeOpaquePathSegment(value string) string {
	decoded, _ := base64.RawURLEncoding.DecodeString(value)
	return string(decoded)
}

func validOpaqueTransportValue(value string) bool {
	return value != "" && len(value) <= 256 && utf8.ValidString(value) && value == strings.TrimSpace(value) && !strings.ContainsRune(value, '\x00')
}

func validPublicEventRouteLookup(value string) bool {
	if len(value) < 2 || len(value) > 512 || !utf8.ValidString(value) || value[0] != '/' || value != strings.TrimSpace(value) {
		return false
	}
	for _, character := range value {
		if character == '\x00' || character == '?' || character == '#' || character == '\\' || character < ' ' || character == '\x7f' {
			return false
		}
	}
	return true
}
