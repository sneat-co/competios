package competiostest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// primarySlotHarness keeps corruption outside the production in-memory
// repository while exercising the shared conformance flow against its real
// draft behavior. Adapter packages separately prove their physical no-write
// traces and persistence corruption paths.
type primarySlotHarness struct {
	competios.MultiDraftRepository
	slotID     competios.DraftID
	slotExists bool
	forcedSlot bool
}

func (r *primarySlotHarness) StartOrResumeDraft(
	ctx context.Context,
	command competios.StartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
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
	principal competios.DraftPrincipal,
	gameID string,
	now time.Time,
) (*competios.Draft, error) {
	if r.forcedSlot {
		return nil, competios.ErrInvalidDraft
	}
	draft, err := r.MultiDraftRepository.GetPrimaryDraft(ctx, principal, gameID, now)
	if err == nil {
		r.slotID = draft.ID
		r.slotExists = true
	} else if errors.Is(err, competios.ErrDraftNotFound) {
		r.slotID = ""
		r.slotExists = false
	}
	return draft, err
}

func (r *primarySlotHarness) MakePrimaryDraft(
	ctx context.Context,
	command competios.MakePrimaryDraftCommand,
	now time.Time,
) (competios.DraftMutationOutcome, error) {
	if r.forcedSlot {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
	}
	outcome, err := r.MultiDraftRepository.MakePrimaryDraft(ctx, command, now)
	if err == nil {
		r.slotID = command.Target
		r.slotExists = true
	} else if errors.Is(err, competios.ErrDraftExpired) {
		r.slotID = ""
		r.slotExists = false
	}
	return outcome, err
}

func TestMissingPrimarySlotConformanceFlow(t *testing.T) {
	for _, violation := range competiostest.CheckMissingPrimarySlotFailsClosed(func() competiostest.MissingPrimarySlotFixture {
		repository := &primarySlotHarness{MultiDraftRepository: memoryrepo.New()}
		return competiostest.MissingPrimarySlotFixture{
			Repository: repository,
			CorruptPrimarySlot: func(_ competios.DraftPrincipal, _ string, id competios.DraftID) error {
				repository.slotID = id
				repository.slotExists = true
				repository.forcedSlot = true
				return nil
			},
			ClearPrimarySlot: func(_ competios.DraftPrincipal, _ string) error {
				repository.slotID = ""
				repository.slotExists = false
				repository.forcedSlot = true
				return nil
			},
			ReadPrimarySlot: func(_ competios.DraftPrincipal, _ string) (competios.DraftID, bool, error) {
				return repository.slotID, repository.slotExists, nil
			},
			VerifyNoWriteTrace: func() error { return nil },
		}
	}) {
		t.Error(violation)
	}
}

func TestMissingPrimarySlotConformanceRejectsIncompleteFixtures(t *testing.T) {
	if violations := competiostest.CheckMissingPrimarySlotFailsClosed(nil); len(violations) != 1 {
		t.Fatalf("nil factory violations = %v", violations)
	}
	if violations := competiostest.CheckMissingPrimarySlotFailsClosed(func() competiostest.MissingPrimarySlotFixture {
		return competiostest.MissingPrimarySlotFixture{}
	}); len(violations) != 1 {
		t.Fatalf("incomplete fixture violations = %v", violations)
	}
}
