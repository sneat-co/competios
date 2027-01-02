package leaderboards

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
)

type VisibilityRequest struct {
	BoardID         string `json:"boardId"`
	Visible         bool   `json:"visible"`
	ExpectedVersion int64  `json:"expectedVersion"`
	OperationID     string `json:"operationId"`
}

type VisibilityReceipt struct {
	OperationID string `json:"operationId"`
	Version     int64  `json:"identityVersion"`
	Visible     bool   `json:"visible"`
}

type ErasureRequest struct {
	BoardID     string `json:"boardId"`
	ProviderID  string `json:"providerId"`
	SubjectID   string `json:"subjectId"`
	OperationID string `json:"operationId"`
}

type ErasureReceipt struct {
	OperationID string `json:"operationId"`
	Version     int64  `json:"identityVersion"`
	Status      string `json:"status"`
}

type BindingRequest struct {
	BoardID                 string  `json:"boardId"`
	ProviderID              string  `json:"providerId"`
	SubjectID               string  `json:"subjectId"`
	ParticipantRef          string  `json:"participantRef"`
	DisplayLabel            *string `json:"displayLabel,omitempty"`
	ExpectedVersion         int64   `json:"expectedVersion"`
	ExpectedIdentityVersion *int64  `json:"expectedParticipantIdentityVersion,omitempty"`
	OperationID             string  `json:"operationId"`
}

type BindingReceipt struct {
	OperationID     string `json:"operationId"`
	BindingVersion  int64  `json:"bindingVersion"`
	IdentityVersion int64  `json:"participantIdentityVersion"`
}

type Identity interface {
	AuthorizeBinding(context.Context, Principal, BindingRequest) error
	SetVisibility(context.Context, VisibilityRequest, string, string, string, time.Time) (VisibilityReceipt, error)
	Erase(context.Context, ErasureRequest, string, string, string, time.Time) (ErasureReceipt, error)
	Bind(context.Context, BindingRequest, string, string, string, string, time.Time) (BindingReceipt, error)
}

type CooldownError struct{ RetryAt time.Time }

func (e CooldownError) Error() string { return "opt-in-cooldown" }

const VisibilityCooldown = 24 * time.Hour

func NextVisibility(p Participant, request VisibilityRequest, now time.Time) (Participant, bool, error) {
	if request.Visible {
		if request.ExpectedVersion != p.IdentityVersion {
			return p, false, ErrStale
		}
		if p.Visible {
			return p, false, nil
		}
		if retryAt := p.LastWithdrawal.Add(VisibilityCooldown); !p.LastWithdrawal.IsZero() && now.Before(retryAt) {
			return p, false, CooldownError{retryAt}
		}
		p.Visible = true
		version, err := increment(p.IdentityVersion, 1)
		p.IdentityVersion = version
		return p, false, err
	}
	tightens := p.Visible
	if tightens {
		p.LastWithdrawal = now
		p.Visible = false
	}
	if tightens || p.IdentityVersion == request.ExpectedVersion {
		version, err := increment(p.IdentityVersion, 1)
		p.IdentityVersion = version
		return p, tightens, err
	}
	return p, false, nil
}

func (s *Service) SetVisibility(ctx context.Context, p Principal, req VisibilityRequest) (VisibilityReceipt, error) {
	if !Identifier(req.BoardID) || !Identifier(req.OperationID) || req.ExpectedVersion < 0 {
		return VisibilityReceipt{}, ErrInvalid
	}
	if !Identifier(p.ViewerRef) {
		return VisibilityReceipt{}, ErrNotFound
	}
	if req.Visible {
		if err := s.repo.Read(ctx, func(tx Tx) error {
			board, err := tx.Board(req.BoardID)
			if err != nil {
				return err
			}
			if board.State != "enabled" || !readAllowed(board.AudienceID, p.AudienceKeys) {
				return ErrNotFound
			}
			return nil
		}); err != nil {
			return VisibilityReceipt{}, err
		}
		if err := s.limit.Allow(ctx, "opt_in", req.BoardID, p.ViewerRef); err != nil {
			return VisibilityReceipt{}, err
		}
	}
	handle := s.participantHandle(req.BoardID, p.ViewerRef)
	opKey := s.opaque("leaderboard-consent", handle, req.OperationID)
	return s.identity.SetVisibility(ctx, req, handle, opKey, s.fingerprint(req), s.now().UTC())
}

func (s *Service) Erase(ctx context.Context, p Principal, req ErasureRequest) (ErasureReceipt, error) {
	if !Identifier(req.BoardID) || !Identifier(req.ProviderID) || !Identifier(req.SubjectID) ||
		!Identifier(req.OperationID) {
		return ErasureReceipt{}, ErrInvalid
	}
	if p.ProviderID == "" || p.ProviderID != req.ProviderID {
		return ErasureReceipt{}, ErrNotFound
	}
	ref := s.bindingRef(req.BoardID, req.ProviderID, req.SubjectID)
	opKey := s.opaque("leaderboard-erasure", req.BoardID, req.ProviderID, req.OperationID)
	fingerprint := s.fingerprint(req)
	req.SubjectID = ""
	return s.identity.Erase(ctx, req, ref, opKey, fingerprint, s.now().UTC())
}

func (s *Service) Bind(ctx context.Context, p Principal, req BindingRequest) (BindingReceipt, error) {
	if !Identifier(req.BoardID) || !Identifier(req.ProviderID) || !Identifier(req.SubjectID) ||
		!Identifier(req.ParticipantRef) || !Identifier(req.OperationID) || req.ExpectedVersion < 0 ||
		req.ExpectedIdentityVersion != nil && *req.ExpectedIdentityVersion < 0 {
		return BindingReceipt{}, ErrInvalid
	}
	if req.DisplayLabel != nil && !ValidLabel(*req.DisplayLabel) {
		return BindingReceipt{}, ErrInvalid
	}
	if !Identifier(p.IdentityAuthorityRef) {
		return BindingReceipt{}, ErrNotFound
	}
	if err := s.identity.AuthorizeBinding(ctx, p, req); err != nil {
		return BindingReceipt{}, err
	}
	ref := s.bindingRef(req.BoardID, req.ProviderID, req.SubjectID)
	handle := s.participantHandle(req.BoardID, req.ParticipantRef)
	opKey := s.opaque("leaderboard-binding", req.BoardID, p.IdentityAuthorityRef, req.OperationID)
	fingerprint := s.fingerprint(req)
	req.SubjectID = ""
	return s.identity.Bind(ctx, req, ref, handle, opKey, fingerprint, s.now().UTC())
}

func (s *Service) participantHandle(boardID, ref string) string {
	return s.opaque("leaderboard-participant", boardID, ref)
}

func (s *Service) fingerprint(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return s.opaque("leaderboard-operation", string(data))
}

func ValidLabel(label string) bool {
	return label != "" && len(label) <= 96 && strings.TrimSpace(label) == label &&
		!strings.ContainsFunc(label, func(r rune) bool {
			if r == '\u200c' || r == '\u200d' {
				return false
			}
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf) || r == unicode.ReplacementChar
		})
}

func DefaultLabel(handle string) string { return "Player " + handle[:min(len(handle), 10)] }

func RetryAt(err error) *time.Time {
	var cooldown CooldownError
	if errors.As(err, &cooldown) {
		return &cooldown.RetryAt
	}
	return nil
}
