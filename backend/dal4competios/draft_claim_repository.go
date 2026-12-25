package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
)

func claimSourceOwnerRemovalPoint() string {
	return beforeWrite("claim-source-owner", "remove")
}

func claimTargetOwnerAdditionPoint() string {
	return beforeWrite("claim-target-owner", "add")
}

func claimTargetPrimaryPreservePoint() string {
	return beforeWrite("claim-target-primary", "preserve")
}

func claimOwnershipBindingPoint() string {
	return beforeWrite("claim-ownership", "bind")
}

func claimSourceSlotRemovalPoint() string {
	return beforeWrite("claim-source-slot", "remove")
}

func claimMovedDraftOwnerPagePoint() string {
	return beforeWrite("claim-moved-draft-owner-page", "set")
}

func draftOwnerIndexDeletePoint() string {
	return beforeWrite("owner-index", "delete")
}

func draftOwnerPageDeletePoint() string {
	return beforeWrite("owner-page-manifest", "delete")
}

func draftOwnerPageChunkDeletePoint(index int) string {
	return beforeIndexedWrite("owner-page-chunk", "delete", index)
}

func claimPhysicalWriteHook(scope string, hook func(string) error) func(string) error {
	return func(point string) error {
		physicalPoint := strings.TrimPrefix(point, "before-write:")
		return hook(beforeWrite(scope, physicalPoint))
	}
}

func claimOwnerPageScope(owner string, pageNumber int) string {
	return fmt.Sprintf("claim-%s-owner-page-%06d", owner, pageNumber)
}

type draftClaimOwnerRemovalPlan struct {
	principal           competios.DraftOwner
	index               persistedDraftOwnerIndex
	sourcePageNumber    int
	sourcePageIDs       []competios.DraftID
	sourcePage          persistedDraftOwnerPage
	lastPageNumber      int
	lastPageIDs         []competios.DraftID
	lastPage            persistedDraftOwnerPage
	movedDraft          *competios.Draft
	movedDraftPersisted persistedDraftRecord
}

func loadDraftClaimOwnerRemovalPlan(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	draft *competios.Draft,
	persisted persistedDraftRecord,
) (draftClaimOwnerRemovalPlan, error) {
	index, hasIndex, err := loadDraftOwnerIndex(ctx, getter, principal)
	if err != nil {
		return draftClaimOwnerRemovalPlan{}, err
	}
	sourceIDs, sourcePage, found, err := loadDraftOwnerPage(ctx, getter, principal, persisted.OwnerPage)
	if err != nil {
		return draftClaimOwnerRemovalPlan{}, err
	}
	position := slices.Index(sourceIDs, draft.ID)
	if !hasIndex || !found || position < 0 || len(sourceIDs) != ownerPageExpectedCount(index, persisted.OwnerPage) {
		return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
	}
	plan := draftClaimOwnerRemovalPlan{
		principal:        principal,
		index:            index,
		sourcePageNumber: persisted.OwnerPage,
		sourcePageIDs:    slices.Clone(sourceIDs),
		sourcePage:       sourcePage,
		lastPageNumber:   index.PageCount - 1,
	}
	if plan.lastPageNumber == plan.sourcePageNumber {
		plan.lastPageIDs = plan.sourcePageIDs
		plan.lastPage = plan.sourcePage
	} else {
		plan.lastPageIDs, plan.lastPage, found, err = loadDraftOwnerPage(ctx, getter, principal, plan.lastPageNumber)
		if err != nil {
			return draftClaimOwnerRemovalPlan{}, err
		}
		if !found || len(plan.lastPageIDs) != ownerPageExpectedCount(index, plan.lastPageNumber) || slices.Contains(plan.lastPageIDs, draft.ID) {
			return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
		}
	}
	lastID := plan.lastPageIDs[len(plan.lastPageIDs)-1]
	if lastID != draft.ID {
		plan.movedDraft, plan.movedDraftPersisted, err = loadDraft(ctx, getter, lastID)
		if err != nil {
			return draftClaimOwnerRemovalPlan{}, err
		}
		if !ownsDraft(principal, plan.movedDraft) ||
			plan.movedDraftPersisted.OwnerPage != plan.lastPageNumber {
			return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
		}
	}
	plan.sourcePageIDs[position] = lastID
	if plan.lastPageNumber == plan.sourcePageNumber {
		plan.sourcePageIDs = plan.sourcePageIDs[:len(plan.sourcePageIDs)-1]
		plan.lastPageIDs = plan.sourcePageIDs
	} else {
		plan.lastPageIDs = append([]competios.DraftID(nil), plan.lastPageIDs[:len(plan.lastPageIDs)-1]...)
	}
	return plan, nil
}

func deleteDraftOwnerPage(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal competios.DraftOwner,
	pageNumber int,
	page persistedDraftOwnerPage,
	hook func(string) error,
) error {
	if err := hook(draftOwnerPageDeletePoint()); err != nil {
		return err
	}
	if err := tx.Delete(ctx, draftOwnerPageKey(principal, pageNumber)); err != nil {
		return err
	}
	for index := 0; index < page.ChunkCount; index++ {
		if err := hook(draftOwnerPageChunkDeletePoint(index)); err != nil {
			return err
		}
		if err := tx.Delete(ctx, draftOwnerPageChunkKey(principal, pageNumber, index)); err != nil {
			return err
		}
	}
	return nil
}

func writeMovedDraftOwnerPage(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	persisted persistedDraftRecord,
	pageNumber int,
	hook func(string) error,
) error {
	if err := hook(claimMovedDraftOwnerPagePoint()); err != nil {
		return err
	}
	persisted.OwnerPage = pageNumber
	entry := newPersistedDraftEntry(persisted.DraftID)
	*entry.Data = persisted
	return tx.Set(ctx, entry.Record)
}

// writeClaimSourcePage stores what the claim leaves of a page of the source
// owner.
func writeClaimSourcePage(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, pageNumber int, ids []competios.DraftID, previous persistedDraftOwnerPage, hook func(string) error) error {
	hook = claimPhysicalWriteHook(claimOwnerPageScope("source", pageNumber), hook)
	if len(ids) == 0 {
		return deleteDraftOwnerPage(ctx, tx, principal, pageNumber, previous, hook)
	}
	return writeDraftOwnerPage(ctx, tx, principal, pageNumber, ids, hook)
}

func writeDraftClaimOwnerRemoval(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	plan draftClaimOwnerRemovalPlan,
	hook func(string) error,
) error {
	if err := hook(claimSourceOwnerRemovalPoint()); err != nil {
		return err
	}
	if plan.movedDraft != nil {
		if err := writeMovedDraftOwnerPage(ctx, tx, plan.movedDraftPersisted, plan.sourcePageNumber, hook); err != nil {
			return err
		}
	}
	if err := writeClaimSourcePage(ctx, tx, plan.principal, plan.sourcePageNumber, plan.sourcePageIDs, plan.sourcePage, hook); err != nil {
		return err
	}
	if plan.lastPageNumber != plan.sourcePageNumber {
		if err := writeClaimSourcePage(ctx, tx, plan.principal, plan.lastPageNumber, plan.lastPageIDs, plan.lastPage, hook); err != nil {
			return err
		}
	}
	index := plan.index
	index.DraftCount--
	index.Revision++
	index.PageCount = ownerPageCount(index.DraftCount)
	if index.DraftCount == 0 {
		if err := claimPhysicalWriteHook("claim-source-owner-index", hook)(draftOwnerIndexDeletePoint()); err != nil {
			return err
		}
		return tx.Delete(ctx, draftOwnerIndexKey(plan.principal))
	}
	return writeDraftOwnerIndex(
		ctx,
		tx,
		plan.principal,
		index,
		claimPhysicalWriteHook("claim-source-owner-index", hook),
	)
}

func (r *Repository) ClaimAndSubmitDraft(
	ctx context.Context,
	command competios.DraftClaimAndSubmitCommand,
	now time.Time,
) (competios.DraftSubmissionOutcome, error) {
	if now.IsZero() || competios.ValidateDraftClaimAndSubmitCommand(command) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraftCommand
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.DraftSubmissionOutcome, err error) {
		draft, previous, err := loadDraft(ctx, tx, command.DraftID)
		if err != nil {
			return none, err
		}
		claimed, owner := draft.OwnershipClaim != nil, command.Source
		if claimed {
			owner = command.Target
		}
		if !command.Source.Equal(draft.SourcePrincipal()) || !ownsDraft(owner, draft) {
			return none, competios.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, owner, draft, previous); err != nil {
			return none, err
		}
		if draft.State == competios.DraftStateExpired {
			return none, competios.ErrDraftExpired
		}
		sourceSlot, err := loadDraftSlot(ctx, tx, command.Source, draft.GameID)
		if err != nil {
			return none, err
		}
		if !claimed && (sourceSlot == nil || sourceSlot.DraftID != draft.ID) {
			return none, competios.ErrInvalidDraft
		}
		if draft.ExpireIfDue(now) {
			return none, r.endExpired(ctx, tx, owner, draft, previous, sourceSlot, end)
		}
		scope, err := competios.DraftClaimAndSubmitScope(command, draft)
		if err != nil {
			return none, err
		}
		storedResult, _, err := loadDraftMutationResult(ctx, tx, command.Target, command.DraftID, command.CommandID)
		if err != nil {
			return none, err
		}
		recorded, known, err := findDraftScopedCommand(ctx, tx, command.Target, scope)
		if err != nil {
			return none, err
		}
		if known != claimed || recorded != claimed || (storedResult != nil) != claimed {
			return none, competios.ErrInvalidDraft
		}
		existing, persistedCompetition, err := loadCompetition(ctx, tx, competios.DraftCompetitionID(draft.ID))
		if err != nil && (claimed || !errors.Is(err, competios.ErrCompetitionNotFound)) {
			return none, err
		}
		if claimed {
			submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
			if err != nil {
				return none, err
			}
			end.readOnly = true
			return replaySubmission(draft, submission.Outcome, storedResult, existing, persistedCompetition)
		}
		if existing != nil {
			return none, competios.ErrCompetitionAlreadyExists
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Target, scope.GameID)
		if err != nil {
			return none, err
		}
		sourcePlan, err := loadDraftClaimOwnerRemovalPlan(ctx, tx, command.Source, draft, previous)
		if err != nil {
			return none, err
		}
		targetPlan, err := loadDraftOwnerAppendPlan(ctx, tx, command.Target, draft.ID)
		if err != nil {
			return none, err
		}
		targetSlot, err := loadDraftSlot(ctx, tx, command.Target, draft.GameID)
		if err != nil {
			return none, err
		}
		if targetSlot != nil {
			if _, _, err := loadCurrentPrimaryDraft(ctx, tx, command.Target, draft.GameID, targetSlot); err != nil {
				return none, err
			}
		}
		if err := r.failDraft(claimTargetPrimaryPreservePoint()); err != nil {
			return none, err
		}
		submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
		if err != nil {
			return none, err
		}
		competition, result, err := newSubmission(draft, submission, command.CommandID, competios.NewDraftClaimMutationResult)
		if err != nil {
			return none, err
		}
		// Every source/target owner, slot, namespace, result and competition
		// record was read above; Firestore's read-before-write rule is preserved.
		if err := writeDraftClaimOwnerRemoval(ctx, tx, sourcePlan, r.failDraft); err != nil {
			return none, err
		}
		if err := r.failDraft(claimTargetOwnerAdditionPoint()); err != nil {
			return none, err
		}
		if err := targetPlan.write(ctx, tx,
			claimPhysicalWriteHook(claimOwnerPageScope("target", targetPlan.pageNumber), r.failDraft),
			claimPhysicalWriteHook("claim-target-owner-index", r.failDraft),
		); err != nil {
			return none, err
		}
		if err := r.failDraft(claimOwnershipBindingPoint()); err != nil {
			return none, err
		}
		previous.OwnerPage = targetPlan.pageNumber
		if err := writeDraft(ctx, tx, draft, previous, r.failDraft); err != nil {
			return none, err
		}
		if err := writeDraftMutationResult(ctx, tx, command.Target, draft.ID, result, r.failDraft); err != nil {
			return none, err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, command.Target, scope, namespace, r.failDraft); err != nil {
			return none, err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, r.failDraft); err != nil {
			return none, err
		}
		if err := r.failDraft(claimSourceSlotRemovalPoint()); err != nil {
			return none, err
		}
		if err := deleteDraftSlot(ctx, tx, command.Source, draft.GameID, r.failDraft); err != nil {
			return none, err
		}
		return competios.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}, r.finishDraftCommit()
	})
}

var _ competios.ProvisionalDraftRepository = (*Repository)(nil)
