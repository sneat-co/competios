package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
	"golang.org/x/sync/errgroup"
)

type LeaderboardBindingAuthority func(context.Context, leaderboards.Principal, leaderboards.BindingRequest) error

type LeaderboardIdentity struct {
	Views     LeaderboardViews
	Authority LeaderboardBindingAuthority
}

type privacyReceipt struct {
	Fingerprint string                          `firestore:"requestFingerprint"`
	Visibility  *leaderboards.VisibilityReceipt `firestore:"visibility,omitempty"`
	Erasure     *leaderboards.ErasureReceipt    `firestore:"erasure,omitempty"`
	Binding     *leaderboards.BindingReceipt    `firestore:"binding,omitempty"`
	Fences      []privacyFenceWork              `firestore:"fences,omitempty"`
	Drained     bool                            `firestore:"drained,omitempty"`
}

type privacyFenceWork struct {
	Scope LeaderboardDeliveryScope
	Epoch int64
}

type privacyChange struct {
	Handle      string
	Label       string
	Hidden      bool
	RebuildOnly bool
}

type participantWindow struct {
	Period leaderboards.Period `firestore:"period"`
	Start  time.Time           `firestore:"start"`
}

func (r LeaderboardRepository) write(ctx context.Context, call func(leaderboardTx) error) error {
	return r.Update(ctx, func(tx leaderboards.Tx) error { return call(tx.(leaderboardTx)) })
}

func (i LeaderboardIdentity) AuthorizeBinding(ctx context.Context, p leaderboards.Principal, req leaderboards.BindingRequest) error {
	return i.Authority(ctx, p, req)
}

func privacyKey(boardID, op string) *record.Key {
	return leaderboardKey(boardKey(boardID), privacyOperationsCollection, op)
}

func subjectBindingKey(boardID, ref string) *record.Key {
	return leaderboardKey(boardKey(boardID), bindingsCollection, ref)
}

func (i LeaderboardIdentity) SetVisibility(ctx context.Context, req leaderboards.VisibilityRequest,
	handle, op, fingerprint string, now time.Time,
) (leaderboards.VisibilityReceipt, error) {
	var effect privacyReceipt
	err := i.Views.Repository.write(ctx, func(t leaderboardTx) error {
		previous, exists, err := optionalLeaderboard[privacyReceipt](t, privacyKey(req.BoardID, op))
		if err != nil {
			return err
		}
		if exists {
			if previous.Fingerprint != fingerprint || previous.Visibility == nil {
				return leaderboards.ErrConflict
			}
			effect = previous
			return nil
		}
		board, err := boardEnabled(t, req.BoardID)
		if err != nil {
			return err
		}
		key := leaderboardParticipantKey(board.ID, handle)
		part, err := leaderboardGet[leaderboards.Participant](t, key)
		if err != nil {
			return err
		}
		if part.Bindings == 0 {
			return leaderboards.ErrNotFound
		}
		next, tightens, err := leaderboards.NextVisibility(part, req, now)
		if err != nil {
			return err
		}
		effect = privacyReceipt{Fingerprint: fingerprint, Visibility: &leaderboards.VisibilityReceipt{
			OperationID: req.OperationID, Version: next.IdentityVersion, Visible: next.Visible,
		}}
		// A second private hide cannot acknowledge ahead of an earlier
		// effective hide whose permits still need to drain.
		if !next.Visible && !tightens {
			effect.Fences, err = pendingFenceWork(t, board.ID, part.FenceOperation)
			if err != nil {
				return err
			}
		}
		if next.IdentityVersion != part.IdentityVersion && (tightens || next.Visible != part.Visible) {
			effect.Fences, err = i.markParticipantWindows(t, board, handle, tightens, privacyChange{Handle: handle, Hidden: true})
			if err != nil {
				return err
			}
		}
		if next.IdentityVersion != part.IdentityVersion {
			if tightens {
				next.FenceOperation = op
			}
			if next.Visible != part.Visible {
				board.IdentityGeneration++
				if err = leaderboardSet(t, boardKey(board.ID), board); err != nil {
					return err
				}
			}
			if err = leaderboardSet(t, key, next); err != nil {
				return err
			}
		}
		return leaderboardInsert(t, privacyKey(req.BoardID, op), effect)
	})
	if err == nil {
		err = i.finishPrivacy(ctx, req.BoardID, op, effect)
	}
	if err != nil {
		return leaderboards.VisibilityReceipt{}, err
	}
	return *effect.Visibility, nil
}

func (i LeaderboardIdentity) Erase(ctx context.Context, req leaderboards.ErasureRequest,
	ref, op, fingerprint string, now time.Time,
) (leaderboards.ErasureReceipt, error) {
	var effect privacyReceipt
	err := i.Views.Repository.write(ctx, func(t leaderboardTx) error {
		board, err := boardEnabled(t, req.BoardID)
		if err != nil {
			return err
		}
		grant, err := t.Grant(req.BoardID, req.ProviderID)
		if err != nil {
			return err
		}
		if !grant.Enabled {
			return leaderboards.ErrNotFound
		}
		previous, exists, err := optionalLeaderboard[privacyReceipt](t, privacyKey(req.BoardID, op))
		if err != nil {
			return err
		}
		if exists {
			if previous.Fingerprint != fingerprint || previous.Erasure == nil {
				return leaderboards.ErrConflict
			}
			effect = previous
			return nil
		}
		binding, found, err := optionalLeaderboard[leaderboards.Binding](t, subjectBindingKey(board.ID, ref))
		if err != nil {
			return err
		}
		tomb, revoked, err := optionalLeaderboard[leaderboards.Tombstone](t, leaderboardKey(boardKey(board.ID), revokedCollection, ref))
		if err != nil {
			return err
		}
		if !revoked {
			tomb = leaderboards.Tombstone{Version: binding.Version + 1, At: now, FenceOperation: op}
		}
		effect = privacyReceipt{Fingerprint: fingerprint, Erasure: &leaderboards.ErasureReceipt{
			OperationID: req.OperationID, Version: tomb.Version, Status: "erased",
		}}
		if revoked {
			effect.Fences, err = pendingFenceWork(t, board.ID, tomb.FenceOperation)
			if err != nil {
				return err
			}
		}
		if found && !revoked {
			partKey := leaderboardParticipantKey(board.ID, binding.ParticipantHandle)
			part, err := leaderboardGet[leaderboards.Participant](t, partKey)
			if err != nil {
				return err
			}
			if part.Bindings < 1 {
				return leaderboards.ErrUnavailable
			}
			part.Bindings--
			part.IdentityVersion++
			if part.Bindings == 0 {
				part.SubjectRef = ""
				part.Label = ""
				part.Visible = false
				part.LastWithdrawal = now
				part.FenceOperation = op
			}
			// A participant may have other providers' valid points. Until
			// reprojection proves the replacement row, never mask only a
			// portion of its score or serve its previous rank.
			effect.Fences, err = i.markParticipantWindows(t, board, binding.ParticipantHandle, true,
				privacyChange{Handle: binding.ParticipantHandle, Hidden: part.Bindings == 0, RebuildOnly: part.Bindings > 0})
			if err != nil {
				return err
			}
			if err = leaderboardSet(t, partKey, part); err != nil {
				return err
			}
			if err = t.write.Delete(t.ctx, subjectBindingKey(board.ID, ref)); err != nil {
				return err
			}
		}
		if !revoked {
			board.IdentityGeneration++
			board.BindingGeneration++
			if err = leaderboardSet(t, boardKey(board.ID), board); err != nil {
				return err
			}
			if err = leaderboardInsert(t, leaderboardKey(boardKey(board.ID), revokedCollection, ref), tomb); err != nil {
				return err
			}
		}
		return leaderboardInsert(t, privacyKey(req.BoardID, op), effect)
	})
	if err == nil {
		err = i.finishPrivacy(ctx, req.BoardID, op, effect)
	}
	if err != nil {
		return leaderboards.ErasureReceipt{}, err
	}
	return *effect.Erasure, nil
}

func (i LeaderboardIdentity) Bind(ctx context.Context, req leaderboards.BindingRequest,
	ref, handle, op, fingerprint string, _ time.Time,
) (leaderboards.BindingReceipt, error) {
	var effect privacyReceipt
	err := i.Views.Repository.write(ctx, func(t leaderboardTx) error {
		previous, exists, err := optionalLeaderboard[privacyReceipt](t, privacyKey(req.BoardID, op))
		if err != nil {
			return err
		}
		if exists {
			if previous.Fingerprint != fingerprint || previous.Binding == nil {
				return leaderboards.ErrConflict
			}
			effect = previous
			return nil
		}
		board, err := boardEnabled(t, req.BoardID)
		if err != nil {
			return err
		}
		grant, err := t.Grant(req.BoardID, req.ProviderID)
		if err != nil {
			return err
		}
		if !grant.Enabled {
			return leaderboards.ErrNotFound
		}
		if _, err = t.Revoked(board.ID, ref); err == nil {
			return leaderboards.ErrConflict
		}
		if !errors.Is(err, leaderboards.ErrNotFound) {
			return err
		}
		bindingKey := subjectBindingKey(board.ID, ref)
		binding, exists, err := optionalLeaderboard[leaderboards.Binding](t, bindingKey)
		if err != nil {
			return err
		}
		if binding.Version != req.ExpectedVersion {
			return leaderboards.ErrStale
		}
		if exists && binding.ParticipantHandle != handle {
			return leaderboards.ErrConflict
		}
		partKey := leaderboardParticipantKey(board.ID, handle)
		part, known, err := optionalLeaderboard[leaderboards.Participant](t, partKey)
		if err != nil {
			return err
		}
		next, tightens, err := bindingParticipant(part, known, exists, req, handle)
		if err != nil {
			return err
		}
		if !exists || next.IdentityVersion != part.IdentityVersion {
			binding.Version++
			binding.ParticipantHandle = handle
		}
		effect = privacyReceipt{Fingerprint: fingerprint, Binding: &leaderboards.BindingReceipt{
			OperationID: req.OperationID, BindingVersion: binding.Version, IdentityVersion: next.IdentityVersion,
		}}
		if tightens {
			effect.Fences, err = i.markParticipantWindows(t, board, handle, true,
				privacyChange{Handle: handle, Label: next.Label})
			if err != nil {
				return err
			}
		}
		if !exists || next.IdentityVersion != part.IdentityVersion {
			board.IdentityGeneration++
			if !exists {
				board.BindingGeneration++
			}
			if err = leaderboardSet(t, boardKey(board.ID), board); err != nil {
				return err
			}
			if err = leaderboardSet(t, bindingKey, binding); err != nil {
				return err
			}
			if err = leaderboardSet(t, partKey, next); err != nil {
				return err
			}
		}
		return leaderboardInsert(t, privacyKey(req.BoardID, op), effect)
	})
	if err == nil {
		err = i.finishPrivacy(ctx, req.BoardID, op, effect)
	}
	if err != nil {
		return leaderboards.BindingReceipt{}, err
	}
	return *effect.Binding, nil
}

func bindingParticipant(part leaderboards.Participant, known, existingBinding bool, req leaderboards.BindingRequest, handle string) (
	leaderboards.Participant, bool, error,
) {
	if !known {
		part = leaderboards.Participant{Handle: handle, SubjectRef: req.ParticipantRef, Label: leaderboards.DefaultLabel(handle)}
	} else if part.Bindings == 0 && part.SubjectRef == "" && !existingBinding {
		part.SubjectRef = req.ParticipantRef
		part.Label = leaderboards.DefaultLabel(handle)
	} else if part.SubjectRef != req.ParticipantRef {
		return part, false, leaderboards.ErrConflict
	}
	if !existingBinding {
		part.Bindings++
	}
	rename := req.DisplayLabel != nil && *req.DisplayLabel != part.Label
	if rename {
		if known && (req.ExpectedIdentityVersion == nil || *req.ExpectedIdentityVersion != part.IdentityVersion) {
			return part, false, leaderboards.ErrStale
		}
		part.Label = *req.DisplayLabel
	}
	if !known || rename || !existingBinding {
		part.IdentityVersion++
	}
	return part, rename && part.Visible, nil
}

func (i LeaderboardIdentity) markParticipantWindows(t leaderboardTx, board leaderboards.Board, handle string,
	tightens bool, change privacyChange,
) ([]privacyFenceWork, error) {
	windows, err := readLeaderboardCollection[participantWindow](t,
		leaderboardParticipantKey(board.ID, handle), participantWindowsCollection, 256)
	if err != nil {
		return nil, err
	}
	var work []privacyFenceWork
	type update struct {
		key   *record.Key
		value leaderboardFence
	}
	var updates []update
	for _, entry := range windows {
		window, err := leaderboards.CalendarWindow(entry.Period, entry.Start.UTC())
		if err != nil {
			return nil, err
		}
		scope := leaderboardScope(board, window)
		key := leaderboardFenceKey(scope)
		fence, _, err := optionalLeaderboard[leaderboardFence](t, key)
		if err != nil {
			return nil, err
		}
		fence.Version++
		fence.Dirty = true
		if tightens && i.Views.mayExpose(t.ctx, scope, fence, handle) {
			fence.Epoch++
			fence.State = "blocked"
			fence.Pending = mergePrivacyChange(fence.Pending, change)
			if len(fence.Pending) > 256 {
				fence.Pending = []privacyChange{{RebuildOnly: true}}
			}
			work = append(work, privacyFenceWork{scope, fence.Epoch})
		}
		updates = append(updates, update{key, fence})
	}
	for _, entry := range updates {
		if err = leaderboardSet(t, entry.key, entry.value); err != nil {
			return nil, err
		}
	}
	return work, nil
}

func mergePrivacyChange(changes []privacyChange, change privacyChange) []privacyChange {
	for index, item := range changes {
		if item.Handle == change.Handle {
			if !item.Hidden && !item.RebuildOnly {
				changes[index] = change
			}
			return changes
		}
	}
	return append(changes, change)
}

func readLeaderboardCollection[T any](t leaderboardTx, parent *record.Key, collection string, limit int) ([]T, error) {
	query := dal.From(dal.NewCollectionRef(collection, "", parent)).NewQuery().Limit(limit + 1).
		SelectIntoRecord(func() record.Record {
			return record.NewRecordWithData(record.NewIncompleteKey(collection, reflect.String, parent), new(T))
		})
	rows, err := dal.ExecuteQueryAndReadAllToRecords(t.ctx, query, t.read, dal.WithLimit(limit+1))
	if err != nil {
		return nil, err
	}
	if len(rows) > limit {
		return nil, leaderboards.ErrUnavailable
	}
	result := make([]T, 0, len(rows))
	for _, row := range rows {
		result = append(result, *row.Data().(*T))
	}
	return result, nil
}

func pendingFenceWork(t leaderboardTx, boardID, op string) ([]privacyFenceWork, error) {
	if op == "" {
		return nil, nil
	}
	previous, err := leaderboardGet[privacyReceipt](t, privacyKey(boardID, op))
	if err != nil {
		return nil, err
	}
	if previous.Drained {
		return nil, nil
	}
	return previous.Fences, nil
}

func (i LeaderboardIdentity) finishPrivacy(ctx context.Context, boardID, op string, receipt privacyReceipt) error {
	if receipt.Drained || len(receipt.Fences) == 0 {
		return nil
	}
	group, groupCtx := errgroup.WithContext(ctx)
	for _, target := range receipt.Fences {
		group.Go(func() error {
			// A proven current-epoch overlay can serve immediately. The
			// acknowledgement still waits for old response permits to drain.
			_ = i.Views.tryOverlay(groupCtx, target.Scope)
			return i.Views.Gate.Fence(groupCtx, target.Scope, target.Epoch)
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	receipt.Drained = true
	return i.Views.Repository.write(ctx, func(t leaderboardTx) error {
		return leaderboardSet(t, privacyKey(boardID, op), receipt)
	})
}

func (v LeaderboardViews) tryOverlay(ctx context.Context, scope LeaderboardDeliveryScope) error {
	fence, _, err := v.loadFenceAndParticipant(ctx, scope, "")
	if err != nil || fence.State != "blocked" || fence.Base == "" {
		return err
	}
	var changes []leaderboards.Change
	root := windowObjectRoot(scope) + "/" + fence.Base
	for _, change := range fence.Pending {
		if change.RebuildOnly {
			return nil
		}
		view, found, err := v.lookupViewer(ctx, root, change.Handle)
		if err != nil {
			return err
		}
		if found {
			changes = append(changes, leaderboards.Change{Ordinal: view.Ordinal, Points: view.Row.Points, Excluded: change.Hidden, Label: change.Label})
		}
	}
	obj := leaderboardOverlay{Epoch: fence.Epoch, Base: fence.Base, Changes: changes}
	// The overlay consists of strings, booleans and integers and has already
	// passed the edit-count and label-size bounds.
	raw, _ := json.Marshal(obj)
	digest := sha256.Sum256(raw)
	id := hex.EncodeToString(digest[:])
	if err = v.Objects.PutImmutable(ctx, root+"/overlays/"+id, raw); err != nil {
		return err
	}
	return v.Repository.write(ctx, func(t leaderboardTx) error {
		current, err := leaderboardGet[leaderboardFence](t, leaderboardFenceKey(scope))
		if err != nil {
			return err
		}
		if current.Epoch != fence.Epoch || current.Base != fence.Base || current.State != "blocked" {
			return nil
		}
		current.Overlay = id
		current.State = "overlay"
		return leaderboardSet(t, leaderboardFenceKey(scope), current)
	})
}
