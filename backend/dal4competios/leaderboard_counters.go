package dal4competios

import (
	"context"
	"fmt"
	"reflect"
	"strconv"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
)

type leaderboardCounter struct {
	Run       string           `firestore:"run"`
	Handle    string           `firestore:"participantHandle"`
	Points    int64            `firestore:"points"`
	Places    map[string]int64 `firestore:"places"`
	Played    int64            `firestore:"played"`
	Wins      int64            `firestore:"wins"`
	Drops     int64            `firestore:"drops"`
	Walkovers int64            `firestore:"walkovers"`
}

func counterFor(run string, row leaderboards.Row) leaderboardCounter {
	places := make(map[string]int64, len(row.Places))
	for place, count := range row.Places {
		places[strconv.Itoa(place)] = count
	}
	return leaderboardCounter{run, row.Handle, row.Points, places, row.Played, row.Wins, row.Drops, row.Walkovers}
}

func (c leaderboardCounter) row() (leaderboards.Row, error) {
	row := leaderboards.Row{Handle: c.Handle, Points: c.Points, Places: make(map[int]int64, len(c.Places)),
		Played: c.Played, Wins: c.Wins, Drops: c.Drops, Walkovers: c.Walkovers}
	for place, count := range c.Places {
		n, err := strconv.Atoi(place)
		if err != nil || n < 1 || n > leaderboards.MaxSeats {
			return row, leaderboards.ErrUnavailable
		}
		row.Places[n] = count
	}
	return row, nil
}

func counterKey(scope LeaderboardDeliveryScope, handle string) *record.Key {
	return leaderboardKey(leaderboardWindowKey(scope.BoardID, scope.Window), windowParticipantsCollection, handle)
}

func loadWindowCounters(t leaderboardTx, board leaderboards.Board, scope LeaderboardDeliveryScope,
	fence leaderboardFence, state leaderboardWindowState,
) ([]leaderboards.Row, string, bool, error) {
	if state.CounterRun != "" && state.BindingGeneration == board.BindingGeneration {
		if fence.Outstanding != 0 {
			return nil, "", false, leaderboards.ErrStale
		}
		rows, err := readLeaderboardCollection[leaderboardCounter](t, leaderboardWindowKey(board.ID, scope.Window),
			windowParticipantsCollection, 150_000)
		if err != nil {
			return nil, "", false, err
		}
		result := make([]leaderboards.Row, 0, len(rows))
		for _, counter := range rows {
			if counter.Run != state.CounterRun || counter.Played == 0 {
				continue
			}
			row, err := counter.row()
			if err != nil {
				return nil, "", false, err
			}
			result = append(result, row)
		}
		return result, state.CounterRun, false, nil
	}
	effective, err := readEffectiveWindow(t, scope, maxLeaderboardRevisions)
	if err != nil {
		return nil, "", false, err
	}
	rows, err := projectWindow(t, board, effective)
	run := fmt.Sprintf("%d-%d", board.BindingGeneration, fence.Version)
	return rows, run, true, err
}

func (v LeaderboardViews) seedCounters(ctx context.Context, build projectionBuild) error {
	for start := 0; start < len(build.counters); start += 100 {
		err := v.Repository.write(ctx, func(t leaderboardTx) error {
			board, err := boardEnabled(t, build.board.ID)
			if err != nil {
				return err
			}
			fence, _, err := optionalLeaderboard[leaderboardFence](t, leaderboardFenceKey(build.scope))
			if err != nil {
				return err
			}
			if board.BindingGeneration != build.board.BindingGeneration || fence.Version != build.fence.Version {
				return leaderboards.ErrStale
			}
			for _, row := range build.counters[start:min(start+100, len(build.counters))] {
				if err = leaderboardSet(t, counterKey(build.scope, row.Handle), counterFor(build.counterRun, row)); err != nil {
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

func (v LeaderboardViews) applyQueued(ctx context.Context, boardID string, limit int) error {
	for shard := 0; shard < 32 && limit > 0; shard++ {
		var selected []leaderboardRevisionRecord
		err := v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
			t := tx.(leaderboardTx)
			query := dal.From(dal.NewCollectionGroupRef(revisionsCollection, "")).NewQuery().
				WhereField("boardRef", dal.Equal, boardID).
				WhereField("enqueueShard", dal.Equal, shard).
				WhereField("state", dal.Equal, "pending").
				OrderBy(dal.AscendingField("acceptedAt"), dal.Ascending(dal.DocumentID())).Limit(limit).
				SelectIntoRecord(func() record.Record {
					return record.NewRecordWithData(record.NewIncompleteKey(revisionsCollection, reflect.String, nil), new(leaderboardRevisionRecord))
				})
			rows, err := dal.ExecuteQueryAndReadAllToRecords(t.ctx, query, t.read, dal.WithLimit(limit))
			if err != nil {
				return err
			}
			for _, row := range rows {
				revision := row.Data().(*leaderboardRevisionRecord)
				if revision.BoardRef != boardID || !row.Key().Equal(outcomeRevisionKey(revision.Outcome.Key(), revision.Outcome.Revision)) {
					return leaderboards.ErrUnavailable
				}
				selected = append(selected, *revision)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, revision := range selected {
			if err = v.applyRevision(ctx, revision.Outcome.Key(), revision.Outcome.Revision); err != nil {
				return err
			}
			limit--
		}
	}
	return nil
}

type counterUpdate struct {
	key   *record.Key
	value leaderboardCounter
}
type counterWindowUpdate struct {
	key   *record.Key
	fence leaderboardFence
}

func (v LeaderboardViews) applyRevision(ctx context.Context, key leaderboards.GameKey, number int64) error {
	return v.Repository.write(ctx, func(t leaderboardTx) error {
		revKey := outcomeRevisionKey(key, number)
		revision, err := leaderboardGet[leaderboardRevisionRecord](t, revKey)
		if err != nil || revision.State != "pending" {
			return err
		}
		board, err := boardEnabled(t, key.BoardID)
		if err != nil {
			return err
		}
		head, err := t.Head(key)
		if err != nil {
			return err
		}
		if number != head.AppliedRevision+1 {
			return nil
		}
		var previous leaderboards.Outcome
		if number > 1 {
			prior, err := t.Revision(key, number-1)
			if err != nil {
				return err
			}
			previous = prior.Outcome
		}
		bindings := make(map[string]string)
		before, err := resolveSeats(t, board.ID, previous, bindings)
		if err != nil {
			return err
		}
		after, err := resolveSeats(t, board.ID, revision.Outcome, bindings)
		if err != nil {
			return err
		}
		var counters []counterUpdate
		var windows []counterWindowUpdate
		for _, period := range []leaderboards.Period{leaderboards.Week, leaderboards.Month, leaderboards.Year} {
			scope, err := outcomeScope(board, revision.Outcome, period)
			if err != nil {
				return err
			}
			counterChanges, windowChange, err := applyCounterWindow(t, board, scope, revision.WindowVersions[string(period)], before, after)
			if err != nil {
				return err
			}
			counters = append(counters, counterChanges...)
			windows = append(windows, windowChange)
		}
		for _, update := range counters {
			if err = leaderboardSet(t, update.key, update.value); err != nil {
				return err
			}
		}
		for _, update := range windows {
			if err = leaderboardSet(t, update.key, update.fence); err != nil {
				return err
			}
		}
		head.AppliedRevision = number
		if err = leaderboardSet(t, outcomeHeadKey(key), head); err != nil {
			return err
		}
		revision.State = "applied"
		return leaderboardSet(t, revKey, revision)
	})
}

func outcomeScope(board leaderboards.Board, out leaderboards.Outcome, period leaderboards.Period) (LeaderboardDeliveryScope, error) {
	window, err := leaderboards.CalendarWindow(period, out.FinishedAt.UTC())
	return leaderboardScope(board, window), err
}

func resolveSeats(t leaderboardTx, boardID string, out leaderboards.Outcome, bindings map[string]string) (
	map[string]leaderboards.Seat, error,
) {
	seats := make(map[string]leaderboards.Seat)
	for _, seat := range out.Entries {
		if seat.SubjectID == "" {
			continue
		}
		handle, loaded := bindings[seat.SubjectID]
		if !loaded {
			binding, _, err := optionalLeaderboard[leaderboards.Binding](t, subjectBindingKey(boardID, seat.SubjectID))
			if err != nil {
				return nil, err
			}
			handle = binding.ParticipantHandle
			bindings[seat.SubjectID] = handle
		}
		if handle == "" {
			continue
		}
		if _, exists := seats[handle]; exists {
			return nil, leaderboards.ErrConflict
		}
		seats[handle] = seat
	}
	return seats, nil
}

func applyCounterWindow(t leaderboardTx, board leaderboards.Board, scope LeaderboardDeliveryScope, version int64,
	before, after map[string]leaderboards.Seat,
) ([]counterUpdate, counterWindowUpdate, error) {
	key := leaderboardFenceKey(scope)
	fence, err := leaderboardGet[leaderboardFence](t, key)
	if err != nil {
		return nil, counterWindowUpdate{}, err
	}
	if fence.Outstanding < 1 {
		return nil, counterWindowUpdate{}, leaderboards.ErrUnavailable
	}
	fence.Outstanding--
	state, err := leaderboardGet[leaderboardWindowState](t, leaderboardWindowKey(board.ID, scope.Window))
	if err != nil {
		return nil, counterWindowUpdate{}, err
	}
	window := counterWindowUpdate{key, fence}
	if state.CounterRun == "" || state.BindingGeneration != board.BindingGeneration || version <= state.AggregateVersion {
		return nil, window, nil
	}
	handles := make(map[string]bool, len(before)+len(after))
	for handle := range before {
		handles[handle] = true
	}
	for handle := range after {
		handles[handle] = true
	}
	var updates []counterUpdate
	for handle := range handles {
		key := counterKey(scope, handle)
		counter, found, err := optionalLeaderboard[leaderboardCounter](t, key)
		if err != nil {
			return nil, window, err
		}
		row := leaderboards.Row{Handle: handle}
		if found && counter.Run == state.CounterRun {
			row, err = counter.row()
			if err != nil {
				return nil, window, err
			}
		}
		if seat, ok := before[handle]; ok {
			row, err = row.AddSeat(seat, -1)
			if err != nil {
				return nil, window, err
			}
		}
		if seat, ok := after[handle]; ok {
			row, err = row.AddSeat(seat, 1)
			if err != nil {
				return nil, window, err
			}
		}
		updates = append(updates, counterUpdate{key, counterFor(state.CounterRun, row)})
	}
	return updates, window, nil
}
