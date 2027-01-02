package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/leaderboards"
)

// LeaderboardObjects stores private immutable projection artifacts. Get returns
// leaderboards.ErrNotFound for missing objects. PutImmutable accepts an
// identical retry and rejects conflicting content for an existing key.
type LeaderboardObjects interface {
	Get(context.Context, string) ([]byte, error)
	PutImmutable(context.Context, string, []byte) error
}

type LeaderboardDeliveryScope struct {
	BoardID    string
	AudienceID string
	Window     leaderboards.Window
}

// LeaderboardDeliveryGate coordinates delivery across all replicas and edge
// proxies. Fence sets a durable monotonic admit floor and drains or cancels
// lower-epoch deliveries before returning. Deliver at a lower epoch must
// reject without invoking the callback.
type LeaderboardDeliveryGate interface {
	Deliver(context.Context, LeaderboardDeliveryScope, int64, func() error) error
	Fence(context.Context, LeaderboardDeliveryScope, int64) error
}

type LeaderboardViews struct {
	Repository LeaderboardRepository
	Objects    LeaderboardObjects
	Gate       LeaderboardDeliveryGate
	Now        func() time.Time
	fenceReads *leaderboards.ReadCohorts[LeaderboardDeliveryScope, leaderboardFence]
}

// WithReadCohorts enables bounded batching of public-scope authoritative
// fences. It neither caches epochs nor batches participant identity reads.
func (v LeaderboardViews) WithReadCohorts() LeaderboardViews {
	v.fenceReads = new(leaderboards.ReadCohorts[LeaderboardDeliveryScope, leaderboardFence])
	return v
}

type leaderboardFence struct {
	Epoch       int64             `firestore:"requiredEpoch"`
	Base        string            `firestore:"activePublication"`
	Overlay     string            `firestore:"overlayRef,omitempty"`
	State       string            `firestore:"state"`
	Version     int64             `firestore:"version"`
	Dirty       bool              `firestore:"dirty"`
	Pending     []privacyChange   `firestore:"pending,omitempty"`
	Retained    []leaderboardBase `firestore:"retained,omitempty"`
	Outstanding int64             `firestore:"outstanding"`
}

type leaderboardBase struct {
	ID    string
	Until time.Time
}

func (v LeaderboardViews) mayExpose(ctx context.Context, scope LeaderboardDeliveryScope,
	fence leaderboardFence, handle string,
) bool {
	for _, base := range append(fence.Retained, leaderboardBase{ID: fence.Base}) {
		if base.ID == "" || !base.Until.IsZero() && !v.Now().UTC().Before(base.Until) {
			continue
		}
		_, found, err := v.lookupViewer(ctx, windowObjectRoot(scope)+"/"+base.ID, handle)
		if err != nil {
			// Uncertain exposure requires protection, not stale service.
			return true
		}
		if found {
			return true
		}
	}
	return false
}

type leaderboardManifest struct {
	Epoch          int64
	Rows           int
	PublishedAt    time.Time
	SourceVersion  int64
	ViewerPrefixes []string
}

type leaderboardOverlay struct {
	Epoch   int64
	Base    string
	Changes []leaderboards.Change
}

type leaderboardViewer struct {
	Ordinal int
	Row     leaderboards.Row
}

const leaderboardPageSize = 50

func leaderboardWindowKey(boardID string, w leaderboards.Window) *record.Key {
	return leaderboardKey(boardKey(boardID), leaderboardWindowsCollection, string(w.Period)+"."+w.Start.Format("2006-01-02"))
}

func leaderboardFenceKey(scope LeaderboardDeliveryScope) *record.Key {
	return leaderboardKey(leaderboardWindowKey(scope.BoardID, scope.Window), audienceFencesCollection, scope.AudienceID)
}

func leaderboardParticipantKey(boardID, handle string) *record.Key {
	return leaderboardKey(boardKey(boardID), participantsCollection, handle)
}

func leaderboardScope(board leaderboards.Board, w leaderboards.Window) LeaderboardDeliveryScope {
	return LeaderboardDeliveryScope{BoardID: board.ID, AudienceID: board.AudienceID, Window: w}
}

func windowObjectRoot(scope LeaderboardDeliveryScope) string {
	return fmt.Sprintf("competios/%s/%s.%s/%s", scope.BoardID, scope.Window.Period,
		scope.Window.Start.Format("2006-01-02"), scope.AudienceID)
}

func (v LeaderboardViews) loadFenceAndParticipant(ctx context.Context, scope LeaderboardDeliveryScope, viewer string) (leaderboardFence, *leaderboards.Participant, error) {
	if v.fenceReads != nil {
		fence, err := v.fenceReads.Read(ctx, scope, func(ctx context.Context) (leaderboardFence, error) {
			fence, _, err := v.loadFenceAndParticipantDirect(ctx, scope, "")
			return fence, err
		})
		if err != nil || viewer == "" {
			return fence, nil, err
		}
		participant, err := v.loadParticipant(ctx, scope.BoardID, viewer)
		return fence, participant, err
	}
	return v.loadFenceAndParticipantDirect(ctx, scope, viewer)
}

func (v LeaderboardViews) loadParticipant(ctx context.Context, boardID, viewer string) (*leaderboards.Participant, error) {
	var participant *leaderboards.Participant
	err := v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		value, found, err := optionalLeaderboard[leaderboards.Participant](tx.(leaderboardTx), leaderboardParticipantKey(boardID, viewer))
		if err == nil && found && value.Bindings > 0 {
			participant = &value
		}
		return err
	})
	return participant, err
}

func (v LeaderboardViews) loadFenceAndParticipantDirect(ctx context.Context, scope LeaderboardDeliveryScope,
	viewer string,
) (leaderboardFence, *leaderboards.Participant, error) {
	var fence leaderboardFence
	var participant *leaderboards.Participant
	err := v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		t := tx.(leaderboardTx)
		var err error
		fence, _, err = optionalLeaderboard[leaderboardFence](t, leaderboardFenceKey(scope))
		if err != nil || viewer == "" {
			return err
		}
		value, found, err := optionalLeaderboard[leaderboards.Participant](t, leaderboardParticipantKey(scope.BoardID, viewer))
		if err == nil && found && value.Bindings > 0 {
			participant = &value
		}
		return err
	})
	return fence, participant, err
}

func (v LeaderboardViews) Serve(ctx context.Context, board leaderboards.Board, w leaderboards.Window,
	request leaderboards.PageSelection, viewer string, deliver func(leaderboards.Page) error,
) error {
	scope := leaderboardScope(board, w)
	fence, participant, err := v.loadFenceAndParticipant(ctx, scope, viewer)
	if err != nil {
		return err
	}
	if request.PublicationID != "" && request.Epoch != fence.Epoch {
		return leaderboards.ErrRestart
	}
	if fence.State == "blocked" {
		return leaderboards.ErrPublicationBlocked
	}
	page, err := v.page(ctx, scope, fence, request, viewer, participant)
	if err != nil {
		return err
	}
	return v.Gate.Deliver(ctx, scope, fence.Epoch, func() error {
		// If a fence write committed before invoking Fence on the gate, this
		// recheck rejects materialized old data even in that brief interval.
		current, _, err := v.loadFenceAndParticipant(ctx, scope, "")
		if err != nil {
			return err
		}
		if current.Epoch != fence.Epoch || current.State == "blocked" {
			return leaderboards.ErrRestart
		}
		return deliver(page)
	})
}

func (v LeaderboardViews) page(ctx context.Context, scope LeaderboardDeliveryScope, fence leaderboardFence,
	request leaderboards.PageSelection, viewer string, participant *leaderboards.Participant,
) (leaderboards.Page, error) {
	selection := fence.Base
	if fence.Overlay != "" {
		selection += "~" + fence.Overlay
	}
	if request.PublicationID != "" {
		selection = request.PublicationID
	}
	if selection == "" {
		return leaderboards.Page{Epoch: fence.Epoch, Participant: participant}, nil
	}
	base, id, hasOverlay := strings.Cut(selection, "~")
	root := windowObjectRoot(scope) + "/" + base
	manifest, err := getLeaderboardObject[leaderboardManifest](ctx, v.Objects, root+"/manifest")
	if err != nil {
		if request.PublicationID != "" && errors.Is(err, leaderboards.ErrNotFound) {
			return leaderboards.Page{}, leaderboards.ErrRestart
		}
		return leaderboards.Page{}, leaderboards.ErrUnavailable
	}
	var changes []leaderboards.Change
	if hasOverlay {
		payload, err := getLeaderboardObject[leaderboardOverlay](ctx, v.Objects, root+"/overlays/"+id)
		if err != nil || payload.Base != base || payload.Epoch != fence.Epoch {
			return leaderboards.Page{}, leaderboards.ErrRestart
		}
		changes = payload.Changes
	} else if manifest.Epoch != fence.Epoch {
		return leaderboards.Page{}, leaderboards.ErrRestart
	}
	overlay, err := leaderboards.NewOverlay(changes)
	if err != nil {
		return leaderboards.Page{}, err
	}
	rows, next, err := v.readRows(ctx, root, manifest, overlay, request)
	if err != nil {
		return leaderboards.Page{}, err
	}
	var viewerRow *leaderboards.Row
	if viewer != "" && participant != nil && participant.Visible {
		lookup, found, err := v.lookupViewerIn(ctx, root, manifest, viewer)
		if err != nil {
			return leaderboards.Page{}, err
		}
		if found {
			if row, ok := overlay.Apply(lookup.Ordinal, lookup.Row); ok {
				viewerRow = &row
			}
		}
	}
	return leaderboards.Page{PublicationID: selection, Epoch: fence.Epoch, PublishedAt: manifest.PublishedAt,
		Rows: rows, NextOffset: next, Viewer: viewerRow, Participant: participant}, nil
}

func (v LeaderboardViews) readRows(ctx context.Context, root string, manifest leaderboardManifest, overlay leaderboards.Overlay,
	request leaderboards.PageSelection,
) ([]leaderboards.Row, int, error) {
	rows := make([]leaderboards.Row, 0, request.Count)
	chunkNumber := -1
	var chunk []leaderboards.Row
	next := request.Offset
	for ordinal := request.Offset; ordinal < manifest.Rows; ordinal++ {
		if change := overlay.ByOrdinal[ordinal]; change.Excluded {
			continue
		}
		if len(rows) == request.Count {
			return rows, next, nil
		}
		index := ordinal / leaderboardPageSize
		if index != chunkNumber {
			var err error
			chunk, err = getLeaderboardObject[[]leaderboards.Row](ctx, v.Objects, root+"/pages/"+strconv.Itoa(index))
			if err != nil {
				return nil, 0, leaderboards.ErrUnavailable
			}
			chunkNumber = index
		}
		i := ordinal % leaderboardPageSize
		if i >= len(chunk) {
			return nil, 0, leaderboards.ErrUnavailable
		}
		row, _ := overlay.Apply(ordinal, chunk[i])
		rows = append(rows, row)
		next = ordinal + 1
	}
	return rows, 0, nil
}

func (v LeaderboardViews) lookupViewer(ctx context.Context, root, handle string) (leaderboardViewer, bool, error) {
	manifest, err := getLeaderboardObject[leaderboardManifest](ctx, v.Objects, root+"/manifest")
	if err != nil {
		return leaderboardViewer{}, false, err
	}
	return v.lookupViewerIn(ctx, root, manifest, handle)
}

func (v LeaderboardViews) lookupViewerIn(ctx context.Context, root string, manifest leaderboardManifest, handle string) (
	leaderboardViewer, bool, error,
) {
	prefix := viewerPrefix(handle)
	if _, found := slices.BinarySearch(manifest.ViewerPrefixes, prefix); !found {
		return leaderboardViewer{}, false, nil
	}
	index, err := getLeaderboardObject[map[string]leaderboardViewer](ctx, v.Objects, root+"/viewer/"+prefix)
	if err != nil {
		return leaderboardViewer{}, false, leaderboards.ErrUnavailable
	}
	found, ok := index[handle]
	if ok && (found.Row.Handle != handle || found.Ordinal < 0 || found.Ordinal >= manifest.Rows) {
		return leaderboardViewer{}, false, leaderboards.ErrUnavailable
	}
	return found, ok, nil
}

func viewerPrefix(handle string) string { return handle[:min(2, len(handle))] }

func getLeaderboardObject[T any](ctx context.Context, objects LeaderboardObjects, key string) (T, error) {
	var value T
	body, err := objects.Get(ctx, key)
	if err != nil {
		return value, err
	}
	if len(body) > 100<<10 {
		return value, leaderboards.ErrUnavailable
	}
	if err = json.Unmarshal(body, &value); err != nil {
		return value, leaderboards.ErrUnavailable
	}
	return value, nil
}

func putLeaderboardObject(ctx context.Context, objects LeaderboardObjects, key string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(body) > 100<<10 {
		return leaderboards.ErrUnavailable
	}
	return objects.PutImmutable(ctx, key, body)
}

func (v LeaderboardViews) Status(ctx context.Context, board leaderboards.Board, w leaderboards.Window, key leaderboards.GameKey,
	revision int64,
) (leaderboards.WindowStatus, error) {
	value := leaderboards.WindowStatus{Period: w.Period, Start: w.Start, Status: "pending"}
	days := board.RetentionDays
	if days <= 0 {
		days = 400
	}
	if !w.End.After(v.Now().UTC().AddDate(0, 0, -days)) {
		value.Status = "retired"
		return value, nil
	}
	scope := leaderboardScope(board, w)
	fence, _, err := v.loadFenceAndParticipant(ctx, scope, "")
	if err != nil {
		return value, err
	}
	if fence.State == "blocked" {
		value.Status = "blocked"
		return value, nil
	}
	if fence.Base == "" {
		return value, nil
	}
	var required int64
	err = v.Repository.Read(ctx, func(tx leaderboards.Tx) error {
		row, err := tx.Revision(key, revision)
		required = row.WindowVersions[string(w.Period)]
		return err
	})
	if err != nil {
		return value, err
	}
	manifest, err := getLeaderboardObject[leaderboardManifest](ctx, v.Objects, windowObjectRoot(scope)+"/"+fence.Base+"/manifest")
	if err != nil {
		return value, err
	}
	if required > 0 && manifest.SourceVersion >= required {
		value.Status = "published"
		value.PublicationID = fence.Base
		if fence.Overlay != "" {
			value.PublicationID += "~" + fence.Overlay
		}
	}
	return value, nil
}
