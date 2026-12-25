package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/competios/backend/seriesinteractiontest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// These tests target the two crash-recovery branches of ReserveAndLinkCommand
// that the happy-path and simple-replay tests in
// series_interaction_repository_test.go never reach: a previous attempt that
// crashed after writing the operation-index claim but before linking the
// interaction, and a previous attempt that crashed after writing the command
// document but before either the claim or the link. Both must repair to the
// ORIGINAL reservation rather than adopting whatever candidate a retry
// happens to submit — that is the exactly-once guarantee for this function.

// TestReserveAndLinkCommand_ExistingOperationClaimWinsOverNewCandidate covers
// the "claim written, interaction not yet linked" crash window. Behaviour
// protected: once an operation key has a claimed command, a differently
// shaped retry under the same key must not steal or overwrite that
// reservation. Regression caught: one actor's retry (or a second actor
// racing the same operation) silently adopts a different command than the
// one already reserved, which is the "stolen in-flight command" failure the
// plan calls out.
func TestReserveAndLinkCommand_ExistingOperationClaimWinsOverNewCandidate(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	ctx := context.Background()
	interaction := interactionTestValue("claim-wins", now)
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	reserved := interactionTestCommand("claim-wins-reserved", contract4competios.InteractionActionAcceptInvite, now)
	if err := plantOperationClaimAndCommand(ctx, repository, reserved); err != nil {
		t.Fatal(err)
	}
	// interaction.LastCommandID is still empty: the plant simulates a crash
	// between the operation-claim write and the interaction-link write.
	candidate := interactionTestCommand("claim-wins-candidate", contract4competios.InteractionActionDeclineInvite, now)
	if candidate.OperationKey != reserved.OperationKey {
		t.Fatalf("test fixture must share one operation key")
	}
	result, created, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, candidate)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if created {
		t.Fatal("candidate was created instead of repairing the existing claim")
	}
	if result.CommandID != reserved.CommandID {
		t.Fatalf("linked %q, want the already-claimed %q", result.CommandID, reserved.CommandID)
	}
	stored, err := repository.Get(ctx, interaction.Hash)
	if err != nil || stored.LastCommandID != reserved.CommandID {
		t.Fatalf("interaction=%+v err=%v, want LastCommandID=%q", stored, err, reserved.CommandID)
	}
	if _, err := repository.GetCommand(ctx, candidate.Hash); !errors.Is(err, seriesinteraction.ErrInteractionNotFound) {
		t.Fatalf("candidate command must never be persisted, got err=%v", err)
	}
}

// TestReserveAndLinkCommand_CrashBeforeClaimRepairsFromCommandDocument covers
// the earlier crash window: the command document was written but neither the
// operation claim nor the interaction link were. Behaviour protected: a
// retry with the IDENTICAL command must repair the missing claim and link
// rather than reporting a fresh creation. Regression caught: a retried
// command after this specific crash point is treated as brand new, which
// would let the operation-key index skip the command that already exists.
func TestReserveAndLinkCommand_CrashBeforeClaimRepairsFromCommandDocument(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	ctx := context.Background()
	interaction := interactionTestValue("command-only-crash", now)
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	command := interactionTestCommand("command-only", contract4competios.InteractionActionAcceptInvite, now)
	if err := plantCommandOnly(ctx, repository, command); err != nil {
		t.Fatal(err)
	}
	result, created, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, command)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if created {
		t.Fatal("repair reported as a fresh creation")
	}
	if result.CommandID != command.CommandID {
		t.Fatalf("linked %q, want %q", result.CommandID, command.CommandID)
	}
	stored, err := repository.Get(ctx, interaction.Hash)
	if err != nil || stored.LastCommandID != command.CommandID {
		t.Fatalf("interaction=%+v err=%v, want LastCommandID=%q", stored, err, command.CommandID)
	}
	// The claim must now exist: a second, different candidate under the same
	// operation key must resolve to the repaired command, not itself.
	other := interactionTestCommand("command-only-other", contract4competios.InteractionActionDeclineInvite, now)
	again, createdAgain, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, other)
	if err != nil || createdAgain || again.CommandID != command.CommandID {
		t.Fatalf("again=%+v createdAgain=%v err=%v, want the repaired command to win", again, createdAgain, err)
	}
}

// TestReserveAndLinkCommand_MismatchedCommandUnderReusedHashFailsClosed
// covers the defensive branch guarded by SameCommandReservation: a stored
// command document keyed by the candidate's hash whose other fields do not
// match the candidate. Behaviour protected: ReserveAndLinkCommand must never
// silently adopt or overwrite a document it cannot prove is the same
// command. Regression caught: a hash-key collision or storage corruption
// making a retry link to (or report success for) somebody else's command.
func TestReserveAndLinkCommand_MismatchedCommandUnderReusedHashFailsClosed(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	ctx := context.Background()
	interaction := interactionTestValue("mismatch-crash", now)
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	candidate := interactionTestCommand("mismatch", contract4competios.InteractionActionAcceptInvite, now)
	stored := candidate
	stored.Action = contract4competios.InteractionActionDeclineInvite
	if err := plantCommandOnly(ctx, repository, stored); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, candidate); !errors.Is(err, seriesinteraction.ErrInvalidInteraction) {
		t.Fatalf("mismatched command under a reused hash must fail closed, got err=%v", err)
	}
	interactionAfter, err := repository.Get(ctx, interaction.Hash)
	if err != nil || interactionAfter.LastCommandID != "" {
		t.Fatalf("interaction must stay unlinked after a rejected candidate: %+v err=%v", interactionAfter, err)
	}
}

// TestReserveAndLinkCommand_CorruptOperationClaimIsTypedError covers
// decodeOperationClaimPersistence directly. Behaviour protected: a corrupt
// operation-claim envelope (checksum mismatch) must map to a typed,
// zero-value-free error rather than a silently truncated claim that could
// steer a repair at the wrong command hash. Regression caught: corrupted
// claim storage causing ReserveAndLinkCommand to link an interaction to an
// empty or wrong command hash instead of failing the whole reservation.
func TestReserveAndLinkCommand_CorruptOperationClaimIsTypedError(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	ctx := context.Background()
	interaction := interactionTestValue("corrupt-claim", now)
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	candidate := interactionTestCommand("corrupt-claim-candidate", contract4competios.InteractionActionAcceptInvite, now)
	if err := repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newSeriesInteractionOperationEntry(candidate.OperationKey)
		entry.Data.SchemaVersion = seriesInteractionSchemaVersion
		entry.Data.Payload = []byte(`{"operationKey":"` + candidate.OperationKey + `","commandHash":"` + candidate.Hash + `"}`)
		// A checksum that is well-formed (64 lowercase hex chars) but does not
		// match Payload: validateInteractionPersistence must reject this rather
		// than decode a partial persistedOperationClaim.
		entry.Data.PayloadSHA256 = "1111111111111111111111111111111111111111111111111111111111111111"[:64]
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, candidate); !errors.Is(err, seriesinteraction.ErrInvalidInteraction) {
		t.Fatalf("corrupt operation claim must surface a typed error, got err=%v", err)
	}
	interactionAfter, err := repository.Get(ctx, interaction.Hash)
	if err != nil || interactionAfter.LastCommandID != "" {
		t.Fatalf("interaction must stay unlinked after a corrupt claim: %+v err=%v", interactionAfter, err)
	}
	if _, err := repository.GetCommand(ctx, candidate.Hash); !errors.Is(err, seriesinteraction.ErrInteractionNotFound) {
		t.Fatalf("candidate command must never be persisted after a corrupt claim read, got err=%v", err)
	}
}

// TestSeriesInteractionRepositoryServiceRecoveryConformance runs the shared
// Service-level recovery conformance suite (seriesinteractiontest) against
// the dalgo2memory-backed production repository. AGENTS.md requires fake and
// real adapters to run the same conformance suite; today this suite only
// runs against the Firestore emulator job, which produces no coverage
// profile, so ExecuteInteraction's crash-recovery path is invisible to the
// floor even though it is exercised. Behaviour protected: a command whose
// domain effect is slow past its lease is recovered by a second caller
// without a second domain effect, and both callers observe the same
// canonical outcome. Regression caught: a timed-out organiser retry running
// the underlying domain command a second time. Genuinely races two
// goroutines against the same repository; run with -race.
func TestSeriesInteractionRepositoryServiceRecoveryConformance(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	if err := seriesinteractiontest.CheckServiceRecoveryConformance(context.Background(), repository, &now, seriesinteractiontest.RecoveryOptions{}); err != nil {
		t.Fatalf("service recovery conformance: %v", err)
	}
}

// TestSeriesInteractionRepositorySeriesReceiptBindingRecoveryConformance
// extends the same shared-suite reuse to the Series receipt binding
// recovery proof, again against the memory-backed production repository
// instead of only the emulator. Behaviour protected: a recovered command
// must not adopt an aggregate receipt whose edition or expected-version
// binding changed since the command was issued. Regression caught: a
// recovered organiser command silently binding to a different edition or a
// stale aggregate version than the one the caller actually requested.
func TestSeriesInteractionRepositorySeriesReceiptBindingRecoveryConformance(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	if err := seriesinteractiontest.CheckSeriesReceiptBindingRecoveryConformance(context.Background(), repository, &now); err != nil {
		t.Fatalf("Series receipt binding recovery conformance: %v", err)
	}
}

// plantOperationClaimAndCommand simulates a crash between writing the
// operation-index claim and linking the interaction: both the claim and the
// command document exist, but nothing has set the interaction's
// LastCommandID.
func plantOperationClaimAndCommand(ctx context.Context, repository *SeriesInteractionRepository, command seriesinteraction.StoredCommand) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		commandStored, err := newCommandPersistence(command)
		if err != nil {
			return err
		}
		commandEntry := newSeriesInteractionCommandEntry(command.Hash)
		*commandEntry.Data = commandStored
		if err := tx.Insert(ctx, commandEntry.Record); err != nil {
			return err
		}
		claimStored, err := newOperationClaimPersistence(persistedOperationClaim{OperationKey: command.OperationKey, CommandHash: command.Hash})
		if err != nil {
			return err
		}
		operationEntry := newSeriesInteractionOperationEntry(command.OperationKey)
		*operationEntry.Data = claimStored
		return tx.Insert(ctx, operationEntry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

// plantCommandOnly simulates an earlier crash point: only the command
// document was written, before either the operation claim or the
// interaction link.
func plantCommandOnly(ctx context.Context, repository *SeriesInteractionRepository, command seriesinteraction.StoredCommand) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		commandStored, err := newCommandPersistence(command)
		if err != nil {
			return err
		}
		commandEntry := newSeriesInteractionCommandEntry(command.Hash)
		*commandEntry.Data = commandStored
		return tx.Insert(ctx, commandEntry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}
