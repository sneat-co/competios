package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/competios/backend/seriesinteractiontest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestSeriesInteractionRepositoryReserveAndLinkIsAtomic(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	interaction := interactionTestValue("interaction", now)
	if err := repository.Create(context.Background(), interaction); err != nil {
		t.Fatal(err)
	}
	commands := []seriesinteraction.StoredCommand{
		interactionTestCommand("command-a", contract4competios.InteractionActionAcceptInvite, now),
		interactionTestCommand("command-b", contract4competios.InteractionActionDeclineInvite, now),
	}
	var wg sync.WaitGroup
	results := make(chan seriesinteraction.StoredCommand, len(commands))
	for _, command := range commands {
		wg.Add(1)
		go func(command seriesinteraction.StoredCommand) {
			defer wg.Done()
			result, _, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, command)
			if err != nil {
				t.Errorf("reserve: %v", err)
				return
			}
			results <- result
		}(command)
	}
	wg.Wait()
	close(results)
	var winner string
	for result := range results {
		if winner == "" {
			winner = result.CommandID
		} else if winner != result.CommandID {
			t.Fatalf("different linked commands: %q and %q", winner, result.CommandID)
		}
	}
	stored, err := repository.Get(context.Background(), interaction.Hash)
	if err != nil || stored.LastCommandID != winner {
		t.Fatalf("interaction=%+v err=%v winner=%q", stored, err, winner)
	}
	if _, err := repository.Update(context.Background(), interaction.Hash, func(value *seriesinteraction.StoredInteraction) error {
		value.RevokedAt = now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, commands[0]); err == nil {
		t.Fatal("revoked interaction reserved a command")
	}
}

func TestSeriesInteractionRepositorySharedConformance(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	if err := seriesinteraction.CheckRepositoryConformance(context.Background(), repository, &now); err != nil {
		t.Fatalf("production-memory conformance: %v", err)
	}
}

func TestSeriesInteractionRepositoryRejectsExpiredAndCopiesNestedValues(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	expired := interactionTestValue("expired", now)
	expired.Surface, expired.ExpiresAt = contract4competios.InteractionSurfaceWeb, now
	if err := repository.Create(context.Background(), expired); err == nil {
		t.Fatal("accepted expired interaction")
	}
	value := expired
	value.Hash, value.ExpiresAt = interactionTestHash("active"), now.Add(time.Hour)
	if err := repository.Create(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	value.AllowedActions[0] = contract4competios.InteractionActionDeclineInvite
	stored, err := repository.Get(context.Background(), value.Hash)
	if err != nil || stored.AllowedActions[0] != contract4competios.InteractionActionAcceptInvite {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestSeriesInteractionRepositoryOnlyRevocationIsMutableAndPublicNeedsNoPrincipal(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	public := interactionTestValue("public", now)
	public.PrincipalRef, public.TelegramUserRef, public.Purpose, public.Surface, public.AllowedActions = "", "", contract4competios.InteractionPurposePublicDiscovery, contract4competios.InteractionSurfaceWeb, []contract4competios.InteractionAction{contract4competios.InteractionActionRefresh}
	if err := repository.Create(context.Background(), public); err != nil {
		t.Fatalf("public discovery: %v", err)
	}
	private := public
	private.Hash, private.Purpose, private.PrincipalRef = interactionTestHash("private"), contract4competios.InteractionPurposeCommitment, interactionTestDigest("principal")
	private.AllowedActions = []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}
	if err := repository.Create(context.Background(), private); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*seriesinteraction.StoredInteraction){
		func(value *seriesinteraction.StoredInteraction) { value.BindingRef = "br1.b3RoZXJvdGhlcm90aGVyb3RoZXI" },
		func(value *seriesinteraction.StoredInteraction) {
			value.AllowedActions[0] = contract4competios.InteractionActionDeclineInvite
		},
		func(value *seriesinteraction.StoredInteraction) { value.LastCommandID = "forbidden" },
		func(value *seriesinteraction.StoredInteraction) { value.ExpiresAt = value.ExpiresAt.Add(time.Minute) },
	} {
		if _, err := repository.Update(context.Background(), private.Hash, func(value *seriesinteraction.StoredInteraction) error { mutate(value); return nil }); err == nil {
			t.Fatal("accepted immutable interaction mutation")
		}
	}
	if _, err := repository.Update(context.Background(), private.Hash, func(value *seriesinteraction.StoredInteraction) error { value.RevokedAt = now; return nil }); err != nil {
		t.Fatalf("revoke: %v", err)
	}
}

func TestSeriesInteractionRepositoryCommandReceiptIsImmutableAfterCompletion(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	interaction := interactionTestValue("command-interaction", now)
	interaction.Surface = contract4competios.InteractionSurfaceWeb
	if err := repository.Create(context.Background(), interaction); err != nil {
		t.Fatal(err)
	}
	command := interactionTestCommand("receipt", contract4competios.InteractionActionAcceptInvite, now)
	if _, _, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, command); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpdateCommand(context.Background(), command.Hash, func(value *seriesinteraction.StoredCommand) error {
		value.State, value.CompletedAt = seriesinteraction.CommandCompleted, now.Add(time.Second)
		value.LeaseExpiresAt = time.Time{}
		projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
		value.Outcome = contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: contract4competios.InteractionActionAcceptInvite, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpdateCommand(context.Background(), command.Hash, func(value *seriesinteraction.StoredCommand) error {
		value.CompletedAt = value.CompletedAt.Add(time.Second)
		return nil
	}); err == nil {
		t.Fatal("accepted completed receipt mutation")
	}
}

func TestSeriesInteractionRepositoryRejectsCorruptPayloadAndExpiryManifest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	interaction := interactionTestValue("corrupt", now)
	interaction.Surface = contract4competios.InteractionSurfaceWeb
	if err := repository.Create(context.Background(), interaction); err != nil {
		t.Fatal(err)
	}
	if err := repository.DB.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newSeriesInteractionEntry(interaction.Hash)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		entry.Data.ExpiresAt = entry.Data.ExpiresAt.Add(time.Minute)
		return tx.Set(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(context.Background(), interaction.Hash); err == nil {
		t.Fatal("accepted expiry manifest mismatch")
	}
}

func TestSeriesInteractionRepositoryRejectsChecksumValidCorruptCompletedEnvelope(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	interaction := interactionTestValue("corrupt-command-envelope", now)
	if err := repository.Create(context.Background(), interaction); err != nil {
		t.Fatal(err)
	}
	command := interactionTestCommand("corrupt-command", contract4competios.InteractionActionAcceptInvite, now)
	if _, _, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, command); err != nil {
		t.Fatal(err)
	}
	projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
	command.State, command.CompletedAt, command.LeaseExpiresAt = seriesinteraction.CommandCompleted, now.Add(time.Second), time.Time{}
	command.Outcome = contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: command.Action, Projection: &projection, Public: &contract4competios.PublicTournamentSeriesProjection{Slug: "leak"}, ProjectionVersion: projection.ProjectionVersion}
	payload, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	if err := repository.DB.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newSeriesInteractionCommandEntry(command.Hash)
		entry.Data.SchemaVersion = seriesInteractionSchemaVersion
		entry.Data.Payload = payload
		entry.Data.PayloadSHA256 = hex.EncodeToString(digest[:])
		return tx.Set(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetCommand(context.Background(), command.Hash); err == nil {
		t.Fatal("accepted checksum-valid command envelope with irrelevant public projection")
	}
}

// TestFirestoreEmulatorSeriesInteractionRepositoryConformance exercises the
// same transactional reserve/link path against Firestore when CI configures
// the emulator. It remains skipped for credential-free local unit runs.
func TestFirestoreEmulatorSeriesInteractionRepositoryConformance(t *testing.T) {
	client := newFirestoreEmulatorClientFactory(t)()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewSeriesInteractionRepository(dalgo2firestore.NewDatabase("competios-series-interaction-emulator", client), func() time.Time { return now })
	repositories := []*SeriesInteractionRepository{repository, NewSeriesInteractionRepository(repository.DB, func() time.Time { return now })}
	interaction := interactionTestValue("firestore-interaction", now)
	if err := repository.Create(context.Background(), interaction); err != nil {
		t.Fatal(err)
	}
	commands := []seriesinteraction.StoredCommand{interactionTestCommand("firestore-command-a", contract4competios.InteractionActionAcceptInvite, now), interactionTestCommand("firestore-command-b", contract4competios.InteractionActionDeclineInvite, now)}
	results := make(chan seriesinteraction.StoredCommand, len(commands))
	var wg sync.WaitGroup
	for index, command := range commands {
		wg.Add(1)
		go func(repository *SeriesInteractionRepository, command seriesinteraction.StoredCommand) {
			defer wg.Done()
			stored, _, reserveErr := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, command)
			if reserveErr != nil {
				t.Errorf("concurrent reserve: %v", reserveErr)
				return
			}
			results <- stored
		}(repositories[index], command)
	}
	wg.Wait()
	close(results)
	winner := ""
	for stored := range results {
		if winner == "" {
			winner = stored.CommandID
		} else if winner != stored.CommandID {
			t.Fatalf("concurrent commands diverged: %q and %q", winner, stored.CommandID)
		}
	}
	winnerCommand := commands[0]
	if winner == commands[1].CommandID {
		winnerCommand = commands[1]
	}
	replay, created, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, winnerCommand)
	if err != nil || created || replay.CommandID != winner {
		t.Fatalf("exact replay=%+v created=%v err=%v", replay, created, err)
	}
	conflict := commands[0]
	if conflict.CommandID == winner {
		conflict = commands[1]
	}
	conflicting, created, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, conflict)
	if err != nil || created || conflicting.CommandID != winner {
		t.Fatalf("conflict=%+v created=%v err=%v", conflicting, created, err)
	}
	if _, err := repository.Update(context.Background(), interaction.Hash, func(value *seriesinteraction.StoredInteraction) error {
		value.RevokedAt = now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.ReserveAndLinkCommand(context.Background(), interaction.Hash, winnerCommand); err == nil {
		t.Fatal("revoked interaction admitted a command")
	}
	if err := seriesinteraction.CheckRepositoryConformance(context.Background(), NewSeriesInteractionRepository(repository.DB, func() time.Time { return now }), &now); err != nil {
		t.Fatalf("shared Firestore conformance: %v", err)
	}
	if err := seriesinteractiontest.CheckServiceRecoveryConformance(context.Background(), NewSeriesInteractionRepository(repository.DB, func() time.Time { return now }), &now, seriesinteractiontest.RecoveryOptions{}); err != nil {
		t.Fatalf("full service Firestore recovery conformance: %v", err)
	}
	if err := seriesinteractiontest.CheckSeriesReceiptBindingRecoveryConformance(context.Background(), NewSeriesInteractionRepository(repository.DB, func() time.Time { return now }), &now); err != nil {
		t.Fatalf("Series receipt binding Firestore recovery conformance: %v", err)
	}
}

func interactionTestHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func interactionTestDigest(value string) seriesinteraction.IdentityDigest {
	return seriesinteraction.IdentityDigest(interactionTestHash("subject:" + value))
}

func interactionTestValue(value string, now time.Time) seriesinteraction.StoredInteraction {
	return seriesinteraction.StoredInteraction{Hash: interactionTestHash(value), BotProfileID: "bot", PrincipalRef: interactionTestDigest("principal"), TelegramUserRef: interactionTestDigest("telegram"), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: "op1.MDEyMzQ1Njc4OWFiY2RlZg", BindingRef: "br1.MDEyMzQ1Njc4OWFiY2RlZg", ExpiresAt: now.Add(time.Hour)}
}

func interactionTestCommand(value string, action contract4competios.InteractionAction, now time.Time) seriesinteraction.StoredCommand {
	return seriesinteraction.StoredCommand{CommandID: value, Hash: interactionTestHash(value), OperationKey: seriesinteraction.OperationKey(interactionTestValue("operation-key", now)), State: seriesinteraction.CommandInFlight, Action: action, Version: "v1", CreatedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
}
