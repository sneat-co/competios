package competiostest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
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

// newMissingPrimarySlots corrupts the slots of a harness over the repository
// that each fixture is given. Every step of the fixture can be made to fail.
func newMissingPrimarySlots(repository func() competios.MultiDraftRepository, script *faulttest.Script) MissingPrimarySlotFactory {
	return func() MissingPrimarySlotFixture {
		harness := &primarySlotHarness{MultiDraftRepository: repository()}
		force := func(id competios.DraftID, exists bool) error {
			harness.slotID, harness.slotExists, harness.forcedSlot = id, exists, true
			return script.Result("force", nil)
		}
		return MissingPrimarySlotFixture{
			Repository: harness,
			CorruptPrimarySlot: func(_ competios.DraftPrincipal, _ string, id competios.DraftID) error {
				return force(id, true)
			},
			ClearPrimarySlot: func(competios.DraftPrincipal, string) error { return force("", false) },
			ReadPrimarySlot: func(competios.DraftPrincipal, string) (competios.DraftID, bool, error) {
				return harness.slotID, harness.slotExists, script.Result("read", nil)
			},
			VerifyNoWriteTrace: func() error { return script.Result("trace", nil) },
		}
	}
}

func TestMissingPrimarySlotConformanceFlow(t *testing.T) {
	for _, violation := range CheckMissingPrimarySlotFailsClosed(newMissingPrimarySlots(func() competios.MultiDraftRepository {
		return memoryrepo.New()
	}, new(faulttest.Script))) {
		t.Error(violation)
	}
}

func TestMissingPrimarySlotConformanceNoticesEveryDefect(t *testing.T) {
	t.Parallel()
	sweepChecks(t, missingPrimarySlotChecks, func(script *faulttest.Script) MissingPrimarySlotFactory {
		return newMissingPrimarySlots(func() competios.MultiDraftRepository {
			return faultyDrafts{memoryrepo.New(), script}
		}, script)
	}, "force", "read", "trace", "StartOrResumeDraft", "UpdateDraft", "AbandonDraft")
}

func TestMissingPrimarySlotConformanceRejectsIncompleteFixtures(t *testing.T) {
	if violations := CheckMissingPrimarySlotFailsClosed(nil); len(violations) != 1 {
		t.Fatalf("nil factory violations = %v", violations)
	}
	if violations := CheckMissingPrimarySlotFailsClosed(func() MissingPrimarySlotFixture {
		return MissingPrimarySlotFixture{}
	}); len(violations) != 1 {
		t.Fatalf("incomplete fixture violations = %v", violations)
	}
}
