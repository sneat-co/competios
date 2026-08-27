package seriesinteraction

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// CheckRepositoryConformance exercises the storage invariants that matter to
// every adapter: canonical hashes, immutable interactions/receipts, expiry and
// revocation, concurrent reservation, and operation-wide action exclusion.
// It is intentionally adapter-neutral so memory, deliberately broken fixtures
// and Firestore run the same proof.
func CheckRepositoryConformance(ctx context.Context, repository Repository, clock *time.Time) error {
	if clock == nil || clock.IsZero() || clock.Location() != time.UTC {
		return fmt.Errorf("invalid conformance clock")
	}
	now := *clock
	interaction := StoredInteraction{Hash: hashString("conformance-interaction"), BotProfileID: "bot", PrincipalRef: IdentityDigest(hashString("principal")), TelegramUserRef: IdentityDigest(hashString("telegram")), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite}, OperationRef: "op1.MDEyMzQ1Njc4OWFiY2RlZg", BindingRef: "br1.MDEyMzQ1Njc4OWFiY2RlZg", ExpiresAt: now.Add(time.Hour)}
	malformed := interaction
	malformed.Hash = "ABCDEF" + malformed.Hash[6:]
	if err := repository.Create(ctx, malformed); err == nil {
		return fmt.Errorf("accepted malformed storage hash")
	}
	if err := repository.Create(ctx, interaction); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if _, err := repository.Update(ctx, interaction.Hash, func(value *StoredInteraction) error { value.BindingRef = "br1.b3RoZXJvdGhlcm90aGVyb3RoZXI"; return nil }); err == nil {
		return fmt.Errorf("accepted immutable interaction mutation")
	}
	command := func(name string, action contract4competios.InteractionAction) StoredCommand {
		id := "bot-i1-" + hashString(name)
		return StoredCommand{Hash: hashString(id), CommandID: id, OperationKey: OperationKey(interaction), State: CommandInFlight, Action: action, Version: "v1", CreatedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	}
	accept, decline := command("accept", contract4competios.InteractionActionAcceptInvite), command("decline", contract4competios.InteractionActionDeclineInvite)
	results := make(chan StoredCommand, 2)
	errors := make(chan error, 2)
	var wg sync.WaitGroup
	for _, value := range []StoredCommand{accept, decline} {
		wg.Add(1)
		go func(value StoredCommand) {
			defer wg.Done()
			result, _, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, value)
			if err != nil {
				errors <- err
				return
			}
			results <- result
		}(value)
	}
	wg.Wait()
	close(errors)
	close(results)
	for err := range errors {
		return fmt.Errorf("concurrent reserve: %w", err)
	}
	var winner StoredCommand
	for result := range results {
		if winner.CommandID == "" {
			winner = result
		} else if winner.CommandID != result.CommandID {
			return fmt.Errorf("concurrent commands diverged")
		}
	}
	if winner.CommandID == "" {
		return fmt.Errorf("no command winner")
	}
	replayedCandidate := accept
	if winner.CommandID == decline.CommandID {
		replayedCandidate = decline
	}
	if replay, created, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, replayedCandidate); err != nil || created || replay.CommandID != winner.CommandID {
		return fmt.Errorf("exact replay created=%v command=%q err=%v", created, replay.CommandID, err)
	}
	stored, err := repository.Get(ctx, interaction.Hash)
	if err != nil || stored.LastCommandID != winner.CommandID {
		return fmt.Errorf("reservation not linked: interaction=%+v err=%v", stored, err)
	}
	if _, err = repository.UpdateCommand(ctx, winner.Hash, func(value *StoredCommand) error {
		value.State, value.CompletedAt, value.LeaseExpiresAt = CommandCompleted, now.Add(time.Second), time.Time{}
		projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
		value.Outcome = contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: value.Action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}
		return nil
	}); err != nil {
		return fmt.Errorf("complete: %w", err)
	}
	if _, err = repository.UpdateCommand(ctx, winner.Hash, func(value *StoredCommand) error { value.CompletedAt = value.CompletedAt.Add(time.Second); return nil }); err == nil {
		return fmt.Errorf("accepted completed receipt mutation")
	}
	if _, err = repository.Update(ctx, interaction.Hash, func(value *StoredInteraction) error { value.RevokedAt = now; return nil }); err != nil {
		return fmt.Errorf("revoke: %w", err)
	}
	if _, _, err = repository.ReserveAndLinkCommand(ctx, interaction.Hash, accept); err == nil {
		return fmt.Errorf("revoked interaction reserved a command")
	}
	expiring := interaction
	expiring.Hash, expiring.ExpiresAt = hashString("expiring-conformance"), now.Add(time.Second)
	if err := repository.Create(ctx, expiring); err != nil {
		return fmt.Errorf("create expiring interaction: %w", err)
	}
	*clock = now.Add(2 * time.Second)
	if _, _, err := repository.ReserveAndLinkCommand(ctx, expiring.Hash, StoredCommand{Hash: hashString("bot-i1-" + hashString("expired-command")), CommandID: "bot-i1-" + hashString("expired-command"), OperationKey: OperationKey(expiring), State: CommandInFlight, Action: contract4competios.InteractionActionAcceptInvite, Version: "v1", CreatedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}); err == nil {
		return fmt.Errorf("expired interaction reserved a command")
	}
	return nil
}
