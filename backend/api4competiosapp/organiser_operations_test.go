package api4competiosapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

func TestOrganiserSelectionDigestCoversPrivateExecutionFields(t *testing.T) {
	selection := OrganiserOperationSelection{
		Key: "trusted-operation", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket",
		CompetitionID: "generic-cup", CompetitionVersion: 7,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}},
	}
	selection.StateDigest = canonicalSelectionDigest(selection)
	if !validPrivateSelection(selection) {
		t.Fatal("valid private selection was rejected")
	}
	selection.Seeding.AdminOrder[0] = "substituted"
	if validPrivateSelection(selection) {
		t.Fatal("digest did not cover an execution field")
	}
}

func TestMemoryOrganiserHandleRepositoryIsDurableRetryAndConflictSafe(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repo := new(MemoryOrganiserOperationHandleRepository)
	selection := OrganiserOperationSelection{
		Key: "trusted-operation", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket",
		CompetitionID: "generic-cup", CompetitionVersion: 7,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}},
	}
	selection.StateDigest = canonicalSelectionDigest(selection)
	value := OrganiserOperationRecord{
		Hash: hashOrganiserHandle("ops1.abcdefghijklmnop"), BindingDigest: hashOrganiserHandle("binding"), ActorDigest: hashOrganiserHandle("actor"),
		SeriesSpace: "generic-space", EditionID: "edition", Deployment: "test", Action: selection.Action, ExpectedVersion: selection.CompetitionVersion, Selection: &selection,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute), PrivatePayloadExpiresAt: now.Add(organiserPrivateRetention), ReplayExpiresAt: now.Add(organiserReceiptReplayWindow),
	}
	if err := repo.CreateOrganiserOperation(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	first, execute, err := repo.ReserveOrganiserOperation(context.Background(), value.Hash, hashOrganiserHandle("command"), now, now.Add(organiserLease))
	if err != nil || !execute || first.CommandDigest == "" {
		t.Fatalf("first reserve = (%+v, %v, %v)", first, execute, err)
	}
	if _, execute, err := repo.ReserveOrganiserOperation(context.Background(), value.Hash, hashOrganiserHandle("other"), now, now.Add(organiserLease)); err == nil || execute {
		t.Fatal("conflicting command digest was accepted")
	}
	outcome := api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: "lock-bracket"}
	if err := repo.CompleteOrganiserOperation(context.Background(), value.Hash, first.CommandDigest, first.RedemptionGeneration, outcome, now); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteOrganiserOperation(context.Background(), value.Hash, first.CommandDigest, first.RedemptionGeneration, outcome, now); err != nil {
		t.Fatalf("same completion must be idempotent: %v", err)
	}
	replay, execute, err := repo.ReserveOrganiserOperation(context.Background(), value.Hash, first.CommandDigest, now.Add(2*organiserLease), now.Add(3*organiserLease))
	if err != nil || execute || replay.Outcome == nil || *replay.Outcome != outcome {
		t.Fatalf("replay reserve = (%+v, %v, %v)", replay, execute, err)
	}
}

func TestProductionOrganiserOperationsFactoryFailsClosed(t *testing.T) {
	if _, err := NewProductionOrganiserOperations(ProductionOrganiserOperationsConfig{}); !errors.Is(err, errOrganiserOperation) {
		t.Fatalf("incomplete production factory error = %v", err)
	}
}

func TestOrganiserOperationCommandIdentityIncludesDeploymentScope(t *testing.T) {
	selection := OrganiserOperationSelection{
		Key: "trusted-operation", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket",
		CompetitionID: "generic-cup", CompetitionVersion: 7,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}},
	}
	selection.StateDigest = canonicalSelectionDigest(selection)
	key := []byte("0123456789abcdef0123456789abcdef")
	left := operationCommandID(key, "deployment-one", "organiser", selection, "retry-key")
	right := operationCommandID(key, "deployment-two", "organiser", selection, "retry-key")
	if left == right {
		t.Fatalf("deployment-scoped command IDs collided: %q", left)
	}
}
