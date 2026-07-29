package memoryrepo

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
)

// DraftFailurePoint names a crash boundary used by repository conformance.
// Production callers leave the hook nil. A failed hook before commit leaves no
// staged state behind; a failed response-after-commit simulates an uncertain
// client response after the durable commit succeeded.
type DraftFailurePoint string

const (
	DraftFailureBeforeDraftWrite                  DraftFailurePoint = "before-write:draft"
	DraftFailureBeforePrimarySlotWrite            DraftFailurePoint = "before-write:primary-slot"
	DraftFailureBeforeStartReceiptWrite           DraftFailurePoint = "before-write:start-receipt"
	DraftFailureBeforeMutationResultWrite         DraftFailurePoint = "before-write:mutation-result"
	DraftFailureBeforePrimarySwitchReceiptWrite   DraftFailurePoint = "before-write:primary-switch-receipt"
	DraftFailureBeforeScopedCommandNamespaceWrite DraftFailurePoint = "before-write:scoped-command-namespace"
	DraftFailureBeforeScopedCommandWrite          DraftFailurePoint = "before-write:scoped-command"
	DraftFailureBeforeCompetitionWrite            DraftFailurePoint = "before-write:competition"
	DraftFailureBeforeClaimSourceSlotRemoval      DraftFailurePoint = "before-write:claim-source-slot:remove"
	DraftFailureBeforeClaimOwnershipBinding       DraftFailurePoint = "before-write:claim-ownership:bind"
	DraftFailureBeforeClaimTargetPrimaryPreserve  DraftFailurePoint = "before-write:claim-target-primary:preserve"
	DraftFailureBeforeClaimSourceOwnerRemoval     DraftFailurePoint = "before-write:claim-source-owner:remove"
	DraftFailureBeforeClaimTargetOwnerAddition    DraftFailurePoint = "before-write:claim-target-owner:add"
	DraftFailureBeforeCommit                      DraftFailurePoint = "before-commit"
	DraftFailureResponseAfterCommit               DraftFailurePoint = "response-after-commit"
)

type DraftFailureHook func(DraftFailurePoint) error

type draftSlotKey struct {
	ownerKind  matchups.DraftOwnerKind
	subject    string
	spaceID    matchups.SpaceID
	contextRef string
	gameID     string
}

type draftReceiptKey struct {
	slot      draftSlotKey
	commandID string
}

type draftMutationResultKey struct {
	draftID   matchups.DraftID
	commandID string
}

type legacyScopedCommandSummary struct {
	scope       matchups.DraftScopedCommand
	conflicting bool
}

type repositoryState struct {
	competitions            map[matchups.CompetitionID]*matchups.Competition
	drafts                  map[matchups.DraftID]*matchups.Draft
	competitionSourceDrafts map[matchups.CompetitionID]matchups.DraftID
	primaryDrafts           map[draftSlotKey]matchups.DraftID
	startReceipts           map[draftReceiptKey]matchups.DraftCreationReceipt
	mutationResults         map[draftMutationResultKey]matchups.DraftMutationResult
	primarySwitchReceipts   map[draftReceiptKey]matchups.DraftPrimarySwitchReceipt
	scopedCommandNamespaces map[draftSlotKey]matchups.DraftScopedCommandNamespace
	legacyScopedCommands    map[draftReceiptKey]legacyScopedCommandSummary
	scopedCommands          map[draftReceiptKey]matchups.DraftScopedCommand
}

type Repository struct {
	mu    sync.RWMutex
	state repositoryState
	hook  DraftFailureHook
}

func New() *Repository { return NewWithDraftFailureHook(nil) }

func NewWithDraftFailureHook(hook DraftFailureHook) *Repository {
	return &Repository{
		state: repositoryState{
			competitions:            make(map[matchups.CompetitionID]*matchups.Competition),
			drafts:                  make(map[matchups.DraftID]*matchups.Draft),
			competitionSourceDrafts: make(map[matchups.CompetitionID]matchups.DraftID),
			primaryDrafts:           make(map[draftSlotKey]matchups.DraftID),
			startReceipts:           make(map[draftReceiptKey]matchups.DraftCreationReceipt),
			mutationResults:         make(map[draftMutationResultKey]matchups.DraftMutationResult),
			primarySwitchReceipts:   make(map[draftReceiptKey]matchups.DraftPrimarySwitchReceipt),
			scopedCommandNamespaces: make(map[draftSlotKey]matchups.DraftScopedCommandNamespace),
			legacyScopedCommands:    make(map[draftReceiptKey]legacyScopedCommandSummary),
			scopedCommands:          make(map[draftReceiptKey]matchups.DraftScopedCommand),
		},
		hook: hook,
	}
}

func (r *Repository) Create(_ context.Context, competition *matchups.Competition) error {
	if err := competition.Validate(); err != nil {
		return err
	}
	if matchups.IsDraftCompetitionID(competition.ID) {
		return matchups.ErrInvalidCompetition
	}
	clone, err := matchups.CloneCompetition(competition)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.state.competitions[competition.ID]; exists {
		return matchups.ErrCompetitionAlreadyExists
	}
	r.state.competitions[competition.ID] = clone
	return nil
}

func (r *Repository) Get(
	_ context.Context,
	competitionID matchups.CompetitionID,
) (*matchups.Competition, error) {
	if err := matchups.ValidateCompetitionID(competitionID); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	competition, exists := r.state.competitions[competitionID]
	if !exists {
		return nil, matchups.ErrCompetitionNotFound
	}
	if err := validateCompetitionSource(r.state, competitionID, competition); err != nil {
		return nil, err
	}
	return matchups.CloneCompetition(competition)
}

func (r *Repository) Update(
	_ context.Context,
	competitionID matchups.CompetitionID,
	update func(competition *matchups.Competition) error,
) (*matchups.Competition, error) {
	if update == nil {
		return nil, matchups.ErrInvalidCommand
	}
	if err := matchups.ValidateCompetitionID(competitionID); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.state.competitions[competitionID]
	if !exists {
		return nil, matchups.ErrCompetitionNotFound
	}
	if err := validateCompetitionSource(r.state, competitionID, stored); err != nil {
		return nil, err
	}
	candidate, err := matchups.CloneCompetition(stored)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	if candidate.ID != competitionID {
		return nil, matchups.ErrInvalidCompetition
	}
	if err := candidate.Validate(); err != nil {
		return nil, err
	}
	if err := validateCompetitionSource(r.state, competitionID, candidate); err != nil {
		return nil, err
	}
	if reflect.DeepEqual(candidate, stored) {
		return matchups.CloneCompetition(candidate)
	}
	committed, err := matchups.CloneCompetition(candidate)
	if err != nil {
		return nil, err
	}
	r.state.competitions[competitionID] = committed
	return matchups.CloneCompetition(committed)
}

func (r *Repository) StartOrResumeDraft(
	ctx context.Context,
	command matchups.StartOrResumeDraftCommand,
	now time.Time,
) (matchups.StartOrResumeDraftOutcome, error) {
	return r.startOrResumeDraftForOwner(ctx, matchups.DraftOwnerStartOrResumeDraftCommand{
		CommandID:      command.CommandID,
		Principal:      matchups.AuthenticatedDraftOwner(command.Principal),
		GameID:         command.GameID,
		RulesetVersion: command.RulesetVersion,
		DraftID:        command.DraftID,
	}, now)
}

func (r *Repository) StartOrResumeProvisionalDraft(
	ctx context.Context,
	command matchups.ProvisionalStartOrResumeDraftCommand,
	now time.Time,
) (matchups.StartOrResumeDraftOutcome, error) {
	if matchups.ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
	}
	return r.startOrResumeDraftForOwner(ctx, command, now)
}

func (r *Repository) startOrResumeDraftForOwner(
	_ context.Context,
	command matchups.DraftOwnerStartOrResumeDraftCommand,
	now time.Time,
) (matchups.StartOrResumeDraftOutcome, error) {
	if err := validateStart(command, now); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	slot := draftSlot(command.Principal, command.GameID)
	receiptKey := draftReceiptKey{slot: slot, commandID: command.CommandID}
	if receipt, exists := state.startReceipts[receiptKey]; exists {
		if err := validateReceipt(matchups.DraftOwnerStartOrResumeDraftCommand{
			CommandID: command.CommandID,
			Principal: command.Principal,
			GameID:    command.GameID,
		}, receipt, state.drafts); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		target := state.drafts[receipt.Receipt.Outcome.DraftID]
		if target == nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
		}
		canonicalCommand := command
		canonicalCommand.RulesetVersion = target.RulesetVersion
		if receipt.Action != matchups.DraftCreationActionStartOrResume || matchups.ValidateDraftOwnerStartReceipt(canonicalCommand, receipt.Receipt) != nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrCommandConflict
		}
		scope, scopeErr := matchups.DraftOwnerStartOrResumeScope(canonicalCommand)
		if scopeErr != nil {
			return matchups.StartOrResumeDraftOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, command.Principal, scope); scopeErr != nil {
			return matchups.StartOrResumeDraftOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *matchups.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
			if scopeErr != nil {
				return matchups.StartOrResumeDraftOutcome{}, scopeErr
			}
		}
		if target == nil || now.Before(target.CreatedAt) || now.Before(target.LastMutation) {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
		}
		if target.State == matchups.DraftStateExpired {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrDraftExpired
		}
		if target.State == matchups.DraftStateActive {
			writes := make([]DraftFailurePoint, 0, 2)
			if expireDraft(state, target, now, &writes) {
				if err := r.commitDraftState(state, writes); err != nil {
					return matchups.StartOrResumeDraftOutcome{}, err
				}
				return matchups.StartOrResumeDraftOutcome{}, matchups.ErrDraftExpired
			}
		}
		writes := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, command.Principal, scope, namespace, &writes); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.StartOrResumeDraftOutcome{}, err
			}
		}
		outcome := receipt.Receipt.Outcome
		outcome.Replayed = true
		return matchups.CloneStartOrResumeDraftOutcome(outcome), nil
	}

	writes := make([]DraftFailurePoint, 0, 3)
	if existingID, exists := state.primaryDrafts[slot]; exists {
		draft, found := state.drafts[existingID]
		if !found || draft.Validate() != nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
		}
		if !owns(command.Principal, draft) || draft.GameID != command.GameID {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
		}
		if now.Before(draft.CreatedAt) || now.Before(draft.LastMutation) {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
		}
		if expireDraft(state, draft, now, &writes) || draft.State != matchups.DraftStateActive {
			delete(state.primaryDrafts, slot)
			appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
		} else {
			canonicalCommand := command
			canonicalCommand.RulesetVersion = draft.RulesetVersion
			scope, scopeErr := matchups.DraftOwnerStartOrResumeScope(canonicalCommand)
			if scopeErr != nil {
				return matchups.StartOrResumeDraftOutcome{}, scopeErr
			}
			if scopeKnown, scopeErr := checkScopedCommand(state, command.Principal, scope); scopeErr != nil {
				return matchups.StartOrResumeDraftOutcome{}, scopeErr
			} else if scopeKnown {
				// A matching scoped ledger entry without its start receipt cannot
				// establish a replay. It is corrupt persisted state, not a licence
				// to mint a second outcome for the command ID.
				return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
			}
			_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
			var namespace *matchups.DraftScopedCommandNamespace
			if !scopedLedgerExists {
				namespace, scopeErr = prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
				if scopeErr != nil {
					return matchups.StartOrResumeDraftOutcome{}, scopeErr
				}
			}
			return r.recordStartReceipt(state, canonicalCommand, slot, draft, scope, namespace, now, writes)
		}
	}
	if existing, exists := state.drafts[command.DraftID]; exists && existing != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
	}
	draft, err := matchups.NewDraftForOwner(
		command.DraftID,
		command.Principal,
		command.GameID,
		command.RulesetVersion,
		now.UTC(),
	)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	scope, err := matchups.DraftOwnerStartOrResumeScope(command)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, command.Principal, scope); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	} else if scopeKnown {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	state.drafts[draft.ID] = draft
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	state.primaryDrafts[slot] = draft.ID
	appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
	return r.recordStartReceipt(state, command, slot, draft, scope, namespace, now, writes)
}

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

func (r *Repository) createAdditionalDraftForOwner(_ context.Context, command matchups.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	if now.IsZero() || matchups.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
	}
	owner := command.Principal
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	slot := draftSlot(owner, command.GameID)
	key := draftReceiptKey{slot: slot, commandID: command.CommandID}
	if receipt, exists := state.startReceipts[key]; exists {
		if err := validateReceipt(matchups.DraftOwnerStartOrResumeDraftCommand{CommandID: command.CommandID, Principal: owner, GameID: command.GameID}, receipt, state.drafts); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		if receipt.Action != matchups.DraftCreationActionAdditional ||
			matchups.ValidateStoredDraftCreationReceiptForOwner(owner, command.GameID, receipt) != nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrCommandConflict
		}
		draft := state.drafts[receipt.Receipt.Outcome.DraftID]
		scope, scopeErr := matchups.DraftOwnerCreateAdditionalScope(command)
		if scopeErr != nil {
			return matchups.StartOrResumeDraftOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, owner, scope); scopeErr != nil {
			return matchups.StartOrResumeDraftOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *matchups.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, owner, scope.GameID)
			if scopeErr != nil {
				return matchups.StartOrResumeDraftOutcome{}, scopeErr
			}
		}
		if now.Before(draft.CreatedAt) || now.Before(draft.LastMutation) {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
		}
		expiryWrites := make([]DraftFailurePoint, 0, 2)
		if expireDraft(state, draft, now, &expiryWrites) || draft.State == matchups.DraftStateExpired {
			if len(expiryWrites) > 0 {
				if err := r.commitDraftState(state, expiryWrites); err != nil {
					return matchups.StartOrResumeDraftOutcome{}, err
				}
			}
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrDraftExpired
		}
		writes := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.StartOrResumeDraftOutcome{}, err
			}
		}
		outcome := receipt.Receipt.Outcome
		outcome.Replayed = true
		return matchups.CloneStartOrResumeDraftOutcome(outcome), nil
	}
	if _, exists := state.drafts[command.DraftID]; exists {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
	}
	draft, err := matchups.NewDraftForOwner(
		command.DraftID,
		owner,
		command.GameID,
		command.RulesetVersion,
		now.UTC(),
	)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	scope, err := matchups.DraftOwnerCreateAdditionalScope(command)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, owner, scope); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	} else if scopeKnown {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, owner, scope.GameID)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	writes := []DraftFailurePoint{DraftFailureBeforeDraftWrite}
	state.drafts[draft.ID] = draft
	receipt, err := matchups.NewDraftOwnerAdditionalCreationReceipt(
		command,
		draft,
		now,
	)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	state.startReceipts[key] = receipt
	appendWrite(&writes, DraftFailureBeforeStartReceiptWrite)
	if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	return matchups.CloneStartOrResumeDraftOutcome(startOutcome(draft)), nil
}

func (r *Repository) GetPrimaryDraft(_ context.Context, principal matchups.DraftPrincipal, gameID string, now time.Time) (*matchups.Draft, error) {
	return r.getPrimaryDraftForOwner(matchups.AuthenticatedDraftOwner(principal), gameID, now)
}

func (r *Repository) GetProvisionalPrimaryDraft(_ context.Context, principal matchups.DraftOwner, gameID string, now time.Time) (*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.getPrimaryDraftForOwner(principal, gameID, now)
}

func (r *Repository) getPrimaryDraftForOwner(owner matchups.DraftOwner, gameID string, now time.Time) (*matchups.Draft, error) {
	if validatePrincipalAndNow(owner, now) != nil || gameID != "chess-raiders" {
		return nil, matchups.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return nil, err
	}
	id, exists := state.primaryDrafts[draftSlot(owner, gameID)]
	if !exists {
		return nil, matchups.ErrDraftNotFound
	}
	draft, found := state.drafts[id]
	if !found || !owns(owner, draft) || draft.GameID != gameID ||
		draft.Validate() != nil || draft.State != matchups.DraftStateActive {
		return nil, matchups.ErrInvalidDraft
	}
	writes := make([]DraftFailurePoint, 0, 2)
	if expireDraft(state, draft, now, &writes) {
		if err := r.commitDraftState(state, writes); err != nil {
			return nil, err
		}
		return nil, matchups.ErrDraftNotFound
	}
	return matchups.CloneDraft(draft)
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

func (r *Repository) getDraftRulesetPinForOwner(_ context.Context, principal matchups.DraftOwner, id matchups.DraftID) (string, error) {
	if matchups.ValidateDraftOwner(principal) != nil || matchups.ValidateDraftID(id) != nil {
		return "", matchups.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	draft, exists := r.state.drafts[id]
	if !exists || !owns(principal, draft) {
		return "", matchups.ErrDraftNotFound
	}
	if draft.Validate() != nil {
		return "", matchups.ErrInvalidDraft
	}
	return draft.RulesetVersion, nil
}

// GetDraftCreationReceipt is deliberately read-only: it resolves an exact
// creation command without expiry projection, writes, or failure hooks.
func (r *Repository) GetDraftCreationReceipt(ctx context.Context, principal matchups.DraftPrincipal, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	return r.getDraftCreationReceiptForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), gameID, action, commandID)
}

func (r *Repository) GetProvisionalDraftCreationReceipt(ctx context.Context, principal matchups.DraftOwner, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	if !principal.IsProvisional() {
		return matchups.DraftCreationReceipt{}, matchups.ErrDraftNotFound
	}
	return r.getDraftCreationReceiptForOwner(ctx, principal, gameID, action, commandID)
}

func (r *Repository) getDraftCreationReceiptForOwner(_ context.Context, principal matchups.DraftOwner, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	if matchups.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" ||
		(commandID == "" || action != matchups.DraftCreationActionStartOrResume && action != matchups.DraftCreationActionAdditional) {
		return matchups.DraftCreationReceipt{}, matchups.ErrInvalidDraftCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	receipt, exists := r.state.startReceipts[draftReceiptKey{slot: draftSlot(principal, gameID), commandID: commandID}]
	if !exists || receipt.Action != action {
		return matchups.DraftCreationReceipt{}, matchups.ErrDraftNotFound
	}
	draft := r.state.drafts[receipt.Receipt.Outcome.DraftID]
	if draft == nil || !owns(principal, draft) ||
		matchups.ValidateDraftCreationReceiptAgainstDraftForOwner(principal, gameID, receipt, draft) != nil {
		return matchups.DraftCreationReceipt{}, matchups.ErrInvalidDraft
	}
	snapshot, err := matchups.DraftCreationSnapshotForOwner(principal, gameID, receipt, draft)
	if err != nil {
		return matchups.DraftCreationReceipt{}, err
	}
	result := matchups.CloneDraftCreationReceipt(receipt)
	result.Snapshot = snapshot
	return result, nil
}

// GetDraftMutationResult is the matching read-only historical result lookup.
// Legacy receipts without a separate result record are reconstructed from the
// immutable aggregate history but are never backfilled by this read.
func (r *Repository) GetDraftMutationResult(ctx context.Context, principal matchups.DraftPrincipal, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	return r.getDraftMutationResultForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), draftID, commandID)
}

func (r *Repository) GetProvisionalDraftMutationResult(ctx context.Context, principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	if !principal.IsProvisional() {
		return matchups.DraftMutationResult{}, matchups.ErrDraftNotFound
	}
	return r.getDraftMutationResultForOwner(ctx, principal, draftID, commandID)
}

func (r *Repository) getDraftMutationResultForOwner(_ context.Context, principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	if matchups.ValidateDraftOwner(principal) != nil || matchups.ValidateDraftID(draftID) != nil || commandID == "" {
		return matchups.DraftMutationResult{}, matchups.ErrInvalidDraftCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	draft := r.state.drafts[draftID]
	if draft == nil || !owns(principal, draft) {
		return matchups.DraftMutationResult{}, matchups.ErrDraftNotFound
	}
	key := draftMutationResultKey{draftID: draftID, commandID: commandID}
	if result, exists := r.state.mutationResults[key]; exists {
		if matchups.ValidateDraftMutationResult(draft, result) != nil {
			return matchups.DraftMutationResult{}, matchups.ErrInvalidDraft
		}
		return matchups.CloneDraftMutationResult(result), nil
	}
	result, err := matchups.NewDraftMutationResult(draft, commandID)
	if err != nil {
		return matchups.DraftMutationResult{}, err
	}
	return result, nil
}

func (r *Repository) MakePrimaryDraft(_ context.Context, command matchups.MakePrimaryDraftCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	if now.IsZero() || matchups.ValidateMakePrimaryDraftCommand(command) != nil {
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraftCommand
	}
	owner := matchups.AuthenticatedDraftOwner(command.Principal)
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	target := state.drafts[command.Target]
	if !owns(owner, target) {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	slot := draftSlot(owner, target.GameID)
	writes := make([]DraftFailurePoint, 0, 5)
	if receipt, exists := state.primarySwitchReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}]; exists {
		if target.State == matchups.DraftStateExpired {
			return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
		}
		current, err := currentPrimaryDraft(state, owner, target.GameID)
		if err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		if expireDraft(state, current, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
			return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
		}
		if expireDraft(state, target, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
			return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
		}
		if err := matchups.ValidateDraftPrimarySwitchReceipt(command, receipt); err != nil {
			return matchups.DraftMutationOutcome{}, matchups.ErrCommandConflict
		}
		previousID, err := matchups.DraftPrimarySwitchPreviousDraftID(receipt)
		if err != nil {
			return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
		}
		var previous *matchups.Draft
		if previousID != "" {
			previous = state.drafts[previousID]
		}
		if err := matchups.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, target, previous); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		if err := validateStoredMutationResult(state, target, command.CommandID); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		if previous != nil {
			if err := validateStoredMutationResult(state, previous, command.CommandID); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
		}
		scope, scopeErr := matchups.DraftScopeFromPrimarySwitchReceipt(target.GameID, receipt)
		if scopeErr != nil {
			return matchups.DraftMutationOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, owner, scope); scopeErr != nil {
			return matchups.DraftMutationOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *matchups.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, owner, scope.GameID)
			if scopeErr != nil {
				return matchups.DraftMutationOutcome{}, scopeErr
			}
		}
		replayWrites := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, owner, scope, namespace, &replayWrites); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		if len(replayWrites) > 0 {
			if err := r.commitDraftState(state, replayWrites); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
		}
		outcome := receipt.Outcome
		outcome.Replayed = true
		return matchups.CloneDraftMutationOutcome(outcome), nil
	}
	if expireDraft(state, target, now, &writes) {
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
		}
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
	}
	if target.State == matchups.DraftStateExpired {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
	}
	if target.State != matchups.DraftStateActive {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftClosed
	}
	currentID, hasCurrent := state.primaryDrafts[slot]
	if hasCurrent && currentID == target.ID {
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraftCommand
	}
	var previous *matchups.Draft
	if hasCurrent {
		previous = state.drafts[currentID]
		if previous == nil {
			return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
		} else if !owns(owner, previous) || previous.GameID != target.GameID {
			return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
		} else if expireDraft(state, previous, now, &writes) || previous.State == matchups.DraftStateExpired {
			// Expiry is committed with the target promotion. Do not advertise an
			// action that must first fail merely because its old slot expired.
			previous = nil
			hasCurrent = false
		} else if previous.State != matchups.DraftStateActive {
			return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
		}
	}
	previousID := matchups.DraftID("")
	if hasCurrent {
		previousID = previous.ID
	}
	scope, err := matchups.DraftMakePrimaryScope(command, target.GameID, previousID)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, owner, scope); err != nil {
		return matchups.DraftMutationOutcome{}, err
	} else if scopeKnown {
		// A primary-switch outcome is scoped by its separate receipt. A lone
		// ledger entry must not be allowed to recreate that receipt.
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, owner, scope.GameID)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	result, err := target.RecordPrimarySwitchForOwner(command.CommandID, owner, command.ExpectedAggregateVersion, "draft.make-primary", previousID, now)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if hasCurrent {
		if _, err := previous.RecordPrimarySwitchForOwner(command.CommandID, owner, previous.AggregateVersion, "draft.relinquish-primary", target.ID, now); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
	}
	receipt, err := matchups.NewDraftPrimarySwitchReceipt(command, previousID, result, now)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if err := recordMutationResult(&state, target, command.CommandID, &writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if hasCurrent {
		if err := recordMutationResult(&state, previous, command.CommandID, &writes); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
	}
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	if hasCurrent {
		appendWrite(&writes, DraftFailureBeforeDraftWrite)
	}
	state.primaryDrafts[slot] = target.ID
	appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
	state.primarySwitchReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}] = receipt
	appendWrite(&writes, DraftFailureBeforePrimarySwitchReceiptWrite)
	if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	return matchups.CloneDraftMutationOutcome(result), nil
}

func owns(principal matchups.DraftOwner, draft *matchups.Draft) bool {
	return draft != nil && principal.Equal(draft.EffectivePrincipal())
}

// currentPrimaryDraft treats the current primary slot as required authority
// while a historical command is replayed. Absence is corruption too: a switch
// receipt cannot re-create or bypass a slot that a later lifecycle transition
// legitimately removed.
func currentPrimaryDraft(state repositoryState, principal matchups.DraftOwner, gameID string) (*matchups.Draft, error) {
	id, exists := state.primaryDrafts[draftSlot(principal, gameID)]
	if !exists {
		return nil, matchups.ErrInvalidDraft
	}
	draft, found := state.drafts[id]
	if !found || !owns(principal, draft) || draft.GameID != gameID ||
		draft.Validate() != nil || draft.State != matchups.DraftStateActive {
		return nil, matchups.ErrInvalidDraft
	}
	return draft, nil
}

func (r *Repository) recordStartReceipt(
	state repositoryState,
	command matchups.DraftOwnerStartOrResumeDraftCommand,
	slot draftSlotKey,
	draft *matchups.Draft,
	scope matchups.DraftScopedCommand,
	namespace *matchups.DraftScopedCommandNamespace,
	now time.Time,
	writes []DraftFailurePoint,
) (matchups.StartOrResumeDraftOutcome, error) {
	receipt, err := matchups.NewDraftOwnerCreationReceipt(
		command,
		draft,
		now,
	)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	outcome := startOutcome(draft)
	state.startReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}] = receipt
	appendWrite(&writes, DraftFailureBeforeStartReceiptWrite)
	if err := recordScopedCommand(&state, command.Principal, scope, namespace, &writes); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	return matchups.CloneStartOrResumeDraftOutcome(outcome), nil
}

func (r *Repository) GetDraft(
	ctx context.Context,
	principal matchups.DraftPrincipal,
	draftID matchups.DraftID,
	now time.Time,
) (*matchups.Draft, error) {
	return r.getDraftForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), draftID, now)
}

func (r *Repository) GetProvisionalDraft(
	ctx context.Context,
	principal matchups.DraftOwner,
	draftID matchups.DraftID,
	now time.Time,
) (*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.getDraftForOwner(ctx, principal, draftID, now)
}

func (r *Repository) getDraftForOwner(
	_ context.Context,
	principal matchups.DraftOwner,
	draftID matchups.DraftID,
	now time.Time,
) (*matchups.Draft, error) {
	if err := validateRead(principal, draftID, now); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return nil, err
	}
	draft, exists := state.drafts[draftID]
	if !exists || draft.Validate() != nil {
		return nil, matchups.ErrDraftNotFound
	}
	if !owns(principal, draft) {
		return nil, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 2)
	expireDraft(state, draft, now, &writes)
	if len(writes) > 0 {
		if err := r.commitDraftState(state, writes); err != nil {
			return nil, err
		}
	}
	return matchups.CloneDraft(draft)
}

func (r *Repository) ListDrafts(
	ctx context.Context,
	principal matchups.DraftPrincipal,
	now time.Time,
) ([]*matchups.Draft, error) {
	return r.listDraftsForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), now)
}

func (r *Repository) ListProvisionalDrafts(
	ctx context.Context,
	principal matchups.DraftOwner,
	now time.Time,
) ([]*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.listDraftsForOwner(ctx, principal, now)
}

func (r *Repository) listDraftsForOwner(
	_ context.Context,
	principal matchups.DraftOwner,
	now time.Time,
) ([]*matchups.Draft, error) {
	if err := validatePrincipalAndNow(principal, now); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return nil, err
	}
	writes := make([]DraftFailurePoint, 0)
	owned := make([]*matchups.Draft, 0)
	for _, draft := range state.drafts {
		if draft.Validate() != nil {
			return nil, matchups.ErrInvalidDraft
		}
		if !owns(principal, draft) {
			continue
		}
		expireDraft(state, draft, now, &writes)
		owned = append(owned, draft)
	}
	if len(writes) > 0 {
		if err := r.commitDraftState(state, writes); err != nil {
			return nil, err
		}
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i].ID < owned[j].ID })
	result := make([]*matchups.Draft, 0, len(owned))
	for _, draft := range owned {
		clone, err := matchups.CloneDraft(draft)
		if err != nil {
			return nil, err
		}
		result = append(result, clone)
	}
	return result, nil
}

func (r *Repository) UpdateDraft(
	_ context.Context,
	command matchups.DraftUpdateCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(matchups.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.DraftUpdateScope(command, gameID)
	}, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.Update(command, now)
	})
}

func (r *Repository) UpdateProvisionalDraft(
	_ context.Context,
	command matchups.ProvisionalDraftUpdateCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	return r.mutateDraft(command.Principal, command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.ProvisionalDraftUpdateScope(command, gameID)
	}, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.UpdateProvisional(command, now)
	})
}

func (r *Repository) AbandonDraft(
	_ context.Context,
	command matchups.DraftAbandonCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(matchups.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.DraftAbandonScope(command, gameID)
	}, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.Abandon(command, now)
	})
}

func (r *Repository) AbandonProvisionalDraft(
	_ context.Context,
	command matchups.ProvisionalDraftAbandonCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	return r.mutateDraft(command.Principal, command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.ProvisionalDraftAbandonScope(command, gameID)
	}, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.AbandonProvisional(command, now)
	})
}

func (r *Repository) mutateDraft(
	principal matchups.DraftOwner,
	draftID matchups.DraftID,
	now time.Time,
	newScope func(string) (matchups.DraftScopedCommand, error),
	mutate func(*matchups.Draft) (matchups.DraftMutationOutcome, error),
) (matchups.DraftMutationOutcome, error) {
	if mutate == nil || newScope == nil || validateRead(principal, draftID, now) != nil {
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	draft, exists := state.drafts[draftID]
	if !exists || draft.Validate() != nil {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	if !owns(principal, draft) {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 2)
	if draft.State == matchups.DraftStateExpired {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
	}
	if !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
			return matchups.DraftMutationOutcome{}, matchups.ErrDraftExpired
		}
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftClosed
	}
	scope, err := newScope(draft.GameID)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, principal, scope)
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if ledgerPresent {
		if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
			return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
		}
	}
	_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{
		slot:      draftSlot(principal, scope.GameID),
		commandID: scope.CommandID,
	}]
	var namespace *matchups.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, principal, scope.GameID)
		if err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
	}
	if scopedLedgerExists {
		// Deterministic expiry has already been evaluated. Before that boundary,
		// a durable scoped ledger pins this to a pure historical read.
		outcome, mutationErr := mutate(draft)
		if mutationErr != nil {
			return matchups.DraftMutationOutcome{}, mutationErr
		}
		if outcome.Replayed {
			if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
			return matchups.CloneDraftMutationOutcome(outcome), nil
		}
		return matchups.DraftMutationOutcome{}, matchups.ErrInvalidDraft
	}
	outcome, mutationErr := mutate(draft)
	if mutationErr != nil {
		return matchups.DraftMutationOutcome{}, mutationErr
	}
	if outcome.Replayed {
		if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		// A matching aggregate receipt without a scoped ledger is legacy state.
		// Reserve the shared namespace once, without rewriting its aggregate.
		if err := recordScopedCommand(&state, principal, scope, namespace, &writes); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		if err := r.commitDraftState(state, writes); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
		return matchups.CloneDraftMutationOutcome(outcome), nil
	}
	if err := recordMutationResult(&state, draft, scope.CommandID, &writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if err := recordScopedCommand(&state, principal, scope, namespace, &writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	if draft.State != matchups.DraftStateActive {
		clearPrimarySlot(state, draft, &writes)
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	return matchups.CloneDraftMutationOutcome(outcome), nil
}

func (r *Repository) SubmitDraft(
	_ context.Context,
	command matchups.DraftSubmitCommand,
	now time.Time,
) (matchups.DraftSubmissionOutcome, error) {
	owner := matchups.AuthenticatedDraftOwner(command.Principal)
	if validateRead(owner, command.Target, now) != nil {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	draft, exists := state.drafts[command.Target]
	if !exists || draft.Validate() != nil {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
	}
	if !owns(owner, draft) {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 3)
	if draft.State == matchups.DraftStateExpired {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftExpired
	}
	if !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftExpired
		}
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftClosed
	}
	scope, err := matchups.DraftSubmitScope(command, draft.GameID)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, owner, scope)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if ledgerPresent {
		if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraft
		}
	}
	_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{
		slot:      draftSlot(owner, scope.GameID),
		commandID: scope.CommandID,
	}]
	var namespace *matchups.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, owner, scope.GameID)
		if err != nil {
			return matchups.DraftSubmissionOutcome{}, err
		}
	}
	if scopedLedgerExists {
		// Expiry has already lost at this timestamp, so serving an authoritative
		// scoped command is read-only and cannot touch the draft or slot.
		submission, submitErr := draft.Submit(command, now)
		if submitErr != nil {
			return matchups.DraftSubmissionOutcome{}, submitErr
		}
		if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
			return matchups.DraftSubmissionOutcome{}, err
		}
		competitionID := submission.Outcome.CompetitionID
		existing, exists := state.competitions[competitionID]
		if !exists || !submission.Outcome.Replayed ||
			state.competitionSourceDrafts[competitionID] != draft.ID ||
			validateCompetitionSource(state, competitionID, existing) != nil {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
		}
		return matchups.CloneDraftSubmissionOutcome(matchups.DraftSubmissionOutcome{
			Replayed:      true,
			Draft:         submission.Outcome,
			CompetitionID: competitionID,
		}), nil
	}
	submission, submitErr := draft.Submit(command, now)
	if submitErr != nil {
		return matchups.DraftSubmissionOutcome{}, submitErr
	}
	competitionID := submission.Outcome.CompetitionID
	if existing, exists := state.competitions[competitionID]; exists {
		if submission.Outcome.Replayed {
			if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			if state.competitionSourceDrafts[competitionID] != draft.ID ||
				validateCompetitionSource(state, competitionID, existing) != nil {
				return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
			}
			// This is the one-time legacy aggregate-receipt migration. The scoped
			// record is intentionally the only changed durable state.
			if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			if len(writes) > 0 {
				if err := r.commitDraftState(state, writes); err != nil {
					return matchups.DraftSubmissionOutcome{}, err
				}
			}
			return matchups.CloneDraftSubmissionOutcome(matchups.DraftSubmissionOutcome{
				Replayed:      true,
				Draft:         submission.Outcome,
				CompetitionID: competitionID,
			}), nil
		}
		if matchups.ValidateCompetitionMatchesSubmittedDraft(draft, existing) != nil {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
		}
		return matchups.DraftSubmissionOutcome{}, matchups.ErrCompetitionAlreadyExists
	}
	competition, err := matchups.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if err := recordMutationResult(&state, draft, scope.CommandID, &writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	state.competitions[competition.ID] = competition
	state.competitionSourceDrafts[competition.ID] = draft.ID
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	appendWrite(&writes, DraftFailureBeforeCompetitionWrite)
	clearPrimarySlot(state, draft, &writes)
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return matchups.CloneDraftSubmissionOutcome(matchups.DraftSubmissionOutcome{
		Draft:         submission.Outcome,
		CompetitionID: competition.ID,
	}), nil
}

func (r *Repository) ClaimAndSubmitDraft(
	_ context.Context,
	command matchups.DraftClaimAndSubmitCommand,
	now time.Time,
) (matchups.DraftSubmissionOutcome, error) {
	if now.IsZero() || matchups.ValidateDraftClaimAndSubmitCommand(command) != nil {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	draft := state.drafts[command.DraftID]
	if draft == nil || draft.Validate() != nil {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
	}
	claimed := draft.OwnershipClaim != nil
	if claimed {
		if !command.Target.Equal(draft.EffectivePrincipal()) ||
			!command.Source.Equal(draft.SourcePrincipal()) {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
		}
	} else if !command.Source.Equal(draft.SourcePrincipal()) {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 10)
	if draft.State == matchups.DraftStateExpired {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftExpired
	}
	if !claimed && !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftExpired
		}
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftClosed
	}
	scope, err := matchups.DraftClaimAndSubmitScope(command, draft)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, command.Target, scope)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	ledgerKey := draftReceiptKey{
		slot:      draftSlot(command.Target, scope.GameID),
		commandID: scope.CommandID,
	}
	_, scopedLedgerExists := state.scopedCommands[ledgerKey]
	var namespace *matchups.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, command.Target, scope.GameID)
		if err != nil {
			return matchups.DraftSubmissionOutcome{}, err
		}
	}
	if scopedLedgerExists || ledgerPresent {
		submission, submitErr := matchups.ClaimAndSubmitDraft(draft, command, now)
		if submitErr != nil {
			return matchups.DraftSubmissionOutcome{}, submitErr
		}
		if !submission.Outcome.Replayed ||
			validateStoredMutationResult(state, draft, command.CommandID) != nil {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraft
		}
		competition := state.competitions[submission.Outcome.CompetitionID]
		if competition == nil ||
			state.competitionSourceDrafts[competition.ID] != draft.ID ||
			matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
		}
		if !scopedLedgerExists {
			if err := recordScopedCommand(&state, command.Target, scope, namespace, &writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
		}
		return matchups.CloneDraftSubmissionOutcome(matchups.DraftSubmissionOutcome{
			Replayed:      true,
			Draft:         submission.Outcome,
			CompetitionID: competition.ID,
		}), nil
	}

	// The target slot is read and deliberately preserved. A corrupt target
	// slot fails closed before the ownership binding is staged.
	if targetPrimaryID, exists := state.primaryDrafts[draftSlot(command.Target, draft.GameID)]; exists {
		targetPrimary := state.drafts[targetPrimaryID]
		if targetPrimary == nil || targetPrimary.State != matchups.DraftStateActive ||
			!owns(command.Target, targetPrimary) || targetPrimary.GameID != draft.GameID {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraft
		}
	}
	appendWrite(&writes, DraftFailureBeforeClaimTargetPrimaryPreserve)
	sourceSlot := draftSlot(command.Source, draft.GameID)
	sourceSlotID, sourceSlotExists := state.primaryDrafts[sourceSlot]
	if !sourceSlotExists || sourceSlotID != draft.ID {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidDraft
	}
	submission, err := matchups.ClaimAndSubmitDraft(draft, command, now)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	competition, err := matchups.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
	if err != nil || matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
	}
	if _, exists := state.competitions[competition.ID]; exists {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrCompetitionAlreadyExists
	}
	result, err := matchups.NewDraftClaimMutationResult(draft, command.CommandID)
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	state.mutationResults[draftMutationResultKey{draftID: draft.ID, commandID: command.CommandID}] = result
	appendWrite(&writes, DraftFailureBeforeMutationResultWrite)
	if err := recordScopedCommand(&state, command.Target, scope, namespace, &writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	state.competitions[competition.ID] = competition
	state.competitionSourceDrafts[competition.ID] = draft.ID
	appendWrite(&writes, DraftFailureBeforeClaimOwnershipBinding)
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	appendWrite(&writes, DraftFailureBeforeCompetitionWrite)
	delete(state.primaryDrafts, sourceSlot)
	appendWrite(&writes, DraftFailureBeforeClaimSourceSlotRemoval)
	appendWrite(&writes, DraftFailureBeforeClaimSourceOwnerRemoval)
	appendWrite(&writes, DraftFailureBeforeClaimTargetOwnerAddition)
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return matchups.CloneDraftSubmissionOutcome(matchups.DraftSubmissionOutcome{
		Draft:         submission.Outcome,
		CompetitionID: competition.ID,
	}), nil
}

func (r *Repository) commitDraftState(state repositoryState, writes []DraftFailurePoint) error {
	if err := validateState(state); err != nil {
		return err
	}
	for _, point := range writes {
		if err := r.fail(point); err != nil {
			return err
		}
	}
	if err := r.fail(DraftFailureBeforeCommit); err != nil {
		return err
	}
	r.state = state
	return r.fail(DraftFailureResponseAfterCommit)
}

func (r *Repository) fail(point DraftFailurePoint) error {
	if r.hook == nil {
		return nil
	}
	return r.hook(point)
}

func draftSlot(principal matchups.DraftOwner, gameID string) draftSlotKey {
	ownerKind := matchups.DraftOwnerKind("")
	if principal.IsProvisional() {
		ownerKind = matchups.DraftOwnerProvisional
	}
	return draftSlotKey{
		ownerKind:  ownerKind,
		subject:    principal.Subject,
		spaceID:    principal.SpaceID,
		contextRef: principal.ContextRef,
		gameID:     gameID,
	}
}

func principalFromDraftSlot(slot draftSlotKey) matchups.DraftOwner {
	return matchups.DraftOwner{
		Kind:       slot.ownerKind,
		Subject:    slot.subject,
		SpaceID:    slot.spaceID,
		ContextRef: slot.contextRef,
	}
}

// checkScopedCommand makes the direct shared ledger authoritative while using
// either the sealed legacy set or a complete pre-migration scan to detect an
// older aggregate-local receipt. New commands are sealed atomically with their
// first direct ledger entry, so later owner growth cannot make valid commands
// unprovable.
func checkScopedCommand(state repositoryState, principal matchups.DraftOwner, scope matchups.DraftScopedCommand) (bool, error) {
	return checkScopedCommandLegacy(state, principal, scope)
}

func checkScopedCommandLegacy(state repositoryState, principal matchups.DraftOwner, scope matchups.DraftScopedCommand) (bool, error) {
	if scope.Validate() != nil {
		return false, matchups.ErrInvalidDraft
	}
	slot := draftSlot(principal, scope.GameID)
	namespace, sealed := state.scopedCommandNamespaces[slot]
	if sealed {
		if !validSealedScopedCommandNamespaceIdentity(namespace, principal, scope.GameID) {
			return false, matchups.ErrInvalidDraft
		}
	}
	key := draftReceiptKey{slot: slot, commandID: scope.CommandID}
	if existing, found := state.scopedCommands[key]; found {
		if !existing.Matches(scope) {
			return true, matchups.ErrCommandConflict
		}
		return true, nil
	}
	matched := false
	if receipt, found := state.startReceipts[key]; found {
		legacy, err := matchups.DraftScopeFromCreationReceipt(scope.GameID, receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, matchups.ErrCommandConflict
		}
		matched = true
	}
	if receipt, found := state.primarySwitchReceipts[key]; found {
		legacy, err := matchups.DraftScopeFromPrimarySwitchReceipt(scope.GameID, receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, matchups.ErrCommandConflict
		}
		matched = true
	}
	if sealed {
		if legacy, found := state.legacyScopedCommands[key]; found {
			if legacy.conflicting || !legacy.scope.Matches(scope) {
				return false, matchups.ErrCommandConflict
			}
			matched = true
		}
		return matched, nil
	}
	legacyDrafts, err := collectOwnedGameDrafts(state, principal, scope.GameID)
	if err != nil {
		return false, err
	}
	for _, draft := range legacyDrafts {
		receipt, found := draft.CommandReceipts[scope.CommandID]
		if found && receipt.Action != "draft.relinquish-primary" {
			legacy, err := matchups.DraftScopeFromAggregateReceipt(scope.GameID, receipt)
			if err != nil || !legacy.Matches(scope) {
				return false, matchups.ErrCommandConflict
			}
			matched = true
		}
	}
	return matched, nil
}

// prepareScopedCommandNamespace snapshots the complete pre-command legacy
// set. It is intentionally pure: callers attach it to the first successful
// direct-ledger write only, so rejected/conflicting commands cannot seal a
// namespace accidentally.
func prepareScopedCommandNamespace(state repositoryState, principal matchups.DraftOwner, gameID string) (*matchups.DraftScopedCommandNamespace, error) {
	slot := draftSlot(principal, gameID)
	if namespace, found := state.scopedCommandNamespaces[slot]; found {
		if !validSealedScopedCommandNamespaceIdentity(namespace, principal, gameID) {
			return nil, matchups.ErrInvalidDraft
		}
		return nil, nil
	}
	legacyDrafts, err := collectOwnedGameDrafts(state, principal, gameID)
	if err != nil {
		return nil, err
	}
	if len(legacyDrafts) > matchups.MaxSynchronousLegacyScopedCommandDrafts {
		return nil, matchups.ErrDraftMigrationRequired
	}
	ids := make([]matchups.DraftID, len(legacyDrafts))
	for index, draft := range legacyDrafts {
		ids[index] = draft.ID
	}
	namespace, err := matchups.NewDraftScopedCommandNamespaceForOwner(principal, gameID, ids)
	if err != nil {
		return nil, err
	}
	return &namespace, nil
}

func collectOwnedGameDrafts(state repositoryState, principal matchups.DraftOwner, gameID string) ([]*matchups.Draft, error) {
	drafts := make([]*matchups.Draft, 0)
	for _, draft := range state.drafts {
		if !owns(principal, draft) || draft.GameID != gameID {
			continue
		}
		if draft.Validate() != nil {
			return nil, matchups.ErrInvalidDraft
		}
		drafts = append(drafts, draft)
	}
	sort.Slice(drafts, func(i, j int) bool { return drafts[i].ID < drafts[j].ID })
	return drafts, nil
}

func buildLegacyScopedCommandSummaries(
	state repositoryState,
	principal matchups.DraftOwner,
	namespace matchups.DraftScopedCommandNamespace,
	directCommandID string,
) (map[draftReceiptKey]legacyScopedCommandSummary, error) {
	if namespace.Validate() != nil || !namespace.MatchesOwner(principal, namespace.GameID) {
		return nil, matchups.ErrInvalidDraft
	}
	slot := draftSlot(principal, namespace.GameID)
	summaries := make(map[draftReceiptKey]legacyScopedCommandSummary)
	for _, id := range namespace.LegacyDraftIDs {
		draft, found := state.drafts[id]
		if !found || !owns(principal, draft) || draft.GameID != namespace.GameID || draft.Validate() != nil {
			return nil, matchups.ErrInvalidDraft
		}
		for commandID, receipt := range draft.CommandReceipts {
			if commandID == directCommandID || receipt.Action == "draft.relinquish-primary" {
				continue
			}
			scope, err := matchups.DraftScopeFromAggregateReceipt(namespace.GameID, receipt)
			if err != nil || scope.CommandID != commandID {
				return nil, matchups.ErrInvalidDraft
			}
			key := draftReceiptKey{slot: slot, commandID: commandID}
			if existing, found := summaries[key]; found {
				if !existing.scope.Matches(scope) {
					existing.conflicting = true
					summaries[key] = existing
				}
				continue
			}
			summaries[key] = legacyScopedCommandSummary{scope: scope}
		}
	}
	return summaries, nil
}

func recordScopedCommand(
	state *repositoryState,
	principal matchups.DraftOwner,
	scope matchups.DraftScopedCommand,
	namespace *matchups.DraftScopedCommandNamespace,
	writes *[]DraftFailurePoint,
) error {
	key := draftReceiptKey{slot: draftSlot(principal, scope.GameID), commandID: scope.CommandID}
	if existing, found := state.scopedCommands[key]; found {
		if !existing.Matches(scope) {
			return matchups.ErrCommandConflict
		}
		return nil
	}
	slot := draftSlot(principal, scope.GameID)
	if existing, found := state.scopedCommandNamespaces[slot]; found {
		if !validSealedScopedCommandNamespaceIdentity(existing, principal, scope.GameID) {
			return matchups.ErrInvalidDraft
		}
	} else {
		if namespace == nil || namespace.Validate() != nil || !namespace.MatchesOwner(principal, scope.GameID) {
			return matchups.ErrInvalidDraft
		}
		for legacyKey := range state.legacyScopedCommands {
			if legacyKey.slot == slot {
				return matchups.ErrInvalidDraft
			}
		}
		legacyCommands, err := buildLegacyScopedCommandSummaries(*state, principal, *namespace, scope.CommandID)
		if err != nil {
			return err
		}
		state.scopedCommandNamespaces[slot] = matchups.CloneDraftScopedCommandNamespace(*namespace)
		for legacyKey, legacy := range legacyCommands {
			state.legacyScopedCommands[legacyKey] = legacy
		}
		appendWrite(writes, DraftFailureBeforeScopedCommandNamespaceWrite)
	}
	state.scopedCommands[key] = scope
	appendWrite(writes, DraftFailureBeforeScopedCommandWrite)
	return nil
}

func validSealedScopedCommandNamespaceIdentity(
	namespace matchups.DraftScopedCommandNamespace,
	principal matchups.DraftOwner,
	gameID string,
) bool {
	return namespace.SchemaVersion == matchups.DraftScopedCommandNamespaceSchemaVersion &&
		matchups.ValidateDraftOwner(principal) == nil &&
		namespace.MatchesOwner(principal, gameID) &&
		gameID == "chess-raiders"
}

// recordMutationResult persists the response-only snapshot separately from
// the released M1 aggregate receipt/outcome structs. It is written atomically
// with the draft mutation and is never backfilled by a replay path.
func recordMutationResult(state *repositoryState, draft *matchups.Draft, commandID string, writes *[]DraftFailurePoint) error {
	result, err := matchups.NewDraftMutationResult(draft, commandID)
	if err != nil {
		return err
	}
	key := draftMutationResultKey{draftID: draft.ID, commandID: commandID}
	if existing, found := state.mutationResults[key]; found {
		if !sameDraftMutationResult(existing, result) {
			return matchups.ErrInvalidDraft
		}
		return nil
	}
	state.mutationResults[key] = matchups.CloneDraftMutationResult(result)
	appendWrite(writes, DraftFailureBeforeMutationResultWrite)
	return nil
}

// validateStoredMutationResult keeps public command retries fail-closed when
// their additive projection record exists. A missing record remains a valid
// pre-M2 compatibility case and is reconstructed only by the pure reader.
func validateStoredMutationResult(state repositoryState, draft *matchups.Draft, commandID string) error {
	result, found := state.mutationResults[draftMutationResultKey{draftID: draft.ID, commandID: commandID}]
	if !found {
		return nil
	}
	if matchups.ValidateDraftMutationResult(draft, result) != nil {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func sameDraftMutationResult(left, right matchups.DraftMutationResult) bool {
	left = matchups.CloneDraftMutationResult(left)
	right = matchups.CloneDraftMutationResult(right)
	left.Outcome.Replayed = false
	right.Outcome.Replayed = false
	return left.CommandID == right.CommandID && left.Action == right.Action &&
		left.Outcome == right.Outcome &&
		left.Snapshot != nil && right.Snapshot != nil &&
		left.Snapshot.DraftID == right.Snapshot.DraftID &&
		left.Snapshot.OwnerKind == right.Snapshot.OwnerKind &&
		left.Snapshot.OwnerSpaceID == right.Snapshot.OwnerSpaceID &&
		left.Snapshot.OwnerContextRef == right.Snapshot.OwnerContextRef &&
		left.Snapshot.GameID == right.Snapshot.GameID &&
		left.Snapshot.RulesetVersion == right.Snapshot.RulesetVersion &&
		left.Snapshot.Content == right.Snapshot.Content &&
		left.Snapshot.State == right.Snapshot.State &&
		left.Snapshot.CompetitionID == right.Snapshot.CompetitionID &&
		left.Snapshot.AggregateVersion == right.Snapshot.AggregateVersion &&
		left.Snapshot.ContentRevision == right.Snapshot.ContentRevision &&
		left.Snapshot.CreatedAt.Equal(right.Snapshot.CreatedAt) &&
		left.Snapshot.LastMutation.Equal(right.Snapshot.LastMutation) &&
		left.Snapshot.ExpiresAt.Equal(right.Snapshot.ExpiresAt) &&
		sameCompetitionSnapshot(left.CompetitionSnapshot, right.CompetitionSnapshot)
}

func sameCompetitionSnapshot(left, right *matchups.CompetitionOutcomeSnapshot) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func expireDraft(state repositoryState, draft *matchups.Draft, now time.Time, writes *[]DraftFailurePoint) bool {
	if !draft.ExpireIfDue(now) {
		return false
	}
	appendWrite(writes, DraftFailureBeforeDraftWrite)
	clearPrimarySlot(state, draft, writes)
	return true
}

func clearPrimarySlot(state repositoryState, draft *matchups.Draft, writes *[]DraftFailurePoint) {
	slot := draftSlot(draft.SourcePrincipal(), draft.GameID)
	if state.primaryDrafts[slot] == draft.ID {
		delete(state.primaryDrafts, slot)
		appendWrite(writes, DraftFailureBeforePrimarySlotWrite)
	}
}

func appendWrite(writes *[]DraftFailurePoint, point DraftFailurePoint) {
	*writes = append(*writes, point)
}

func cloneState(source repositoryState) (repositoryState, error) {
	state := repositoryState{
		competitions:            make(map[matchups.CompetitionID]*matchups.Competition, len(source.competitions)),
		drafts:                  make(map[matchups.DraftID]*matchups.Draft, len(source.drafts)),
		competitionSourceDrafts: make(map[matchups.CompetitionID]matchups.DraftID, len(source.competitionSourceDrafts)),
		primaryDrafts:           make(map[draftSlotKey]matchups.DraftID, len(source.primaryDrafts)),
		startReceipts:           make(map[draftReceiptKey]matchups.DraftCreationReceipt, len(source.startReceipts)),
		mutationResults:         make(map[draftMutationResultKey]matchups.DraftMutationResult, len(source.mutationResults)),
		primarySwitchReceipts:   make(map[draftReceiptKey]matchups.DraftPrimarySwitchReceipt, len(source.primarySwitchReceipts)),
		scopedCommandNamespaces: make(map[draftSlotKey]matchups.DraftScopedCommandNamespace, len(source.scopedCommandNamespaces)),
		legacyScopedCommands:    make(map[draftReceiptKey]legacyScopedCommandSummary, len(source.legacyScopedCommands)),
		scopedCommands:          make(map[draftReceiptKey]matchups.DraftScopedCommand, len(source.scopedCommands)),
	}
	for id, competition := range source.competitions {
		clone, err := matchups.CloneCompetition(competition)
		if err != nil {
			return repositoryState{}, err
		}
		state.competitions[id] = clone
	}
	for id, draft := range source.drafts {
		clone, err := matchups.CloneDraft(draft)
		if err != nil {
			return repositoryState{}, err
		}
		state.drafts[id] = clone
	}
	for competitionID, draftID := range source.competitionSourceDrafts {
		state.competitionSourceDrafts[competitionID] = draftID
	}
	for key, draftID := range source.primaryDrafts {
		state.primaryDrafts[key] = draftID
	}
	for key, receipt := range source.startReceipts {
		state.startReceipts[key] = matchups.CloneDraftCreationReceipt(receipt)
	}
	for key, result := range source.mutationResults {
		state.mutationResults[key] = matchups.CloneDraftMutationResult(result)
	}
	for key, receipt := range source.primarySwitchReceipts {
		receipt.CanonicalPayload = append(receipt.CanonicalPayload[:0:0], receipt.CanonicalPayload...)
		receipt.Outcome = matchups.CloneDraftMutationOutcome(receipt.Outcome)
		state.primarySwitchReceipts[key] = receipt
	}
	for key, namespace := range source.scopedCommandNamespaces {
		state.scopedCommandNamespaces[key] = matchups.CloneDraftScopedCommandNamespace(namespace)
	}
	for key, command := range source.legacyScopedCommands {
		state.legacyScopedCommands[key] = command
	}
	for key, command := range source.scopedCommands {
		state.scopedCommands[key] = command
	}
	return state, nil
}

func validateState(state repositoryState) error {
	for competitionID, competition := range state.competitions {
		if competition == nil || competition.Validate() != nil {
			return matchups.ErrInvalidCompetition
		}
		if err := validateCompetitionSource(state, competitionID, competition); err != nil {
			return err
		}
	}
	for _, draft := range state.drafts {
		if draft == nil || draft.Validate() != nil {
			return matchups.ErrInvalidDraft
		}
		if draft.State == matchups.DraftStateSubmitted && state.competitionSourceDrafts[draft.CompetitionID] != draft.ID {
			return matchups.ErrInvalidCompetition
		}
	}
	for slot, draftID := range state.primaryDrafts {
		draft, exists := state.drafts[draftID]
		if !exists || draft.State != matchups.DraftStateActive ||
			slot != draftSlot(draft.EffectivePrincipal(), draft.GameID) {
			return matchups.ErrInvalidDraft
		}
	}
	for key, receipt := range state.startReceipts {
		command := matchups.DraftOwnerStartOrResumeDraftCommand{
			CommandID: key.commandID,
			Principal: principalFromDraftSlot(key.slot),
			GameID:    key.slot.gameID,
		}
		if receipt.Receipt.CommandID != key.commandID || receipt.Receipt.Outcome.DraftID == "" {
			return matchups.ErrInvalidDraft
		}
		if validateReceipt(command, receipt, state.drafts) != nil {
			return matchups.ErrInvalidDraft
		}
	}
	for key, receipt := range state.primarySwitchReceipts {
		principal := principalFromDraftSlot(key.slot)
		authenticated, authErr := principal.AuthenticatedPrincipal()
		if authErr != nil {
			return matchups.ErrInvalidDraft
		}
		previousID, err := matchups.DraftPrimarySwitchPreviousDraftID(receipt)
		if err != nil {
			return matchups.ErrInvalidDraft
		}
		var previous *matchups.Draft
		if previousID != "" {
			previous = state.drafts[previousID]
		}
		if receipt.CommandID != key.commandID ||
			matchups.ValidateStoredDraftPrimarySwitchReceipt(authenticated, receipt) != nil ||
			matchups.ValidateDraftPrimarySwitchReceiptAgainstDrafts(matchups.MakePrimaryDraftCommand{
				CommandID:                receipt.CommandID,
				Principal:                authenticated,
				Target:                   receipt.Target,
				ExpectedAggregateVersion: receipt.ExpectedAggregateVersion,
			}, receipt, state.drafts[receipt.Target], previous) != nil {
			return matchups.ErrInvalidDraft
		}
	}
	for key, result := range state.mutationResults {
		draft := state.drafts[key.draftID]
		if draft == nil || result.CommandID != key.commandID || matchups.ValidateDraftMutationResult(draft, result) != nil {
			return matchups.ErrInvalidDraft
		}
	}
	for slot, namespace := range state.scopedCommandNamespaces {
		principal := principalFromDraftSlot(slot)
		if namespace.Validate() != nil || !namespace.MatchesOwner(principal, slot.gameID) {
			return matchups.ErrInvalidDraft
		}
		for _, id := range namespace.LegacyDraftIDs {
			draft, found := state.drafts[id]
			if !found ||
				(!owns(principal, draft) && !principal.Equal(draft.SourcePrincipal())) ||
				draft.GameID != slot.gameID {
				return matchups.ErrInvalidDraft
			}
		}
	}
	for key, summary := range state.legacyScopedCommands {
		principal := principalFromDraftSlot(key.slot)
		namespace, sealed := state.scopedCommandNamespaces[key.slot]
		if !sealed || !validSealedScopedCommandNamespaceIdentity(namespace, principal, key.slot.gameID) ||
			summary.scope.CommandID != key.commandID || summary.scope.GameID != key.slot.gameID ||
			summary.scope.Validate() != nil {
			return matchups.ErrInvalidDraft
		}
	}
	for key, command := range state.scopedCommands {
		if command.CommandID != key.commandID || command.GameID != key.slot.gameID || command.Validate() != nil {
			return matchups.ErrInvalidDraft
		}
		if err := validateScopedCommandSource(state, key, command); err != nil {
			return matchups.ErrInvalidDraft
		}
	}
	return nil
}

func validateScopedCommandSource(
	state repositoryState,
	key draftReceiptKey,
	command matchups.DraftScopedCommand,
) error {
	matched := false
	if receipt, found := state.startReceipts[key]; found {
		scope, err := matchups.DraftScopeFromCreationReceipt(command.GameID, receipt)
		if err != nil || !scope.Matches(command) {
			return matchups.ErrInvalidDraft
		}
		matched = true
	}
	if receipt, found := state.primarySwitchReceipts[key]; found {
		scope, err := matchups.DraftScopeFromPrimarySwitchReceipt(command.GameID, receipt)
		if err != nil || !scope.Matches(command) {
			return matchups.ErrInvalidDraft
		}
		matched = true
	}
	if draft := state.drafts[command.Target]; draft != nil {
		if claim := draft.OwnershipClaim; claim != nil && claim.CommandID == key.commandID {
			scope, err := matchups.DraftClaimAndSubmitScope(matchups.DraftClaimAndSubmitCommand{
				CommandID:                claim.CommandID,
				Source:                   claim.Source,
				Target:                   claim.Target,
				DraftID:                  draft.ID,
				ExpectedAggregateVersion: claim.ExpectedAggregateVersion,
			}, draft)
			if err != nil || !scope.Matches(command) {
				return matchups.ErrInvalidDraft
			}
			matched = true
		}
		if receipt, found := draft.CommandReceipts[key.commandID]; found && receipt.Action != "draft.relinquish-primary" {
			scope, err := matchups.DraftScopeFromAggregateReceipt(command.GameID, receipt)
			if err != nil || !scope.Matches(command) {
				return matchups.ErrInvalidDraft
			}
			matched = true
		}
	}
	if !matched {
		return matchups.ErrInvalidDraft
	}
	return nil
}

// validateCompetitionSource proves the durable submission join before a
// draft-derived competition can be observed or changed. Ordinary legacy
// Create records have no source draft; deterministic draft competition IDs do.
func validateCompetitionSource(state repositoryState, competitionID matchups.CompetitionID, competition *matchups.Competition) error {
	draftID, linked := state.competitionSourceDrafts[competitionID]
	if !linked {
		if matchups.IsDraftCompetitionID(competitionID) {
			return matchups.ErrInvalidCompetition
		}
		return nil
	}
	if matchups.ValidateDraftID(draftID) != nil {
		return matchups.ErrInvalidCompetition
	}
	draft := state.drafts[draftID]
	if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return matchups.ErrInvalidCompetition
	}
	return nil
}

func validateStart(command matchups.DraftOwnerStartOrResumeDraftCommand, now time.Time) error {
	if now.IsZero() {
		return matchups.ErrInvalidDraftCommand
	}
	return matchups.ValidateDraftOwnerStartOrResumeDraftCommand(command)
}

func validatePrincipalAndNow(principal matchups.DraftOwner, now time.Time) error {
	if now.IsZero() || matchups.ValidateDraftOwner(principal) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

func validateRead(principal matchups.DraftOwner, draftID matchups.DraftID, now time.Time) error {
	if validatePrincipalAndNow(principal, now) != nil || matchups.ValidateDraftID(draftID) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

func startOutcome(draft *matchups.Draft) matchups.StartOrResumeDraftOutcome {
	return matchups.DraftStartOutcomeFor(draft)
}

func validateReceiptTarget(command matchups.DraftOwnerStartOrResumeDraftCommand, receipt matchups.DraftCreationReceipt, drafts map[matchups.DraftID]*matchups.Draft) error {
	outcome := receipt.Receipt.Outcome
	draft := drafts[outcome.DraftID]
	if outcome.DraftID == "" || draft == nil ||
		!command.Principal.Equal(draft.SourcePrincipal()) ||
		draft.GameID != command.GameID || outcome.AggregateVersion > draft.AggregateVersion ||
		outcome.ContentRevision > draft.ContentRevision ||
		receipt.Receipt.ProcessedAt.Before(draft.CreatedAt) || outcome.ExpiresAt.After(draft.ExpiresAt) {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func validateReceipt(command matchups.DraftOwnerStartOrResumeDraftCommand, receipt matchups.DraftCreationReceipt, drafts map[matchups.DraftID]*matchups.Draft) error {
	if err := validateReceiptTarget(command, receipt, drafts); err != nil {
		return err
	}
	if matchups.ValidateStoredDraftCreationReceiptForOwner(command.Principal, command.GameID, receipt) != nil {
		return matchups.ErrInvalidDraft
	}
	draft := drafts[receipt.Receipt.Outcome.DraftID]
	_, action, err := matchups.DraftCreationCommandFromReceipt(command.GameID, receipt)
	if err != nil {
		return err
	}
	if action == matchups.DraftCreationActionAdditional {
		return matchups.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft)
	}
	return matchups.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft)
}

var _ matchups.Repository = (*Repository)(nil)
var _ matchups.DraftRepository = (*Repository)(nil)
var _ matchups.MultiDraftRepository = (*Repository)(nil)
var _ matchups.ProvisionalDraftRepository = (*Repository)(nil)
var _ matchups.DraftCommandResultReader = (*Repository)(nil)
