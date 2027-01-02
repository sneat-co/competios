package leaderboards

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

type ReadRequest struct {
	BoardID string    `json:"boardId"`
	Period  Period    `json:"period"`
	At      time.Time `json:"at"`
	Cursor  string    `json:"cursor,omitempty"`
	Limit   int       `json:"limit,omitempty"`
}

type ViewerVisibility struct {
	Visible      bool       `json:"visible"`
	Version      int64      `json:"identityVersion"`
	OptInRetryAt *time.Time `json:"optInRetryAt,omitempty"`
}

type Standings struct {
	WindowStart      time.Time         `json:"windowStart"`
	WindowEnd        time.Time         `json:"windowEnd"`
	PublicationID    string            `json:"publicationId"`
	PublishedAt      time.Time         `json:"publishedAt"`
	Rows             []Row             `json:"rows"`
	Viewer           *Row              `json:"viewer,omitempty"`
	ViewerVisibility *ViewerVisibility `json:"viewerVisibility,omitempty"`
	NextCursor       string            `json:"nextCursor,omitempty"`
}

type PageSelection struct {
	PublicationID string
	Epoch         int64
	Offset        int
	Count         int
}

type Page struct {
	PublicationID string
	Epoch         int64
	PublishedAt   time.Time
	Rows          []Row
	NextOffset    int
	Viewer        *Row
	Participant   *Participant
}

type Views interface {
	// Serve runs deliver while response delivery is admitted under the
	// authoritative epoch. A tightening drains or cancels stale permits
	// before acknowledging the operation.
	Serve(context.Context, Board, Window, PageSelection, string, func(Page) error) error
	Status(context.Context, Board, Window, GameKey, int64) (WindowStatus, error)
}

type pageCursor struct {
	Scope         string    `json:"scope"`
	PublicationID string    `json:"publication"`
	Epoch         int64     `json:"epoch"`
	Offset        int       `json:"offset"`
	Limit         int       `json:"limit"`
	Expires       time.Time `json:"expiration"`
}

func (s *Service) Read(ctx context.Context, p Principal, req ReadRequest, deliver func(Standings) error) error {
	if !Identifier(req.BoardID) || req.Limit < 0 || req.Limit > 50 || deliver == nil {
		return ErrInvalid
	}
	if req.Limit == 0 {
		req.Limit = 25
	}
	window, err := CalendarWindow(req.Period, req.At)
	if err != nil {
		return err
	}
	board, err := s.readBoards.Read(ctx, req.BoardID, func(ctx context.Context) (Board, error) {
		var board Board
		err := s.repo.Read(ctx, func(tx Tx) error {
			var err error
			board, err = tx.Board(req.BoardID)
			return err
		})
		return board, err
	})
	if err != nil {
		return err
	}
	if board.State != "enabled" || !readAllowed(board.AudienceID, p.AudienceKeys) {
		return ErrNotFound
	}
	now := s.now().UTC()
	days := board.RetentionDays
	if days <= 0 {
		days = 400
	}
	if !window.End.After(now.AddDate(0, 0, -days)) || !window.End.After(board.FirstFinish) {
		return ErrWindow
	}
	scope := s.opaque("leaderboard-cursor-scope", req.BoardID, board.AudienceID, p.ViewerRef, string(window.Period), window.Start.Format(time.RFC3339))
	selection := PageSelection{Count: req.Limit}
	expires := now.Add(5 * time.Minute)
	if req.Cursor != "" {
		cursor, err := s.decodeCursor(req.Cursor)
		if err != nil || cursor.Scope != scope || cursor.Limit != req.Limit || !now.Before(cursor.Expires) {
			return ErrRestart
		}
		selection.PublicationID = cursor.PublicationID
		selection.Epoch = cursor.Epoch
		selection.Offset = cursor.Offset
		expires = cursor.Expires
	}
	viewer := ""
	if p.ViewerRef != "" {
		viewer = s.participantHandle(board.ID, p.ViewerRef)
	}
	return s.views.Serve(ctx, board, window, selection, viewer, func(page Page) error {
		result := Standings{
			WindowStart: window.Start, WindowEnd: window.End, PublicationID: page.PublicationID,
			PublishedAt: page.PublishedAt, Rows: page.Rows, Viewer: page.Viewer,
		}
		if result.Rows == nil {
			result.Rows = []Row{}
		}
		if viewer != "" && page.Participant != nil {
			part := page.Participant
			result.ViewerVisibility = &ViewerVisibility{Visible: part.Visible, Version: part.IdentityVersion}
			if !part.LastWithdrawal.IsZero() && now.Before(part.LastWithdrawal.Add(VisibilityCooldown)) {
				when := part.LastWithdrawal.Add(VisibilityCooldown)
				result.ViewerVisibility.OptInRetryAt = &when
			}
		}
		if page.NextOffset > selection.Offset {
			result.NextCursor = s.encodeCursor(pageCursor{scope, page.PublicationID, page.Epoch, page.NextOffset, req.Limit, expires})
		}
		return deliver(result)
	})
}

func readAllowed(audience string, keys []string) bool {
	if audience == "public" {
		return true
	}
	for _, key := range keys {
		if key == audience && key != "" {
			return true
		}
	}
	return false
}

func (s *Service) encodeCursor(cursor pageCursor) string {
	data, _ := json.Marshal(cursor)
	body := base64.RawURLEncoding.EncodeToString(data)
	return body + "." + s.opaque("leaderboard-cursor", body)
}

func (s *Service) decodeCursor(value string) (pageCursor, error) {
	var cursor pageCursor
	body, signature, ok := strings.Cut(value, ".")
	if !ok || len(value) > 2048 || !hmac.Equal([]byte(signature), []byte(s.opaque("leaderboard-cursor", body))) {
		return cursor, ErrRestart
	}
	data, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return cursor, ErrRestart
	}
	if err = json.Unmarshal(data, &cursor); err != nil || cursor.Offset < 1 || cursor.PublicationID == "" {
		return cursor, ErrRestart
	}
	return cursor, nil
}
