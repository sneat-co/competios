package api4competios

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/sneat-co/competios/backend/leaderboards"
)

const LeaderboardResponseWindow = time.Second

const LeaderboardPrefix = "/api/competios/leaderboards/"

type LeaderboardAuthenticator func(*http.Request) (leaderboards.Principal, error)

// NewLeaderboardHandler leaves credential verification to the host. The body
// is never an authority for provider, viewer or identity-issuer role.
func NewLeaderboardHandler(service *leaderboards.Service, authenticate LeaderboardAuthenticator) http.Handler {
	mux := http.NewServeMux()
	addLeaderboardRoute(mux, "submit", authenticate, service.Submit)
	addLeaderboardRoute(mux, "status", authenticate, service.Status)
	addLeaderboardRoute(mux, "visibility", authenticate, service.SetVisibility)
	addLeaderboardRoute(mux, "erase", authenticate, service.Erase)
	addLeaderboardRoute(mux, "binding", authenticate, service.Bind)
	addLeaderboardRoute(mux, "revocations", authenticate, service.Revocations)
	mux.HandleFunc("POST "+LeaderboardPrefix+"read", func(w http.ResponseWriter, r *http.Request) {
		deadline := time.Now().Add(LeaderboardResponseWindow)
		var request leaderboards.ReadRequest
		principal, ok := readLeaderboardRequest(w, r, authenticate, &request)
		if !ok {
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil {
			writeLeaderboardError(w, leaderboards.ErrUnavailable)
			return
		}
		readCtx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		written := false
		err := service.Read(readCtx, principal, request, func(data leaderboards.Standings) error {
			// Serialize and write while holding the epoch permit.
			if err := readCtx.Err(); err != nil {
				return err
			}
			written = true
			return json.NewEncoder(w).Encode(data)
		})
		if err != nil && !written {
			writeLeaderboardError(w, err)
		}
	})
	return mux
}

func addLeaderboardRoute[Req, Resp any](mux *http.ServeMux, path string, authenticate LeaderboardAuthenticator,
	call func(context.Context, leaderboards.Principal, Req) (Resp, error),
) {
	mux.HandleFunc("POST "+LeaderboardPrefix+path, func(w http.ResponseWriter, r *http.Request) {
		var request Req
		principal, ok := readLeaderboardRequest(w, r, authenticate, &request)
		if !ok {
			return
		}
		response, err := call(r.Context(), principal, request)
		if err != nil {
			writeLeaderboardError(w, err)
			return
		}
		_ = json.NewEncoder(w).Encode(response)
	})
}

func readLeaderboardRequest(w http.ResponseWriter, r *http.Request, authenticate LeaderboardAuthenticator, target any) (leaderboards.Principal, bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	if authenticate == nil {
		writeLeaderboardError(w, leaderboards.ErrUnavailable)
		return leaderboards.Principal{}, false
	}
	principal, err := authenticate(r)
	if err != nil {
		writeLeaderboardError(w, err)
		return leaderboards.Principal{}, false
	}
	body := http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(target); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeLeaderboardError(w, leaderboards.ErrInvalid)
		return leaderboards.Principal{}, false
	}
	return principal, true
}

type leaderboardErrorBody struct {
	Code         string     `json:"code"`
	Message      string     `json:"message"`
	OptInRetryAt *time.Time `json:"optInRetryAt,omitempty"`
}

func writeLeaderboardError(w http.ResponseWriter, err error) {
	status, code := leaderboardStatus(err)
	retryAt := leaderboards.RetryAt(err)
	if retryAt != nil {
		w.Header().Set("Retry-After", retryAt.UTC().Format(http.TimeFormat))
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(leaderboardErrorBody{code, code, retryAt})
}

func leaderboardStatus(err error) (int, string) {
	switch {
	case errors.Is(err, leaderboards.ErrInvalid):
		return http.StatusBadRequest, "invalid"
	case errors.Is(err, leaderboards.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, leaderboards.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, leaderboards.ErrStale):
		return http.StatusConflict, "stale"
	case errors.Is(err, leaderboards.ErrPublicationBlocked):
		return http.StatusServiceUnavailable, "publication_blocked"
	case errors.Is(err, leaderboards.ErrRestart):
		return http.StatusConflict, "restart_required"
	case errors.Is(err, leaderboards.ErrWindow):
		return http.StatusGone, "unavailable_window"
	case errors.Is(err, leaderboards.ErrThrottled):
		return http.StatusTooManyRequests, "throttled"
	case leaderboards.RetryAt(err) != nil:
		return http.StatusConflict, "opt-in-cooldown"
	default:
		return http.StatusServiceUnavailable, "unavailable"
	}
}
