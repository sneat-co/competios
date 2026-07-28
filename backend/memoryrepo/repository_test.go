package memoryrepo

import (
	"testing"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New()
	}) {
		t.Error(violation)
	}
}

func TestDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(func(point DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
	}) {
		t.Error(violation)
	}
}
