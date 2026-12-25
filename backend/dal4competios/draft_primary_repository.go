package dal4competios

import (
	"context"
	"errors"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
)

// CreateAdditionalDraft deliberately has its own transaction rather than
// reusing start/resume: the only semantic difference is important -- it must
// never read, create or replace the primary slot.
func (r *Repository) CreateAdditionalDraft(ctx context.Context, command competios.CreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	return r.createAdditionalDraftForOwner(ctx, competios.DraftOwnerCreateAdditionalDraftCommand{
		CommandID: command.CommandID, Principal: competios.AuthenticatedDraftOwner(command.Principal),
		GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (r *Repository) CreateAdditionalProvisionalDraft(ctx context.Context, command competios.ProvisionalCreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if competios.ValidateProvisionalCreateAdditionalDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return r.createAdditionalDraftForOwner(ctx, command, now)
}

func (r *Repository) createAdditionalDraftForOwner(ctx context.Context, command competios.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (outcome competios.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || competios.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return outcome, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, competios.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome, postCommitErr = competios.StartOrResumeDraftOutcome{}, nil
		skipPostCommitResponse = false
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			draft, previous, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
			if err != nil {
				return brokenBy(err, competios.ErrCommandConflict)
			}
			if !ownsDraft(command.Principal, draft) || draft.GameID != command.GameID ||
				receipt.Action != competios.DraftCreationActionAdditional ||
				competios.ValidateStoredDraftCreationReceiptForOwner(command.Principal, command.GameID, *receipt) != nil {
				return competios.ErrCommandConflict
			}
			if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, command.Principal, draft, previous); err != nil {
				return err
			}
			if err := competios.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, *receipt, draft); err != nil {
				return err
			}
			scope, err := competios.DraftOwnerCreateAdditionalScope(command)
			if err != nil {
				return err
			}
			scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, command.Principal, scope)
			if err != nil {
				return err
			}
			if _, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
				return err
			}
			if draft.ExpireIfDue(now) {
				slot, err := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
				if err != nil {
					return err
				}
				if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = competios.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if draft.State == competios.DraftStateExpired {
				postCommitErr = competios.ErrDraftExpired
				return nil
			}
			outcome = receipt.Receipt.Outcome
			outcome.Replayed = true
			if scopedLedgerExists {
				skipPostCommitResponse = true
				return nil
			}
			namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Principal, scope.GameID)
			if err != nil {
				return err
			}
			if err := writeDraftScopedCommandWithNamespace(ctx, tx, command.Principal, scope, namespace, r.failDraft); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}
		if existing, _, getErr := loadDraft(ctx, tx, command.DraftID); getErr != nil && !errors.Is(getErr, competios.ErrDraftNotFound) {
			return getErr
		} else if existing != nil {
			return competios.ErrInvalidDraft
		}
		index, hasIndex, err := loadDraftOwnerIndex(ctx, tx, command.Principal)
		if err != nil {
			return err
		}
		if hasIndex && index.DraftCount >= maxPersistedDraftsPerOwner {
			return competios.ErrInvalidDraft
		}
		pageNumber := 0
		var ids []competios.DraftID
		var page persistedDraftOwnerPage
		var hasPage bool
		if hasIndex {
			pageNumber = index.PageCount - 1
			ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if !hasPage || len(ids) != ownerPageExpectedCount(index, pageNumber) {
				return competios.ErrInvalidDraft
			}
			if len(ids) == maxDraftsPerOwnerPage {
				pageNumber++
				ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
				if err != nil {
					return err
				}
				if hasPage {
					return competios.ErrInvalidDraft
				}
			}
		} else {
			ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if hasPage {
				return competios.ErrInvalidDraft
			}
		}
		draft, err := competios.NewDraftForOwner(
			command.DraftID,
			command.Principal,
			command.GameID,
			command.RulesetVersion,
			now.UTC(),
		)
		if err != nil {
			return err
		}
		scope, err := competios.DraftOwnerCreateAdditionalScope(command)
		if err != nil {
			return err
		}
		if scopeKnown, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
			return err
		} else if scopeKnown {
			return competios.ErrInvalidDraft
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Principal, scope.GameID)
		if err != nil {
			return err
		}
		if err := writeDraft(ctx, tx, draft, persistedDraftRecord{OwnerPage: pageNumber}, false, r.failDraft); err != nil {
			return err
		}
		ids = append(ids, draft.ID)
		if err := writeDraftOwnerPage(ctx, tx, command.Principal, pageNumber, ids, page, hasPage, r.failDraft); err != nil {
			return err
		}
		if !hasIndex {
			index = persistedDraftOwnerIndex{SchemaVersion: draftOwnerSchemaVersion, OwnerKind: normalizedPersistedDraftOwnerKind(command.Principal), Subject: command.Principal.Subject, SpaceID: command.Principal.SpaceID, ContextRef: command.Principal.ContextRef, PageCount: 1, DraftCount: 1, Revision: 1}
		} else {
			if pageNumber == index.PageCount {
				index.PageCount++
			}
			index.DraftCount++
			index.Revision++
		}
		if err := writeDraftOwnerIndex(ctx, tx, command.Principal, index, r.failDraft); err != nil {
			return err
		}
		newReceipt, err := competios.NewDraftOwnerAdditionalCreationReceipt(
			command,
			draft,
			now,
		)
		if err != nil {
			return err
		}
		receipt = &newReceipt
		if err := writeDraftStartReceipt(ctx, tx, command.Principal, command.GameID, *receipt, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, command.Principal, scope, namespace, r.failDraft); err != nil {
			return err
		}
		outcome = receipt.Receipt.Outcome
		return r.finishDraftCommit()
	})
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
	}
	return competios.CloneStartOrResumeDraftOutcome(outcome), nil
}

func (r *Repository) GetPrimaryDraft(ctx context.Context, principal competios.DraftPrincipal, gameID string, now time.Time) (*competios.Draft, error) {
	return r.getPrimaryDraftForOwner(ctx, competios.AuthenticatedDraftOwner(principal), gameID, now)
}

func (r *Repository) GetProvisionalPrimaryDraft(ctx context.Context, principal competios.DraftOwner, gameID string, now time.Time) (*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.getPrimaryDraftForOwner(ctx, principal, gameID, now)
}

func (r *Repository) getPrimaryDraftForOwner(ctx context.Context, principal competios.DraftOwner, gameID string, now time.Time) (result *competios.Draft, err error) {
	if now.IsZero() || competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" {
		return nil, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	var postCommitErr error
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, postCommitErr = nil, nil
		slot, err := loadDraftSlot(ctx, tx, principal, gameID)
		if err != nil {
			return err
		}
		if slot == nil {
			return competios.ErrDraftNotFound
		}
		draft, previous, err := loadDraft(ctx, tx, slot.DraftID)
		if errors.Is(err, competios.ErrDraftNotFound) {
			return competios.ErrInvalidDraft
		}
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) || draft.GameID != gameID || draft.State != competios.DraftStateActive {
			return competios.ErrInvalidDraft
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, previous); err != nil {
			return err
		}
		if draft.ExpireIfDue(now) {
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if err := deleteDraftSlot(ctx, tx, principal, gameID, r.failDraft); err != nil {
				return err
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
			postCommitErr = competios.ErrDraftNotFound
			return nil
		}
		result, err = competios.CloneDraft(draft)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.finishDraftResponse(postCommitErr); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) GetDraftRulesetPin(ctx context.Context, principal competios.DraftPrincipal, id competios.DraftID) (string, error) {
	return r.getDraftRulesetPinForOwner(ctx, competios.AuthenticatedDraftOwner(principal), id)
}

func (r *Repository) GetProvisionalDraftRulesetPin(ctx context.Context, principal competios.DraftOwner, id competios.DraftID) (string, error) {
	if !principal.IsProvisional() {
		return "", competios.ErrDraftNotFound
	}
	return r.getDraftRulesetPinForOwner(ctx, principal, id)
}

func (r *Repository) getDraftRulesetPinForOwner(ctx context.Context, principal competios.DraftOwner, id competios.DraftID) (result string, err error) {
	if competios.ValidateDraftOwner(principal) != nil || competios.ValidateDraftID(id) != nil {
		return "", competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return "", competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, persisted, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return competios.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, persisted); err != nil {
			return err
		}
		result = draft.RulesetVersion
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

// GetDraftCreationReceipt reads only the command's durable envelope. It does
// not project expiry or invoke the adapter's response hook.
func (r *Repository) GetDraftCreationReceipt(ctx context.Context, principal competios.DraftPrincipal, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	return r.getDraftCreationReceiptForOwner(ctx, competios.AuthenticatedDraftOwner(principal), gameID, action, commandID)
}

func (r *Repository) GetProvisionalDraftCreationReceipt(ctx context.Context, principal competios.DraftOwner, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	if !principal.IsProvisional() {
		return competios.DraftCreationReceipt{}, competios.ErrDraftNotFound
	}
	return r.getDraftCreationReceiptForOwner(ctx, principal, gameID, action, commandID)
}

func (r *Repository) getDraftCreationReceiptForOwner(ctx context.Context, principal competios.DraftOwner, gameID string, action competios.DraftCreationAction, commandID string) (result competios.DraftCreationReceipt, err error) {
	if competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" || competios.ValidateDraftCommandID(commandID) != nil ||
		(action != competios.DraftCreationActionStartOrResume && action != competios.DraftCreationActionAdditional) {
		return result, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return result, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, principal, gameID, commandID)
		if err != nil {
			return err
		}
		if receipt == nil || receipt.Action != action {
			return competios.ErrDraftNotFound
		}
		draft, persisted, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return competios.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, persisted); err != nil {
			return err
		}
		snapshot, err := competios.DraftCreationSnapshotForOwner(principal, gameID, *receipt, draft)
		if err != nil {
			return err
		}
		result = competios.CloneDraftCreationReceipt(*receipt)
		result.Snapshot = snapshot
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

// GetDraftMutationResult is the companion pure historical result reader. A
// legacy aggregate receipt is reconstructed but never mutated/backfilled.
func (r *Repository) GetDraftMutationResult(ctx context.Context, principal competios.DraftPrincipal, draftID competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	return r.getDraftMutationResultForOwner(ctx, competios.AuthenticatedDraftOwner(principal), draftID, commandID)
}

func (r *Repository) GetProvisionalDraftMutationResult(ctx context.Context, principal competios.DraftOwner, draftID competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	if !principal.IsProvisional() {
		return competios.DraftMutationResult{}, competios.ErrDraftNotFound
	}
	return r.getDraftMutationResultForOwner(ctx, principal, draftID, commandID)
}

func (r *Repository) getDraftMutationResultForOwner(ctx context.Context, principal competios.DraftOwner, draftID competios.DraftID, commandID string) (result competios.DraftMutationResult, err error) {
	if competios.ValidateDraftOwner(principal) != nil || competios.ValidateDraftID(draftID) != nil || competios.ValidateDraftCommandID(commandID) != nil {
		return result, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return result, competios.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, persisted, err := loadDraft(ctx, tx, draftID)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return competios.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, persisted); err != nil {
			return err
		}
		stored, _, err := loadDraftMutationResult(ctx, tx, principal, draftID, commandID)
		if err != nil {
			return err
		}
		if stored != nil {
			if err := competios.ValidateDraftMutationResult(draft, *stored); err != nil {
				return err
			}
			result = competios.CloneDraftMutationResult(*stored)
			return nil
		}
		result, err = competios.NewDraftMutationResult(draft, commandID)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *Repository) MakePrimaryDraft(ctx context.Context, command competios.MakePrimaryDraftCommand, now time.Time) (outcome competios.DraftMutationOutcome, err error) {
	if now.IsZero() || competios.ValidateMakePrimaryDraftCommand(command) != nil {
		return outcome, competios.ErrInvalidDraftCommand
	}
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	if r == nil || r.DB == nil {
		return outcome, competios.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome, postCommitErr = competios.DraftMutationOutcome{}, nil
		skipPostCommitResponse = false
		target, targetPersisted, err := loadDraft(ctx, tx, command.Target)
		if err != nil {
			return err
		}
		if !ownsDraft(owner, target) {
			return competios.ErrDraftNotFound
		}
		receipt, _, err := loadDraftPrimarySwitchReceipt(ctx, tx, owner, target.GameID, command.CommandID)
		if err != nil {
			return err
		}
		slot, err := loadDraftSlot(ctx, tx, owner, target.GameID)
		if err != nil {
			return err
		}
		ownerIndex, hasOwnerIndex, err := loadAndValidateDraftOwnerMembership(ctx, tx, owner, target, targetPersisted)
		if err != nil {
			return err
		}
		storedTargetResult, _, err := loadDraftMutationResult(ctx, tx, owner, command.Target, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			if target.State == competios.DraftStateExpired {
				return competios.ErrDraftExpired
			}
			current, currentPersisted, err := loadCurrentPrimaryDraft(ctx, tx, owner, target.GameID, slot, ownerIndex, hasOwnerIndex)
			if err != nil {
				return err
			}
			if current.ExpireIfDue(now) {
				if err := writeDraft(ctx, tx, current, currentPersisted, true, r.failDraft); err != nil {
					return err
				}
				if err := deleteDraftSlot(ctx, tx, owner, target.GameID, r.failDraft); err != nil {
					return err
				}
				postCommitErr = competios.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if target.ExpireIfDue(now) {
				if err := writeDraft(ctx, tx, target, targetPersisted, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == target.ID {
					if err := deleteDraftSlot(ctx, tx, owner, target.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = competios.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if err := competios.ValidateDraftPrimarySwitchReceipt(command, *receipt); err != nil {
				return competios.ErrCommandConflict
			}
			previousID, err := competios.DraftPrimarySwitchPreviousDraftID(*receipt)
			if err != nil {
				return competios.ErrInvalidDraft
			}
			var previous *competios.Draft
			var previousPersisted persistedDraftRecord
			if previousID != "" {
				previous, previousPersisted, err = loadDraft(ctx, tx, previousID)
				if errors.Is(err, competios.ErrDraftNotFound) {
					return competios.ErrInvalidDraft
				}
				if err != nil {
					return err
				}
				if !ownsDraft(owner, previous) || previous.GameID != target.GameID {
					return competios.ErrInvalidDraft
				}
			}
			if previous != nil {
				if err := validateDraftOwnerMembership(ctx, tx, owner, ownerIndex, hasOwnerIndex, previous, previousPersisted); err != nil {
					return err
				}
				storedPreviousResult, _, err := loadDraftMutationResult(ctx, tx, owner, previous.ID, command.CommandID)
				if err != nil {
					return err
				}
				if err := validateStoredDraftMutationResult(previous, storedPreviousResult); err != nil {
					return err
				}
			}
			if err := competios.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, *receipt, target, previous); err != nil {
				return err
			}
			if err := validateStoredDraftMutationResult(target, storedTargetResult); err != nil {
				return err
			}
			scope, err := competios.DraftScopeFromPrimarySwitchReceipt(target.GameID, *receipt)
			if err != nil {
				return err
			}
			scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, owner, scope)
			if err != nil {
				return err
			}
			if _, err := checkDraftScopedCommand(ctx, tx, owner, scope); err != nil {
				return err
			}
			outcome = receipt.Outcome
			outcome.Replayed = true
			if scopedLedgerExists {
				skipPostCommitResponse = true
				return nil
			}
			namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
			if err != nil {
				return err
			}
			if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}

		var previous *competios.Draft
		var previousPersisted persistedDraftRecord
		var previousToWrite *competios.Draft
		if slot != nil && slot.DraftID != target.ID {
			previous, previousPersisted, err = loadDraft(ctx, tx, slot.DraftID)
			if errors.Is(err, competios.ErrDraftNotFound) {
				return competios.ErrInvalidDraft
			}
			if err != nil {
				return err
			}
			if previous != nil {
				if !ownsDraft(owner, previous) || previous.GameID != target.GameID {
					return competios.ErrInvalidDraft
				}
				if err := validateDraftOwnerMembership(ctx, tx, owner, ownerIndex, hasOwnerIndex, previous, previousPersisted); err != nil {
					return err
				}
				if previous.ExpireIfDue(now) {
					previousToWrite = previous
					previous = nil
				} else if previous.State == competios.DraftStateExpired {
					previous = nil
				} else if previous.State != competios.DraftStateActive {
					return competios.ErrInvalidDraft
				}
			}
		}
		if target.ExpireIfDue(now) {
			if err := writeDraft(ctx, tx, target, targetPersisted, true, r.failDraft); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == target.ID {
				if err := deleteDraftSlot(ctx, tx, owner, target.GameID, r.failDraft); err != nil {
					return err
				}
			}
			postCommitErr = competios.ErrDraftExpired
			return r.finishDraftCommit()
		}
		if target.State == competios.DraftStateExpired {
			return competios.ErrDraftExpired
		}
		if target.State != competios.DraftStateActive {
			return competios.ErrDraftClosed
		}
		if slot != nil && slot.DraftID == target.ID {
			return competios.ErrInvalidDraftCommand
		}

		previousID := competios.DraftID("")
		if previous != nil {
			previousID = previous.ID
		}
		scope, err := competios.DraftMakePrimaryScope(command, target.GameID, previousID)
		if err != nil {
			return err
		}
		if scopeKnown, err := checkDraftScopedCommand(ctx, tx, owner, scope); err != nil {
			return err
		} else if scopeKnown {
			// The switch receipt is the history-pinned source of the scoped
			// outcome. Do not recreate it from a standalone ledger entry.
			return competios.ErrInvalidDraft
		}
		if storedTargetResult != nil {
			return competios.ErrInvalidDraft
		}
		var storedPreviousResult *competios.DraftMutationResult
		if previous != nil {
			storedPreviousResult, _, err = loadDraftMutationResult(ctx, tx, owner, previous.ID, command.CommandID)
			if err != nil {
				return err
			}
			if storedPreviousResult != nil {
				return competios.ErrInvalidDraft
			}
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
		if err != nil {
			return err
		}
		outcome, err = target.RecordPrimarySwitchForOwner(command.CommandID, owner, command.ExpectedAggregateVersion, "draft.make-primary", previousID, now)
		if err != nil {
			return err
		}
		if previous != nil {
			if _, err := previous.RecordPrimarySwitchForOwner(command.CommandID, owner, previous.AggregateVersion, "draft.relinquish-primary", target.ID, now); err != nil {
				return err
			}
			previousToWrite = previous
		}
		switchReceipt, err := competios.NewDraftPrimarySwitchReceipt(command, previousID, outcome, now)
		if err != nil {
			return err
		}
		targetResult, err := competios.NewDraftMutationResult(target, command.CommandID)
		if err != nil {
			return err
		}
		var previousResult competios.DraftMutationResult
		if previous != nil {
			previousResult, err = competios.NewDraftMutationResult(previous, command.CommandID)
			if err != nil {
				return err
			}
		}
		if err := writeDraft(ctx, tx, target, targetPersisted, true, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftMutationResult(ctx, tx, owner, target.ID, targetResult, r.failDraft); err != nil {
			return err
		}
		if previousToWrite != nil {
			// If expiry cleared a previous primary, its record was loaded and
			// owner-index verified before any write, just like an active switch.
			if err := writeDraft(ctx, tx, previousToWrite, previousPersisted, true, r.failDraft); err != nil {
				return err
			}
			if previous != nil {
				if err := writeDraftMutationResult(ctx, tx, owner, previous.ID, previousResult, r.failDraft); err != nil {
					return err
				}
			}
		}
		if err := writeDraftSlot(ctx, tx, owner, target.GameID, target.ID, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftPrimarySwitchReceipt(ctx, tx, owner, target.GameID, switchReceipt, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
			return err
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
	}
	return competios.CloneDraftMutationOutcome(outcome), nil
}
