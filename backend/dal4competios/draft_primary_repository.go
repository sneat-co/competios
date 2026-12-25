package dal4competios

import (
	"context"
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

func (r *Repository) createAdditionalDraftForOwner(ctx context.Context, command competios.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if now.IsZero() || competios.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	creation := draftCreation{
		action: competios.DraftCreationActionAdditional, owner: command.Principal, gameID: command.GameID,
		rulesetVersion: command.RulesetVersion, draftID: command.DraftID, now: now,
		scope: func(string) (competios.DraftScopedCommand, error) {
			return competios.DraftOwnerCreateAdditionalScope(command)
		},
		receipt: func(draft *competios.Draft) (competios.DraftCreationReceipt, error) {
			return competios.NewDraftOwnerAdditionalCreationReceipt(command, draft, now)
		},
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.StartOrResumeDraftOutcome, err error) {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return none, err
		}
		if receipt != nil {
			return creation.replay(ctx, r, tx, *receipt, end)
		}
		if err := requireDraftAbsent(ctx, tx, command.DraftID); err != nil {
			return none, err
		}
		return creation.create(ctx, r, tx, func(*competios.Draft) error { return nil })
	})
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

func (r *Repository) getPrimaryDraftForOwner(ctx context.Context, principal competios.DraftOwner, gameID string, now time.Time) (*competios.Draft, error) {
	if now.IsZero() || competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" {
		return nil, competios.ErrInvalidDraftCommand
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (*competios.Draft, error) {
		slot, err := loadDraftSlot(ctx, tx, principal, gameID)
		if err != nil {
			return nil, err
		}
		if slot == nil {
			return nil, competios.ErrDraftNotFound
		}
		draft, previous, err := loadCurrentPrimaryDraft(ctx, tx, principal, gameID, slot)
		if err != nil {
			return nil, err
		}
		if draft.ExpireIfDue(now) {
			if err := r.writeExpiredDraft(ctx, tx, principal, draft, previous, slot); err != nil {
				return nil, err
			}
			end.err = competios.ErrDraftNotFound
			return nil, r.finishDraftCommit()
		}
		return draft, nil
	})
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
	err = r.runReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, _, _, err := loadOwnedDraft(ctx, tx, principal, id)
		if err != nil {
			return err
		}
		result = draft.RulesetVersion
		return nil
	})
	return committed(result, err)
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
	err = r.runReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, principal, gameID, commandID)
		if err != nil {
			return err
		}
		if receipt == nil || receipt.Action != action {
			return competios.ErrDraftNotFound
		}
		draft, _, _, err := loadOwnedDraft(ctx, tx, principal, receipt.Receipt.Outcome.DraftID)
		if err != nil {
			return err
		}
		snapshot, err := competios.DraftCreationSnapshotForOwner(principal, gameID, *receipt, draft)
		if err != nil {
			return err
		}
		result = competios.CloneDraftCreationReceipt(*receipt)
		result.Snapshot = snapshot
		return nil
	})
	return committed(result, err)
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
	err = r.runReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		draft, _, _, err := loadOwnedDraft(ctx, tx, principal, draftID)
		if err != nil {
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
	})
	return committed(result, err)
}

func (r *Repository) MakePrimaryDraft(ctx context.Context, command competios.MakePrimaryDraftCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	if now.IsZero() || competios.ValidateMakePrimaryDraftCommand(command) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.DraftMutationOutcome, err error) {
		target, targetPersisted, _, err := loadOwnedDraft(ctx, tx, owner, command.Target)
		if err != nil {
			return none, err
		}
		receipt, _, err := loadDraftPrimarySwitchReceipt(ctx, tx, owner, target.GameID, command.CommandID)
		if err != nil {
			return none, err
		}
		slot, err := loadDraftSlot(ctx, tx, owner, target.GameID)
		if err != nil {
			return none, err
		}
		storedTargetResult, _, err := loadDraftMutationResult(ctx, tx, owner, command.Target, command.CommandID)
		if err != nil {
			return none, err
		}
		if receipt != nil {
			return r.replayPrimarySwitch(ctx, tx, command, *receipt, target, targetPersisted, storedTargetResult, slot, now, end)
		}

		// previous is the primary draft that the switch relinquishes. One that is
		// expired, or expires now, is only stored.
		var previous, previousToWrite *competios.Draft
		var previousPersisted persistedDraftRecord
		if slot != nil && slot.DraftID != target.ID {
			previous, previousPersisted, _, err = loadOwnedDraft(ctx, tx, owner, slot.DraftID)
			if err != nil {
				return none, brokenBy(err, competios.ErrInvalidDraft)
			}
			if previous.GameID != target.GameID || previous.State != competios.DraftStateActive && previous.State != competios.DraftStateExpired {
				return none, competios.ErrInvalidDraft
			}
			if previous.ExpireIfDue(now) {
				previousToWrite = previous
			}
			if previous.State == competios.DraftStateExpired {
				previous = nil
			}
		}
		if target.ExpireIfDue(now) {
			return none, r.endExpired(ctx, tx, owner, target, targetPersisted, slot, end)
		}
		if target.State == competios.DraftStateExpired {
			return none, competios.ErrDraftExpired
		}
		if target.State != competios.DraftStateActive {
			return none, competios.ErrDraftClosed
		}
		if slot != nil && slot.DraftID == target.ID {
			return none, competios.ErrInvalidDraftCommand
		}

		previousID := competios.DraftID("")
		if previous != nil {
			previousID = previous.ID
		}
		// A failure leaves the zero scope, which claimNewScope refuses. The
		// switch receipt is the history-pinned source of the scoped outcome, so
		// it is not recreated from a standalone ledger entry either.
		scope, _ := competios.DraftMakePrimaryScope(command, target.GameID, previousID)
		namespace, err := claimNewScope(ctx, tx, owner, scope)
		if err != nil {
			return none, err
		}
		if storedTargetResult != nil {
			return none, competios.ErrInvalidDraft
		}
		if previous != nil {
			stored, _, err := loadDraftMutationResult(ctx, tx, owner, previous.ID, command.CommandID)
			if err != nil {
				return none, err
			}
			if stored != nil {
				return none, competios.ErrInvalidDraft
			}
		}
		outcome, err := target.RecordPrimarySwitchForOwner(command.CommandID, owner, command.ExpectedAggregateVersion, "draft.make-primary", previousID, now)
		if err != nil {
			return none, err
		}
		switchReceipt, err := competios.NewDraftPrimarySwitchReceipt(command, previousID, outcome, now)
		if err != nil {
			return none, err
		}
		if err := r.writePrimarySwitchSide(ctx, tx, owner, target, targetPersisted, command.CommandID); err != nil {
			return none, err
		}
		if previousToWrite != nil {
			// If expiry cleared a previous primary, its record was loaded and
			// owner-index verified before any write, just like an active switch.
			if err := writeDraft(ctx, tx, previousToWrite, previousPersisted, r.failDraft); err != nil {
				return none, err
			}
		}
		if previous != nil {
			if _, err := previous.RecordPrimarySwitchForOwner(command.CommandID, owner, previous.AggregateVersion, "draft.relinquish-primary", target.ID, now); err != nil {
				return none, err
			}
			if err := r.writePrimarySwitchSide(ctx, tx, owner, previous, previousPersisted, command.CommandID); err != nil {
				return none, err
			}
		}
		if err := writeDraftSlot(ctx, tx, owner, target.GameID, target.ID, r.failDraft); err != nil {
			return none, err
		}
		if err := writeDraftPrimarySwitchReceipt(ctx, tx, owner, target.GameID, switchReceipt, r.failDraft); err != nil {
			return none, err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
			return none, err
		}
		return outcome, r.finishDraftCommit()
	})
}

// writePrimarySwitchSide stores one of the two drafts of a primary switch with
// its durable result.
func (r *Repository) writePrimarySwitchSide(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, draft *competios.Draft, persisted persistedDraftRecord, commandID string) error {
	result, err := competios.NewDraftMutationResult(draft, commandID)
	if err != nil {
		return err
	}
	if err := writeDraft(ctx, tx, draft, persisted, r.failDraft); err != nil {
		return err
	}
	return writeDraftMutationResult(ctx, tx, owner, draft.ID, result, r.failDraft)
}

// replayPrimarySwitch answers a switch whose receipt exists. The current
// primary draft and the target may still expire first.
func (r *Repository) replayPrimarySwitch(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	command competios.MakePrimaryDraftCommand,
	receipt competios.DraftPrimarySwitchReceipt,
	target *competios.Draft,
	targetPersisted persistedDraftRecord,
	storedTargetResult *competios.DraftMutationResult,
	slot *persistedDraftSlot,
	now time.Time,
	end *draftCommandEnd,
) (none competios.DraftMutationOutcome, err error) {
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	if target.State == competios.DraftStateExpired {
		return none, competios.ErrDraftExpired
	}
	current, currentPersisted, err := loadCurrentPrimaryDraft(ctx, tx, owner, target.GameID, slot)
	if err != nil {
		return none, err
	}
	if current.ExpireIfDue(now) {
		return none, r.endExpired(ctx, tx, owner, current, currentPersisted, slot, end)
	}
	if target.ExpireIfDue(now) {
		return none, r.endExpired(ctx, tx, owner, target, targetPersisted, slot, end)
	}
	previousID, err := competios.DraftPrimarySwitchPreviousDraftID(receipt)
	if err != nil || competios.ValidateDraftPrimarySwitchReceipt(command, receipt) != nil {
		return none, competios.ErrCommandConflict
	}
	var previous *competios.Draft
	if previousID != "" {
		previous, _, _, err = loadOwnedDraft(ctx, tx, owner, previousID)
		if err != nil {
			return none, brokenBy(err, competios.ErrInvalidDraft)
		}
		stored, _, err := loadDraftMutationResult(ctx, tx, owner, previousID, command.CommandID)
		if err != nil {
			return none, err
		}
		if err := validateStoredDraftMutationResult(previous, stored); err != nil {
			return none, err
		}
	}
	if err := competios.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, target, previous); err != nil {
		return none, err
	}
	if err := validateStoredDraftMutationResult(target, storedTargetResult); err != nil {
		return none, err
	}
	scope, _ := competios.DraftScopeFromPrimarySwitchReceipt(target.GameID, receipt)
	recorded, _, err := findDraftScopedCommand(ctx, tx, owner, scope)
	if err != nil {
		return none, err
	}
	outcome := receipt.Outcome
	outcome.Replayed = true
	return outcome, r.recordLegacyReplay(ctx, tx, owner, scope, recorded, end)
}
