package api4competios

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/leaderboards"
)

type canceledLeaderboardRepo struct{ leaderboards.Repository }

func (canceledLeaderboardRepo) Read(_ context.Context, read func(leaderboards.Tx) error) error {
	return read(canceledLeaderboardTx{})
}

type canceledLeaderboardTx struct{ leaderboards.Tx }

func (canceledLeaderboardTx) Board(id string) (leaderboards.Board, error) {
	return leaderboards.Board{ID: id, AudienceID: "public", State: "enabled"}, nil
}

type canceledLeaderboardViews struct {
	leaderboards.Views
	cancel context.CancelFunc
}

func (v canceledLeaderboardViews) Serve(_ context.Context, _ leaderboards.Board, _ leaderboards.Window,
	_ leaderboards.PageSelection, _ string, deliver func(leaderboards.Page) error,
) error {
	v.cancel()
	return deliver(leaderboards.Page{})
}

type canceledLeaderboardIdentity struct{ leaderboards.Identity }
type canceledLeaderboardQuota struct{ leaderboards.RateLimiter }
type boundedLeaderboardRecorder struct{ *httptest.ResponseRecorder }

func (boundedLeaderboardRecorder) SetWriteDeadline(time.Time) error { return nil }

func TestLeaderboardResponseCannotCommitAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	now := time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC)
	s, err := leaderboards.New(canceledLeaderboardRepo{}, canceledLeaderboardViews{cancel: cancel},
		canceledLeaderboardIdentity{}, canceledLeaderboardQuota{}, bytes.Repeat([]byte{7}, 32), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	handler := NewLeaderboardHandler(s, func(*http.Request) (leaderboards.Principal, error) {
		return leaderboards.Principal{}, nil
	})
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, LeaderboardPrefix+"read",
		strings.NewReader(`{"boardId":"table","period":"week","at":"2027-01-07T00:00:00Z"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(boundedLeaderboardRecorder{rec}, request)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("Canceled response committed: %d", rec.Code)
	}
}

type unavailableLeaderboardViews struct {
	leaderboards.Views
	err error
}

func (v unavailableLeaderboardViews) Serve(context.Context, leaderboards.Board, leaderboards.Window,
	leaderboards.PageSelection, string, func(leaderboards.Page) error,
) error {
	return v.err
}

func TestLeaderboardPublicationHoldResponse(t *testing.T) {
	now := time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		err  error
		code string
	}{
		{leaderboards.ErrPublicationBlocked, "publication_blocked"},
		{leaderboards.ErrUnavailable, "unavailable"},
	} {
		t.Run(test.code, func(t *testing.T) {
			service, err := leaderboards.New(canceledLeaderboardRepo{}, unavailableLeaderboardViews{err: test.err},
				canceledLeaderboardIdentity{}, canceledLeaderboardQuota{}, bytes.Repeat([]byte{7}, 32), func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			handler := NewLeaderboardHandler(service, func(*http.Request) (leaderboards.Principal, error) {
				return leaderboards.Principal{ViewerRef: "viewer"}, nil
			})
			request := httptest.NewRequest(http.MethodPost, LeaderboardPrefix+"read",
				strings.NewReader(`{"boardId":"table","period":"week","at":"2027-01-07T00:00:00Z"}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(boundedLeaderboardRecorder{rec}, request)
			want := `{"code":"` + test.code + `","message":"` + test.code + `"}` + "\n"
			if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want {
				t.Fatalf("Got %d %q, want 503 %q", rec.Code, rec.Body.String(), want)
			}
		})
	}
}
