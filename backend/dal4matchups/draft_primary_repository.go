package dal4matchups

import (
	"context"
	"errors"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/matchups/backend/matchups"
)

// CreateAdditionalDraft deliberately has its own transaction rather than
// reusing start/resume: the only semantic difference is important -- it must
// never read, create or replace the primary slot.
func (r *Repository) CreateAdditionalDraft(ctx context.Context, command matchups.CreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	return r.createAdditionalDraftForOwner(ctx, matchups.DraftOwnerCreateAdditionalDraftCommand{
		CommandID: command.CommandID, Principal: matchups.AuthenticatedDraftOwner(command.Principal),
		GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (r *Repository) CreateAdditionalProvisionalDraft(ctx context.Context, command matchups.ProvisionalCreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	if matchups.ValidateProvisionalCreateAdditionalDraftCommand(command) != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
	}
	return r.createAdditionalDraftForOwner(ctx, command, now)
}

func (r *Repository) createAdditionalDraftForOwner(ctx context.Context, command matchups.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (outcome matchups.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || matchups.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome, postCommitErr = matchups.StartOrResumeDraftOutcome{}, nil
		skipPostCommitResponse = false
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			draft, previous, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
			if err != nil || !ownsDraft(command.Principal, draft) || draft.GameID != command.GameID ||
				receipt.Action != matchups.DraftCreationActionAdditional ||
				matchups.ValidateStoredDraftCreationReceiptForOwner(command.Principal, command.GameID, *receipt) != nil {
				return matchups.ErrCommandConflict
			}
			if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, command.Principal, draft, previous); err != nil {
				return err
			}
			if err := matchups.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, *receipt, draft); err != nil {
				return err
			}
			scope, err := matchups.DraftOwnerCreateAdditionalScope(command)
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
				postCommitErr = matchups.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if draft.State == matchups.DraftStateExpired {
				postCommitErr = matchups.ErrDraftExpired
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
		if existing, _, getErr := loadDraft(ctx, tx, command.DraftID); getErr != nil && !errors.Is(getErr, matchups.ErrDraftNotFound) {
			return getErr
		} else if existing != nil {
			return matchups.ErrInvalidDraft
		}
		index, hasIndex, err := loadDraftOwnerIndex(ctx, tx, command.Principal)
		if err != nil {
			return err
		}
		if hasIndex && index.DraftCount >= maxPersistedDraftsPerOwner {
			return matchups.ErrInvalidDraft
		}
		pageNumber := 0
		var ids []matchups.DraftID
		var page persistedDraftOwnerPage
		var hasPage bool
		if hasIndex {
			pageNumber = index.PageCount - 1
			ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil || !hasPage || len(ids) != ownerPageExpectedCount(index, pageNumber) {
				return matchups.ErrInvalidDraft
			}
			if len(ids) == maxDraftsPerOwnerPage {
				pageNumber++
				ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
				if err != nil || hasPage {
					return matchups.ErrInvalidDraft
				}
			}
		} else {
			ids, page, hasPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil || hasPage {
				return matchups.ErrInvalidDraft
			}
		}
		draft, err := matchups.NewDraftForOwner(
			command.DraftID,
			command.Principal,
			command.GameID,
			command.RulesetVersion,
			now.UTC(),
		)
		if err != nil {
			return err
		}
		scope, err := matchups.DraftOwnerCreateAdditionalScope(command)
		if err != nil {
			return err
		}
		if scopeKnown, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
			return err
		} else if scopeKnown {
			return matchups.ErrInvalidDraft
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
		newReceipt, err := matchups.NewDraftOwnerAdditionalCreationReceipt(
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
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
	}
	return matchups.CloneStartOrResumeDraftOutcome(outcome), nil
}

func (r *Repository) GetPrimaryDraft(ctx context.Context, principal matchups.DraftPrincipal, gameID string, now time.Time) (*matchups.Draft, error) {
	return r.getPrimaryDraftForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), gameID, now)
}

func (r *Repository) GetProvisionalPrimaryDraft(ctx context.Context, principal matchups.DraftOwner, gameID string, now time.Time) (*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.getPrimaryDraftForOwner(ctx, principal, gameID, now)
}

func (r *Repository) getPrimaryDraftForOwner(ctx context.Context, principal matchups.DraftOwner, gameID string, now time.Time) (result *matchups.Draft, err error) {
	if now.IsZero() || matchups.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" {
		return nil, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		result, postCommitErr = nil, nil
		slot, err := loadDraftSlot(ctx, tx, principal, gameID)
		if err != nil {
			return err
		}
		if slot == nil {
			return matchups.ErrDraftNotFound
		}
		draft, previous, err := loadDraft(ctx, tx, slot.DraftID)
		if errors.Is(err, matchups.ErrDraftNotFound) {
			return matchups.ErrInvalidDraft
		}
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) || draft.GameID != gameID || draft.State != matchups.DraftStateActive {
			return matchups.ErrInvalidDraft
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
			postCommitErr = matchups.ErrDraftNotFound
			return nil
		}
		result, err = matchups.CloneDraft(draft)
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

func (r *Repository) GetDraftRulesetPin(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID) (string, error) {
	return r.getDraftRulesetPinForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), id)
}

func (r *Repository) GetProvisionalDraftRulesetPin(ctx context.Context, principal matchups.DraftOwner, id matchups.DraftID) (string, error) {
	if !principal.IsProvisional() {
		return "", matchups.ErrDraftNotFound
	}
	return r.getDraftRulesetPinForOwner(ctx, principal, id)
}

func (r *Repository) getDraftRulesetPinForOwner(ctx context.Context, principal matchups.DraftOwner, id matchups.DraftID) (result string, err error) {
	if matchups.ValidateDraftOwner(principal) != nil || matchups.ValidateDraftID(id) != nil {
		return "", matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return "", matchups.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, persisted, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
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
func (r *Repository) GetDraftCreationReceipt(ctx context.Context, principal matchups.DraftPrincipal, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	return r.getDraftCreationReceiptForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), gameID, action, commandID)
}

func (r *Repository) GetProvisionalDraftCreationReceipt(ctx context.Context, principal matchups.DraftOwner, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	if !principal.IsProvisional() {
		return matchups.DraftCreationReceipt{}, matchups.ErrDraftNotFound
	}
	return r.getDraftCreationReceiptForOwner(ctx, principal, gameID, action, commandID)
}

func (r *Repository) getDraftCreationReceiptForOwner(ctx context.Context, principal matchups.DraftOwner, gameID string, action matchups.DraftCreationAction, commandID string) (result matchups.DraftCreationReceipt, err error) {
	if matchups.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" || matchups.ValidateDraftCommandID(commandID) != nil ||
		(action != matchups.DraftCreationActionStartOrResume && action != matchups.DraftCreationActionAdditional) {
		return result, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return result, matchups.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, principal, gameID, commandID)
		if err != nil {
			return err
		}
		if receipt == nil || receipt.Action != action {
			return matchups.ErrDraftNotFound
		}
		draft, persisted, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, persisted); err != nil {
			return err
		}
		snapshot, err := matchups.DraftCreationSnapshotForOwner(principal, gameID, *receipt, draft)
		if err != nil {
			return err
		}
		result = matchups.CloneDraftCreationReceipt(*receipt)
		result.Snapshot = snapshot
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

// GetDraftMutationResult is the companion pure historical result reader. A
// legacy aggregate receipt is reconstructed but never mutated/backfilled.
func (r *Repository) GetDraftMutationResult(ctx context.Context, principal matchups.DraftPrincipal, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	return r.getDraftMutationResultForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), draftID, commandID)
}

func (r *Repository) GetProvisionalDraftMutationResult(ctx context.Context, principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	if !principal.IsProvisional() {
		return matchups.DraftMutationResult{}, matchups.ErrDraftNotFound
	}
	return r.getDraftMutationResultForOwner(ctx, principal, draftID, commandID)
}

func (r *Repository) getDraftMutationResultForOwner(ctx context.Context, principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) (result matchups.DraftMutationResult, err error) {
	if matchups.ValidateDraftOwner(principal) != nil || matchups.ValidateDraftID(draftID) != nil || matchups.ValidateDraftCommandID(commandID) != nil {
		return result, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return result, matchups.ErrPortNotConfigured
	}
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, persisted, err := loadDraft(ctx, tx, draftID)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, persisted); err != nil {
			return err
		}
		stored, _, err := loadDraftMutationResult(ctx, tx, principal, draftID, commandID)
		if err != nil {
			return err
		}
		if stored != nil {
			if err := matchups.ValidateDraftMutationResult(draft, *stored); err != nil {
				return err
			}
			result = matchups.CloneDraftMutationResult(*stored)
			return nil
		}
		result, err = matchups.NewDraftMutationResult(draft, commandID)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return result, err
}

func (r *Repository) MakePrimaryDraft(ctx context.Context, command matchups.MakePrimaryDraftCommand, now time.Time) (outcome matchups.DraftMutationOutcome, err error) {
	if now.IsZero() || matchups.ValidateMakePrimaryDraftCommand(command) != nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	owner := matchups.AuthenticatedDraftOwner(command.Principal)
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome, postCommitErr = matchups.DraftMutationOutcome{}, nil
		skipPostCommitResponse = false
		target, targetPersisted, err := loadDraft(ctx, tx, command.Target)
		if err != nil {
			return err
		}
		if !ownsDraft(owner, target) {
			return matchups.ErrDraftNotFound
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
			if target.State == matchups.DraftStateExpired {
				return matchups.ErrDraftExpired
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
				postCommitErr = matchups.ErrDraftExpired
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
				postCommitErr = matchups.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if err := matchups.ValidateDraftPrimarySwitchReceipt(command, *receipt); err != nil {
				return matchups.ErrCommandConflict
			}
			previousID, err := matchups.DraftPrimarySwitchPreviousDraftID(*receipt)
			if err != nil {
				return matchups.ErrInvalidDraft
			}
			var previous *matchups.Draft
			var previousPersisted persistedDraftRecord
			if previousID != "" {
				previous, previousPersisted, err = loadDraft(ctx, tx, previousID)
				if errors.Is(err, matchups.ErrDraftNotFound) {
					return matchups.ErrInvalidDraft
				}
				if err != nil {
					return err
				}
				if !ownsDraft(owner, previous) || previous.GameID != target.GameID {
					return matchups.ErrInvalidDraft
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
			if err := matchups.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, *receipt, target, previous); err != nil {
				return err
			}
			if err := validateStoredDraftMutationResult(target, storedTargetResult); err != nil {
				return err
			}
			scope, err := matchups.DraftScopeFromPrimarySwitchReceipt(target.GameID, *receipt)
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

		var previous *matchups.Draft
		var previousPersisted persistedDraftRecord
		var previousToWrite *matchups.Draft
		if slot != nil && slot.DraftID != target.ID {
			previous, previousPersisted, err = loadDraft(ctx, tx, slot.DraftID)
			if errors.Is(err, matchups.ErrDraftNotFound) {
				return matchups.ErrInvalidDraft
			}
			if err != nil {
				return err
			}
			if previous != nil {
				if !ownsDraft(owner, previous) || previous.GameID != target.GameID {
					return matchups.ErrInvalidDraft
				}
				if err := validateDraftOwnerMembership(ctx, tx, owner, ownerIndex, hasOwnerIndex, previous, previousPersisted); err != nil {
					return err
				}
				if previous.ExpireIfDue(now) {
					previousToWrite = previous
					previous = nil
				} else if previous.State == matchups.DraftStateExpired {
					previous = nil
				} else if previous.State != matchups.DraftStateActive {
					return matchups.ErrInvalidDraft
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
			postCommitErr = matchups.ErrDraftExpired
			return r.finishDraftCommit()
		}
		if target.State == matchups.DraftStateExpired {
			return matchups.ErrDraftExpired
		}
		if target.State != matchups.DraftStateActive {
			return matchups.ErrDraftClosed
		}
		if slot != nil && slot.DraftID == target.ID {
			return matchups.ErrInvalidDraftCommand
		}

		previousID := matchups.DraftID("")
		if previous != nil {
			previousID = previous.ID
		}
		scope, err := matchups.DraftMakePrimaryScope(command, target.GameID, previousID)
		if err != nil {
			return err
		}
		if scopeKnown, err := checkDraftScopedCommand(ctx, tx, owner, scope); err != nil {
			return err
		} else if scopeKnown {
			// The switch receipt is the history-pinned source of the scoped
			// outcome. Do not recreate it from a standalone ledger entry.
			return matchups.ErrInvalidDraft
		}
		if storedTargetResult != nil {
			return matchups.ErrInvalidDraft
		}
		var storedPreviousResult *matchups.DraftMutationResult
		if previous != nil {
			storedPreviousResult, _, err = loadDraftMutationResult(ctx, tx, owner, previous.ID, command.CommandID)
			if err != nil {
				return err
			}
			if storedPreviousResult != nil {
				return matchups.ErrInvalidDraft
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
		switchReceipt, err := matchups.NewDraftPrimarySwitchReceipt(command, previousID, outcome, now)
		if err != nil {
			return err
		}
		targetResult, err := matchups.NewDraftMutationResult(target, command.CommandID)
		if err != nil {
			return err
		}
		var previousResult matchups.DraftMutationResult
		if previous != nil {
			previousResult, err = matchups.NewDraftMutationResult(previous, command.CommandID)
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
		return matchups.DraftMutationOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
	}
	return matchups.CloneDraftMutationOutcome(outcome), nil
}
