package dal4competios

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/sneat-co/competios/backend/leaderboards"
	"github.com/sneat-co/sneat-go-core/firestorepolicy"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type testLeaderboardObjects struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (o *testLeaderboardObjects) Get(_ context.Context, key string) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	data, ok := o.data[key]
	if !ok {
		return nil, leaderboards.ErrNotFound
	}
	return bytes.Clone(data), nil
}

func (o *testLeaderboardObjects) PutImmutable(_ context.Context, key string, data []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if prev, ok := o.data[key]; ok && !bytes.Equal(data, prev) {
		return leaderboards.ErrConflict
	}
	o.data[key] = bytes.Clone(data)
	return nil
}

type testLeaderboardGate struct{}

func (testLeaderboardGate) Deliver(_ context.Context, _ LeaderboardDeliveryScope, _ int64, fn func() error) error {
	return fn()
}
func (testLeaderboardGate) Fence(context.Context, LeaderboardDeliveryScope, int64) error { return nil }

type testLeaderboardLimiter struct{}

func (testLeaderboardLimiter) Allow(context.Context, string, string, string) error { return nil }

type leaderboardFixture struct {
	service *leaderboards.Service
	views   LeaderboardViews
	now     time.Time
	board   string
}

func newLeaderboardFixture(t *testing.T, db dal.DB) leaderboardFixture {
	t.Helper()
	ctx := t.Context()
	now := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	repo := LeaderboardRepository{DB: db}
	boardID := "ordinary-table"
	err := repo.CreateBoard(ctx, leaderboards.Board{
		ID: boardID, State: "enabled", AudienceID: "public", MaxSeats: 8, MaxPoints: 100,
		FirstFinish: now.AddDate(0, 0, -10),
	}, map[string]leaderboards.Grant{"provider": {Enabled: true, Rulesets: []string{"rules"}}})
	if err != nil {
		t.Fatal(err)
	}
	views := LeaderboardViews{Repository: repo, Objects: &testLeaderboardObjects{data: make(map[string][]byte)},
		Gate: testLeaderboardGate{}, Now: func() time.Time { return now }}
	identity := LeaderboardIdentity{Views: views, Authority: func(_ context.Context, p leaderboards.Principal, _ leaderboards.BindingRequest) error {
		if p.IdentityAuthorityRef != "identity-fixture" {
			return leaderboards.ErrNotFound
		}
		return nil
	}}
	service, err := leaderboards.New(repo, views, identity, testLeaderboardLimiter{}, []byte(strings.Repeat("x", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return leaderboardFixture{service: service, views: views, now: now, board: boardID}
}

func (f leaderboardFixture) bind(t *testing.T, subject, viewer string) leaderboards.BindingReceipt {
	t.Helper()
	receipt, err := f.service.Bind(t.Context(), leaderboards.Principal{IdentityAuthorityRef: "identity-fixture"},
		leaderboards.BindingRequest{BoardID: f.board, ProviderID: "provider", SubjectID: subject,
			ParticipantRef: viewer, OperationID: "bind-" + subject})
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func (f leaderboardFixture) visibility(t *testing.T, viewer string, expected int64, visible bool, op string) leaderboards.VisibilityReceipt {
	t.Helper()
	value, err := f.service.SetVisibility(t.Context(), leaderboards.Principal{ViewerRef: viewer},
		leaderboards.VisibilityRequest{BoardID: f.board, Visible: visible, ExpectedVersion: expected, OperationID: op})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func place(n int) *int { return &n }

func (f leaderboardFixture) outcome() leaderboards.Outcome {
	return leaderboards.Outcome{BoardID: f.board, ProviderID: "provider", GameID: "game-1", RulesetID: "rules",
		Revision: 1, FinishedAt: f.now.Add(-time.Hour), Kind: leaderboards.Result, Entries: []leaderboards.Seat{
			{Seat: "A", Status: leaderboards.Placed, Place: place(1), Points: 10},
			{Seat: "B", SubjectID: "subject-B", Status: leaderboards.Placed, Place: place(2), Points: 5},
			{Seat: "C", SubjectID: "subject-C", Status: leaderboards.Placed, Place: place(2), Points: 5},
			{Seat: "D", SubjectID: "subject-D", Status: leaderboards.Placed, Place: place(4), Points: 1},
		}}
}

func (f leaderboardFixture) read(t *testing.T, viewer, cursor string, limit int) (leaderboards.Standings, error) {
	t.Helper()
	var result leaderboards.Standings
	err := f.service.Read(t.Context(), leaderboards.Principal{ViewerRef: viewer},
		leaderboards.ReadRequest{BoardID: f.board, Period: leaderboards.Week, At: f.now, Limit: limit, Cursor: cursor},
		func(out leaderboards.Standings) error { result = out; return nil })
	return result, err
}

func TestOrdinaryLeaderboardDALJourney(t *testing.T) {
	runOrdinaryLeaderboardDALJourney(t, sneatcoretesting.NewInMemoryTestDB())
}

func TestOrdinaryLeaderboardFirestoreJourney(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not configured")
	}
	project := fmt.Sprintf("demo-lb-%x", time.Now().UnixNano())
	client, err := firestore.NewClient(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	db, err := firestorepolicy.ProtectRootCollections(dalgo2firestore.NewDatabase("ordinary-leaderboards", client))
	if err != nil {
		t.Fatal(err)
	}
	runOrdinaryLeaderboardDALJourney(t, db)
}

func runOrdinaryLeaderboardDALJourney(t *testing.T, db dal.DB) {
	f := newLeaderboardFixture(t, db)
	service := f.service
	provider := leaderboards.Principal{ProviderID: "provider"}
	input := f.outcome()
	receipt, err := service.Submit(t.Context(), provider, input)
	if err != nil || receipt.Revision != 1 {
		t.Fatalf("Initial submission = %+v, %v", receipt, err)
	}
	reply, err := service.Submit(t.Context(), provider, input)
	if err != nil || reply != receipt {
		t.Fatalf("Retry = %+v, %v", reply, err)
	}
	for _, v := range []string{"B", "C", "D"} {
		binding := f.bind(t, "subject-"+v, "viewer-"+v)
		f.visibility(t, "viewer-"+v, binding.IdentityVersion, true, "consent-"+v)
	}
	if count, err := f.views.ProjectPending(t.Context(), f.board, 3); err != nil || count != 3 {
		t.Fatalf("Publish = %d, %v", count, err)
	}
	page, err := f.read(t, "viewer-D", "", 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Rank != 1 || page.Rows[0].Played != 1 ||
		page.Viewer == nil || page.Viewer.Rank != 3 || page.NextCursor == "" {
		t.Fatalf("First page = %+v, %v", page, err)
	}
	next, err := f.read(t, "viewer-D", page.NextCursor, 1)
	if err != nil || len(next.Rows) != 1 || next.Rows[0].Rank != 1 || next.Rows[0].Points != 5 {
		t.Fatalf("Next page = %+v, %v", next, err)
	}
	if _, err = f.read(t, "viewer-C", page.NextCursor, 1); !errors.Is(err, leaderboards.ErrRestart) {
		t.Fatalf("Wrong principal cursor = %v", err)
	}
	corrected := f.outcome()
	previous := int64(1)
	corrected.Revision = 2
	corrected.PreviousRevision = &previous
	corrected.Entries[3].Points = 7
	if received, err := service.Submit(t.Context(), provider, corrected); err != nil || received.Revision != 2 {
		t.Fatalf("Correction = %+v, %v", received, err)
	}
	if count, err := f.views.ProjectPending(t.Context(), f.board, 3); err != nil || count != 3 {
		t.Fatalf("Second publication = %d, %v", count, err)
	}
	fresh, err := f.read(t, "viewer-D", "", 1)
	if err != nil || len(fresh.Rows) != 1 || fresh.Rows[0].Points != 7 || fresh.Viewer == nil || fresh.Viewer.Rank != 1 {
		t.Fatalf("Corrected page = %+v, %v", fresh, err)
	}
	stable, err := f.read(t, "viewer-D", page.NextCursor, 1)
	if err != nil || len(stable.Rows) != 1 || stable.Rows[0].Points != 5 || stable.PublicationID != page.PublicationID {
		t.Fatalf("Older page snapshot = %+v, %v", stable, err)
	}
	f.visibility(t, "viewer-B", 2, false, "withdraw-B")
	if _, err = f.read(t, "viewer-D", page.NextCursor, 1); !errors.Is(err, leaderboards.ErrRestart) {
		t.Fatalf("Old privacy cursor = %v", err)
	}
	page, err = f.read(t, "viewer-D", "", 3)
	if err != nil || len(page.Rows) != 2 || page.Rows[1].Rank != 2 {
		t.Fatalf("Withdraw overlay = %+v, %v", page, err)
	}
	status, err := service.Status(t.Context(), provider, leaderboards.StatusRequest{
		BoardID: f.board, ProviderID: "provider", GameID: input.GameID, Revision: &input.Revision, Submitted: &input,
	})
	if err != nil || status.Comparison != "match" || status.EffectiveRevision != 2 || len(status.Windows) != 3 || status.Windows[0].Status != "published" {
		t.Fatalf("Provider status = %+v, %v", status, err)
	}
}

func TestLeaderboardRevocationAndReplay(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	provider := leaderboards.Principal{ProviderID: "provider"}
	operation := leaderboards.ErasureRequest{BoardID: f.board, ProviderID: "provider", SubjectID: "subject-B", OperationID: "erase-B"}
	input := f.outcome()
	old, err := f.service.Submit(t.Context(), provider, input)
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.service.Erase(t.Context(), provider, operation)
	if err != nil || first.Status != "erased" {
		t.Fatalf("Initial erasure = %+v, %v", first, err)
	}
	again, err := f.service.Erase(t.Context(), provider, operation)
	if err != nil || again != first {
		t.Fatalf("Erasure replay = %+v, %v", again, err)
	}
	check := leaderboards.RevocationsRequest{BoardID: f.board, ProviderID: "provider", SubjectIDs: []string{"subject-A", "subject-B"}}
	revoked, err := f.service.Revocations(t.Context(), provider, check)
	if err != nil || len(revoked.Revoked) != 1 || revoked.Revoked[0] != "subject-B" {
		t.Fatalf("Revocations = %+v, %v", revoked, err)
	}
	if _, err = f.service.Revocations(t.Context(), leaderboards.Principal{ProviderID: "other"}, check); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatalf("Scoped denial = %v", err)
	}
	check.SubjectIDs = append(check.SubjectIDs, "subject-A")
	if _, err = f.service.Revocations(t.Context(), provider, check); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatalf("Repeated validation = %v", err)
	}
	redacted := f.outcome()
	redacted.Entries[1].SubjectID = ""
	retry, err := f.service.Submit(t.Context(), provider, redacted)
	if err != nil || retry != old {
		t.Fatalf("Redacted lost-ack retry = %+v, %v", retry, err)
	}
	redacted.Entries[1].SubjectID = "subject-new"
	if _, err = f.service.Submit(t.Context(), provider, redacted); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatalf("Unproven lost-ack retry = %v", err)
	}
	redacted.Entries[1].SubjectID = ""
	redacted.Entries[1].Points = 3
	oldRevision := int64(1)
	redacted.Revision = 2
	redacted.PreviousRevision = &oldRevision
	if _, err = f.service.Submit(t.Context(), provider, redacted); err != nil {
		t.Fatal(err)
	}
}

// Exercise the same public journey under injected DAL operation failures and
// retried transactions, with no external resources or test-only production
// bypass. The probe rolls back each perturbed transaction before the real call.
func TestOrdinaryLeaderboardDALFaults(t *testing.T) {
	runOrdinaryLeaderboardDALJourney(t, newStoreProbe().db())
}

func TestLeaderboardRenameErasureAndVoid(t *testing.T) {
	f := newLeaderboardFixture(t, newStoreProbe().db())
	ctx := t.Context()
	p := leaderboards.Principal{ProviderID: "provider"}
	issuer := leaderboards.Principal{IdentityAuthorityRef: "identity-fixture"}
	bound := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", bound.IdentityVersion, true, "opt")
	input := f.outcome()
	if _, err := f.service.Submit(ctx, p, input); err != nil {
		t.Fatal(err)
	}
	if count, err := f.views.ProjectPending(ctx, f.board, 3); err != nil || count != 3 {
		t.Fatalf("Initial build %d, %v", count, err)
	}
	label := "New label"
	visibleVersion := int64(2)
	rename := leaderboards.BindingRequest{BoardID: f.board, ProviderID: "provider", SubjectID: "subject-B",
		ParticipantRef: "viewer-B", DisplayLabel: &label, OperationID: "rename", ExpectedVersion: bound.BindingVersion,
		ExpectedIdentityVersion: &visibleVersion}
	receipt, err := f.service.Bind(ctx, issuer, rename)
	if err != nil || receipt.IdentityVersion != 3 {
		t.Fatalf("Rename = %+v, %v", receipt, err)
	}
	retry, err := f.service.Bind(ctx, issuer, rename)
	if err != nil || retry != receipt {
		t.Fatalf("Rename retry = %+v, %v", retry, err)
	}
	page, err := f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer == nil || page.Viewer.Label != label || page.Viewer.Rank != 1 || page.Viewer.Points != 5 {
		t.Fatalf("Rename overlay = %+v, %v", page, err)
	}
	erase := leaderboards.ErasureRequest{BoardID: f.board, ProviderID: "provider", SubjectID: "subject-B", OperationID: "erase"}
	if _, err = f.service.Erase(ctx, p, erase); err != nil {
		t.Fatal(err)
	}
	erase.OperationID = "erase-no-op"
	if _, err = f.service.Erase(ctx, p, erase); err != nil {
		t.Fatal(err)
	}
	if erased, err := f.read(t, "viewer-B", "", 1); err != nil || len(erased.Rows) != 0 ||
		erased.Viewer != nil || erased.ViewerVisibility != nil {
		t.Fatalf("Erasure overlay = %+v, %v", erased, err)
	}
	rename.OperationID = "restore-erased"
	rename.ExpectedVersion = receipt.BindingVersion
	if _, err = f.service.Bind(ctx, issuer, rename); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatalf("Binding resurrected: %v", err)
	}
	f.bind(t, "subject-new", "viewer-B")
	if count, err := f.views.ProjectPending(ctx, f.board, 3); err != nil || count != 3 {
		t.Fatalf("Erased build %d, %v", count, err)
	}
	page, err = f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer != nil || page.ViewerVisibility == nil || page.ViewerVisibility.Visible || len(page.Rows) != 0 {
		t.Fatalf("Erased view = %+v, %v", page, err)
	}
	rev1 := int64(1)
	void := input
	void.Kind = leaderboards.Void
	void.Revision = 2
	void.PreviousRevision = &rev1
	void.Entries = []leaderboards.Seat{}
	if _, err = f.service.Submit(ctx, p, void); err != nil {
		t.Fatal(err)
	}
	rev2 := int64(2)
	rev3 := input
	rev3.Revision = 3
	rev3.PreviousRevision = &rev2
	rev3.Entries[1].SubjectID = ""
	if _, err = f.service.Submit(ctx, p, rev3); err != nil {
		t.Fatal(err)
	}
	if count, err := f.views.ProjectPending(ctx, f.board, 3); err != nil || count != 3 {
		t.Fatalf("Reinstatement build %d, %v", count, err)
	}
	status, err := f.service.Status(ctx, p, leaderboards.StatusRequest{
		BoardID: f.board, ProviderID: "provider", GameID: input.GameID, Revision: &rev2, Submitted: &void})
	if err != nil || status.Comparison != "match" || status.EffectiveRevision != 3 || status.Accepted.Revision != 2 {
		t.Fatalf("Superseded void receipt = %+v, %v", status, err)
	}
	if err = f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderboardInvalidAuthoritiesAndConflicts(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	provider := leaderboards.Principal{ProviderID: "provider"}
	input := f.outcome()
	if _, err := f.service.Submit(ctx, leaderboards.Principal{}, input); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatal(err)
	}
	wrong := input
	wrong.RulesetID = "foreign"
	if _, err := f.service.Submit(ctx, provider, wrong); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatal(err)
	}
	wrong = input
	wrong.FinishedAt = f.now.Add(time.Second)
	if _, err := f.service.Submit(ctx, provider, wrong); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := f.service.Submit(ctx, provider, input); err != nil {
		t.Fatal(err)
	}
	wrong = f.outcome()
	wrong.Entries[1].Points++
	if _, err := f.service.Submit(ctx, provider, wrong); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatal(err)
	}
	status, err := f.service.Status(ctx, provider, leaderboards.StatusRequest{
		BoardID: f.board, ProviderID: "provider", GameID: input.GameID, Revision: &input.Revision, Submitted: &wrong})
	if err != nil || status.Comparison != "conflict" || status.Windows[0].Status != "pending" {
		t.Fatalf("Conflicting reconciliation = %+v, %v", status, err)
	}
	previous := int64(2)
	wrong.Revision = 3
	wrong.PreviousRevision = &previous
	if _, err = f.service.Submit(ctx, provider, wrong); !errors.Is(err, leaderboards.ErrStale) {
		t.Fatal(err)
	}
}

type faultyLeaderboardObjects struct {
	LeaderboardObjects
	get func(string) ([]byte, error)
	put error
}

func (o faultyLeaderboardObjects) Get(ctx context.Context, key string) ([]byte, error) {
	if o.get != nil {
		return o.get(key)
	}
	return o.LeaderboardObjects.Get(ctx, key)
}

func (o faultyLeaderboardObjects) PutImmutable(ctx context.Context, key string, data []byte) error {
	if o.put != nil {
		return o.put
	}
	return o.LeaderboardObjects.PutImmutable(ctx, key, data)
}

func TestLeaderboardCorruptPublicationAndFailedWrite(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	provider := leaderboards.Principal{ProviderID: "provider"}
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	if _, err := f.service.Submit(ctx, provider, f.outcome()); err != nil {
		t.Fatal(err)
	}
	live := f.views.Objects
	failed := f.views
	failed.Objects = faultyLeaderboardObjects{LeaderboardObjects: live, put: leaderboards.ErrUnavailable}
	if count, err := failed.ProjectPending(ctx, f.board, 3); count != 0 || !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatalf("Incomplete publication = %d, %v", count, err)
	}
	if count, err := f.views.ProjectPending(ctx, f.board, 3); count != 3 || err != nil {
		t.Fatalf("Retry = %d, %v", count, err)
	}
	window, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	board := leaderboards.Board{ID: f.board, AudienceID: "public"}
	for _, tc := range []struct {
		name, artifact     string
		data               []byte
		failure, errorWant error
	}{
		{"missing object", "/manifest", nil, leaderboards.ErrNotFound, leaderboards.ErrUnavailable},
		{"invalid encoding", "/manifest", []byte("not json"), nil, leaderboards.ErrUnavailable},
		{"oversized object", "/manifest", make([]byte, 101<<10), nil, leaderboards.ErrUnavailable},
		{"page missing", "/pages/", nil, leaderboards.ErrNotFound, leaderboards.ErrUnavailable},
		{"page malformed", "/pages/", []byte("[]"), nil, leaderboards.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failed.Objects = faultyLeaderboardObjects{LeaderboardObjects: live, get: func(key string) ([]byte, error) {
				if strings.Contains(key, tc.artifact) {
					return tc.data, tc.failure
				}
				return live.Get(ctx, key)
			}}
			err := failed.Serve(ctx, board, window, leaderboards.PageSelection{Count: 25}, "",
				func(leaderboards.Page) error { t.Fatal("corrupt publication served"); return nil })
			if !errors.Is(err, tc.errorWant) {
				t.Fatalf("Malformed publication = %v", err)
			}
		})
	}
	failed.Objects = live
	if err := failed.Serve(ctx, board, window, leaderboards.PageSelection{Count: 1, PublicationID: "expired"}, "",
		func(leaderboards.Page) error { return nil }); !errors.Is(err, leaderboards.ErrRestart) {
		t.Fatal(err)
	}
	if err := f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); err != nil {
		t.Fatal(err)
	}
	page, err := f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer == nil || page.Viewer.Points != 5 {
		t.Fatalf("Rebuild differed = %+v, %v", page, err)
	}
}

type waitingLeaderboardGate struct {
	testLeaderboardGate
	entered chan struct{}
	release chan struct{}
}

func (g waitingLeaderboardGate) Deliver(ctx context.Context, _ LeaderboardDeliveryScope, _ int64, fn func() error) error {
	close(g.entered)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.release:
		return fn()
	}
}

func TestLeaderboardResponseRace(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	p := leaderboards.Principal{ProviderID: "provider"}
	if _, err := f.service.Submit(t.Context(), p, f.outcome()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.views.ProjectPending(t.Context(), f.board, 3); err != nil {
		t.Fatal(err)
	}
	views := f.views
	gate := waitingLeaderboardGate{entered: make(chan struct{}), release: make(chan struct{})}
	views.Gate = gate
	result := make(chan error, 1)
	window, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		result <- views.Serve(t.Context(), leaderboards.Board{ID: f.board, AudienceID: "public"}, window,
			leaderboards.PageSelection{Count: 25}, "", func(leaderboards.Page) error { return errors.New("stale response emitted") })
	}()
	<-gate.entered
	f.visibility(t, "viewer-B", 2, false, "hide")
	close(gate.release)
	if err := <-result; !errors.Is(err, leaderboards.ErrRestart) {
		t.Fatalf("Stale admission = %v", err)
	}
}

func TestLeaderboardCorruptCounterAndRecovery(t *testing.T) {
	f := newLeaderboardFixture(t, newStoreProbe().db())
	ctx := t.Context()
	p := leaderboards.Principal{ProviderID: "provider"}
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	input := f.outcome()
	if _, err := f.service.Submit(ctx, p, input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	page, err := f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer == nil {
		t.Fatalf("Initial page = %+v, %v", page, err)
	}
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	scope := LeaderboardDeliveryScope{BoardID: f.board, AudienceID: "public", Window: w}
	repo := f.views.Repository
	if err = repo.write(ctx, func(tx leaderboardTx) error {
		_, err := readLeaderboardCollection[leaderboardWindowState](tx, boardKey(f.board), leaderboardWindowsCollection, 1)
		return err
	}); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatalf("Collection bound = %v", err)
	}
	if err = repo.write(ctx, func(tx leaderboardTx) error {
		row, err := leaderboardGet[leaderboardCounter](tx, counterKey(scope, page.Viewer.Handle))
		if err != nil {
			return err
		}
		row.Places = map[string]int64{"bad": 1}
		return leaderboardSet(tx, counterKey(scope, page.Viewer.Handle), row)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.views.rebuild(ctx, f.board, w); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatalf("Corrupted aggregate = %v", err)
	}
	if err = f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.read(t, "viewer-B", "", 1)
	if err != nil || fresh.Viewer == nil || fresh.Viewer.Points != 5 {
		t.Fatalf("Repair = %+v, %v", fresh, err)
	}
	for _, test := range []struct {
		id     string
		period leaderboards.Period
		at     time.Time
		want   error
	}{
		{"", leaderboards.Week, f.now, leaderboards.ErrInvalid},
		{f.board, "future", f.now, leaderboards.ErrInvalid},
		{"missing", leaderboards.Week, f.now, leaderboards.ErrNotFound},
		{f.board, leaderboards.Week, f.now.AddDate(-5, 0, 0), leaderboards.ErrWindow},
	} {
		if err = f.views.RebuildWindow(ctx, test.id, test.period, test.at); !errors.Is(err, test.want) {
			t.Fatalf("Rebuild %q: %v", test.id, err)
		}
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 0); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, "missing", 1); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatal(err)
	}
	if count, err := f.views.ProjectPending(ctx, f.board, 1); count != 0 || err != nil {
		t.Fatalf("No pending updates = %d, %v", count, err)
	}
}

type errorLeaderboardGate struct {
	testLeaderboardGate
	err error
}

func (g *errorLeaderboardGate) Fence(context.Context, LeaderboardDeliveryScope, int64) error {
	return g.err
}

func TestLeaderboardWithdrawalAckRecovery(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	gate := &errorLeaderboardGate{err: leaderboards.ErrUnavailable}
	f.views.Gate = gate
	identity := LeaderboardIdentity{Views: f.views, Authority: func(context.Context, leaderboards.Principal, leaderboards.BindingRequest) error { return nil }}
	var err error
	f.service, err = leaderboards.New(f.views.Repository, f.views, identity, testLeaderboardLimiter{},
		[]byte(strings.Repeat("x", 32)), func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	if _, err = f.service.Submit(t.Context(), leaderboards.Principal{ProviderID: "provider"}, f.outcome()); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(t.Context(), f.board, 3); err != nil {
		t.Fatal(err)
	}
	first := leaderboards.VisibilityRequest{BoardID: f.board, ExpectedVersion: 2, OperationID: "first-hide"}
	p := leaderboards.Principal{ViewerRef: "viewer-B"}
	if _, err = f.service.SetVisibility(t.Context(), p, first); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if safe, err := f.read(t, "viewer-B", "", 1); err != nil || len(safe.Rows) != 0 || safe.Viewer != nil {
		t.Fatalf("Current epoch may serve while earlier permits drain: %+v, %v", safe, err)
	}
	next := first
	next.ExpectedVersion = 3
	next.OperationID = "second-hide"
	if _, err = f.service.SetVisibility(t.Context(), p, next); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	gate.err = nil
	retry, err := f.service.SetVisibility(t.Context(), p, next)
	if err != nil || retry.Visible || retry.Version != 4 {
		t.Fatalf("Second hide = %+v, %v", retry, err)
	}
	previous, err := f.service.SetVisibility(t.Context(), p, first)
	if err != nil || previous.Visible || previous.Version != 3 {
		t.Fatalf("Original hide receipt = %+v, %v", previous, err)
	}
	first.ExpectedVersion = 4
	if _, err = f.service.SetVisibility(t.Context(), p, first); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatal(err)
	}
	page, err := f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer != nil || page.ViewerVisibility == nil || page.ViewerVisibility.OptInRetryAt == nil {
		t.Fatalf("Cleared after recoverable fence = %+v, %v", page, err)
	}
}

type countingLeaderboardObjects struct {
	LeaderboardObjects
	gets []string
}

func (o *countingLeaderboardObjects) Get(ctx context.Context, key string) ([]byte, error) {
	o.gets = append(o.gets, key)
	return o.LeaderboardObjects.Get(ctx, key)
}

func TestLeaderboardViewerAtFiftyThousandWithoutHistoryRead(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	board := leaderboards.Board{ID: f.board, AudienceID: "public"}
	scope := leaderboardScope(board, w)
	const rows = 50_000
	standings := make([]leaderboards.Row, rows)
	for i := range standings {
		standings[i] = leaderboards.Row{
			Handle: fmt.Sprintf("%02x-player-%05d", i%256, i),
			Label:  "Fixture player", Points: int64(rows - i), Played: 1,
		}
	}
	ordered := leaderboards.Rank(standings)
	viewer := ordered[len(ordered)-1].Handle
	id, _, err := f.views.writeProjection(ctx, projectionBuild{scope: scope, rows: ordered})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		if err := leaderboardSet(tx, leaderboardFenceKey(scope), leaderboardFence{Base: id, State: "active"}); err != nil {
			return err
		}
		return leaderboardSet(tx, leaderboardParticipantKey(board.ID, viewer),
			leaderboards.Participant{Handle: viewer, Visible: true, Bindings: 1})
	}); err != nil {
		t.Fatal(err)
	}
	objects := &countingLeaderboardObjects{LeaderboardObjects: f.views.Objects}
	f.views.Objects = objects
	f.views.Repository.DB = &faultLeaderboardReadDB{DB: f.views.Repository.DB, denyQuery: true}
	start := time.Now()
	err = f.views.Serve(ctx, board, w, leaderboards.PageSelection{Count: 25}, viewer, func(page leaderboards.Page) error {
		if len(page.Rows) != 25 || page.Rows[0].Rank != 1 || page.Viewer == nil || page.Viewer.Rank != rows ||
			page.Viewer.Handle != viewer || page.NextOffset != 25 {
			t.Fatalf("Viewer lookup = %+v", page)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects.gets) != 3 || !strings.HasSuffix(objects.gets[0], "/manifest") ||
		!strings.HasSuffix(objects.gets[1], "/pages/0") || !strings.Contains(objects.gets[2], "/viewer/") {
		t.Fatalf("Object reads = %v", objects.gets)
	}
	t.Logf("synthetic 50,000-row DAL view: %v, %d private object gets, history queries disabled", time.Since(start), len(objects.gets))
}
