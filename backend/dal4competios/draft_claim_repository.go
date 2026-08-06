package dal4competios

import (
	"context"
	"errors"
	"fmt"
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

type draftClaimOwnerAppendPlan struct {
	principal  competios.DraftOwner
	index      persistedDraftOwnerIndex
	hasIndex   bool
	pageNumber int
	pageIDs    []competios.DraftID
	page       persistedDraftOwnerPage
	hasPage    bool
}

func loadDraftClaimOwnerRemovalPlan(
	ctx context.Context,
	getter competitionGetter,
	principal competios.DraftOwner,
	draft *competios.Draft,
	persisted persistedDraftRecord,
) (draftClaimOwnerRemovalPlan, error) {
	index, hasIndex, err := loadDraftOwnerIndex(ctx, getter, principal)
	if err != nil {
		return draftClaimOwnerRemovalPlan{}, err
	}
	if err := validateDraftOwnerMembership(ctx, getter, principal, index, hasIndex, draft, persisted); err != nil {
		return draftClaimOwnerRemovalPlan{}, err
	}
	sourceIDs, sourcePage, found, err := loadDraftOwnerPage(ctx, getter, principal, persisted.OwnerPage)
	if err != nil {
		return draftClaimOwnerRemovalPlan{}, err
	}
	if !found || len(sourceIDs) != ownerPageExpectedCount(index, persisted.OwnerPage) {
		return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
	}
	position := -1
	for candidatePosition, candidateID := range sourceIDs {
		if candidateID == draft.ID {
			position = candidatePosition
			break
		}
	}
	if position < 0 {
		return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
	}
	plan := draftClaimOwnerRemovalPlan{
		principal:        principal,
		index:            index,
		sourcePageNumber: persisted.OwnerPage,
		sourcePageIDs:    append([]competios.DraftID(nil), sourceIDs...),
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
		if !found || len(plan.lastPageIDs) != ownerPageExpectedCount(index, plan.lastPageNumber) {
			return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
		}
	}
	lastID := plan.lastPageIDs[len(plan.lastPageIDs)-1]
	if plan.lastPageNumber != plan.sourcePageNumber && lastID == draft.ID {
		return draftClaimOwnerRemovalPlan{}, competios.ErrInvalidDraft
	}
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

func loadDraftClaimOwnerAppendPlan(
	ctx context.Context,
	getter competitionGetter,
	principal competios.DraftOwner,
) (draftClaimOwnerAppendPlan, error) {
	index, hasIndex, err := loadDraftOwnerIndex(ctx, getter, principal)
	if err != nil {
		return draftClaimOwnerAppendPlan{}, err
	}
	if hasIndex && index.DraftCount >= maxPersistedDraftsPerOwner {
		return draftClaimOwnerAppendPlan{}, competios.ErrInvalidDraft
	}
	plan := draftClaimOwnerAppendPlan{principal: principal, index: index, hasIndex: hasIndex}
	if hasIndex {
		plan.pageNumber = index.PageCount - 1
		plan.pageIDs, plan.page, plan.hasPage, err = loadDraftOwnerPage(ctx, getter, principal, plan.pageNumber)
		if err != nil {
			return draftClaimOwnerAppendPlan{}, err
		}
		if !plan.hasPage || len(plan.pageIDs) != ownerPageExpectedCount(index, plan.pageNumber) {
			return draftClaimOwnerAppendPlan{}, competios.ErrInvalidDraft
		}
		if len(plan.pageIDs) == maxDraftsPerOwnerPage {
			plan.pageNumber++
			plan.pageIDs, plan.page, plan.hasPage, err = loadDraftOwnerPage(ctx, getter, principal, plan.pageNumber)
			if err != nil {
				return draftClaimOwnerAppendPlan{}, err
			}
			if plan.hasPage {
				return draftClaimOwnerAppendPlan{}, competios.ErrInvalidDraft
			}
		}
	} else {
		plan.pageIDs, plan.page, plan.hasPage, err = loadDraftOwnerPage(ctx, getter, principal, 0)
		if err != nil {
			return draftClaimOwnerAppendPlan{}, err
		}
		if plan.hasPage {
			return draftClaimOwnerAppendPlan{}, competios.ErrInvalidDraft
		}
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
	if len(plan.sourcePageIDs) == 0 {
		if err := deleteDraftOwnerPage(
			ctx,
			tx,
			plan.principal,
			plan.sourcePageNumber,
			plan.sourcePage,
			claimPhysicalWriteHook(claimOwnerPageScope("source", plan.sourcePageNumber), hook),
		); err != nil {
			return err
		}
	} else if err := writeDraftOwnerPage(
		ctx,
		tx,
		plan.principal,
		plan.sourcePageNumber,
		plan.sourcePageIDs,
		plan.sourcePage,
		true,
		claimPhysicalWriteHook(claimOwnerPageScope("source", plan.sourcePageNumber), hook),
	); err != nil {
		return err
	}
	if plan.lastPageNumber != plan.sourcePageNumber {
		if len(plan.lastPageIDs) == 0 {
			if err := deleteDraftOwnerPage(
				ctx,
				tx,
				plan.principal,
				plan.lastPageNumber,
				plan.lastPage,
				claimPhysicalWriteHook(claimOwnerPageScope("source", plan.lastPageNumber), hook),
			); err != nil {
				return err
			}
		} else if err := writeDraftOwnerPage(
			ctx,
			tx,
			plan.principal,
			plan.lastPageNumber,
			plan.lastPageIDs,
			plan.lastPage,
			true,
			claimPhysicalWriteHook(claimOwnerPageScope("source", plan.lastPageNumber), hook),
		); err != nil {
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

func writeDraftClaimOwnerAddition(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	plan draftClaimOwnerAppendPlan,
	draftID competios.DraftID,
	hook func(string) error,
) error {
	if err := hook(claimTargetOwnerAdditionPoint()); err != nil {
		return err
	}
	ids := append(append([]competios.DraftID(nil), plan.pageIDs...), draftID)
	if err := writeDraftOwnerPage(
		ctx,
		tx,
		plan.principal,
		plan.pageNumber,
		ids,
		plan.page,
		plan.hasPage,
		claimPhysicalWriteHook(claimOwnerPageScope("target", plan.pageNumber), hook),
	); err != nil {
		return err
	}
	index := plan.index
	if !plan.hasIndex {
		index = persistedDraftOwnerIndex{
			SchemaVersion: draftOwnerSchemaVersion,
			OwnerKind:     normalizedPersistedDraftOwnerKind(plan.principal),
			Subject:       plan.principal.Subject,
			SpaceID:       plan.principal.SpaceID,
			ContextRef:    plan.principal.ContextRef,
			PageCount:     1,
			DraftCount:    1,
			Revision:      1,
		}
	} else {
		if plan.pageNumber == index.PageCount {
			index.PageCount++
		}
		index.DraftCount++
		index.Revision++
	}
	return writeDraftOwnerIndex(
		ctx,
		tx,
		plan.principal,
		index,
		claimPhysicalWriteHook("claim-target-owner-index", hook),
	)
}

func (r *Repository) ClaimAndSubmitDraft(
	ctx context.Context,
	command competios.DraftClaimAndSubmitCommand,
	now time.Time,
) (outcome competios.DraftSubmissionOutcome, err error) {
	if now.IsZero() || competios.ValidateDraftClaimAndSubmitCommand(command) != nil {
		return outcome, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, competios.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = competios.DraftSubmissionOutcome{}
		postCommitErr = nil
		skipPostCommitResponse = false
		draft, previous, err := loadDraft(ctx, tx, command.DraftID)
		if err != nil {
			return err
		}
		claimed := draft.OwnershipClaim != nil
		if claimed {
			if !command.Source.Equal(draft.SourcePrincipal()) ||
				!command.Target.Equal(draft.EffectivePrincipal()) {
				return competios.ErrDraftNotFound
			}
			if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, command.Target, draft, previous); err != nil {
				return err
			}
		} else {
			if !command.Source.Equal(draft.SourcePrincipal()) {
				return competios.ErrDraftNotFound
			}
			if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, command.Source, draft, previous); err != nil {
				return err
			}
		}
		if draft.State == competios.DraftStateExpired {
			return competios.ErrDraftExpired
		}
		if !claimed && !now.Before(draft.ExpiresAt) {
			sourceSlot, err := loadDraftSlot(ctx, tx, command.Source, draft.GameID)
			if err != nil {
				return err
			}
			if sourceSlot == nil || sourceSlot.DraftID != draft.ID || !draft.ExpireIfDue(now) {
				return competios.ErrInvalidDraft
			}
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if err := deleteDraftSlot(ctx, tx, command.Source, draft.GameID, r.failDraft); err != nil {
				return err
			}
			postCommitErr = competios.ErrDraftExpired
			return r.finishDraftCommit()
		}
		scope, err := competios.DraftClaimAndSubmitScope(command, draft)
		if err != nil {
			return err
		}
		storedResult, _, err := loadDraftMutationResult(ctx, tx, command.Target, command.DraftID, command.CommandID)
		if err != nil {
			return err
		}
		scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, command.Target, scope)
		if err != nil {
			return err
		}
		knownScope, err := checkDraftScopedCommand(ctx, tx, command.Target, scope)
		if err != nil {
			return err
		}
		if claimed {
			if !knownScope || !scopedLedgerExists {
				return competios.ErrInvalidDraft
			}
			submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
			if err != nil || !submission.Outcome.Replayed {
				if err == nil {
					err = competios.ErrInvalidDraft
				}
				return err
			}
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil || storedResult == nil {
				return competios.ErrInvalidDraft
			}
			competition, persistedCompetition, err := loadCompetition(ctx, tx, submission.Outcome.CompetitionID)
			if err != nil {
				return err
			}
			if persistedCompetition.SourceDraftID != draft.ID ||
				competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
				return competios.ErrInvalidCompetition
			}
			outcome = competios.DraftSubmissionOutcome{
				Replayed:      true,
				Draft:         submission.Outcome,
				CompetitionID: competition.ID,
			}
			skipPostCommitResponse = true
			return nil
		}
		if knownScope || storedResult != nil {
			return competios.ErrInvalidDraft
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Target, scope.GameID)
		if err != nil {
			return err
		}
		sourceSlot, err := loadDraftSlot(ctx, tx, command.Source, draft.GameID)
		if err != nil {
			return err
		}
		if sourceSlot == nil || sourceSlot.DraftID != draft.ID {
			return competios.ErrInvalidDraft
		}
		sourcePlan, err := loadDraftClaimOwnerRemovalPlan(ctx, tx, command.Source, draft, previous)
		if err != nil {
			return err
		}
		targetPlan, err := loadDraftClaimOwnerAppendPlan(ctx, tx, command.Target)
		if err != nil {
			return err
		}
		targetSlot, err := loadDraftSlot(ctx, tx, command.Target, draft.GameID)
		if err != nil {
			return err
		}
		if targetSlot != nil {
			if _, _, err := loadCurrentPrimaryDraft(
				ctx,
				tx,
				command.Target,
				draft.GameID,
				targetSlot,
				targetPlan.index,
				targetPlan.hasIndex,
			); err != nil {
				return err
			}
		}
		if err := r.failDraft(claimTargetPrimaryPreservePoint()); err != nil {
			return err
		}
		existingCompetition, _, competitionErr := loadCompetition(ctx, tx, competios.DraftCompetitionID(draft.ID))
		if competitionErr != nil && !errors.Is(competitionErr, competios.ErrCompetitionNotFound) {
			return competitionErr
		}
		if existingCompetition != nil {
			return competios.ErrCompetitionAlreadyExists
		}
		submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
		if err != nil {
			return err
		}
		competition, err := competios.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
		if err != nil || competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
			return competios.ErrInvalidCompetition
		}
		result, err := competios.NewDraftClaimMutationResult(draft, command.CommandID)
		if err != nil {
			return err
		}
		// Every source/target owner, slot, namespace, result and competition
		// record was read above; Firestore's read-before-write rule is preserved.
		if err := writeDraftClaimOwnerRemoval(ctx, tx, sourcePlan, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftClaimOwnerAddition(ctx, tx, targetPlan, draft.ID, r.failDraft); err != nil {
			return err
		}
		if err := r.failDraft(claimOwnershipBindingPoint()); err != nil {
			return err
		}
		targetPersisted := previous
		targetPersisted.OwnerPage = targetPlan.pageNumber
		if err := writeDraft(ctx, tx, draft, targetPersisted, true, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftMutationResult(ctx, tx, command.Target, draft.ID, result, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, command.Target, scope, namespace, r.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, r.failDraft); err != nil {
			return err
		}
		if err := r.failDraft(claimSourceSlotRemovalPoint()); err != nil {
			return err
		}
		if err := deleteDraftSlot(ctx, tx, command.Source, draft.GameID, r.failDraft); err != nil {
			return err
		}
		outcome = competios.DraftSubmissionOutcome{
			Draft:         submission.Outcome,
			CompetitionID: competition.ID,
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
	}
	return competios.CloneDraftSubmissionOutcome(outcome), nil
}

var _ competios.ProvisionalDraftRepository = (*Repository)(nil)
