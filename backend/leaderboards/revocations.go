package leaderboards

import (
	"context"
	"errors"
)

type RevocationsRequest struct {
	BoardID    string   `json:"boardId"`
	ProviderID string   `json:"providerId"`
	SubjectIDs []string `json:"subjectIds"`
}

type RevocationsResponse struct {
	Revoked []string `json:"revoked"`
}

func (s *Service) Revocations(ctx context.Context, p Principal, req RevocationsRequest) (RevocationsResponse, error) {
	if p.ProviderID == "" || p.ProviderID != req.ProviderID {
		return RevocationsResponse{}, ErrNotFound
	}
	if !Identifier(req.BoardID) || !Identifier(req.ProviderID) || len(req.SubjectIDs) == 0 || len(req.SubjectIDs) > MaxSeats {
		return RevocationsResponse{}, ErrInvalid
	}
	seen := make(map[string]bool, len(req.SubjectIDs))
	for _, subject := range req.SubjectIDs {
		if !Identifier(subject) || seen[subject] {
			return RevocationsResponse{}, ErrInvalid
		}
		seen[subject] = true
	}
	if err := s.limit.Allow(ctx, "revocations", req.BoardID, req.ProviderID); err != nil {
		return RevocationsResponse{}, err
	}
	response := RevocationsResponse{Revoked: []string{}}
	err := s.repo.Read(ctx, func(tx Tx) error {
		if _, _, err := readProviderGrant(tx, req.BoardID, req.ProviderID); err != nil {
			return err
		}
		response.Revoked = response.Revoked[:0]
		for _, subject := range req.SubjectIDs {
			_, err := tx.Revoked(req.BoardID, s.bindingRef(req.BoardID, req.ProviderID, subject))
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			response.Revoked = append(response.Revoked, subject)
		}
		return nil
	})
	if err != nil {
		return RevocationsResponse{}, err
	}
	return response, nil
}
