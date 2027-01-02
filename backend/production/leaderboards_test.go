package production

import (
	"bytes"
	"container/list"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/leaderboards"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"google.golang.org/api/option"
)

type testObjects struct{}

func (testObjects) Get(context.Context, string) ([]byte, error)        { return nil, leaderboards.ErrNotFound }
func (testObjects) PutImmutable(context.Context, string, []byte) error { return nil }

func TestProductionLeaderboardHTTP(t *testing.T) {
	ctx := t.Context()
	db := sneatcoretesting.NewInMemoryTestDB()
	now := time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC)
	config := LeaderboardConfig{
		DB: db, Objects: testObjects{}, Key: bytes.Repeat([]byte{7}, 32), DeploymentScope: "fixture",
		RateLimitPolicy: api4competios.RateLimitPolicy{
			Version: "fixture", Window: time.Minute, Retention: time.Hour, MaxRequests: 3,
		},
		Now:              func() time.Time { return now },
		BindingAuthority: func(context.Context, leaderboards.Principal, leaderboards.BindingRequest) error { return nil },
	}
	if _, err := NewLeaderboards(LeaderboardConfig{}); err == nil {
		t.Fatal("Missing config accepted")
	}
	unconfigured := config
	unconfigured.Objects = nil
	if _, err := NewLeaderboards(unconfigured); err == nil {
		t.Fatal("Missing objects accepted")
	}
	unconfigured = config
	unconfigured.RateLimitPolicy = api4competios.RateLimitPolicy{}
	if _, err := NewLeaderboards(unconfigured); err == nil {
		t.Fatal("Missing rate config accepted")
	}
	invalidKey := config
	invalidKey.Key = nil
	invalidKey.RateLimiter = leaderboardQuota{}
	if _, err := NewLeaderboards(invalidKey); err == nil {
		t.Fatal("Missing key accepted")
	}
	app, err := NewLeaderboards(config)
	if err != nil {
		t.Fatal(err)
	}
	repo := dal4competios.LeaderboardRepository{DB: db}
	if err = repo.CreateBoard(ctx, leaderboards.Board{
		ID: "board", AudienceID: "public", State: "enabled", FirstFinish: now.Add(-time.Hour), MaxSeats: 8, MaxPoints: 100,
	}, map[string]leaderboards.Grant{"provider": {Enabled: true, Rulesets: []string{"rules"}}}); err != nil {
		t.Fatal(err)
	}
	auth := func(r *http.Request) (leaderboards.Principal, error) {
		switch r.Header.Get("Fixture-Role") {
		case "provider":
			return leaderboards.Principal{ProviderID: "provider"}, nil
		case "identity":
			return leaderboards.Principal{IdentityAuthorityRef: "authority"}, nil
		case "viewer":
			return leaderboards.Principal{ViewerRef: "viewer"}, nil
		case "rejected":
			return leaderboards.Principal{}, leaderboards.ErrNotFound
		default:
			return leaderboards.Principal{}, nil
		}
	}
	server := httptest.NewServer(app.Handler(auth))
	defer server.Close()
	post := func(route, role, body string, want int) map[string]any {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+api4competios.LeaderboardPrefix+route, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Fixture-Role", role)
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var result map[string]any
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want || resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s (%s) = %d, want %d. %+v", route, role, resp.StatusCode, want, result)
		}
		return result
	}
	post("read", "", `{"boardId":"board","period":"week","at":"2027-01-07T00:00:00Z"}`, 200)
	post("read", "", `{"boardId":"board","period":"week","at":"2027-01-07T00:00:00Z","cursor":"fake"}`, 409)
	post("read", "", `{"boardId":"board","period":"week","at":"2000-01-01T00:00:00Z"}`, 410)
	result := post("status", "provider", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 200)
	if len(result["windows"].([]any)) != 0 {
		t.Fatal(result)
	}
	post("status", "provider", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 200)
	post("status", "provider", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 200)
	post("status", "provider", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 429)
	post("status", "rejected", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 404)
	post("status", "viewer", `{"boardId":"board","providerId":"provider","gameId":"missing"}`, 404)
	post("submit", "provider", `{"boardId":"board","extraField":true}`, 400)
	post("submit", "provider", `{}{}`, 400)
	post("binding", "identity", `{"boardId":"board","providerId":"provider","subjectId":"subject","participantRef":"viewer","operationId":"create","expectedVersion":0}`, 200)
	post("visibility", "viewer", `{"boardId":"board","visible":false,"expectedVersion":1,"operationId":"hide"}`, 200)
	post("visibility", "viewer", `{"boardId":"board","visible":true,"expectedVersion":1,"operationId":"opt"}`, 409)
	post("visibility", "viewer", `{"boardId":"board","visible":true,"expectedVersion":2,"operationId":"opt-current"}`, 200)
	post("visibility", "viewer", `{"boardId":"board","visible":false,"expectedVersion":3,"operationId":"withdraw"}`, 200)
	cooldown := post("visibility", "viewer", `{"boardId":"board","visible":true,"expectedVersion":4,"operationId":"opt-too-soon"}`, 409)
	if cooldown["optInRetryAt"] != "2027-01-08T00:00:00Z" {
		t.Fatalf("Cooldown response = %+v", cooldown)
	}
	submit := `{"boardId":"board","providerId":"provider","gameId":"game","rulesetId":"rules","revision":1,"finishedAt":"2027-01-07T00:00:00Z","kind":"result","entries":[{"seat":"A","status":"placed","place":1,"points":7},{"seat":"B","status":"placed","place":2,"points":2}]}`
	post("submit", "provider", submit, 200)
	post("submit", "provider", strings.Replace(submit, `"points":7`, `"points":8`, 1), 409)
	post("revocations", "provider", `{"boardId":"board","providerId":"provider","subjectIds":["subject"]}`, 200)
	rec := httptest.NewRecorder()
	app.Handler(auth).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, api4competios.LeaderboardPrefix+"read",
		strings.NewReader(`{"boardId":"board","period":"week","at":"2027-01-07T00:00:00Z"}`)))
	if rec.Code != 503 {
		t.Fatalf("Unbounded read transport = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	app.Handler(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, api4competios.LeaderboardPrefix+"read", strings.NewReader("{}")))
	if rec.Code != 503 {
		t.Fatalf("Missing authentication = %d", rec.Code)
	}
}

func TestBoundedLeaderboardDeliveryGate(t *testing.T) {
	gate := BoundedLeaderboardDeliveryGate{}
	scope := dal4competios.LeaderboardDeliveryScope{BoardID: "table"}
	called := false
	if err := gate.Deliver(t.Context(), scope, 1, func() error { called = true; return nil }); err != nil || !called {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := gate.Deliver(canceled, scope, 1, func() error { t.Fatal("canceled delivery ran"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := gate.Fence(canceled, scope, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	start := time.Now()
	if err := gate.Fence(t.Context(), scope, 1); err != nil || time.Since(start) < api4competios.LeaderboardResponseWindow {
		t.Fatal(err)
	}
}

func TestGCSLeaderboardObjects(t *testing.T) {
	var mu sync.Mutex
	var content []byte
	var mode string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if mode == "denied" || mode == "read denied" && r.Method == http.MethodGet {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodGet {
			if content == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(content)
			return
		}
		if content != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(412)
			_, _ = io.WriteString(w, `{"error":{"code":412,"message":"exists"}}`)
			return
		}
		// The zero-chunk writer sends a handful of multipart metadata fields.
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Error(err)
			http.Error(w, "multipart", 400)
			return
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		_, err = reader.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		content, err = io.ReadAll(part)
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		checksum := binary.BigEndian.AppendUint32(nil, crc32.Checksum(content, crc32.MakeTable(crc32.Castagnoli)))
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "fixture", "generation": "1",
			"crc32c": base64.StdEncoding.EncodeToString(checksum)})
	}))
	defer server.Close()
	client, err := storage.NewClient(t.Context(), option.WithEndpoint(server.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	objects := GCSLeaderboardObjects{Bucket: client.Bucket("fixture")}
	if _, err = objects.Get(t.Context(), "fixture"); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatalf("Missing object = %v", err)
	}
	for _, body := range []string{`{"fixture":1}`, `{"fixture":1}`} {
		if err = objects.PutImmutable(t.Context(), "fixture", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err = objects.PutImmutable(t.Context(), "fixture", []byte(`{"fixture":2}`)); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatalf("Conflicting object = %v", err)
	}
	_, err = NewLeaderboards(LeaderboardConfig{
		DB: sneatcoretesting.NewInMemoryTestDB(), StorageClient: client, PrivateBucket: "fixture",
		Key: bytes.Repeat([]byte{9}, 32), RateLimiter: leaderboardQuota{},
		BindingAuthority: func(context.Context, leaderboards.Principal, leaderboards.BindingRequest) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	content = make([]byte, 101<<10)
	mu.Unlock()
	if _, err = objects.Get(t.Context(), "fixture"); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}

	for _, fault := range []string{"read denied", "denied"} {
		mu.Lock()
		mode = fault
		mu.Unlock()
		if _, err = objects.Get(t.Context(), "fixture"); err == nil {
			t.Fatal("Unauthorized object read succeeded")
		}
		if err = objects.PutImmutable(t.Context(), "fixture", []byte("body")); err == nil {
			t.Fatal("Unauthorized object write succeeded")
		}
	}

}

type cacheFixtureBackend struct {
	gets int
	data []byte
	err  error
}

func (b *cacheFixtureBackend) Get(context.Context, string) ([]byte, error) {
	b.gets++
	return bytes.Clone(b.data), b.err
}
func (b *cacheFixtureBackend) PutImmutable(context.Context, string, []byte) error { return b.err }

func TestLeaderboardArtifactCache(t *testing.T) {
	ctx := t.Context()
	store := cacheFixtureBackend{data: []byte("original")}
	now := time.Now()
	cache := leaderboardObjectCache{objects: &store, now: func() time.Time { return now }, entries: make(map[string]*list.Element), max: 8}
	first, err := cache.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	first[0] = 'X'
	hot, err := cache.Get(ctx, "key")
	if err != nil || store.gets != 1 || string(hot) != "original" {
		t.Fatalf("Cache = %q, %d, %v", hot, store.gets, err)
	}
	if late, err := cache.load(ctx, "key"); err != nil || store.gets != 1 || string(late) != "original" {
		t.Fatal("Concurrent fill was reloaded")
	}

	now = now.Add(leaderboardArtifactCacheTTL)
	if _, err = cache.Get(ctx, "key"); err != nil || store.gets != 2 {
		t.Fatalf("Expiry = %d, %v", store.gets, err)
	}
	if err = cache.PutImmutable(ctx, "next", []byte("test")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.entries["key"]; ok {
		t.Fatal("Capacity did not evict oldest")
	}
	_ = cache.PutImmutable(ctx, "next", []byte("ignored"))
	if cached, err := cache.Get(ctx, "next"); err != nil || string(cached) != "test" {
		t.Fatalf("Immutable cache = %q, %v", cached, err)
	}
	_ = cache.PutImmutable(ctx, "oversize", []byte("long payload"))
	if _, ok := cache.entries["oversize"]; ok {
		t.Fatal("Oversized object cached")
	}
	store.err = leaderboards.ErrUnavailable
	if _, err := cache.Get(ctx, "unavailable"); !errors.Is(err, store.err) {
		t.Fatal(err)
	}
	if err := cache.PutImmutable(ctx, "unavailable", []byte("test")); !errors.Is(err, store.err) {
		t.Fatal(err)
	}
}

type waitingArtifactStore struct {
	dal4competios.LeaderboardObjects
	started chan struct{}
	release chan struct{}
}

func (o waitingArtifactStore) Get(context.Context, string) ([]byte, error) {
	close(o.started)
	<-o.release
	return []byte("body"), nil
}

func TestLeaderboardArtifactWaitMayCancel(t *testing.T) {
	store := waitingArtifactStore{started: make(chan struct{}), release: make(chan struct{})}
	cache := leaderboardObjectCache{objects: store, now: time.Now, entries: make(map[string]*list.Element), max: 8}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := cache.Get(ctx, "key"); done <- err }()
	<-store.started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(store.release)
}
