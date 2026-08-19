package api4competios

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// errorCode decodes the {"error":{"code":"..."}} envelope written by
// writeError/writeApplicationError so tests can assert on the wire-level
// error code, not just the incidental JSON shape.
func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var decoded struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("error body did not decode: %v (%s)", err, body)
	}
	return decoded.Error.Code
}

// --- Withdraw route: zero pre-existing coverage before this file. ---

// TestWithdrawReachesApplicationWithCanonicalCommand catches a regression
// where the withdraw route stops forwarding the caller's idempotency key,
// reason, or expected-version (from either the body or If-Match) to
// Application.WithdrawCreatorApplication, or stops answering with the
// application's DTO.
func TestWithdrawReachesApplicationWithCanonicalCommand(t *testing.T) {
	t.Run("expectedVersion from body", func(t *testing.T) {
		app, _, _, _, _, handler := fixture()
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", `{"expectedVersion":5,"reason":"Personal reasons"}`)
		r.Header.Set("Idempotency-Key", "withdraw-key-body")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		want := WithdrawCreatorApplicationCommand{IdempotencyKey: "withdraw-key-body", ExpectedVersion: 5, Reason: "Personal reasons"}
		if app.withdraw != want || len(app.calls) != 1 || app.calls[0] != "withdraw" {
			t.Fatalf("command=%+v calls=%v", app.withdraw, app.calls)
		}
		if !strings.Contains(w.Body.String(), `"applicationState":"withdrawn"`) {
			t.Fatalf("response did not carry the application's DTO: %s", w.Body.String())
		}
	})
	t.Run("expectedVersion from If-Match header", func(t *testing.T) {
		app, _, _, _, _, handler := fixture()
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", `{"reason":"Stepping back"}`)
		r.Header.Set("Idempotency-Key", "withdraw-key-header")
		r.Header.Set("If-Match", `"v9"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		want := WithdrawCreatorApplicationCommand{IdempotencyKey: "withdraw-key-header", ExpectedVersion: 9, Reason: "Stepping back"}
		if app.withdraw != want {
			t.Fatalf("command=%+v", app.withdraw)
		}
	})
}

// TestWithdrawValidationRejectsBadVersionAndOverlongReason catches a
// regression in validWithdraw: a missing/non-positive expectedVersion or a
// reason past validText's 2000-char bound must be rejected with 400 before
// the application is ever called (guards against silently accepting an
// unversioned/unbounded withdrawal).
func TestWithdrawValidationRejectsBadVersionAndOverlongReason(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	tests := []struct {
		name string
		body string
	}{
		{"expectedVersion missing and no If-Match", `{"reason":"no version supplied"}`},
		{"expectedVersion zero and no If-Match", `{"expectedVersion":0,"reason":"zero version"}`},
		{"reason exceeds 2000 chars", `{"expectedVersion":5,"reason":"` + strings.Repeat("a", 2001) + `"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := len(app.calls)
			r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", test.body)
			r.Header.Set("Idempotency-Key", "withdraw-key-invalid")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest || len(app.calls) != before {
				t.Fatalf("status=%d calls=%v", w.Code, app.calls)
			}
		})
	}
}

// TestWithdrawRequiresValidIdempotencyKey catches a regression where the
// withdraw route stops enforcing the Idempotency-Key header shape, letting an
// unkeyed or malformed mutation reach the application (which would break
// replay safety).
func TestWithdrawRequiresValidIdempotencyKey(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	for _, key := range []string{"", "short1"} {
		before := len(app.calls)
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", `{"expectedVersion":5,"reason":"ok"}`)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("key=%q status=%d calls=%v", key, w.Code, app.calls)
		}
	}
}

// TestWithdrawRejectsNonEmptyQueryString catches a regression in the
// `r.URL.RawQuery != ""` guard shared by nearly every mutation case in
// serveProtected: a stray query string on a canonical mutation URL must 400
// before the body is even decoded, not silently ignore the query.
func TestWithdrawRejectsNonEmptyQueryString(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw?foo=bar", `{"expectedVersion":5}`)
	r.Header.Set("Idempotency-Key", "withdraw-key-query")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || len(app.calls) != 0 {
		t.Fatalf("status=%d calls=%v", w.Code, app.calls)
	}
}

// TestWithdrawUnauthenticatedCallerRejected catches an authorisation hole
// where an invalid bearer token would still reach WithdrawCreatorApplication.
func TestWithdrawUnauthenticatedCallerRejected(t *testing.T) {
	app, bearer, _, _, _, handler := fixture()
	bearer.err = errors.New("bad token")
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", `{"expectedVersion":5}`)
	r.Header.Set("Idempotency-Key", "withdraw-key-auth")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || len(app.calls) != 0 {
		t.Fatalf("status=%d calls=%v", w.Code, app.calls)
	}
}

// --- Application error forwarding sweep across representative routes. ---

// TestServeProtectedForwardsApplicationErrorsToMappedStatus catches the
// regression this task exists to prevent: if writeApplicationError's mapping
// is ever changed or a case in serveProtected forgets to call it, a client
// would see the wrong HTTP semantics for a mutation failure (e.g. a
// stale-version conflict silently becoming a generic 500, or a forbidden
// becoming a 404 when `protected=true` should NOT redact it). Exercised
// across three representative protected routes and four error kinds.
func TestServeProtectedForwardsApplicationErrorsToMappedStatus(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		key    string
	}{
		{"me", http.MethodGet, "/v1/series/crcc/creator-applications/me", "", ""},
		{"withdraw", http.MethodPost, "/v1/series/crcc/creator-applications/me/withdraw", `{"expectedVersion":5}`, "withdraw-key-errmap"},
		{"organiser-operation", http.MethodPost, "/v1/series/crcc/editions/season-1/organiser-operations/qualify-champion", `{"expectedVersion":5,"selectionHandle":"ops1.abcdefghijklmnop"}`, "operation-key-errmap"},
	}
	errs := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrConflict, http.StatusConflict, "conflict"},
		{ErrStale, http.StatusPreconditionFailed, "stale_version"},
	}
	for _, route := range cases {
		for _, want := range errs {
			t.Run(route.name+"/"+want.wantCode, func(t *testing.T) {
				app, _, _, _, _, handler := fixture()
				app.protectedErr = want.err
				r := protectedRequest(route.method, route.path, route.body)
				if route.key != "" {
					r.Header.Set("Idempotency-Key", route.key)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want.wantStatus {
					t.Fatalf("route=%s err=%v status=%d body=%s", route.name, want.err, w.Code, w.Body.String())
				}
				if got := errorCode(t, w.Body.Bytes()); got != want.wantCode {
					t.Fatalf("route=%s err=%v code=%q body=%s", route.name, want.err, got, w.Body.String())
				}
				if len(app.calls) != 1 {
					t.Fatalf("route=%s did not reach the application exactly once: calls=%v", route.name, app.calls)
				}
			})
		}
	}
}

// TestServeProtectedUnavailableWhenConfigIncomplete catches a regression in
// the top-of-function guard (`c.Application == nil || c.BearerVerifier ==
// nil || c.ClientKeyResolver == nil || c.RateLimiter == nil`): an incomplete
// Config must 503 a plain creator-applications route before ever attempting
// to authenticate or classify it (which would otherwise nil-pointer panic).
func TestServeProtectedUnavailableWhenConfigIncomplete(t *testing.T) {
	app, bearer, _, client, _, _ := fixture()
	incomplete := Handler(Config{Application: app, BearerVerifier: bearer, ClientKeyResolver: client, RateLimiter: nil})
	w := httptest.NewRecorder()
	incomplete.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", ""))
	if w.Code != http.StatusServiceUnavailable || len(app.calls) != 0 {
		t.Fatalf("status=%d calls=%v", w.Code, app.calls)
	}
	if got := errorCode(t, w.Body.Bytes()); got != "unavailable" {
		t.Fatalf("code=%q", got)
	}
}

// --- Route-table sweep: every listed protected route kind is reachable with
// a valid principal, and rejects a missing principal, a malformed path
// segment, and an unknown/mismatched HTTP method, never reaching the
// application in the negative cases. This is the routing/authorisation
// regression the task targets: a minted canonical link must never 404, and a
// non-owning/unauthenticated caller must never reach a protected handler. ---

type protectedRouteCase struct {
	name string
	// method/path/body describe the canonical, valid request; wantStatus is
	// the status a valid principal must receive; wantCall (if non-empty) is
	// asserted as a substring of the fakeApplication call recorded.
	method     string
	path       string
	body       string
	needsKey   bool
	wantStatus int
	wantCall   string
	// malformedPath is the same route shape with the series slug corrupted
	// so classifyProtectedRoute's leading validSlug check fails.
	malformedPath string
	// siblingMethod, if set, is a method that is itself allowed by the
	// top-level POST/GET gate but does not match this route's shape *and*
	// does not alias a different valid route at the same path (submit/queue
	// share a path and alias each other, so they omit this case).
	siblingMethod string
}

func TestProtectedRouteTableReachabilityAndRejection(t *testing.T) {
	cases := []protectedRouteCase{
		{
			name: "submit", method: http.MethodPost, path: "/v1/series/crcc/creator-applications", body: validSubmitJSON(), needsKey: true,
			wantStatus: http.StatusAccepted, wantCall: "submit",
			malformedPath: "/v1/series/INVALID/creator-applications",
			// GET on this path is the valid "queue" route, not a mismatch;
			// no siblingMethod case for submit/queue.
		},
		{
			name: "queue", method: http.MethodGet, path: "/v1/series/crcc/creator-applications", body: "",
			wantStatus: http.StatusOK, wantCall: "queue",
			malformedPath: "/v1/series/INVALID/creator-applications",
			// POST on this path is the valid "submit" route; see above.
		},
		{
			name: "me", method: http.MethodGet, path: "/v1/series/crcc/creator-applications/me", body: "",
			wantStatus: http.StatusOK, wantCall: "me",
			malformedPath: "/v1/series/INVALID/creator-applications/me",
			siblingMethod: http.MethodPost,
		},
		{
			name: "withdraw", method: http.MethodPost, path: "/v1/series/crcc/creator-applications/me/withdraw", body: `{"expectedVersion":5}`, needsKey: true,
			wantStatus: http.StatusOK, wantCall: "withdraw",
			malformedPath: "/v1/series/INVALID/creator-applications/me/withdraw",
			siblingMethod: http.MethodGet,
		},
		{
			name: "review", method: http.MethodPost, path: "/v1/series/crcc/creator-applications/creator-1/review", body: `{"expectedVersion":5,"state":"approved"}`, needsKey: true,
			wantStatus: http.StatusOK, wantCall: "review",
			malformedPath: "/v1/series/INVALID/creator-applications/creator-1/review",
			siblingMethod: http.MethodGet,
		},
		{
			name: "commitment", method: http.MethodPost, path: "/v1/series/crcc/creator-applications/creator-1/commitments/season-1/accept", body: `{"expectedVersion":5}`, needsKey: true,
			wantStatus: http.StatusOK, wantCall: "commitment:accept",
			malformedPath: "/v1/series/INVALID/creator-applications/creator-1/commitments/season-1/accept",
			siblingMethod: http.MethodGet,
		},
		{
			name: "organiser-operations-workspace", method: http.MethodGet, path: "/v1/series/crcc/editions/season-1/organiser-operations", body: "",
			wantStatus: http.StatusOK, wantCall: "organiser-operations.workspace",
			malformedPath: "/v1/series/INVALID/editions/season-1/organiser-operations",
			siblingMethod: http.MethodPost,
		},
		{
			name: "organiser-operation", method: http.MethodPost, path: "/v1/series/crcc/editions/season-1/organiser-operations/qualify-champion", body: `{"expectedVersion":5,"selectionHandle":"ops1.abcdefghijklmnop"}`, needsKey: true,
			wantStatus: http.StatusOK, wantCall: "organiser-operation:qualify-champion",
			malformedPath: "/v1/series/INVALID/editions/season-1/organiser-operations/qualify-champion",
			siblingMethod: http.MethodGet,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("reachable with valid principal", func(t *testing.T) {
				app, _, _, _, _, handler := fixture()
				r := protectedRequest(tc.method, tc.path, tc.body)
				if tc.needsKey {
					r.Header.Set("Idempotency-Key", "route-table-key-"+tc.name)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != tc.wantStatus {
					t.Fatalf("a valid canonical link 404'd or errored: status=%d body=%s", w.Code, w.Body.String())
				}
				if len(app.calls) != 1 || app.calls[0] != tc.wantCall {
					t.Fatalf("did not reach the expected application call: calls=%v", app.calls)
				}
			})

			t.Run("missing principal rejected", func(t *testing.T) {
				app, _, _, _, _, handler := fixture()
				// No Authorization header at all: catches an authorisation
				// hole where an unauthenticated caller reaches a protected
				// application method.
				r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				if tc.body != "" {
					r.Header.Set("Content-Type", "application/json")
				}
				if tc.needsKey {
					r.Header.Set("Idempotency-Key", "route-table-key-"+tc.name)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusUnauthorized || len(app.calls) != 0 {
					t.Fatalf("status=%d calls=%v", w.Code, app.calls)
				}
			})

			t.Run("malformed path segment 404s", func(t *testing.T) {
				app, _, _, _, _, handler := fixture()
				// A corrupted series slug must 404, not panic or route
				// through to the application: catches a routing hole where
				// classifyProtectedRoute's validators are bypassed.
				r := protectedRequest(tc.method, tc.malformedPath, tc.body)
				if tc.needsKey {
					r.Header.Set("Idempotency-Key", "route-table-key-"+tc.name)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusNotFound || len(app.calls) != 0 {
					t.Fatalf("status=%d calls=%v", w.Code, app.calls)
				}
				if got := errorCode(t, w.Body.Bytes()); got != "not_found" {
					t.Fatalf("code=%q", got)
				}
			})

			t.Run("globally disallowed method 405s", func(t *testing.T) {
				app, _, _, _, _, handler := fixture()
				// DELETE hits the top-level method guard before any
				// path-specific logic: catches a regression that lets an
				// unsupported verb slip through to routing/application code.
				r := protectedRequest(http.MethodDelete, tc.path, "")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusMethodNotAllowed || len(app.calls) != 0 {
					t.Fatalf("status=%d calls=%v", w.Code, app.calls)
				}
				if got := errorCode(t, w.Body.Bytes()); got != "method_not_allowed" {
					t.Fatalf("code=%q", got)
				}
			})

			if tc.siblingMethod != "" {
				t.Run("wrong sibling verb on known shape 404s", func(t *testing.T) {
					app, _, _, _, _, handler := fixture()
					// A method that passes the top-level POST/GET gate but
					// does not match this route's shape in
					// classifyProtectedRoute must 404, not silently route to
					// a different (possibly wrongly authorised) handler.
					r := protectedRequest(tc.siblingMethod, tc.path, "")
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, r)
					if w.Code != http.StatusNotFound || len(app.calls) != 0 {
						t.Fatalf("status=%d calls=%v", w.Code, app.calls)
					}
					if got := errorCode(t, w.Body.Bytes()); got != "not_found" {
						t.Fatalf("code=%q", got)
					}
				})
			}
		})
	}
}
