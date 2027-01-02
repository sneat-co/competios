package dal4competios

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
)

// LeaderboardRepository applies only the Competios-owned ordinary leaderboard
// paths. It shares the secured host DAL without depending on contest storage.
type LeaderboardRepository struct{ DB dal.DB }

func (r LeaderboardRepository) Read(ctx context.Context, call func(leaderboards.Tx) error) error {
	return r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		return call(leaderboardTx{ctx: ctx, read: tx})
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func (r LeaderboardRepository) Update(ctx context.Context, call func(leaderboards.Tx) error) error {
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return call(leaderboardTx{ctx: ctx, read: tx, write: tx})
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

type leaderboardTx struct {
	ctx   context.Context
	read  dal.ReadSession
	write dal.WriteSession
}

const (
	boardsCollection             = "competiosBoards"
	grantsCollection             = "competiosProviderGrants"
	headsCollection              = "competiosOutcomeHeads"
	revisionsCollection          = "competiosOutcomeRevisions"
	bindingsCollection           = "competiosSubjectBindings"
	participantsCollection       = "competiosParticipants"
	participantWindowsCollection = "competiosParticipantWindows"
	revokedCollection            = "competiosRevokedBindings"
	privacyOperationsCollection  = "competiosPrivacyOperations"
	leaderboardWindowsCollection = "competiosWindows"
	audienceFencesCollection     = "competiosAudienceFences"
	windowParticipantsCollection = "competiosWindowParticipants"
)

func leaderboardKey(parent *record.Key, collection, id string) *record.Key {
	return record.NewKeyWithParentAndID(parent, collection, id)
}

func boardKey(boardID string) *record.Key {
	return leaderboardKey(extensionKey(), boardsCollection, boardID)
}

func compound(a, b string) string {
	left := base64.RawURLEncoding.EncodeToString([]byte(a))
	right := base64.RawURLEncoding.EncodeToString([]byte(b))
	return strconv.Itoa(len(left)) + "-" + left + right
}

func outcomeHeadKey(key leaderboards.GameKey) *record.Key {
	return leaderboardKey(boardKey(key.BoardID), headsCollection, compound(key.ProviderID, key.GameID))
}

func outcomeRevisionKey(key leaderboards.GameKey, revision int64) *record.Key {
	return leaderboardKey(outcomeHeadKey(key), revisionsCollection, fmt.Sprintf("%019d", revision))
}

func leaderboardGet[T any](t leaderboardTx, key *record.Key) (T, error) {
	var data T
	row := record.NewRecordWithData(key, &data)
	err := getRequired(t.ctx, t.read, row, leaderboards.ErrNotFound)
	return data, err
}

func leaderboardSet[T any](t leaderboardTx, key *record.Key, data T) error {
	return t.write.Set(t.ctx, record.NewRecordWithData(key, &data))
}

func leaderboardInsert[T any](t leaderboardTx, key *record.Key, data T) error {
	return t.write.Insert(t.ctx, record.NewRecordWithData(key, &data))
}

func (t leaderboardTx) Board(id string) (leaderboards.Board, error) {
	board, err := leaderboardGet[leaderboards.Board](t, boardKey(id))
	if err == nil && board.ID != id {
		return leaderboards.Board{}, leaderboards.ErrUnavailable
	}
	return board, err
}

func (t leaderboardTx) Grant(boardID, providerID string) (leaderboards.Grant, error) {
	return leaderboardGet[leaderboards.Grant](t, leaderboardKey(boardKey(boardID), grantsCollection, providerID))
}

func (t leaderboardTx) Head(key leaderboards.GameKey) (leaderboards.Head, error) {
	return leaderboardGet[leaderboards.Head](t, outcomeHeadKey(key))
}

func (t leaderboardTx) Revoked(boardID, bindingRef string) (leaderboards.Tombstone, error) {
	return leaderboardGet[leaderboards.Tombstone](t, leaderboardKey(boardKey(boardID), revokedCollection, bindingRef))
}

type leaderboardRevisionRecord struct {
	BoardRef       string               `json:"boardRef" firestore:"boardRef"`
	ProviderID     string               `json:"providerId" firestore:"providerId"`
	GameID         string               `json:"gameId" firestore:"gameId"`
	FinishedAt     time.Time            `json:"finishedAt" firestore:"finishedAt"`
	AcceptedAt     time.Time            `json:"acceptedAt" firestore:"acceptedAt"`
	EnqueueShard   int                  `json:"enqueueShard" firestore:"enqueueShard"`
	State          string               `json:"state" firestore:"state"`
	Outcome        leaderboards.Outcome `firestore:"outcome"`
	Receipt        leaderboards.Receipt `firestore:"receipt"`
	WindowVersions map[string]int64     `firestore:"windowVersions"`
}

func (t leaderboardTx) Revision(key leaderboards.GameKey, revision int64) (leaderboards.Revision, error) {
	row, err := leaderboardGet[leaderboardRevisionRecord](t, outcomeRevisionKey(key, revision))
	if err == nil && (row.Outcome.Key() != key || row.Outcome.Revision != revision) {
		err = leaderboards.ErrUnavailable
	}
	return leaderboards.Revision{Outcome: row.Outcome, Receipt: row.Receipt, EnqueueShard: row.EnqueueShard, State: row.State, WindowVersions: row.WindowVersions}, err
}

func (t leaderboardTx) Accept(key leaderboards.GameKey, head leaderboards.Head, revision leaderboards.Revision) error {
	board, err := t.Board(key.BoardID)
	if err != nil {
		return err
	}
	type update struct {
		scope LeaderboardDeliveryScope
		fence leaderboardFence
		known bool
	}
	var updates []update
	versions := make(map[string]int64, 3)
	for _, period := range []leaderboards.Period{leaderboards.Week, leaderboards.Month, leaderboards.Year} {
		window, err := leaderboards.CalendarWindow(period, head.FinishedAt.UTC())
		if err != nil {
			return err
		}
		scope := leaderboardScope(board, window)
		fence, _, err := optionalLeaderboard[leaderboardFence](t, leaderboardFenceKey(scope))
		if err != nil {
			return err
		}
		_, known, err := optionalLeaderboard[leaderboardWindowState](t, leaderboardWindowKey(board.ID, window))
		if err != nil {
			return err
		}
		fence.Version++
		fence.Outstanding++
		fence.Dirty = true
		versions[string(period)] = fence.Version
		updates = append(updates, update{scope, fence, known})
	}
	row := leaderboardRevisionRecord{
		BoardRef: key.BoardID, ProviderID: key.ProviderID, GameID: key.GameID, FinishedAt: head.FinishedAt,
		AcceptedAt: revision.Receipt.AcceptedAt, EnqueueShard: revision.EnqueueShard, State: revision.State,
		Outcome: revision.Outcome, Receipt: revision.Receipt, WindowVersions: versions,
	}
	if err := leaderboardInsert(t, outcomeRevisionKey(key, head.Revision), row); err != nil {
		return err
	}
	if err := leaderboardSet(t, outcomeHeadKey(key), head); err != nil {
		return err
	}
	for _, change := range updates {
		if !change.known {
			state := leaderboardWindowState{Period: change.scope.Window.Period, Start: change.scope.Window.Start}
			if err := leaderboardInsert(t, leaderboardWindowKey(board.ID, change.scope.Window), state); err != nil {
				return err
			}
		}
		if err := leaderboardSet(t, leaderboardFenceKey(change.scope), change.fence); err != nil {
			return err
		}
	}
	return nil
}

func boardEnabled(t leaderboardTx, id string) (leaderboards.Board, error) {
	board, err := t.Board(id)
	if err == nil && board.State != "enabled" {
		err = leaderboards.ErrNotFound
	}
	return board, err
}

func optionalLeaderboard[T any](t leaderboardTx, key *record.Key) (T, bool, error) {
	value, err := leaderboardGet[T](t, key)
	if errors.Is(err, leaderboards.ErrNotFound) {
		return value, false, nil
	}
	return value, err == nil, err
}

// CreateBoard is a trusted setup command, never exposed by the public API.
// It inserts a board and its initial grants atomically, and refuses reuse.
func (r LeaderboardRepository) CreateBoard(ctx context.Context, board leaderboards.Board, grants map[string]leaderboards.Grant) error {
	if !leaderboards.Identifier(board.ID) || record.EscapeID(board.ID) != board.ID || !leaderboards.Identifier(board.AudienceID) ||
		board.State != "enabled" || board.FirstFinish.IsZero() || board.MaxSeats < 2 ||
		board.MaxSeats > leaderboards.MaxSeats || board.MaxPoints < 1 || board.MaxPoints > leaderboards.MaxPoints ||
		len(grants) == 0 || len(grants) > 32 {
		return leaderboards.ErrInvalid
	}
	for providerID, grant := range grants {
		if !leaderboards.Identifier(providerID) || len(grant.Rulesets) == 0 || len(grant.Rulesets) > 64 {
			return leaderboards.ErrInvalid
		}
		for _, ruleset := range grant.Rulesets {
			if !leaderboards.Identifier(ruleset) {
				return leaderboards.ErrInvalid
			}
		}
	}
	return r.write(ctx, func(t leaderboardTx) error {
		_, exists, err := optionalLeaderboard[leaderboards.Board](t, boardKey(board.ID))
		if err != nil {
			return err
		}
		if exists {
			return leaderboards.ErrConflict
		}
		if err = leaderboardInsert(t, boardKey(board.ID), board); err != nil {
			return err
		}
		for providerID, grant := range grants {
			if err = leaderboardInsert(t, leaderboardKey(boardKey(board.ID), grantsCollection, providerID), grant); err != nil {
				return err
			}
		}
		return nil
	})
}
