package memoryrepo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestQualificationRepositoryInitializesValidLedgerAndIsolatesReads(t *testing.T) {
	ctx := context.Background()
	repository := NewQualificationRepository()
	initial, err := repository.GetQualificationState(ctx, "event")
	if err != nil || initial.TargetCompetitionID != "event" || initial.Receipts == nil {
		t.Fatalf("initial ledger = (%+v, %v)", initial, err)
	}
	updated, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		return nil
	})
	if err != nil || len(updated.Receipts) != 0 {
		t.Fatalf("updated ledger = (%+v, %v)", updated, err)
	}
	updated.Receipts["caller-mutation"] = competios.QualificationCommandReceipt{}
	stored, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(stored.Receipts) != 0 {
		t.Fatalf("read isolation = (%+v, %v)", stored, err)
	}
}

func TestQualificationRepositoryRejectsInvalidTargetsAndRollsBackFailedUpdates(t *testing.T) {
	ctx := context.Background()
	repository := NewQualificationRepository()
	if _, err := repository.GetQualificationState(ctx, ""); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("empty target read = %v", err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "", func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("empty target update = %v", err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "event", nil); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("nil callback = %v", err)
	}
	sentinel := errors.New("abort")
	if _, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		state.Receipts["must-not-persist"] = competios.QualificationCommandReceipt{}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("callback rollback = %v", err)
	}
	stored, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(stored.Receipts) != 0 {
		t.Fatalf("failed update persisted = (%+v, %v)", stored, err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		state.Relations = append(state.Relations, competios.QualificationRelation{})
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("invalid ledger invariant = %v", err)
	}
}

type qualificationCorruptionAuthorizer struct{}

func (qualificationCorruptionAuthorizer) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	return competios.QualificationAuthorityReservation{
		ID:                  "reservation-" + authorization.Command.CommandID,
		CommandID:           authorization.Command.CommandID,
		TargetCompetitionID: authorization.Command.TargetCompetitionID,
		ActorUserID:         authorization.Command.ActorUserID,
	}, nil
}

type qualificationCorruptionEvidence struct{}

func (qualificationCorruptionEvidence) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}

type qualificationCorruptionMirror struct{ calls int }

func (m *qualificationCorruptionMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	m.calls++
	return nil
}

type qualificationCorruptionContests struct{}

func (qualificationCorruptionContests) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

type qualificationWriteCounter struct {
	*QualificationRepository
	updates int
}

func (r *qualificationWriteCounter) UpdateQualificationState(ctx context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.updates++
	return r.QualificationRepository.UpdateQualificationState(ctx, target, update)
}

// canonicalQualificationLedgerEntry uses the ordinary command path to make a
// receipt/outbox relation that is internally valid before a test transplants it
// into a different persisted ledger.
func canonicalQualificationLedgerEntry(t *testing.T, command competios.QualificationCommand, now time.Time) (competios.QualificationCommandReceipt, competios.QualificationRelation) {
	t.Helper()
	repository := NewQualificationRepository()
	service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, &qualificationCorruptionMirror{}, qualificationCorruptionContests{})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := service.AssignQualifiedChampion(context.Background(), command, now)
	if err != nil {
		t.Fatal(err)
	}
	state, err := repository.GetQualificationState(context.Background(), command.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	return state.Receipts[command.CommandID], outcome.Relation
}

func TestQualificationServiceRejectsCorruptPersistedMemoryStateWithoutWriteOrMirror(t *testing.T) {
	corruptions := map[string]func(*testing.T, *competios.QualificationState, competios.QualificationCommand, time.Time){
		"missing-receipt": func(_ *testing.T, state *competios.QualificationState, command competios.QualificationCommand, _ time.Time) {
			commandID := command.CommandID
			delete(state.Receipts, commandID)
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"missing-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox = nil
		},
		"duplicate-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			duplicate := command
			duplicate.CommandID = "duplicate-receipt-" + command.CommandID
			receipt, _ := canonicalQualificationLedgerEntry(t, duplicate, now)
			state.Receipts[duplicate.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"orphan-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-receipt-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			receipt, _ := canonicalQualificationLedgerEntry(t, orphan, now)
			state.Receipts[orphan.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"duplicate-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, state.Outbox[0])
		},
		"orphan-outbox": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-outbox-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			_, relation := canonicalQualificationLedgerEntry(t, orphan, now)
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, competios.QualificationOutboxItem{Relation: relation})
		},
	}
	for name, corrupt := range corruptions {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
			repository := NewQualificationRepository()
			initialMirror := &qualificationCorruptionMirror{}
			service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, initialMirror, qualificationCorruptionContests{})
			if err != nil {
				t.Fatal(err)
			}
			initial := competiostest.QualificationFixture("persist-memory-" + name)
			if _, err := service.AssignQualifiedChampion(ctx, initial, now); err != nil {
				t.Fatal(err)
			}

			repository.mu.Lock()
			corrupt(t, repository.states[initial.TargetCompetitionID], initial, now)
			before, err := json.Marshal(repository.states[initial.TargetCompetitionID])
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}

			counted := &qualificationWriteCounter{QualificationRepository: repository}
			mirror := &qualificationCorruptionMirror{}
			service, err = competios.NewQualificationService(counted, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, mirror, qualificationCorruptionContests{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.AssignQualifiedChampion(ctx, initial, now.Add(time.Minute)); !errors.Is(err, competios.ErrInvalidQualification) {
				t.Fatalf("corrupt persisted state error = %v", err)
			}

			repository.mu.RLock()
			after, err := json.Marshal(repository.states[initial.TargetCompetitionID])
			repository.mu.RUnlock()
			if err != nil {
				t.Fatal(err)
			}
			if counted.updates != 0 || mirror.calls != 0 || !bytes.Equal(before, after) {
				t.Fatalf("corrupt state escaped: updates=%d mirrors=%d changed=%t", counted.updates, mirror.calls, !bytes.Equal(before, after))
			}
		})
	}
}
