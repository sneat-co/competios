package production

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/leaderboards"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type budgetLeaderboardDB struct {
	dal.DB
	reads   atomic.Int64
	measure atomic.Bool
}

func (d *budgetLeaderboardDB) RunReadonlyTransaction(ctx context.Context, call dal.ROTxWorker,
	options ...dal.TransactionOption,
) error {
	return d.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		return call(ctx, budgetLeaderboardRead{ReadTransaction: tx, db: d})
	}, options...)
}

type budgetLeaderboardRead struct {
	dal.ReadTransaction
	db *budgetLeaderboardDB
}

func (t budgetLeaderboardRead) Get(ctx context.Context, r record.Record) error {
	if t.db.measure.Load() {
		t.db.reads.Add(1)
	}
	return t.ReadTransaction.Get(ctx, r)
}

func (t budgetLeaderboardRead) ExecuteQueryToRecordsReader(ctx context.Context, q dal.Query) (dal.RecordsReader, error) {
	if t.db.measure.Load() {
		return nil, fmt.Errorf("display issued a backing query")
	}
	return t.ReadTransaction.ExecuteQueryToRecordsReader(ctx, q)
}

type budgetLeaderboardObjects struct {
	mu   sync.Mutex
	data map[string][]byte
	gets atomic.Int64
	puts atomic.Int64
}

func (o *budgetLeaderboardObjects) Get(_ context.Context, key string) ([]byte, error) {
	o.gets.Add(1)
	o.mu.Lock()
	defer o.mu.Unlock()
	data, ok := o.data[key]
	if !ok {
		return nil, leaderboards.ErrNotFound
	}
	return bytes.Clone(data), nil
}

func (o *budgetLeaderboardObjects) PutImmutable(_ context.Context, key string, data []byte) error {
	o.puts.Add(1)
	o.mu.Lock()
	defer o.mu.Unlock()
	if before, ok := o.data[key]; ok && !bytes.Equal(before, data) {
		return leaderboards.ErrConflict
	}
	o.data[key] = bytes.Clone(data)
	return nil
}

type budgetLeaderboardQuota struct{}

func (budgetLeaderboardQuota) Allow(context.Context, string, string, string) error { return nil }

func TestLeaderboardBackingReadBudgets(t *testing.T) {
	const readers = 128
	ctx := t.Context()
	db := &budgetLeaderboardDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	store := &budgetLeaderboardObjects{data: make(map[string][]byte)}
	now := time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC)
	tables := []string{"table", "empty"}
	config := LeaderboardConfig{
		DB: db, Objects: store, Key: bytes.Repeat([]byte{9}, 32), Now: func() time.Time { return now },
		RateLimiter:      budgetLeaderboardQuota{},
		BindingAuthority: func(context.Context, leaderboards.Principal, leaderboards.BindingRequest) error { return nil },
	}
	setup, err := NewLeaderboards(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if err = (dal4competios.LeaderboardRepository{DB: db}).CreateBoard(ctx,
			leaderboards.Board{ID: table, AudienceID: "public", State: "enabled", FirstFinish: now.Add(-time.Hour), MaxSeats: 8, MaxPoints: 100},
			map[string]leaderboards.Grant{"provider": {Enabled: true, Rulesets: []string{"rules"}}},
		); err != nil {
			t.Fatal(err)
		}
	}
	viewerRefs := make([]string, readers/2)
	subjects := make([]string, readers/2)
	for index := range viewerRefs {
		viewerRefs[index] = fmt.Sprintf("viewer-%d", index)
		subjects[index] = fmt.Sprintf("subject-%d", index)
		binding, err := setup.Service.Bind(ctx, leaderboards.Principal{IdentityAuthorityRef: "issuer"}, leaderboards.BindingRequest{
			BoardID: "table", ProviderID: "provider", SubjectID: subjects[index],
			ParticipantRef: viewerRefs[index], OperationID: fmt.Sprintf("bind-%d", index),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = setup.Service.SetVisibility(ctx, leaderboards.Principal{ViewerRef: viewerRefs[index]},
			leaderboards.VisibilityRequest{BoardID: "table", Visible: true, ExpectedVersion: binding.IdentityVersion, OperationID: "opt-in"}); err != nil {
			t.Fatal(err)
		}
	}
	place := 1
	for index := 0; index < len(subjects); index += 2 {
		if _, err = setup.Service.Submit(ctx, leaderboards.Principal{ProviderID: "provider"}, leaderboards.Outcome{
			BoardID: "table", ProviderID: "provider", GameID: fmt.Sprintf("game-%d", index), RulesetID: "rules",
			Revision: 1, FinishedAt: now, Kind: leaderboards.Result, Entries: []leaderboards.Seat{
				{Seat: "A", SubjectID: subjects[index], Status: leaderboards.Placed, Place: &place, Points: 7},
				{Seat: "B", SubjectID: subjects[index+1], Status: leaderboards.Placed, Place: &place, Points: 7},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if windows, err := setup.Workers.ProjectPending(ctx, "table", 3); err != nil || windows != 3 {
		t.Fatalf("Publication = %d, %v", windows, err)
	}

	type request struct {
		principal leaderboards.Principal
		query     leaderboards.ReadRequest
	}
	requests := make([]request, readers)
	for index := range requests {
		r := &requests[index]
		r.query = leaderboards.ReadRequest{BoardID: "table", At: now, Period: leaderboards.Week, Limit: 25}
		if index%8 == 0 {
			r.query.BoardID = "empty"
		}
		if index%2 == 1 {
			r.principal.ViewerRef = viewerRefs[index/2]
		}
		if index%4 == 1 {
			if err = setup.Service.Read(ctx, r.principal, r.query, func(page leaderboards.Standings) error {
				r.query.Cursor = page.NextCursor
				return nil
			}); err != nil || r.query.Cursor == "" {
				t.Fatalf("Prepare continuation = %v", err)
			}
		}
	}
	config.Objects = &leaderboardObjectCache{objects: store, now: time.Now, entries: make(map[string]*list.Element), max: leaderboardArtifactCacheSize}
	app, err := NewLeaderboards(config)
	if err != nil {
		t.Fatal(err)
	}
	db.measure.Store(true)
	for _, run := range []struct {
		name               string
		maxReadsPerRequest int64
	}{{"cold", 4}, {"warmed", 2}} {
		t.Run(run.name, func(t *testing.T) {
			db.reads.Store(0)
			store.gets.Store(0)
			store.puts.Store(0)
			start := make(chan struct{})
			failures := make(chan error, len(requests))
			for _, r := range requests {
				go func() {
					<-start
					failures <- app.Service.Read(ctx, r.principal, r.query, func(page leaderboards.Standings) error {
						if r.query.BoardID == "empty" {
							if len(page.Rows) != 0 {
								return fmt.Errorf("empty scope contains rows")
							}
							return nil
						}
						if len(page.Rows) != 25 || page.Rows[0].Rank != 1 {
							return fmt.Errorf("incorrect tied page")
						}
						if r.principal.ViewerRef != "" && (page.Viewer == nil || page.Viewer.Rank != 1 || page.ViewerVisibility == nil) {
							return fmt.Errorf("viewer lookup incomplete")
						}
						if r.principal.ViewerRef == "" && page.Viewer != nil {
							return fmt.Errorf("anonymous viewer")
						}
						return nil
					})
				}()
			}
			begin := time.Now()
			close(start)
			for range requests {
				if err := <-failures; err != nil {
					t.Error(err)
				}
			}
			dalReads, objectReads := db.reads.Load(), store.gets.Load()
			if dalReads < readers/2 || dalReads+objectReads > run.maxReadsPerRequest*readers || store.puts.Load() != 0 {
				t.Fatalf("DAL reads=%d, object reads=%d, object writes=%d for %d requests",
					dalReads, objectReads, store.puts.Load(), readers)
			}
			t.Logf("%d mixed reads, including empty and signed-in continuations: %d DAL + %d object, %.2f backing reads/request, batch %v",
				readers, dalReads, objectReads, float64(dalReads+objectReads)/readers, time.Since(begin))
		})
	}
}
