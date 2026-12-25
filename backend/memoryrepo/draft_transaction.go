package memoryrepo

import (
	"context"
	"sort"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// draftTransaction is the private copy of the repository state that one draft
// operation reads and changes, with the durable writes it has staged.
type draftTransaction struct {
	repositoryState
	writes []DraftFailurePoint
	// keep commits the staged writes although the operation answers an error.
	keep bool
}

// inDraftTransaction runs one operation over a copy of the state and commits
// what it staged. An error discards the copy, unless the operation ended with
// commitThen.
func inDraftTransaction[Result any](r *Repository, run func(*draftTransaction) (Result, error)) (Result, error) {
	var none Result
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return none, err
	}
	tx := &draftTransaction{repositoryState: state}
	result, err := run(tx)
	if err != nil && !tx.keep {
		return none, err
	}
	if len(tx.writes) > 0 {
		if commitErr := r.commitDraftState(tx.repositoryState, tx.writes); commitErr != nil {
			return none, commitErr
		}
	}
	if err != nil {
		return none, err
	}
	return result, nil
}

func (tx *draftTransaction) staged(points ...DraftFailurePoint) {
	tx.writes = append(tx.writes, points...)
}

// commitThen answers err after committing what is staged, such as the expiry
// that caused it.
func (tx *draftTransaction) commitThen(err error) error {
	tx.keep = true
	return err
}

// expire stages the expiry of a draft that is due.
func (tx *draftTransaction) expire(draft *competios.Draft, now time.Time) bool {
	if !draft.ExpireIfDue(now) {
		return false
	}
	tx.staged(DraftFailureBeforeDraftWrite)
	tx.clearPrimarySlot(draft)
	return true
}

func (tx *draftTransaction) clearPrimarySlot(draft *competios.Draft) {
	slot := draftSlot(draft.SourcePrincipal(), draft.GameID)
	if tx.primaryDrafts[slot] == draft.ID {
		delete(tx.primaryDrafts, slot)
		tx.staged(DraftFailureBeforePrimarySlotWrite)
	}
}

// primary returns the draft in the owner's primary slot, or nil when the slot
// is empty. A slot that does not hold an active draft of its owner is corrupt.
func (tx *draftTransaction) primary(owner competios.DraftOwner, gameID string) (*competios.Draft, error) {
	id, exists := tx.primaryDrafts[draftSlot(owner, gameID)]
	if !exists {
		return nil, nil
	}
	draft := tx.drafts[id]
	if !owns(owner, draft) || draft.GameID != gameID || draft.Validate() != nil || draft.State != competios.DraftStateActive {
		return nil, competios.ErrInvalidDraft
	}
	return draft, nil
}

// owned returns a readable draft of the owner; any other draft is not found.
func (tx *draftTransaction) owned(owner competios.DraftOwner, id competios.DraftID) (*competios.Draft, error) {
	draft := tx.drafts[id]
	if !owns(owner, draft) || draft.Validate() != nil {
		return nil, competios.ErrDraftNotFound
	}
	return draft, nil
}

// requireOpen refuses a draft whose lifetime is over, and stages its expiry if
// that is only now noticed.
func (tx *draftTransaction) requireOpen(draft *competios.Draft, now time.Time) error {
	switch {
	case draft.State == competios.DraftStateExpired:
		return competios.ErrDraftExpired
	case tx.expire(draft, now):
		return tx.commitThen(competios.ErrDraftExpired)
	case !now.Before(draft.ExpiresAt):
		return competios.ErrDraftClosed
	}
	return nil
}

// scopeReservation is the outcome of looking one command up in the namespace
// its owner's drafts of a game share, and what recording it would write.
type scopeReservation struct {
	key   draftReceiptKey
	scope competios.DraftScopedCommand
	// recorded: the shared ledger already holds the command.
	recorded bool
	// known: the ledger or an older receipt holds the command.
	known bool
	// namespace and legacy seal an unsealed namespace with the first record.
	namespace *competios.DraftScopedCommandNamespace
	legacy    map[draftReceiptKey]legacyScopedCommandSummary
}

// reserveScope looks up the scope of a command. It takes the error of building
// that scope, so that a scope has one place to fail.
func (tx *draftTransaction) reserveScope(owner competios.DraftOwner, scope competios.DraftScopedCommand, err error) (scopeReservation, error) {
	if err != nil {
		return scopeReservation{}, err
	}
	reservation := scopeReservation{scope: scope, key: draftReceiptKey{slot: draftSlot(owner, scope.GameID), commandID: scope.CommandID}}
	if reservation.known, err = checkScopedCommand(tx.repositoryState, owner, scope); err != nil {
		return scopeReservation{}, err
	}
	if _, reservation.recorded = tx.scopedCommands[reservation.key]; !reservation.recorded {
		reservation.namespace, reservation.legacy, err = prepareScopedCommandNamespace(tx.repositoryState, owner, scope)
	}
	return reservation, err
}

// recordScope adds the command to the shared ledger unless it is there.
func (tx *draftTransaction) recordScope(reservation scopeReservation) {
	if reservation.recorded {
		return
	}
	if reservation.namespace != nil {
		tx.scopedCommandNamespaces[reservation.key.slot] = *reservation.namespace
		for key, summary := range reservation.legacy {
			tx.legacyScopedCommands[key] = summary
		}
		tx.staged(DraftFailureBeforeScopedCommandNamespaceWrite)
	}
	tx.scopedCommands[reservation.key] = reservation.scope
	tx.staged(DraftFailureBeforeScopedCommandWrite)
}

// recordMutation persists the response-only snapshot separately from the
// released M1 aggregate receipt/outcome structs. It is written atomically with
// the draft mutation and is never backfilled by a replay path.
func (tx *draftTransaction) recordMutation(draft *competios.Draft, result competios.DraftMutationResult, err error) error {
	key := draftMutationResultKey{draftID: draft.ID, commandID: result.CommandID}
	if _, found := tx.mutationResults[key]; found {
		err = competios.ErrInvalidDraft // a result without the receipt that made it
	}
	if err != nil {
		return err
	}
	tx.mutationResults[key] = result
	tx.staged(DraftFailureBeforeMutationResultWrite)
	return nil
}

// validateRecordedMutation keeps public command retries fail-closed when their
// additive projection record exists. A missing record remains a valid pre-M2
// compatibility case and is reconstructed only by the pure reader.
func (tx *draftTransaction) validateRecordedMutation(draft *competios.Draft, commandID string) error {
	result, found := tx.mutationResults[draftMutationResultKey{draftID: draft.ID, commandID: commandID}]
	if found && competios.ValidateDraftMutationResult(draft, result) != nil {
		return competios.ErrInvalidDraft
	}
	return nil
}

// newDraft stages a draft that is created by the given command scope.
func (tx *draftTransaction) newDraft(owner competios.DraftOwner, id competios.DraftID, gameID, rulesetVersion string, now time.Time, scope competios.DraftScopedCommand, scopeErr error) (*competios.Draft, scopeReservation, error) {
	if tx.drafts[id] != nil {
		return nil, scopeReservation{}, competios.ErrInvalidDraft
	}
	draft, err := competios.NewDraftForOwner(id, owner, gameID, rulesetVersion, now.UTC())
	if err != nil {
		return nil, scopeReservation{}, err
	}
	reservation, err := tx.reserveScope(owner, scope, scopeErr)
	if err == nil && reservation.known {
		// A matching ledger entry without its receipt cannot establish a replay.
		// It is corrupt persisted state, not a licence to mint a second outcome.
		err = competios.ErrInvalidDraft
	}
	if err != nil {
		return nil, scopeReservation{}, err
	}
	tx.drafts[id] = draft
	tx.staged(DraftFailureBeforeDraftWrite)
	return draft, reservation, nil
}

// recordCreation stages the receipt of a creation command that resolved to the
// draft.
func (tx *draftTransaction) recordCreation(draft *competios.Draft, reservation scopeReservation, receipt competios.DraftCreationReceipt, err error) (competios.StartOrResumeDraftOutcome, error) {
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	tx.startReceipts[reservation.key] = receipt
	tx.staged(DraftFailureBeforeStartReceiptWrite)
	tx.recordScope(reservation)
	return competios.CloneStartOrResumeDraftOutcome(competios.DraftStartOutcomeFor(draft)), nil
}

// replayCreation answers a creation command from its receipt while the draft
// it created is alive.
func (tx *draftTransaction) replayCreation(owner competios.DraftOwner, receipt competios.DraftCreationReceipt, now time.Time, scope competios.DraftScopedCommand, scopeErr error) (competios.StartOrResumeDraftOutcome, error) {
	reservation, err := tx.reserveScope(owner, scope, scopeErr)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	target := tx.drafts[receipt.Receipt.Outcome.DraftID]
	if now.Before(target.CreatedAt) || now.Before(target.LastMutation) {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	if tx.expire(target, now) || target.State == competios.DraftStateExpired {
		return competios.StartOrResumeDraftOutcome{}, tx.commitThen(competios.ErrDraftExpired)
	}
	tx.recordScope(reservation)
	outcome := competios.CloneStartOrResumeDraftOutcome(receipt.Receipt.Outcome)
	outcome.Replayed = true
	return outcome, nil
}

// openForCommand loads a draft for one mutation and reserves its command. A
// command that the shared namespace knows must have left its receipt.
func (tx *draftTransaction) openForCommand(owner competios.DraftOwner, id competios.DraftID, now time.Time, newScope func(gameID string) (competios.DraftScopedCommand, error)) (*competios.Draft, scopeReservation, error) {
	draft, err := tx.owned(owner, id)
	if err == nil {
		err = tx.requireOpen(draft, now)
	}
	if err != nil {
		return nil, scopeReservation{}, err
	}
	scope, err := newScope(draft.GameID)
	reservation, err := tx.reserveScope(owner, scope, err)
	if err != nil {
		return nil, scopeReservation{}, err
	}
	if _, received := draft.CommandReceipts[scope.CommandID]; reservation.known && !received {
		return nil, scopeReservation{}, competios.ErrInvalidDraft
	}
	return draft, reservation, nil
}

// replaySubmission answers a submission from the draft and the competition it
// created, both of which must still agree.
func (tx *draftTransaction) replaySubmission(draft *competios.Draft, reservation scopeReservation, outcome competios.DraftMutationOutcome) (competios.DraftSubmissionOutcome, error) {
	if err := tx.validateRecordedMutation(draft, reservation.key.commandID); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	competitionID := outcome.CompetitionID
	if !outcome.Replayed || tx.competitionSourceDrafts[competitionID] != draft.ID ||
		competios.ValidateCompetitionMatchesSubmittedDraft(draft, tx.competitions[competitionID]) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
	}
	// The one-time migration of a legacy aggregate receipt changes only the
	// shared ledger.
	tx.recordScope(reservation)
	return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{Replayed: true, Draft: outcome, CompetitionID: competitionID}), nil
}

// recordSubmission stages the competition of a draft that was just submitted.
func (tx *draftTransaction) recordSubmission(draft *competios.Draft, reservation scopeReservation, submission competios.DraftSubmission, result competios.DraftMutationResult, resultErr error) (competios.DraftSubmissionOutcome, error) {
	competition, err := competios.NewCompetitionFromDraftSubmission(submission.CompetitionInput, reservation.key.commandID)
	if err != nil || competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
	}
	if _, exists := tx.competitions[competition.ID]; exists {
		return competios.DraftSubmissionOutcome{}, competios.ErrCompetitionAlreadyExists
	}
	if err := tx.recordMutation(draft, result, resultErr); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	tx.recordScope(reservation)
	tx.competitions[competition.ID] = competition
	tx.competitionSourceDrafts[competition.ID] = draft.ID
	return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}), nil
}

func (r *Repository) startOrResumeDraftForOwner(command competios.DraftOwnerStartOrResumeDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if now.IsZero() || competios.ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.StartOrResumeDraftOutcome, error) {
		owner, slot := command.Principal, draftSlot(command.Principal, command.GameID)
		if receipt, exists := tx.startReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}]; exists {
			if err := validateReceipt(owner, command.GameID, receipt, tx.drafts); err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
			// Resuming ignores the ruleset now offered: the draft pinned its own.
			command.RulesetVersion = tx.drafts[receipt.Receipt.Outcome.DraftID].RulesetVersion
			if receipt.Action != competios.DraftCreationActionStartOrResume || competios.ValidateDraftOwnerStartReceipt(command, receipt.Receipt) != nil {
				return competios.StartOrResumeDraftOutcome{}, competios.ErrCommandConflict
			}
			scope, err := competios.DraftOwnerStartOrResumeScope(command)
			return tx.replayCreation(owner, receipt, now, scope, err)
		}
		draft, err := tx.primary(owner, command.GameID)
		if err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		var reservation scopeReservation
		if draft != nil && (now.Before(draft.CreatedAt) || now.Before(draft.LastMutation)) {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
		}
		if draft != nil && !tx.expire(draft, now) {
			command.RulesetVersion = draft.RulesetVersion
			scope, err := competios.DraftOwnerStartOrResumeScope(command)
			reservation, err = tx.reserveScope(owner, scope, err)
			if err == nil && reservation.known {
				err = competios.ErrInvalidDraft // see newDraft
			}
			if err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
		} else {
			scope, err := competios.DraftOwnerStartOrResumeScope(command)
			draft, reservation, err = tx.newDraft(owner, command.DraftID, command.GameID, command.RulesetVersion, now, scope, err)
			if err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
			tx.primaryDrafts[slot] = draft.ID
			tx.staged(DraftFailureBeforePrimarySlotWrite)
		}
		receipt, err := competios.NewDraftOwnerCreationReceipt(command, draft, now)
		return tx.recordCreation(draft, reservation, receipt, err)
	})
}

func (r *Repository) createAdditionalDraftForOwner(command competios.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if now.IsZero() || competios.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.StartOrResumeDraftOutcome, error) {
		owner := command.Principal
		scope, scopeErr := competios.DraftOwnerCreateAdditionalScope(command)
		if receipt, exists := tx.startReceipts[draftReceiptKey{slot: draftSlot(owner, command.GameID), commandID: command.CommandID}]; exists {
			if err := validateReceipt(owner, command.GameID, receipt, tx.drafts); err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
			if receipt.Action != competios.DraftCreationActionAdditional {
				return competios.StartOrResumeDraftOutcome{}, competios.ErrCommandConflict
			}
			return tx.replayCreation(owner, receipt, now, scope, scopeErr)
		}
		draft, reservation, err := tx.newDraft(owner, command.DraftID, command.GameID, command.RulesetVersion, now, scope, scopeErr)
		if err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		receipt, err := competios.NewDraftOwnerAdditionalCreationReceipt(command, draft, now)
		return tx.recordCreation(draft, reservation, receipt, err)
	})
}

func (r *Repository) getPrimaryDraftForOwner(owner competios.DraftOwner, gameID string, now time.Time) (*competios.Draft, error) {
	if validatePrincipalAndNow(owner, now) != nil || gameID != "chess-raiders" {
		return nil, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (*competios.Draft, error) {
		draft, err := tx.primary(owner, gameID)
		if err != nil {
			return nil, err
		}
		if draft == nil || tx.expire(draft, now) {
			return nil, tx.commitThen(competios.ErrDraftNotFound)
		}
		return competios.CloneDraft(draft)
	})
}

func (r *Repository) getDraftForOwner(owner competios.DraftOwner, draftID competios.DraftID, now time.Time) (*competios.Draft, error) {
	if err := validateRead(owner, draftID, now); err != nil {
		return nil, err
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (*competios.Draft, error) {
		draft, err := tx.owned(owner, draftID)
		if err != nil {
			return nil, err
		}
		tx.expire(draft, now)
		return competios.CloneDraft(draft)
	})
}

func (r *Repository) listDraftsForOwner(owner competios.DraftOwner, now time.Time) ([]*competios.Draft, error) {
	if err := validatePrincipalAndNow(owner, now); err != nil {
		return nil, err
	}
	return inDraftTransaction(r, func(tx *draftTransaction) ([]*competios.Draft, error) {
		result := make([]*competios.Draft, 0)
		for _, draft := range tx.drafts {
			if draft.Validate() != nil {
				return nil, competios.ErrInvalidDraft
			}
			if !owns(owner, draft) {
				continue
			}
			tx.expire(draft, now)
			clone, _ := competios.CloneDraft(draft) // the transaction has just cloned every draft
			result = append(result, clone)
		}
		sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
		return result, nil
	})
}

func (r *Repository) mutateDraft(
	owner competios.DraftOwner,
	draftID competios.DraftID,
	now time.Time,
	newScope func(string) (competios.DraftScopedCommand, error),
	mutate func(*competios.Draft) (competios.DraftMutationOutcome, error),
) (competios.DraftMutationOutcome, error) {
	if validateRead(owner, draftID, now) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.DraftMutationOutcome, error) {
		draft, reservation, err := tx.openForCommand(owner, draftID, now, newScope)
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		outcome, err := mutate(draft)
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if outcome.Replayed {
			err = tx.validateRecordedMutation(draft, reservation.key.commandID)
		} else {
			result, resultErr := competios.NewDraftMutationResult(draft, reservation.key.commandID)
			err = tx.recordMutation(draft, result, resultErr)
		}
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		// A replay of a legacy aggregate receipt changes only the shared ledger.
		tx.recordScope(reservation)
		if !outcome.Replayed {
			tx.staged(DraftFailureBeforeDraftWrite)
			if draft.State != competios.DraftStateActive {
				tx.clearPrimarySlot(draft)
			}
		}
		return competios.CloneDraftMutationOutcome(outcome), nil
	})
}

func (r *Repository) SubmitDraft(_ context.Context, command competios.DraftSubmitCommand, now time.Time) (competios.DraftSubmissionOutcome, error) {
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	if validateRead(owner, command.Target, now) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.DraftSubmissionOutcome, error) {
		draft, reservation, err := tx.openForCommand(owner, command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
			return competios.DraftSubmitScope(command, gameID)
		})
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
		submission, err := draft.Submit(command, now)
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
		if reservation.recorded || submission.Outcome.Replayed {
			return tx.replaySubmission(draft, reservation, submission.Outcome)
		}
		result, err := competios.NewDraftMutationResult(draft, command.CommandID)
		outcome, err := tx.recordSubmission(draft, reservation, submission, result, err)
		tx.staged(DraftFailureBeforeDraftWrite, DraftFailureBeforeCompetitionWrite)
		tx.clearPrimarySlot(draft)
		return outcome, err
	})
}

func (r *Repository) ClaimAndSubmitDraft(_ context.Context, command competios.DraftClaimAndSubmitCommand, now time.Time) (competios.DraftSubmissionOutcome, error) {
	if now.IsZero() || competios.ValidateDraftClaimAndSubmitCommand(command) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraftCommand
	}
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.DraftSubmissionOutcome, error) {
		draft := tx.drafts[command.DraftID]
		if draft == nil || draft.Validate() != nil || !command.Source.Equal(draft.SourcePrincipal()) {
			return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
		}
		if claimed := draft.OwnershipClaim != nil; !claimed {
			if err := tx.requireOpen(draft, now); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
		} else if !owns(command.Target, draft) {
			return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
		}
		scope, err := competios.DraftClaimAndSubmitScope(command, draft)
		reservation, err := tx.reserveScope(command.Target, scope, err)
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
		// The target slot is read and deliberately preserved. A corrupt target
		// slot fails closed before the ownership binding is staged.
		if _, err := tx.primary(command.Target, draft.GameID); err != nil && !reservation.known {
			return competios.DraftSubmissionOutcome{}, err
		}
		sourceSlot := draftSlot(command.Source, draft.GameID)
		if !reservation.known && tx.primaryDrafts[sourceSlot] != draft.ID {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraft
		}
		submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
		if reservation.known {
			return tx.replaySubmission(draft, reservation, submission.Outcome)
		}
		tx.staged(DraftFailureBeforeClaimTargetPrimaryPreserve)
		result, err := competios.NewDraftClaimMutationResult(draft, command.CommandID)
		outcome, err := tx.recordSubmission(draft, reservation, submission, result, err)
		delete(tx.primaryDrafts, sourceSlot)
		tx.staged(DraftFailureBeforeClaimOwnershipBinding, DraftFailureBeforeDraftWrite, DraftFailureBeforeCompetitionWrite,
			DraftFailureBeforeClaimSourceSlotRemoval, DraftFailureBeforeClaimSourceOwnerRemoval, DraftFailureBeforeClaimTargetOwnerAddition)
		return outcome, err
	})
}

func (r *Repository) MakePrimaryDraft(_ context.Context, command competios.MakePrimaryDraftCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	if now.IsZero() || competios.ValidateMakePrimaryDraftCommand(command) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	return inDraftTransaction(r, func(tx *draftTransaction) (competios.DraftMutationOutcome, error) {
		target := tx.drafts[command.Target]
		if !owns(owner, target) {
			return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
		}
		slot := draftSlot(owner, target.GameID)
		if receipt, exists := tx.primarySwitchReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}]; exists {
			return tx.replayPrimarySwitch(command, owner, target, receipt, now)
		}
		if tx.expire(target, now) || target.State == competios.DraftStateExpired {
			return competios.DraftMutationOutcome{}, tx.commitThen(competios.ErrDraftExpired)
		}
		if target.State != competios.DraftStateActive {
			return competios.DraftMutationOutcome{}, competios.ErrDraftClosed
		}
		previous, err := tx.primary(owner, target.GameID)
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if previous == target {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
		}
		previousID := competios.DraftID("")
		if previous != nil {
			// Expiry is committed with the target promotion. Do not advertise an
			// action that must first fail merely because its old slot expired.
			if tx.expire(previous, now) {
				previous = nil
			} else {
				previousID = previous.ID
			}
		}
		scope, err := competios.DraftMakePrimaryScope(command, target.GameID, previousID)
		reservation, err := tx.reserveScope(owner, scope, err)
		if err == nil && reservation.known {
			// A primary-switch outcome is scoped by its separate receipt. A lone
			// ledger entry must not be allowed to recreate that receipt.
			err = competios.ErrInvalidDraft
		}
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		outcome, err := tx.recordPrimarySwitch(target, owner, command.CommandID, command.ExpectedAggregateVersion, "draft.make-primary", previousID, now)
		if err == nil && previous != nil {
			_, err = tx.recordPrimarySwitch(previous, owner, command.CommandID, previous.AggregateVersion, "draft.relinquish-primary", target.ID, now)
		}
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		receipt, err := competios.NewDraftPrimarySwitchReceipt(command, previousID, outcome, now)
		tx.primarySwitchReceipts[reservation.key] = receipt
		tx.primaryDrafts[slot] = target.ID
		tx.staged(DraftFailureBeforePrimarySlotWrite, DraftFailureBeforePrimarySwitchReceiptWrite)
		tx.recordScope(reservation)
		return competios.CloneDraftMutationOutcome(outcome), err
	})
}

func (tx *draftTransaction) recordPrimarySwitch(draft *competios.Draft, owner competios.DraftOwner, commandID string, expectedVersion int64, action string, other competios.DraftID, now time.Time) (competios.DraftMutationOutcome, error) {
	outcome, err := draft.RecordPrimarySwitchForOwner(commandID, owner, expectedVersion, action, other, now)
	if err != nil {
		return outcome, err
	}
	result, err := competios.NewDraftMutationResult(draft, commandID)
	tx.staged(DraftFailureBeforeDraftWrite)
	return outcome, tx.recordMutation(draft, result, err)
}

// replayPrimarySwitch answers a primary switch from its receipt. The current
// primary slot is required authority while a historical command is replayed: a
// receipt cannot re-create or bypass a slot that a later lifecycle transition
// legitimately removed.
func (tx *draftTransaction) replayPrimarySwitch(command competios.MakePrimaryDraftCommand, owner competios.DraftOwner, target *competios.Draft, receipt competios.DraftPrimarySwitchReceipt, now time.Time) (competios.DraftMutationOutcome, error) {
	if target.State == competios.DraftStateExpired {
		return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
	}
	current, err := tx.primary(owner, target.GameID)
	if err == nil && current == nil {
		err = competios.ErrInvalidDraft
	}
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if tx.expire(current, now) || tx.expire(target, now) {
		return competios.DraftMutationOutcome{}, tx.commitThen(competios.ErrDraftExpired)
	}
	if competios.ValidateDraftPrimarySwitchReceipt(command, receipt) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrCommandConflict
	}
	previous, err := tx.switchedFrom(receipt)
	if err == nil {
		err = competios.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, target, previous)
	}
	if err == nil {
		err = tx.validateRecordedMutation(target, command.CommandID)
	}
	if err == nil && previous != nil {
		err = tx.validateRecordedMutation(previous, command.CommandID)
	}
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	scope, err := competios.DraftScopeFromPrimarySwitchReceipt(target.GameID, receipt)
	reservation, err := tx.reserveScope(owner, scope, err)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	tx.recordScope(reservation)
	outcome := competios.CloneDraftMutationOutcome(receipt.Outcome)
	outcome.Replayed = true
	return outcome, nil
}
