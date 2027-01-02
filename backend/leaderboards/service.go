package leaderboards

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"
)

type Principal struct {
	ProviderID           string
	ViewerRef            string
	IdentityAuthorityRef string
	AudienceKeys         []string
}

type Receipt struct {
	BoardID    string    `json:"boardId"`
	ProviderID string    `json:"providerId"`
	GameID     string    `json:"gameId"`
	Revision   int64     `json:"revision"`
	AcceptedAt time.Time `json:"acceptedAt"`
	Watermark  string    `json:"acceptanceWatermark"`
}

type Head struct {
	Revision        int64       `firestore:"latestRevision"`
	RulesetID       string      `firestore:"rulesetId"`
	FinishedAt      time.Time   `firestore:"finishedAt"`
	Kind            OutcomeKind `firestore:"kind"`
	Seats           []string    `firestore:"seats"`
	ResultRevision  int64       `firestore:"resultRevision"`
	AppliedRevision int64       `firestore:"appliedRevision"`
}

type Revision struct {
	// SubjectID in stored entries is a board/provider-scoped opaque binding
	// reference. It is never the provider input or an account identifier.
	Outcome        Outcome `firestore:",inline"`
	Receipt        Receipt `firestore:"receipt"`
	EnqueueShard   int     `firestore:"enqueueShard"`
	State          string  `firestore:"state"`
	WindowVersions map[string]int64
}

type Binding struct {
	ParticipantHandle string `firestore:"participantHandle"`
	Version           int64  `firestore:"bindingVersion"`
}

type Tombstone struct {
	Version        int64     `firestore:"bindingVersion"`
	At             time.Time `firestore:"retiredAt"`
	FenceOperation string    `firestore:"fenceOperation,omitempty"`
}

type Repository interface {
	Read(context.Context, func(Tx) error) error
	Update(context.Context, func(Tx) error) error
}

type Tx interface {
	Board(boardID string) (Board, error)
	Grant(boardID, providerID string) (Grant, error)
	Head(GameKey) (Head, error)
	Revision(GameKey, int64) (Revision, error)
	Revoked(boardID, bindingRef string) (Tombstone, error)
	Accept(GameKey, Head, Revision) error
}

type RateLimiter interface {
	Allow(context.Context, string, string, string) error
}

type Service struct {
	repo       Repository
	views      Views
	identity   Identity
	limit      RateLimiter
	key        []byte
	now        func() time.Time
	readBoards ReadCohorts[string, Board]
}

func New(repo Repository, views Views, identity Identity, limiter RateLimiter, key []byte, now func() time.Time) (*Service, error) {
	if repo == nil || views == nil || identity == nil || limiter == nil || len(key) < 32 {
		return nil, ErrUnavailable
	}
	if now == nil {
		now = time.Now
	}
	return &Service{repo: repo, views: views, identity: identity, limit: limiter, key: slices.Clone(key), now: now}, nil
}

func (s *Service) opaque(purpose string, parts ...string) string {
	mac := hmac.New(sha256.New, s.key)
	body, _ := json.Marshal(parts)
	mac.Write([]byte(purpose))
	mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) bindingRef(boardID, providerID, subjectID string) string {
	return s.opaque("leaderboard-subject", boardID, providerID, subjectID)
}

func readProviderGrant(tx Tx, boardID, providerID string) (Board, Grant, error) {
	board, err := tx.Board(boardID)
	if err != nil {
		return Board{}, Grant{}, err
	}
	if board.State != "enabled" {
		return Board{}, Grant{}, ErrNotFound
	}
	grant, err := tx.Grant(boardID, providerID)
	if err != nil {
		return Board{}, Grant{}, err
	}
	if !grant.Enabled {
		return Board{}, Grant{}, ErrNotFound
	}
	return board, grant, nil
}

func (s *Service) Submit(ctx context.Context, p Principal, out Outcome) (Receipt, error) {
	var receipt Receipt
	key := out.Key()
	if !key.Valid() {
		return receipt, ErrInvalid
	}
	if p.ProviderID == "" || p.ProviderID != key.ProviderID {
		return receipt, ErrNotFound
	}
	if err := s.limit.Allow(ctx, "submit", key.BoardID, key.ProviderID); err != nil {
		return receipt, err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	err := s.repo.Update(ctx, func(tx Tx) error {
		board, grant, err := readProviderGrant(tx, key.BoardID, key.ProviderID)
		if err != nil {
			return err
		}
		if !slices.Contains(grant.Rulesets, out.RulesetID) {
			return ErrNotFound
		}
		input, err := Normalize(out, board)
		if err != nil {
			return err
		}
		s.replaceRefs(&input)
		accepted, err := tx.Revision(key, input.Revision)
		if err == nil {
			matches, compareErr := matchesOutcome(tx, accepted.Outcome, input)
			if compareErr != nil {
				return compareErr
			}
			if !matches {
				return ErrConflict
			}
			receipt = accepted.Receipt
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		head, err := tx.Head(key)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err = canAppend(board, grant, head, input, now); err != nil {
			return err
		}
		// Preserve the protected binding token for erasure comparison. Active
		// projection resolves only live bindings; no terminal binding can
		// ever map the stored token to a participant.
		if input.Kind == Result && head.Revision > 0 {
			previous, loadErr := tx.Revision(key, head.ResultRevision)
			if loadErr != nil {
				return loadErr
			}
			if err = preserveRevocations(tx, previous.Outcome, input); err != nil {
				return err
			}
		}
		if input.Kind == Result {
			head.ResultRevision = input.Revision
		}
		if input.Revision == 1 {
			head.Seats = make([]string, len(input.Entries))
			for i, entry := range input.Entries {
				head.Seats[i] = entry.Seat
			}
		}
		head.Revision = input.Revision
		head.FinishedAt = input.FinishedAt
		head.RulesetID = input.RulesetID
		head.Kind = input.Kind
		stamp := s.opaque("leaderboard-receipt", key.BoardID, key.ProviderID, key.GameID, strconv.FormatInt(input.Revision, 10), now.Format(time.RFC3339Nano))
		receipt = Receipt{key.BoardID, key.ProviderID, key.GameID, input.Revision, now, stamp}
		return tx.Accept(key, head, Revision{Outcome: input, Receipt: receipt, EnqueueShard: int(s.opaque("leaderboard-shard", key.BoardID, key.ProviderID, key.GameID)[0]) % 32, State: "pending"})
	})
	return receipt, err
}

func (s *Service) replaceRefs(out *Outcome) {
	for i := range out.Entries {
		seat := &out.Entries[i]
		if seat.SubjectID != "" {
			seat.SubjectID = s.bindingRef(out.BoardID, out.ProviderID, seat.SubjectID)
		}
	}
}

func canAppend(board Board, grant Grant, head Head, out Outcome, now time.Time) error {
	if head.Revision != out.Revision-1 {
		return ErrStale
	}
	if out.Revision > 1 {
		if grant.DenyRevisions || grant.DenyVoid && out.Kind == Void {
			return ErrNotFound
		}
		if !out.FinishedAt.Equal(head.FinishedAt) || out.RulesetID != head.RulesetID {
			return ErrConflict
		}
		if out.Kind == Result {
			if len(out.Entries) != len(head.Seats) {
				return ErrConflict
			}
			for i, seat := range head.Seats {
				if seat != out.Entries[i].Seat {
					return ErrConflict
				}
			}
		}
	}
	days := board.AdmissionDays
	if days <= 0 {
		days = 30
	}
	if out.FinishedAt.Before(board.FirstFinish) || out.FinishedAt.After(now) ||
		!now.Before(out.FinishedAt.AddDate(0, 0, days)) {
		return ErrInvalid
	}
	return nil
}

func preserveRevocations(tx Tx, original, current Outcome) error {
	for i, entry := range original.Entries {
		if entry.SubjectID == current.Entries[i].SubjectID {
			continue
		}
		if entry.SubjectID == "" {
			return ErrConflict
		}
		_, err := tx.Revoked(original.BoardID, entry.SubjectID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if current.Entries[i].SubjectID != "" {
			return ErrConflict
		}
		current.Entries[i].SubjectID = entry.SubjectID
	}
	return nil
}

func matchesOutcome(tx Tx, old, current Outcome) (bool, error) {
	if old.Key() != current.Key() || old.Revision != current.Revision || old.RulesetID != current.RulesetID ||
		old.Kind != current.Kind || !old.FinishedAt.Equal(current.FinishedAt) ||
		len(old.Entries) != len(current.Entries) {
		return false, nil
	}
	for i, entry := range old.Entries {
		submitted := current.Entries[i]
		if entry.Seat != submitted.Seat || entry.Points != submitted.Points || entry.Status != submitted.Status ||
			!samePlace(entry.Place, submitted.Place) {
			return false, nil
		}
		if entry.SubjectID == submitted.SubjectID {
			continue
		}
		if entry.SubjectID == "" || submitted.SubjectID != "" {
			return false, nil
		}
		_, err := tx.Revoked(old.BoardID, entry.SubjectID)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

func samePlace(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type StatusRequest struct {
	BoardID    string   `json:"boardId"`
	ProviderID string   `json:"providerId"`
	GameID     string   `json:"gameId"`
	Revision   *int64   `json:"revision,omitempty"`
	Submitted  *Outcome `json:"submittedOutcome,omitempty"`
}

type WindowStatus struct {
	Period        Period    `json:"period"`
	Start         time.Time `json:"windowStart"`
	Status        string    `json:"status"`
	PublicationID string    `json:"publicationId,omitempty"`
}

type Status struct {
	EffectiveRevision int64          `json:"effectiveRevision,omitempty"`
	EffectiveKind     OutcomeKind    `json:"effectiveKind,omitempty"`
	Accepted          *Receipt       `json:"acceptedRevision,omitempty"`
	Comparison        string         `json:"comparison,omitempty"`
	Windows           []WindowStatus `json:"windows"`
}

func (s *Service) Status(ctx context.Context, p Principal, req StatusRequest) (Status, error) {
	response := Status{Windows: []WindowStatus{}}
	key := GameKey{req.BoardID, req.ProviderID, req.GameID}
	if !key.Valid() {
		return response, ErrInvalid
	}
	if p.ProviderID == "" || p.ProviderID != req.ProviderID {
		return response, ErrNotFound
	}
	if req.Revision != nil && *req.Revision < 1 || req.Submitted != nil &&
		(req.Revision == nil || req.Submitted.Key() != key || req.Submitted.Revision != *req.Revision) {
		return response, ErrInvalid
	}
	if err := s.limit.Allow(ctx, "status", key.BoardID, key.ProviderID); err != nil {
		return response, err
	}
	var board Board
	var head Head
	err := s.repo.Read(ctx, func(tx Tx) error {
		var grant Grant
		var err error
		board, grant, err = readProviderGrant(tx, key.BoardID, key.ProviderID)
		if err != nil {
			return err
		}
		head, err = tx.Head(key)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if head.Revision > 0 && !slices.Contains(grant.Rulesets, head.RulesetID) {
			return ErrNotFound
		}
		response.EffectiveRevision = head.Revision
		response.EffectiveKind = head.Kind
		return s.compareStatus(tx, key, board, head, req, &response)
	})
	if err != nil || head.Revision == 0 {
		return response, err
	}
	for _, period := range []Period{Week, Month, Year} {
		window, err := CalendarWindow(period, head.FinishedAt.UTC())
		if err != nil {
			return Status{}, ErrUnavailable
		}
		win, err := s.views.Status(ctx, board, window, key, head.Revision)
		if err != nil {
			// The receipt and head were already proved by the provider-
			// authorized transaction. A projection outage blocks only its
			// window and is never a reason to redeliver the outcome.
			win = WindowStatus{Period: period, Start: window.Start, Status: "blocked"}
		}
		response.Windows = append(response.Windows, win)
	}
	return response, nil
}

func (s *Service) compareStatus(tx Tx, key GameKey, board Board, head Head, req StatusRequest, response *Status) error {
	if req.Revision == nil {
		return nil
	}
	var input Outcome
	if req.Submitted != nil {
		var err error
		input, err = Normalize(*req.Submitted, board)
		if err != nil {
			return err
		}
		s.replaceRefs(&input)
	}
	rev, err := tx.Revision(key, *req.Revision)
	if errors.Is(err, ErrNotFound) {
		if req.Submitted != nil {
			response.Comparison = "notAccepted"
			if *req.Revision <= head.Revision {
				response.Comparison = "unprovable"
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	response.Accepted = &rev.Receipt
	if req.Submitted == nil {
		return nil
	}
	match, err := matchesOutcome(tx, rev.Outcome, input)
	if err != nil {
		return err
	}
	response.Comparison = "conflict"
	if match {
		response.Comparison = "match"
	}
	return nil
}
