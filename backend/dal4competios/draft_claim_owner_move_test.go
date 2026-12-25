package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestClaimMovedDraftOwnerPageFailureConformanceMemory(t *testing.T) {
	t.Parallel()
	runClaimMovedDraftOwnerPageFailureConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: sneatcoretesting.NewInMemoryTestDB()}
	})
}

func runClaimMovedDraftOwnerPageFailureConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	injected := errors.New("injected moved owner-page failure")
	armed := false
	repository := NewWithDraftFailureHook(newDB(), func(point string) error {
		if armed && point == claimMovedDraftOwnerPagePoint() {
			return injected
		}
		return nil
	})
	source := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "moved-page-source",
		ContextRef: "moved-page-context",
	}
	target := competios.DraftOwner{Subject: "moved-page-target", SpaceID: "moved-page-space"}
	now := time.Date(2026, time.July, 29, 14, 0, 0, 0, time.UTC)
	sourcePrimary := competios.DraftID("moved-page-primary")
	if _, err := repository.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "moved-page-start", Principal: source, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: sourcePrimary,
	}, now); err != nil {
		t.Fatal(err)
	}
	var movedDraftID competios.DraftID
	for index := 0; index < 24; index++ {
		movedDraftID = competios.DraftID(fmt.Sprintf("moved-page-additional-%02d", index))
		if _, err := repository.CreateAdditionalProvisionalDraft(ctx, competios.ProvisionalCreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("moved-page-add-%02d", index),
			Principal: source, GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: movedDraftID,
		}, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	targetPrimary := competios.DraftID("moved-page-target-primary")
	targetPrincipal := competios.DraftPrincipal{Subject: target.Subject, SpaceID: target.SpaceID}
	if _, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
		CommandID: "moved-page-target-start", Principal: targetPrincipal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: targetPrimary,
	}, now); err != nil {
		t.Fatal(err)
	}
	command := competios.DraftClaimAndSubmitCommand{
		CommandID: "moved-page-claim", Source: source, Target: target,
		DraftID: sourcePrimary, ExpectedAggregateVersion: 1,
	}
	armed = true
	if _, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(time.Minute)); !errors.Is(err, injected) {
		t.Fatalf("injected claim error = %v", err)
	}
	armed = false
	sourceDrafts, err := repository.ListProvisionalDrafts(ctx, source, now.Add(2*time.Minute))
	if err != nil || len(sourceDrafts) != 25 {
		t.Fatalf("failed transaction source drafts = %d, %v", len(sourceDrafts), err)
	}
	targetDrafts, err := repository.ListDrafts(ctx, targetPrincipal, now.Add(2*time.Minute))
	if err != nil || len(targetDrafts) != 1 {
		t.Fatalf("failed transaction target drafts = %d, %v", len(targetDrafts), err)
	}
	outcome, err := repository.ClaimAndSubmitDraft(ctx, command, now.Add(3*time.Minute))
	if err != nil || outcome.Replayed {
		t.Fatalf("claim retry = %+v, %v", outcome, err)
	}
	if moved, err := repository.GetProvisionalDraft(ctx, source, movedDraftID, now.Add(4*time.Minute)); err != nil || moved.ID != movedDraftID {
		t.Fatalf("moved draft after retry = %+v, %v", moved, err)
	}
	primary, err := repository.GetPrimaryDraft(ctx, targetPrincipal, "chess-raiders", now.Add(4*time.Minute))
	if err != nil || primary.ID != targetPrimary {
		t.Fatalf("target primary after retry = %+v, %v", primary, err)
	}
}
