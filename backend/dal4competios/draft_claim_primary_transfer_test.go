package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// These tests target ClaimAndSubmitDraft's three exactly-once invariants
// named by the plan: claiming into an owner with an existing primary must
// not clobber it; a repeated submit under the same command ID must return
// the original competition rather than minting a second one; and a claim
// whose provisional slot was already reassigned elsewhere must fail closed
// without touching either owner's slot. None of the three is exercised by
// the existing draft_claim_owner_move_test.go, which only proves the
// injected-failure/rollback-then-retry path.

const claimTransferGameID = "chess-raiders"

func TestClaimAndSubmitDraft_PreservesIncumbentPrimaryAndAttachesAsAdditional(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	now := time.Date(2026, time.August, 19, 12, 0, 0, 0, time.UTC)

	source := competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "primary-preserve-source", ContextRef: "primary-preserve-context"}
	target := competios.DraftOwner{Subject: "primary-preserve-target", SpaceID: "primary-preserve-space"}
	targetPrincipal := competios.DraftPrincipal{Subject: target.Subject, SpaceID: target.SpaceID}

	sourceDraftID := competios.DraftID("primary-preserve-provisional")
	if _, err := repository.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "primary-preserve-start", Principal: source, GameID: claimTransferGameID,
		RulesetVersion: "v1", DraftID: sourceDraftID,
	}, now); err != nil {
		t.Fatal(err)
	}

	// The target already has an authenticated primary draft before the claim
	// arrives -- this is the "signed-in organiser already has a real primary"
	// scenario the plan's regression is about.
	incumbentPrimaryID := competios.DraftID("primary-preserve-incumbent")
	if _, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
		CommandID: "primary-preserve-target-start", Principal: targetPrincipal, GameID: claimTransferGameID,
		RulesetVersion: "v1", DraftID: incumbentPrimaryID,
	}, now); err != nil {
		t.Fatal(err)
	}

	command := competios.DraftClaimAndSubmitCommand{
		CommandID: "primary-preserve-claim", Source: source, Target: target,
		DraftID: sourceDraftID, ExpectedAggregateVersion: 1,
	}
	outcome, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if outcome.CompetitionID == "" {
		t.Fatalf("claim did not produce a competition: %+v", outcome)
	}

	primary, err := repository.GetPrimaryDraft(ctx, targetPrincipal, claimTransferGameID, now.Add(2*time.Minute))
	if err != nil || primary == nil || primary.ID != incumbentPrimaryID {
		t.Fatalf("incumbent primary must survive the claim: primary=%+v err=%v", primary, err)
	}

	drafts, err := repository.ListDrafts(ctx, targetPrincipal, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("list target drafts: %v", err)
	}
	if len(drafts) != 2 {
		t.Fatalf("target must hold both the incumbent primary and the claimed draft, got %d", len(drafts))
	}
	sawIncumbent, sawClaimed := false, false
	for _, draft := range drafts {
		switch draft.ID {
		case incumbentPrimaryID:
			sawIncumbent = true
		case sourceDraftID:
			sawClaimed = true
		}
	}
	if !sawIncumbent || !sawClaimed {
		t.Fatalf("expected both incumbent and claimed drafts in target list: %+v", drafts)
	}
}

func TestClaimAndSubmitDraft_RepeatedSubmitReturnsOriginalCompetitionOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	now := time.Date(2026, time.August, 19, 12, 0, 0, 0, time.UTC)

	source := competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "replay-source", ContextRef: "replay-context"}
	target := competios.DraftOwner{Subject: "replay-target", SpaceID: "replay-space"}

	sourceDraftID := competios.DraftID("replay-provisional")
	if _, err := repository.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "replay-start", Principal: source, GameID: claimTransferGameID,
		RulesetVersion: "v1", DraftID: sourceDraftID,
	}, now); err != nil {
		t.Fatal(err)
	}

	command := competios.DraftClaimAndSubmitCommand{
		CommandID: "replay-claim", Source: source, Target: target,
		DraftID: sourceDraftID, ExpectedAggregateVersion: 1,
	}
	first, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(time.Minute))
	if err != nil || first.Replayed {
		t.Fatalf("first submit: outcome=%+v err=%v", first, err)
	}
	if first.CompetitionID == "" {
		t.Fatalf("first submit produced no competition: %+v", first)
	}

	// A retried delivery of the exact same command, some time later, must not
	// mint a second competition -- it must replay the first one.
	second, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !second.Replayed {
		t.Fatalf("retried submit was not reported as replayed: %+v", second)
	}
	if second.CompetitionID != first.CompetitionID {
		t.Fatalf("replay minted a different competition: first=%q second=%q", first.CompetitionID, second.CompetitionID)
	}

	competition, err := repository.Get(ctx, first.CompetitionID)
	if err != nil || competition == nil {
		t.Fatalf("exactly one competition must exist at %q: err=%v", first.CompetitionID, err)
	}
}

func TestClaimAndSubmitDraft_ConsumedProvisionalSlotFailsWithoutMutatingEitherSlot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	now := time.Date(2026, time.August, 19, 12, 0, 0, 0, time.UTC)

	source := competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "consumed-source", ContextRef: "consumed-context"}
	target := competios.DraftOwner{Subject: "consumed-target", SpaceID: "consumed-space"}
	targetPrincipal := competios.DraftPrincipal{Subject: target.Subject, SpaceID: target.SpaceID}

	sourceDraftID := competios.DraftID("consumed-provisional")
	if _, err := repository.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "consumed-start", Principal: source, GameID: claimTransferGameID,
		RulesetVersion: "v1", DraftID: sourceDraftID,
	}, now); err != nil {
		t.Fatal(err)
	}

	// Simulate the source's provisional slot having moved on to a different
	// draft since sourceDraftID was created -- the exact "already consumed"
	// crash/race window ClaimAndSubmitDraft must fail closed on.
	elsewhereDraftID := competios.DraftID("consumed-elsewhere")
	if err := repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftSlot(ctx, tx, source, claimTransferGameID, elsewhereDraftID, func(string) error { return nil })
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	command := competios.DraftClaimAndSubmitCommand{
		CommandID: "consumed-claim", Source: source, Target: target,
		DraftID: sourceDraftID, ExpectedAggregateVersion: 1,
	}
	if _, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Fatalf("claim against a reassigned provisional slot must fail closed, got err=%v", err)
	}

	// Neither slot may have moved: the source slot still points elsewhere,
	// and the target must still have no primary at all.
	var slot *persistedDraftSlot
	if err := repository.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		slot, loadErr = loadDraftSlot(ctx, tx, source, claimTransferGameID)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil || slot == nil || slot.DraftID != elsewhereDraftID {
		t.Fatalf("source slot must stay pointed at %q: slot=%+v err=%v", elsewhereDraftID, slot, err)
	}
	primary, err := repository.GetPrimaryDraft(ctx, targetPrincipal, claimTransferGameID, now.Add(2*time.Minute))
	if primary != nil || !errors.Is(err, competios.ErrDraftNotFound) {
		t.Fatalf("target must have no primary after a rejected claim: primary=%+v err=%v", primary, err)
	}
	draft, err := repository.GetProvisionalDraft(ctx, source, sourceDraftID, now.Add(2*time.Minute))
	if err != nil || draft == nil || draft.OwnershipClaim != nil {
		t.Fatalf("source draft must remain unclaimed: draft=%+v err=%v", draft, err)
	}
}
