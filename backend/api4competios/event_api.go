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
	answerPublic(w, r, value, err)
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
	path, ok := decodeCanonicalSegment(p[1])
	if !ok || !validPublicEventRouteLookup(path) {
		writeError(w, http.StatusNotFound, "not_found")
		return true
	}
	value, err := application.PublicEventRoute(r.Context(), path)
	answerPublic(w, r, value, err)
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
	application, ok := protectedApplication[EventApplication](c, w)
	if !ok {
		return true
	}
	principal, authenticated := authenticate(c, w, r, "organiser.event-spaces")
	if !authenticated {
		return true
	}
	value, err := application.EventOwnerSpaces(r.Context(), principal)
	answer(w, http.StatusOK, value, err)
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
	application, ok := protectedApplication[EventApplication](c, w)
	if !ok {
		return true
	}
	principal, authenticated := authenticate(c, w, r, "organiser.events")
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
		path, canonical := decodeCanonicalSegment(p[2])
		if !canonical || !validPublicEventRouteLookup(path) || r.URL.RawQuery != "" {
			writeError(w, http.StatusNotFound, "not_found")
			return true
		}
		value, err = application.OrganiserEventAtPath(r.Context(), principal, path)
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
		key, body, valid := keyedBody[createEventBody](w, r)
		if !valid {
			return true
		}
		value, err = application.CreateEvent(r.Context(), principal, CreateEventCommand{IdempotencyKey: key,
			ExpectedVersion: body.ExpectedVersion, OwnerSpaceID: body.OwnerSpaceID, Slug: body.Slug, Name: body.Name,
			Description: body.Description, Kind: body.Kind, SportKey: body.SportKey, OtherSport: body.OtherSport,
			Tags: body.Tags, PrimaryTournament: body.PrimaryTournament})
		status = http.StatusCreated
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "tournaments" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[addTournamentBody](w, r)
		if !valid {
			return true
		}
		value, err = application.AddTournament(r.Context(), principal, AddTournamentCommand{IdempotencyKey: key,
			EventID: decodeOpaquePathSegment(p[2]), ExpectedEventVersion: body.ExpectedEventVersion, Tournament: body.EventTournamentInput})
		status = http.StatusCreated
	case r.Method == http.MethodPost && len(p) == 4 && p[1] == "events" && validOpaquePathSegment(p[2]) && p[3] == "publish" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[publishEventBody](w, r)
		if !valid {
			return true
		}
		value, err = application.PublishEvent(r.Context(), principal, PublishEventCommand{IdempotencyKey: key,
			EventID: decodeOpaquePathSegment(p[2]), ExpectedEventVersion: body.ExpectedEventVersion, ExpectedTournamentVersions: body.ExpectedTournamentVersions})
	case r.Method == http.MethodPost && validTournamentDeskPrefix(p) && len(p) == 6 && p[5] == "entries" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[enrollTournamentBody](w, r)
		if !valid {
			return true
		}
		value, err = application.EnrollTournament(r.Context(), principal, EnrollTournamentCommand{TournamentDeskRef: deskRefFromPath(p, key),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, EntryID: body.EntryID, ParticipantID: body.ParticipantID,
			DisplayName: body.DisplayName, PublicDisplayName: body.PublicDisplayName, RosterUserIDs: body.RosterUserIDs})
		status = http.StatusCreated
	case r.Method == http.MethodPost && validTournamentDeskPrefix(p) && len(p) == 6 && p[5] == "lock" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[lockTournamentBody](w, r)
		if !valid {
			return true
		}
		value, err = application.LockTournamentEnrollment(r.Context(), principal, LockTournamentEnrollmentCommand{TournamentDeskRef: deskRefFromPath(p, key),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, Policy: body.Policy, RandomSeed: body.RandomSeed,
			AdminOrder: body.AdminOrder, RankingSnapshotID: body.RankingSnapshotID})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "schedule" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[scheduleTournamentBody](w, r)
		if !valid {
			return true
		}
		value, err = application.ScheduleTournamentContest(r.Context(), principal, ScheduleTournamentContestCommand{TournamentDeskRef: deskRefFromPath(p, key),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ContestID: decodeOpaquePathSegment(p[6]),
			WindowStartsAt: body.WindowStartsAt, WindowEndsAt: body.WindowEndsAt, DeadlineAt: body.DeadlineAt})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "schedule-confirmation" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[confirmTournamentScheduleBody](w, r)
		if !valid {
			return true
		}
		value, err = application.ConfirmTournamentSchedule(r.Context(), principal, ConfirmTournamentScheduleCommand{TournamentDeskRef: deskRefFromPath(p, key),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ContestID: decodeOpaquePathSegment(p[6]), StartsAt: body.StartsAt})
	case r.Method == http.MethodPost && validTournamentContestDeskPath(p) && p[7] == "result" && r.URL.RawQuery == "":
		key, body, valid := keyedBody[recordTournamentResultBody](w, r)
		if !valid {
			return true
		}
		value, err = application.RecordTournamentResult(r.Context(), principal, RecordTournamentResultCommand{TournamentDeskRef: deskRefFromPath(p, key),
			ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ResultID: body.ResultID, ContestID: decodeOpaquePathSegment(p[6]), Placements: body.Placements})
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return true
	}
	answer(w, status, value, err)
	return true
}

// keyedBody reads one Event-desk command: its canonical idempotency key first,
// then its bounded strict JSON body. It has answered when it returns false.
func keyedBody[Body any](w http.ResponseWriter, r *http.Request) (key string, body Body, ok bool) {
	key = r.Header.Get("Idempotency-Key")
	if !validKeyHeader(key) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return key, body, false
	}
	return key, body, decodeBody(w, r, &body)
}

func validTournamentDeskPrefix(path []string) bool {
	return len(path) >= 6 && path[0] == "organiser" && path[1] == "events" && validOpaquePathSegment(path[2]) &&
		path[3] == "tournaments" && validOpaquePathSegment(path[4])
}

func validTournamentContestDeskPath(path []string) bool {
	return len(path) == 8 && validTournamentDeskPrefix(path) && path[5] == "contests" && validOpaquePathSegment(path[6])
}

func deskRefFromPath(path []string, key string) TournamentDeskRef {
	return TournamentDeskRef{EventID: decodeOpaquePathSegment(path[2]), TournamentID: decodeOpaquePathSegment(path[4]),
		IdempotencyKey: key}
}

// Opaque aggregate identifiers use one canonical base64url segment. This keeps
// bytes that are valid in an identity but not in a URL path out of the route
// shape without deriving or narrowing the underlying identity.
func validOpaquePathSegment(value string) bool {
	decoded, canonical := decodeCanonicalSegment(value)
	return canonical && validOpaqueTransportValue(decoded)
}

func decodeOpaquePathSegment(value string) string {
	decoded, _ := decodeCanonicalSegment(value)
	return decoded
}

// decodeCanonicalSegment accepts exactly one spelling of every value.
func decodeCanonicalSegment(value string) (string, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return string(decoded), err == nil && base64.RawURLEncoding.EncodeToString(decoded) == value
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
