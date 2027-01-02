package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
)

type leaderboardWindowState struct {
	Period                 leaderboards.Period `firestore:"period"`
	Start                  time.Time           `firestore:"start"`
	BuiltEpoch             int64               `firestore:"builtEpoch"`
	LatestBuiltPublication string              `firestore:"latestBuiltPublication"`
	IdentityGeneration     int64               `firestore:"identityGeneration"`
	BuiltAt                time.Time           `firestore:"builtAt"`
	CounterRun             string              `firestore:"counterRun"`
	AggregateVersion       int64               `firestore:"aggregateVersion"`
	BindingGeneration      int64               `firestore:"bindingGeneration"`
}

type projectionBuild struct {
	board      leaderboards.Board
	scope      LeaderboardDeliveryScope
	fence      leaderboardFence
	rows       []leaderboards.Row
	footprints map[string]bool
	counters   []leaderboards.Row
	counterRun string
	reseed     bool
}

// ProjectPending coalesces work by window. The host schedules bounded passes
// over configured boards. CAS promotion cannot clear a concurrent write.
func (v LeaderboardViews) ProjectPending(ctx context.Context, boardID string, limit int) (int, error) {
	if !leaderboards.Identifier(boardID) || limit < 1 || limit > 24 {
		return 0, leaderboards.ErrInvalid
	}
	if err := v.applyQueued(ctx, boardID, min(16*limit, 256)); err != nil {
		return 0, err
	}
	var board leaderboards.Board
	var states []leaderboardWindowState
	err := v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		t := tx.(leaderboardTx)
		var err error
		board, err = boardEnabled(t, boardID)
		if err != nil {
			return err
		}
		states, err = readLeaderboardCollection[leaderboardWindowState](t, boardKey(boardID), leaderboardWindowsCollection, 256)
		return err
	})
	if err != nil {
		return 0, err
	}
	slices.SortFunc(states, func(a, b leaderboardWindowState) int {
		return b.Start.Compare(a.Start)
	})
	done := 0
	for _, state := range states {
		window, err := leaderboards.CalendarWindow(state.Period, state.Start.UTC())
		if err != nil {
			return done, err
		}
		if retiredWindow(board, window, v.Now()) {
			continue
		}
		fence, _, err := v.loadFenceAndParticipant(ctx, leaderboardScope(board, window), "")
		if err != nil {
			return done, err
		}
		if !fence.Dirty && state.IdentityGeneration == board.IdentityGeneration {
			continue
		}
		if err = v.rebuild(ctx, boardID, window); errors.Is(err, leaderboards.ErrStale) {
			continue
		}
		if err != nil {
			return done, err
		}
		done++
		if done == limit {
			break
		}
	}
	return done, nil
}

func (v LeaderboardViews) RebuildWindow(ctx context.Context, boardID string, period leaderboards.Period, at time.Time) error {
	if !leaderboards.Identifier(boardID) {
		return leaderboards.ErrInvalid
	}
	window, err := leaderboards.CalendarWindow(period, at)
	if err != nil {
		return err
	}
	// Clear the incremental checkpoint before reseeding from the authoritative
	// ledger. A concurrent ordinary build cannot promote a partially reseeded
	// counter run, and the previous safe publication remains readable.
	err = v.Repository.write(ctx, func(t leaderboardTx) error {
		board, err := boardEnabled(t, boardID)
		if err != nil {
			return err
		}
		if retiredWindow(board, window, v.Now()) {
			return leaderboards.ErrWindow
		}
		scope := leaderboardScope(board, window)
		key := leaderboardWindowKey(boardID, window)
		state, _, err := optionalLeaderboard[leaderboardWindowState](t, key)
		if err != nil {
			return err
		}
		fence, _, err := optionalLeaderboard[leaderboardFence](t, leaderboardFenceKey(scope))
		if err != nil {
			return err
		}
		state.Period = window.Period
		state.Start = window.Start
		state.CounterRun = ""
		fence.Version++
		fence.Dirty = true
		if err = leaderboardSet(t, key, state); err != nil {
			return err
		}
		return leaderboardSet(t, leaderboardFenceKey(scope), fence)
	})
	if err != nil {
		return err
	}
	return v.rebuild(ctx, boardID, window)
}

func retiredWindow(board leaderboards.Board, w leaderboards.Window, now time.Time) bool {
	days := board.RetentionDays
	if days <= 0 {
		days = 400
	}
	return !w.End.After(now.UTC().AddDate(0, 0, -days))
}

func (v LeaderboardViews) rebuild(ctx context.Context, boardID string, w leaderboards.Window) error {
	var build projectionBuild
	err := v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		t := tx.(leaderboardTx)
		board, err := boardEnabled(t, boardID)
		if err != nil {
			return err
		}
		if retiredWindow(board, w, v.Now()) {
			return leaderboards.ErrWindow
		}
		scope := leaderboardScope(board, w)
		fence, _, err := optionalLeaderboard[leaderboardFence](t, leaderboardFenceKey(scope))
		if err != nil {
			return err
		}
		state, _, err := optionalLeaderboard[leaderboardWindowState](t, leaderboardWindowKey(boardID, w))
		if err != nil {
			return err
		}
		counters, run, reseed, err := loadWindowCounters(t, board, scope, fence, state)
		if err != nil {
			return err
		}
		rows, footprints, err := visibleWindowRows(t, board, counters)
		if err != nil {
			return err
		}
		build = projectionBuild{board: board, scope: scope, fence: fence, rows: leaderboards.Rank(rows),
			footprints: footprints, counters: counters, counterRun: run, reseed: reseed}
		return nil
	})
	if err != nil {
		return err
	}
	id, publishedAt, err := v.writeProjection(ctx, build)
	if err != nil {
		return err
	}
	if build.reseed {
		if err = v.seedCounters(ctx, build); err != nil {
			return err
		}
	}
	if err = v.writeFootprints(ctx, build); err != nil {
		return err
	}
	return v.promote(ctx, build, id, publishedAt)
}

const maxLeaderboardRevisions = 250_000

func readEffectiveWindow(t leaderboardTx, scope LeaderboardDeliveryScope, maxRevisions int) (map[leaderboards.GameKey]leaderboards.Outcome, error) {
	// Read one stable bounded window cut. A source arriving later changes the
	// fence's source version and invalidates the promotion, not the snapshot.
	query := dal.From(dal.NewCollectionGroupRef(revisionsCollection, "")).NewQuery().
		WhereField("boardRef", dal.Equal, scope.BoardID).
		WhereField("finishedAt", dal.GreaterOrEqual, scope.Window.Start).
		WhereField("finishedAt", dal.LessThen, scope.Window.End).
		OrderBy(dal.AscendingField("finishedAt")).Limit(maxRevisions + 1).
		SelectIntoRecord(func() record.Record {
			return record.NewRecordWithData(record.NewIncompleteKey(revisionsCollection, reflect.String, nil), new(leaderboardRevisionRecord))
		})
	result, err := dal.ExecuteQueryAndReadAllToRecords(t.ctx, query, t.read, dal.WithLimit(maxRevisions+1))
	if err != nil {
		return nil, err
	}
	if len(result) > maxRevisions {
		return nil, leaderboards.ErrUnavailable
	}
	effective := make(map[leaderboards.GameKey]leaderboards.Outcome)
	for _, row := range result {
		revision := row.Data().(*leaderboardRevisionRecord)
		key := revision.Outcome.Key()
		if key.BoardID != scope.BoardID || !row.Key().Equal(outcomeRevisionKey(key, revision.Outcome.Revision)) {
			return nil, leaderboards.ErrUnavailable
		}
		if current := effective[key]; current.Revision < revision.Outcome.Revision {
			effective[key] = revision.Outcome
		}
	}
	return effective, nil
}

func projectWindow(t leaderboardTx, board leaderboards.Board, effective map[leaderboards.GameKey]leaderboards.Outcome) (
	[]leaderboards.Row, error,
) {
	grants := make(map[string]bool)
	bindings := make(map[string]string)
	rows := make(map[string]leaderboards.Row)
	for key, outcome := range effective {
		if outcome.Kind == leaderboards.Void {
			continue
		}
		if _, ok := grants[key.ProviderID]; !ok {
			grant, err := t.Grant(board.ID, key.ProviderID)
			if err != nil && !errors.Is(err, leaderboards.ErrNotFound) {
				return nil, err
			}
			grants[key.ProviderID] = grant.Enabled
		}
		if !grants[key.ProviderID] {
			continue
		}
		seats, err := resolveSeats(t, board.ID, outcome, bindings)
		if err != nil {
			return nil, err
		}
		for handle, seat := range seats {
			row := rows[handle]
			row.Handle = handle
			row, err = row.AddSeat(seat, 1)
			if err != nil {
				return nil, err
			}
			rows[handle] = row
		}
	}
	list := make([]leaderboards.Row, 0, len(rows))
	for _, row := range rows {
		list = append(list, row)
	}
	return list, nil
}

func visibleWindowRows(t leaderboardTx, board leaderboards.Board, counters []leaderboards.Row) (
	[]leaderboards.Row, map[string]bool, error,
) {
	rows := make([]leaderboards.Row, 0, len(counters))
	footprints := make(map[string]bool, len(counters))
	for _, row := range counters {
		part, err := leaderboardGet[leaderboards.Participant](t, leaderboardParticipantKey(board.ID, row.Handle))
		if err != nil {
			return nil, nil, err
		}
		footprints[row.Handle] = part.Visible
		if part.Visible {
			row.Label = part.Label
			rows = append(rows, row)
		}
	}
	return rows, footprints, nil
}

func (v LeaderboardViews) writeProjection(ctx context.Context, build projectionBuild) (string, time.Time, error) {
	now := v.Now().UTC()
	manifest := leaderboardManifest{Epoch: build.fence.Epoch, Rows: len(build.rows), PublishedAt: now, SourceVersion: build.fence.Version}
	raw, err := json.Marshal(struct {
		Manifest leaderboardManifest
		Rows     []leaderboards.Row
	}{manifest, build.rows})
	if err != nil {
		return "", time.Time{}, err
	}
	sum := sha256.Sum256(raw)
	id := hex.EncodeToString(sum[:])
	root := windowObjectRoot(build.scope) + "/" + id
	viewers := make(map[string]map[string]leaderboardViewer)
	for i := 0; i < len(build.rows); i += leaderboardPageSize {
		chunk := build.rows[i:min(i+leaderboardPageSize, len(build.rows))]
		if err = putLeaderboardObject(ctx, v.Objects, root+"/pages/"+strconv.Itoa(i/leaderboardPageSize), chunk); err != nil {
			return "", time.Time{}, err
		}
		for offset, row := range chunk {
			prefix := viewerPrefix(row.Handle)
			if viewers[prefix] == nil {
				viewers[prefix] = make(map[string]leaderboardViewer)
			}
			viewers[prefix][row.Handle] = leaderboardViewer{Ordinal: i + offset, Row: row}
		}
	}
	for prefix, index := range viewers {
		if err = putLeaderboardObject(ctx, v.Objects, root+"/viewer/"+prefix, index); err != nil {
			return "", time.Time{}, err
		}
	}
	manifest.ViewerPrefixes = slices.Sorted(maps.Keys(viewers))
	if err = putLeaderboardObject(ctx, v.Objects, root+"/manifest", manifest); err != nil {
		return "", time.Time{}, err
	}
	return id, now, nil
}

func (v LeaderboardViews) writeFootprints(ctx context.Context, build projectionBuild) error {
	keys := make([]string, 0, len(build.footprints))
	for key := range build.footprints {
		keys = append(keys, key)
	}
	for start := 0; start < len(keys); start += 100 {
		err := v.Repository.write(ctx, func(t leaderboardTx) error {
			var missing []*record.Key
			for _, handle := range keys[start:min(start+100, len(keys))] {
				key := leaderboardKey(leaderboardParticipantKey(build.board.ID, handle), participantWindowsCollection,
					string(build.scope.Window.Period)+"."+build.scope.Window.Start.Format("2006-01-02"))
				_, exists, err := optionalLeaderboard[participantWindow](t, key)
				if err != nil {
					return err
				}
				if !exists {
					missing = append(missing, key)
				}
			}
			value := participantWindow{Period: build.scope.Window.Period, Start: build.scope.Window.Start}
			for _, key := range missing {
				if err := leaderboardInsert(t, key, value); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (v LeaderboardViews) promote(ctx context.Context, build projectionBuild, id string, at time.Time) error {
	return v.Repository.write(ctx, func(t leaderboardTx) error {
		board, err := boardEnabled(t, build.board.ID)
		if err != nil {
			return err
		}
		key := leaderboardFenceKey(build.scope)
		fence, _, err := optionalLeaderboard[leaderboardFence](t, key)
		if err != nil {
			return err
		}
		if board.IdentityGeneration != build.board.IdentityGeneration || board.AudienceID != build.board.AudienceID ||
			fence.Epoch != build.fence.Epoch || fence.Version != build.fence.Version {
			return leaderboards.ErrStale
		}
		var retained []leaderboardBase
		for _, base := range fence.Retained {
			if at.Before(base.Until) {
				retained = append(retained, base)
			}
		}
		if fence.Base != "" && fence.State == "active" && fence.Base != id {
			if len(retained) >= 64 {
				return leaderboards.ErrUnavailable
			}
			retained = append(retained, leaderboardBase{ID: fence.Base, Until: at.Add(5 * time.Minute)})
		}
		fence.Retained = retained
		fence.Base = id
		fence.State = "active"
		fence.Overlay = ""
		fence.Pending = nil
		fence.Dirty = false
		state := leaderboardWindowState{Period: build.scope.Window.Period, Start: build.scope.Window.Start,
			BuiltEpoch: fence.Epoch, LatestBuiltPublication: id, IdentityGeneration: board.IdentityGeneration, BuiltAt: at,
			CounterRun: build.counterRun, AggregateVersion: fence.Version, BindingGeneration: board.BindingGeneration}
		if err = leaderboardSet(t, leaderboardWindowKey(board.ID, build.scope.Window), state); err != nil {
			return err
		}
		return leaderboardSet(t, key, fence)
	})
}
