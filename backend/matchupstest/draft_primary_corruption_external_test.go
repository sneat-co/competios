package matchupstest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

// primarySlotHarness keeps corruption outside the production in-memory
// repository while exercising the shared conformance flow against its real
// draft behavior. Adapter packages separately prove their physical no-write
// traces and persistence corruption paths.
type primarySlotHarness struct {
	matchups.MultiDraftRepository
	slotID     matchups.DraftID
	slotExists bool
	forcedSlot bool
}

func (r *primarySlotHarness) StartOrResumeDraft(
	ctx context.Context,
	command matchups.StartOrResumeDraftCommand,
	now time.Time,
) (matchups.StartOrResumeDraftOutcome, error) {
	outcome, err := r.MultiDraftRepository.StartOrResumeDraft(ctx, command, now)
	if err == nil {
		r.slotID = outcome.DraftID
		r.slotExists = true
		r.forcedSlot = false
	}
	return outcome, err
}

func (r *primarySlotHarness) GetPrimaryDraft(
	ctx context.Context,
	principal matchups.DraftPrincipal,
	gameID string,
	now time.Time,
) (*matchups.Draft, error) {
	if r.forcedSlot {
		return nil, matchups.ErrInvalidDraft
	}
	draft, err := r.MultiDraftRepository.GetPrimaryDraft(ctx, principal, gameID, now)
	if err == nil {
		r.slotID = draft.ID
		r.slotExists = true
	} else if errors.Is(err, matchups.ErrDraftNotFound) {
		r.slotID = ""
		r.slotExists = false
	}
	return draft, err
}

func (r *primarySlotHarness) MakePrimaryDraft(
	ctx context.Context,
	command matchups.MakePrimaryDraftCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	if r.forcedSlot {
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
	}
	outcome, err := r.MultiDraftRepository.MakePrimaryDraft(ctx, command, now)
	if err == nil {
		r.slotID = command.Target
		r.slotExists = true
	} else if errors.Is(err, matchups.ErrDraftExpired) {
		r.slotID = ""
		r.slotExists = false
	}
	return outcome, err
}

func TestMissingPrimarySlotConformanceFlow(t *testing.T) {
	for _, violation := range matchupstest.CheckMissingPrimarySlotFailsClosed(func() matchupstest.MissingPrimarySlotFixture {
		repository := &primarySlotHarness{MultiDraftRepository: memoryrepo.New()}
		return matchupstest.MissingPrimarySlotFixture{
			Repository: repository,
			CorruptPrimarySlot: func(_ matchups.DraftPrincipal, _ string, id matchups.DraftID) error {
				repository.slotID = id
				repository.slotExists = true
				repository.forcedSlot = true
				return nil
			},
			ClearPrimarySlot: func(_ matchups.DraftPrincipal, _ string) error {
				repository.slotID = ""
				repository.slotExists = false
				repository.forcedSlot = true
				return nil
			},
			ReadPrimarySlot: func(_ matchups.DraftPrincipal, _ string) (matchups.DraftID, bool, error) {
				return repository.slotID, repository.slotExists, nil
			},
			VerifyNoWriteTrace: func() error { return nil },
		}
	}) {
		t.Error(violation)
	}
}

func TestMissingPrimarySlotConformanceRejectsIncompleteFixtures(t *testing.T) {
	if violations := matchupstest.CheckMissingPrimarySlotFailsClosed(nil); len(violations) != 1 {
		t.Fatalf("nil factory violations = %v", violations)
	}
	if violations := matchupstest.CheckMissingPrimarySlotFailsClosed(func() matchupstest.MissingPrimarySlotFixture {
		return matchupstest.MissingPrimarySlotFixture{}
	}); len(violations) != 1 {
		t.Fatalf("incomplete fixture violations = %v", violations)
	}
}
