package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type faultLeaderboardReadDB struct {
	dal.DB
	denyQuery bool
	denyKey   string
	after     int
}

func (d *faultLeaderboardReadDB) RunReadonlyTransaction(ctx context.Context, call dal.ROTxWorker,
	options ...dal.TransactionOption,
) error {
	return d.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		return call(ctx, faultLeaderboardReadTx{ReadTransaction: tx, db: d})
	}, options...)
}

type faultLeaderboardReadTx struct {
	dal.ReadTransaction
	db *faultLeaderboardReadDB
}

func (tx faultLeaderboardReadTx) Get(ctx context.Context, r record.Record) error {
	if r.Key().Collection() == tx.db.denyKey {
		if tx.db.after == 0 {
			return leaderboards.ErrUnavailable
		}
		tx.db.after--
	}
	return tx.ReadTransaction.Get(ctx, r)
}

func (tx faultLeaderboardReadTx) ExecuteQueryToRecordsReader(ctx context.Context, q dal.Query) (dal.RecordsReader, error) {
	if tx.db.denyQuery {
		return nil, leaderboards.ErrUnavailable
	}
	return tx.ReadTransaction.ExecuteQueryToRecordsReader(ctx, q)
}

func TestLeaderboardAuthoritativeReadFailures(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	provider := leaderboards.Principal{ProviderID: "provider"}
	input := f.outcome()
	if _, err := f.service.Submit(ctx, provider, input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	board := leaderboards.Board{ID: f.board, AudienceID: "public"}
	deliver := func(leaderboards.Page) error { t.Error("Unavailable fence was served"); return nil }
	for _, after := range []int{0, 1} {
		failed := f.views
		failed.Repository.DB = &faultLeaderboardReadDB{DB: f.views.Repository.DB, denyKey: audienceFencesCollection, after: after}
		if err := failed.Serve(ctx, board, w, leaderboards.PageSelection{Count: 25}, "", deliver); !errors.Is(err, leaderboards.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	failed := f.views
	failed.Repository.DB = &faultLeaderboardReadDB{DB: f.views.Repository.DB, denyQuery: true}
	if _, err = failed.ProjectPending(ctx, f.board, 1); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	failed.Repository.DB = &faultLeaderboardReadDB{DB: f.views.Repository.DB, denyKey: audienceFencesCollection}
	if _, err = failed.ProjectPending(ctx, f.board, 1); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = failed.Status(ctx, board, w, input.Key(), 1); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = f.views.Status(ctx, board, w, input.Key(), 99); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatal(err)
	}
	missingArtifact := f.views
	missingArtifact.Objects = faultyLeaderboardObjects{get: func(string) ([]byte, error) { return nil, leaderboards.ErrUnavailable }}
	if _, err = missingArtifact.Status(ctx, board, w, input.Key(), 1); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	retired := w
	retired.End = f.now.AddDate(-2, 0, 0)
	if status, err := f.views.Status(ctx, board, retired, input.Key(), 1); err != nil || status.Status != "retired" {
		t.Fatalf("Expired status = %+v, %v", status, err)
	}
	scope := leaderboardScope(board, w)
	if err = f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		fence, err := leaderboardGet[leaderboardFence](tx, leaderboardFenceKey(scope))
		if err != nil {
			return err
		}
		fence.State = "blocked"
		return leaderboardSet(tx, leaderboardFenceKey(scope), fence)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.views.Serve(ctx, board, w, leaderboards.PageSelection{Count: 25}, "", deliver); !errors.Is(err, leaderboards.ErrPublicationBlocked) || !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if err = f.views.Serve(ctx, board, w, leaderboards.PageSelection{Count: 25, PublicationID: "older", Epoch: -1}, "", deliver); !errors.Is(err, leaderboards.ErrRestart) {
		t.Fatal(err)
	}
	if status, err := f.views.Status(ctx, board, w, input.Key(), 1); err != nil || status.Status != "blocked" {
		t.Fatalf("Blocked status = %+v, %v", status, err)
	}
}

func TestLeaderboardArtifactValidation(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	scope := LeaderboardDeliveryScope{BoardID: f.board, AudienceID: "public", Window: w}
	root := windowObjectRoot(scope) + "/base"
	objects := f.views.Objects
	manifest := leaderboardManifest{Epoch: 1, Rows: 1, ViewerPrefixes: []string{"vi"}}
	if err = putLeaderboardObject(ctx, objects, root+"/manifest", manifest); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, base, overlay string
		epoch               int64
		want                error
	}{
		{"missing overlay", "base", "missing", 1, leaderboards.ErrRestart},
		{"old base epoch", "base", "", 2, leaderboards.ErrRestart},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.views.page(ctx, scope, leaderboardFence{Epoch: test.epoch, Base: test.base, Overlay: test.overlay},
				leaderboards.PageSelection{Count: 25}, "", nil)
			if !errors.Is(err, test.want) {
				t.Fatal(err)
			}
		})
	}
	overlay := leaderboardOverlay{Epoch: 1, Base: "base", Changes: []leaderboards.Change{{Ordinal: -1}}}
	if err = putLeaderboardObject(ctx, objects, root+"/overlays/invalid", overlay); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.page(ctx, scope, leaderboardFence{Epoch: 1, Base: "base", Overlay: "invalid"},
		leaderboards.PageSelection{Count: 25}, "", nil); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if err = putLeaderboardObject(ctx, objects, root+"/pages/0", []leaderboards.Row{{Handle: "viewer", Rank: 1}}); err != nil {
		t.Fatal(err)
	}
	part := &leaderboards.Participant{Visible: true}
	if _, err = f.views.page(ctx, scope, leaderboardFence{Epoch: 1, Base: "base"}, leaderboards.PageSelection{Count: 25}, "viewer", part); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if err = putLeaderboardObject(ctx, objects, root+"/viewer/vi", map[string]leaderboardViewer{
		"viewer": {Ordinal: 99, Row: leaderboards.Row{Handle: "viewer"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.views.lookupViewer(ctx, root, "viewer"); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, found, err := f.views.lookupViewer(ctx, root, "other"); err != nil || found {
		t.Fatal(err)
	}
	for _, payload := range []any{strings.Repeat("x", 101<<10), make(chan int)} {
		if err = putLeaderboardObject(ctx, objects, root+"/invalid", payload); err == nil {
			t.Fatal("Invalid object accepted")
		}
	}
	faulty := f.views
	for _, kind := range []string{"/viewer/", "/manifest"} {
		faulty.Objects = selectiveWriteFault{LeaderboardObjects: objects, segment: kind}
		build := projectionBuild{scope: scope, rows: []leaderboards.Row{{Handle: "viewer", Rank: 1}}}
		if _, _, err = faulty.writeProjection(ctx, build); !errors.Is(err, leaderboards.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	nan := math.NaN()
	if _, _, err = f.views.writeProjection(ctx, projectionBuild{scope: scope, rows: []leaderboards.Row{{Handle: "viewer", WinPercentage: &nan}}}); err == nil {
		t.Fatal("Nonfinite projection accepted")
	}
}

type selectiveWriteFault struct {
	LeaderboardObjects
	segment string
}

func (o selectiveWriteFault) PutImmutable(ctx context.Context, key string, body []byte) error {
	if strings.Contains(key, o.segment) {
		return leaderboards.ErrUnavailable
	}
	return o.LeaderboardObjects.PutImmutable(ctx, key, body)
}

func TestLeaderboardSetupCannotOverwrite(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	board := leaderboards.Board{ID: f.board, State: "enabled", AudienceID: "public",
		FirstFinish: f.now, MaxSeats: 8, MaxPoints: 100}
	for _, grants := range []map[string]leaderboards.Grant{
		nil, {"broken": {}}, {"broken": {Enabled: true, Rulesets: []string{"bad space"}}},
	} {
		if err := f.views.Repository.CreateBoard(t.Context(), board, grants); !errors.Is(err, leaderboards.ErrInvalid) {
			t.Fatal(err)
		}
	}
	unrepresentable := board
	unrepresentable.ID = "board.with.reserved.segments"
	if err := f.views.Repository.CreateBoard(t.Context(), unrepresentable,
		map[string]leaderboards.Grant{"provider": {Enabled: true, Rulesets: []string{"rules"}}}); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
	if err := f.views.Repository.CreateBoard(t.Context(), board, map[string]leaderboards.Grant{
		"provider": {Enabled: true, Rulesets: []string{"rules"}},
	}); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatal(err)
	}
}

func TestLeaderboardCorruptDeltaAndBoundedRecovery(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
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
	view, err := f.read(t, "viewer-B", "", 1)
	if err != nil || view.Viewer == nil {
		t.Fatal(err)
	}
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	scope := LeaderboardDeliveryScope{BoardID: f.board, AudienceID: "public", Window: w}
	counter := counterKey(scope, view.Viewer.Handle)
	previous := int64(1)
	correction := f.outcome()
	correction.Revision = 2
	correction.PreviousRevision = &previous
	correction.Entries[1].Points = 6
	if _, err = f.service.Submit(ctx, p, correction); err != nil {
		t.Fatal(err)
	}
	if err = f.views.rebuild(ctx, f.board, w); !errors.Is(err, leaderboards.ErrStale) {
		t.Fatalf("Unapplied revision was published: %v", err)
	}
	err = f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		_, err := readEffectiveWindow(tx, scope, 1)
		return err
	})
	if !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatalf("Rebuild bound = %v", err)
	}
	err = f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		row, err := leaderboardGet[leaderboardCounter](tx, counter)
		if err != nil {
			return err
		}
		row.Places["bad"] = 1
		return leaderboardSet(tx, counter, row)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	old, err := f.read(t, "viewer-B", "", 1)
	if err != nil || old.Viewer.Points != 5 {
		t.Fatalf("Previous safe publication = %+v, %v", old, err)
	}
	if err = f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	page, err := f.read(t, "viewer-B", "", 1)
	if err != nil || page.Viewer == nil || page.Viewer.Points != 6 {
		t.Fatalf("Recovered publication = %+v, %v", page, err)
	}

	badBuild := projectionBuild{board: leaderboards.Board{ID: f.board, BindingGeneration: -1}, scope: scope,
		counters: []leaderboards.Row{{Handle: view.Viewer.Handle}}}
	if err = f.views.seedCounters(ctx, badBuild); !errors.Is(err, leaderboards.ErrStale) {
		t.Fatal(err)
	}
}

func TestLeaderboardProjectionRejectsIncompleteData(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	p := leaderboards.Principal{ProviderID: "provider"}
	input := f.outcome()
	if _, err := f.service.Submit(ctx, p, input); err != nil {
		t.Fatal(err)
	}
	repo := f.views.Repository
	old := f.now.AddDate(-2, 0, 0).UTC()
	window, err := leaderboards.CalendarWindow(leaderboards.Week, old)
	if err != nil {
		t.Fatal(err)
	}
	badKey := leaderboardKey(boardKey(f.board), leaderboardWindowsCollection, "bad")
	if err = repo.write(ctx, func(tx leaderboardTx) error {
		return leaderboardSet(tx, badKey, leaderboardWindowState{Period: "bad", Start: f.now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
	if err = repo.write(ctx, func(tx leaderboardTx) error {
		return leaderboardSet(tx, badKey, leaderboardWindowState{Period: window.Period, Start: old})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	at := f.now
	f.views.Now = func() time.Time { return at.AddDate(2, 0, 0) }
	if err = f.views.rebuild(ctx, f.board, window); !errors.Is(err, leaderboards.ErrWindow) {
		t.Fatal(err)
	}
}

func TestLeaderboardErasureOperationCollision(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	p := leaderboards.Principal{ProviderID: "provider"}
	first := leaderboards.ErasureRequest{BoardID: f.board, ProviderID: "provider", SubjectID: "erased", OperationID: "erase"}
	if _, err := f.service.Erase(t.Context(), p, first); err != nil {
		t.Fatal(err)
	}
	first.SubjectID = "other"
	if _, err := f.service.Erase(t.Context(), p, first); !errors.Is(err, leaderboards.ErrConflict) {
		t.Fatal(err)
	}
}

func TestLeaderboardOverlayUnavailabilityAndRetention(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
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
	list, err := f.read(t, "viewer-B", "", 1)
	if err != nil || list.Viewer == nil {
		t.Fatal(err)
	}
	w, err := leaderboards.CalendarWindow(leaderboards.Week, f.now)
	if err != nil {
		t.Fatal(err)
	}
	board := leaderboards.Board{ID: f.board, AudienceID: "public"}
	scope := leaderboardScope(board, w)
	repo := f.views.Repository
	setFence := func(update func(*leaderboardFence)) {
		t.Helper()
		if err := repo.write(ctx, func(tx leaderboardTx) error {
			key := leaderboardFenceKey(scope)
			fence, err := leaderboardGet[leaderboardFence](tx, key)
			if err != nil {
				return err
			}
			update(&fence)
			return leaderboardSet(tx, key, fence)
		}); err != nil {
			t.Fatal(err)
		}
	}
	setFence(func(fence *leaderboardFence) {
		fence.Pending = make([]privacyChange, 256)
		fence.Dirty = true
		fence.Outstanding++
	})
	if _, err = f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	f.visibility(t, "viewer-B", 2, false, "hide-overflow")
	if _, err = f.read(t, "viewer-B", "", 25); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	setFence(func(fence *leaderboardFence) {
		fence.Pending = []privacyChange{{Handle: list.Viewer.Handle, Hidden: true}}
		fence.Outstanding = 0
	})
	failed := f.views
	failed.Objects = faultyLeaderboardObjects{get: func(string) ([]byte, error) {
		return nil, leaderboards.ErrUnavailable
	}}
	if err = failed.tryOverlay(ctx, scope); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	failed.Objects = faultyLeaderboardObjects{LeaderboardObjects: f.views.Objects, put: leaderboards.ErrUnavailable}
	if err = failed.tryOverlay(ctx, scope); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
	if err = f.views.tryOverlay(ctx, scope); err != nil {
		t.Fatal(err)
	}
	// Bounded retention refuses to replace a safe publication when the
	// catalog cannot prove that every still-live cursor was retained.
	if err = f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); err != nil {
		t.Fatal(err)
	}
	setFence(func(fence *leaderboardFence) {
		fence.Retained = make([]leaderboardBase, 64)
		for index := range fence.Retained {
			fence.Retained[index] = leaderboardBase{
				ID: "held", Until: f.now.Add(time.Minute),
			}
		}
	})
	if err = f.views.RebuildWindow(ctx, f.board, leaderboards.Week, f.now); !errors.Is(err, leaderboards.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestLeaderboardCorruptIdentityReceiptFailsClosed(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	const handle = "example-handle"
	err := f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		return leaderboardSet(tx, leaderboardParticipantKey(f.board, handle),
			leaderboards.Participant{Handle: handle, Bindings: 1, IdentityVersion: 4, FenceOperation: "missing"})
	})
	if err != nil {
		t.Fatal(err)
	}
	identity := LeaderboardIdentity{Views: f.views}
	if _, err := identity.SetVisibility(ctx, leaderboards.VisibilityRequest{
		BoardID: f.board, ExpectedVersion: 4, OperationID: "hide",
	}, handle, "hide", "hash", f.now); !errors.Is(err, leaderboards.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestLeaderboardDamagedOutcomeCannotApplyCounter(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	binding := f.bind(t, "subject-B", "viewer-B")
	f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
	p := leaderboards.Principal{ProviderID: "provider"}
	initial := f.outcome()
	if _, err := f.service.Submit(ctx, p, initial); err != nil {
		t.Fatal(err)
	}
	if _, err := f.views.ProjectPending(ctx, f.board, 3); err != nil {
		t.Fatal(err)
	}
	prior := int64(1)
	correction := f.outcome()
	correction.Revision = 2
	correction.PreviousRevision = &prior
	if _, err := f.service.Submit(ctx, p, correction); err != nil {
		t.Fatal(err)
	}
	err := f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		key := outcomeRevisionKey(correction.Key(), 2)
		row, err := leaderboardGet[leaderboardRevisionRecord](tx, key)
		if err != nil {
			return err
		}
		row.Outcome.Entries[1].Status = "bad"
		return leaderboardSet(tx, key, row)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.views.ProjectPending(ctx, f.board, 3); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
	if err = f.views.Repository.write(ctx, func(tx leaderboardTx) error {
		game := leaderboards.GameKey{BoardID: f.board, ProviderID: "provider", GameID: "bad-date"}
		return tx.Accept(game, leaderboards.Head{}, leaderboards.Revision{})
	}); !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
}

type faultLeaderboardWriteDB struct {
	dal.DB
	collection string
}

func (d faultLeaderboardWriteDB) RunReadwriteTransaction(ctx context.Context, call dal.RWTxWorker,
	options ...dal.TransactionOption,
) error {
	return d.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return call(ctx, faultLeaderboardWriteTx{ReadwriteTransaction: tx, collection: d.collection})
	}, options...)
}

type faultLeaderboardWriteTx struct {
	dal.ReadwriteTransaction
	collection string
}

func (t faultLeaderboardWriteTx) Set(ctx context.Context, r record.Record) error {
	if r.Key().Collection() == t.collection {
		return leaderboards.ErrUnavailable
	}
	return t.ReadwriteTransaction.Set(ctx, r)
}

func (t faultLeaderboardWriteTx) Insert(ctx context.Context, r record.Record, options ...dal.InsertOption) error {
	if r.Key().Collection() == t.collection {
		return leaderboards.ErrUnavailable
	}
	return t.ReadwriteTransaction.Insert(ctx, r, options...)
}

func TestLeaderboardProjectionStagingFaults(t *testing.T) {
	for _, collection := range []string{windowParticipantsCollection, participantWindowsCollection} {
		t.Run(collection, func(t *testing.T) {
			f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
			ctx := t.Context()
			binding := f.bind(t, "subject-B", "viewer-B")
			f.visibility(t, "viewer-B", binding.IdentityVersion, true, "opt-in")
			input := f.outcome()
			if _, err := f.service.Submit(ctx, leaderboards.Principal{ProviderID: "provider"}, input); err != nil {
				t.Fatal(err)
			}
			broken := f.views
			broken.Repository.DB = faultLeaderboardWriteDB{DB: f.views.Repository.DB, collection: collection}
			if _, err := broken.ProjectPending(ctx, f.board, 3); !errors.Is(err, leaderboards.ErrUnavailable) {
				t.Fatal(err)
			}
			page, err := f.read(t, "viewer-B", "", 25)
			if err != nil || len(page.Rows) != 0 {
				t.Fatalf("Partial snapshot leaked: %+v, %v", page, err)
			}
			if _, err = f.views.ProjectPending(ctx, f.board, 3); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLeaderboardReplayRejectsDamagedSeatFacts(t *testing.T) {
	f := newLeaderboardFixture(t, sneatcoretesting.NewInMemoryTestDB())
	ctx := t.Context()
	f.bind(t, "subject-B", "viewer-B")
	p := leaderboards.Principal{ProviderID: "provider"}
	input := f.outcome()
	if _, err := f.service.Submit(ctx, p, input); err != nil {
		t.Fatal(err)
	}
	err := f.views.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		board, err := tx.Board(f.board)
		if err != nil {
			return err
		}
		rev, err := tx.Revision(input.Key(), 1)
		if err != nil {
			return err
		}
		void := rev.Outcome
		void.Kind = leaderboards.Void
		rows, err := projectWindow(tx.(leaderboardTx), board, map[leaderboards.GameKey]leaderboards.Outcome{input.Key(): void})
		if err != nil || len(rows) != 0 {
			return fmt.Errorf("Voided replay = %v, %w", rows, err)
		}
		rev.Outcome.Entries[1].Status = "unsupported"
		_, err = projectWindow(tx.(leaderboardTx), board, map[leaderboards.GameKey]leaderboards.Outcome{input.Key(): rev.Outcome})
		return err
	})
	if !errors.Is(err, leaderboards.ErrInvalid) {
		t.Fatal(err)
	}
}
