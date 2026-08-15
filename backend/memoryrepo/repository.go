package memoryrepo

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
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
	ownerKind  competios.DraftOwnerKind
	subject    string
	spaceID    competios.SpaceID
	contextRef string
	gameID     string
}

type draftReceiptKey struct {
	slot      draftSlotKey
	commandID string
}

type draftMutationResultKey struct {
	draftID   competios.DraftID
	commandID string
}

type legacyScopedCommandSummary struct {
	scope       competios.DraftScopedCommand
	conflicting bool
}

type repositoryState struct {
	competitions            map[competios.CompetitionID]*competios.Competition
	drafts                  map[competios.DraftID]*competios.Draft
	competitionSourceDrafts map[competios.CompetitionID]competios.DraftID
	primaryDrafts           map[draftSlotKey]competios.DraftID
	startReceipts           map[draftReceiptKey]competios.DraftCreationReceipt
	mutationResults         map[draftMutationResultKey]competios.DraftMutationResult
	primarySwitchReceipts   map[draftReceiptKey]competios.DraftPrimarySwitchReceipt
	scopedCommandNamespaces map[draftSlotKey]competios.DraftScopedCommandNamespace
	legacyScopedCommands    map[draftReceiptKey]legacyScopedCommandSummary
	scopedCommands          map[draftReceiptKey]competios.DraftScopedCommand
}

type Repository struct {
	mu                          sync.RWMutex
	state                       repositoryState
	hook                        DraftFailureHook
	competitionCreationReceipts map[competios.CompetitionID]competios.CompetitionCreationReceipt
	competitionCreationClock    func() time.Time
	events                      eventState
	series                      seriesState
	registrations               registrationState
}

func New() *Repository { return NewWithDraftFailureHook(nil) }

func NewWithDraftFailureHook(hook DraftFailureHook) *Repository {
	return &Repository{
		state: repositoryState{
			competitions:            make(map[competios.CompetitionID]*competios.Competition),
			drafts:                  make(map[competios.DraftID]*competios.Draft),
			competitionSourceDrafts: make(map[competios.CompetitionID]competios.DraftID),
			primaryDrafts:           make(map[draftSlotKey]competios.DraftID),
			startReceipts:           make(map[draftReceiptKey]competios.DraftCreationReceipt),
			mutationResults:         make(map[draftMutationResultKey]competios.DraftMutationResult),
			primarySwitchReceipts:   make(map[draftReceiptKey]competios.DraftPrimarySwitchReceipt),
			scopedCommandNamespaces: make(map[draftSlotKey]competios.DraftScopedCommandNamespace),
			legacyScopedCommands:    make(map[draftReceiptKey]legacyScopedCommandSummary),
			scopedCommands:          make(map[draftReceiptKey]competios.DraftScopedCommand),
		},
		hook:                        hook,
		competitionCreationReceipts: make(map[competios.CompetitionID]competios.CompetitionCreationReceipt),
		competitionCreationClock:    time.Now,
		events:                      newEventState(),
		series:                      newSeriesState(),
		registrations:               newRegistrationState(),
	}
}

func NewWithCompetitionCreationClock(clock func() time.Time) *Repository {
	repository := New()
	if clock != nil {
		repository.competitionCreationClock = clock
	}
	return repository
}

func (r *Repository) EnsureCompetitionCreation(
	_ context.Context,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (*competios.Competition, bool, error) {
	receipt = competios.CloneCompetitionCreationReceipt(receipt)
	if competition == nil || competition.ID != receipt.Request.CompetitionID || competition.OwnerSpaceID != receipt.Request.OwnerSpaceID ||
		competios.IsDraftCompetitionID(competition.ID) {
		return nil, false, competios.ErrInvalidCompetition
	}
	candidate, err := competios.CloneCompetition(competition)
	if err != nil || !competios.ValidCompetitionGenesisCandidate(candidate, receipt) {
		return nil, false, competios.ErrInvalidCompetition
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ensureCompetitionCreationLocked(candidate, receipt)
}

// ensureCompetitionCreationLocked is the single competition-genesis write. The
// Event operations commit a Competition through it rather than restating the
// receipt and source-integrity rules, so a rule added here cannot be missed by
// the Event path.
func (r *Repository) ensureCompetitionCreationLocked(
	candidate *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (*competios.Competition, bool, error) {
	if !competios.ValidCompetitionCreationReceiptAt(receipt, r.competitionCreationClock().UTC()) {
		return nil, false, competios.ErrInvalidCompetition
	}
	if existing, exists := r.state.competitions[candidate.ID]; exists {
		if err := validateCompetitionSource(r.state, candidate.ID, existing); err != nil {
			return nil, false, err
		}
		persistedReceipt, receiptExists := r.competitionCreationReceipts[candidate.ID]
		if !receiptExists || !competios.ValidLoadedCompetitionCreation(existing, persistedReceipt) {
			return nil, false, competios.ErrInvalidCompetition
		}
		clone, err := competios.CloneCompetition(existing)
		return clone, false, err
	}
	r.state.competitions[candidate.ID] = candidate
	r.competitionCreationReceipts[candidate.ID] = competios.CloneCompetitionCreationReceipt(receipt)
	clone, err := competios.CloneCompetition(candidate)
	return clone, true, err
}

func (r *Repository) CompetitionCreationReceipt(competitionID competios.CompetitionID) (competios.CompetitionCreationReceipt, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	receipt, exists := r.competitionCreationReceipts[competitionID]
	return competios.CloneCompetitionCreationReceipt(receipt), exists
}

func (r *Repository) Create(_ context.Context, competition *competios.Competition) error {
	if err := competition.Validate(); err != nil {
		return err
	}
	if competios.IsDraftCompetitionID(competition.ID) {
		return competios.ErrInvalidCompetition
	}
	clone, err := competios.CloneCompetition(competition)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.state.competitions[competition.ID]; exists {
		return competios.ErrCompetitionAlreadyExists
	}
	r.state.competitions[competition.ID] = clone
	return nil
}

func (r *Repository) Get(
	_ context.Context,
	competitionID competios.CompetitionID,
) (*competios.Competition, error) {
	if err := competios.ValidateCompetitionID(competitionID); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	competition, exists := r.state.competitions[competitionID]
	if !exists {
		return nil, competios.ErrCompetitionNotFound
	}
	if err := validateCompetitionSource(r.state, competitionID, competition); err != nil {
		return nil, err
	}
	return competios.CloneCompetition(competition)
}

func (r *Repository) Update(
	_ context.Context,
	competitionID competios.CompetitionID,
	update func(competition *competios.Competition) error,
) (*competios.Competition, error) {
	if update == nil {
		return nil, competios.ErrInvalidCommand
	}
	if err := competios.ValidateCompetitionID(competitionID); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.state.competitions[competitionID]
	if !exists {
		return nil, competios.ErrCompetitionNotFound
	}
	if err := validateCompetitionSource(r.state, competitionID, stored); err != nil {
		return nil, err
	}
	candidate, err := competios.CloneCompetition(stored)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	if candidate.ID != competitionID {
		return nil, competios.ErrInvalidCompetition
	}
	if err := candidate.Validate(); err != nil {
		return nil, err
	}
	if err := validateCompetitionSource(r.state, competitionID, candidate); err != nil {
		return nil, err
	}
	if reflect.DeepEqual(candidate, stored) {
		return competios.CloneCompetition(candidate)
	}
	committed, err := competios.CloneCompetition(candidate)
	if err != nil {
		return nil, err
	}
	r.state.competitions[competitionID] = committed
	return competios.CloneCompetition(committed)
}

func (r *Repository) StartOrResumeDraft(
	ctx context.Context,
	command competios.StartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	return r.startOrResumeDraftForOwner(ctx, competios.DraftOwnerStartOrResumeDraftCommand{
		CommandID:      command.CommandID,
		Principal:      competios.AuthenticatedDraftOwner(command.Principal),
		GameID:         command.GameID,
		RulesetVersion: command.RulesetVersion,
		DraftID:        command.DraftID,
	}, now)
}

func (r *Repository) StartOrResumeProvisionalDraft(
	ctx context.Context,
	command competios.ProvisionalStartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	if competios.ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return r.startOrResumeDraftForOwner(ctx, command, now)
}

func (r *Repository) startOrResumeDraftForOwner(
	_ context.Context,
	command competios.DraftOwnerStartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	if err := validateStart(command, now); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	slot := draftSlot(command.Principal, command.GameID)
	receiptKey := draftReceiptKey{slot: slot, commandID: command.CommandID}
	if receipt, exists := state.startReceipts[receiptKey]; exists {
		if err := validateReceipt(competios.DraftOwnerStartOrResumeDraftCommand{
			CommandID: command.CommandID,
			Principal: command.Principal,
			GameID:    command.GameID,
		}, receipt, state.drafts); err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		target := state.drafts[receipt.Receipt.Outcome.DraftID]
		if target == nil {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
		}
		canonicalCommand := command
		canonicalCommand.RulesetVersion = target.RulesetVersion
		if receipt.Action != competios.DraftCreationActionStartOrResume || competios.ValidateDraftOwnerStartReceipt(canonicalCommand, receipt.Receipt) != nil {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrCommandConflict
		}
		scope, scopeErr := competios.DraftOwnerStartOrResumeScope(canonicalCommand)
		if scopeErr != nil {
			return competios.StartOrResumeDraftOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, command.Principal, scope); scopeErr != nil {
			return competios.StartOrResumeDraftOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *competios.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
			if scopeErr != nil {
				return competios.StartOrResumeDraftOutcome{}, scopeErr
			}
		}
		if target == nil || now.Before(target.CreatedAt) || now.Before(target.LastMutation) {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
		}
		if target.State == competios.DraftStateExpired {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrDraftExpired
		}
		if target.State == competios.DraftStateActive {
			writes := make([]DraftFailurePoint, 0, 2)
			if expireDraft(state, target, now, &writes) {
				if err := r.commitDraftState(state, writes); err != nil {
					return competios.StartOrResumeDraftOutcome{}, err
				}
				return competios.StartOrResumeDraftOutcome{}, competios.ErrDraftExpired
			}
		}
		writes := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, command.Principal, scope, namespace, &writes); err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
		}
		outcome := receipt.Receipt.Outcome
		outcome.Replayed = true
		return competios.CloneStartOrResumeDraftOutcome(outcome), nil
	}

	writes := make([]DraftFailurePoint, 0, 3)
	if existingID, exists := state.primaryDrafts[slot]; exists {
		draft, found := state.drafts[existingID]
		if !found || draft.Validate() != nil {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
		}
		if !owns(command.Principal, draft) || draft.GameID != command.GameID {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
		}
		if now.Before(draft.CreatedAt) || now.Before(draft.LastMutation) {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
		}
		if expireDraft(state, draft, now, &writes) || draft.State != competios.DraftStateActive {
			delete(state.primaryDrafts, slot)
			appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
		} else {
			canonicalCommand := command
			canonicalCommand.RulesetVersion = draft.RulesetVersion
			scope, scopeErr := competios.DraftOwnerStartOrResumeScope(canonicalCommand)
			if scopeErr != nil {
				return competios.StartOrResumeDraftOutcome{}, scopeErr
			}
			if scopeKnown, scopeErr := checkScopedCommand(state, command.Principal, scope); scopeErr != nil {
				return competios.StartOrResumeDraftOutcome{}, scopeErr
			} else if scopeKnown {
				// A matching scoped ledger entry without its start receipt cannot
				// establish a replay. It is corrupt persisted state, not a licence
				// to mint a second outcome for the command ID.
				return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
			}
			_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
			var namespace *competios.DraftScopedCommandNamespace
			if !scopedLedgerExists {
				namespace, scopeErr = prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
				if scopeErr != nil {
					return competios.StartOrResumeDraftOutcome{}, scopeErr
				}
			}
			return r.recordStartReceipt(state, canonicalCommand, slot, draft, scope, namespace, now, writes)
		}
	}
	if existing, exists := state.drafts[command.DraftID]; exists && existing != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
	}
	draft, err := competios.NewDraftForOwner(
		command.DraftID,
		command.Principal,
		command.GameID,
		command.RulesetVersion,
		now.UTC(),
	)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	scope, err := competios.DraftOwnerStartOrResumeScope(command)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, command.Principal, scope); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	} else if scopeKnown {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, command.Principal, scope.GameID)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	state.drafts[draft.ID] = draft
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	state.primaryDrafts[slot] = draft.ID
	appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
	return r.recordStartReceipt(state, command, slot, draft, scope, namespace, now, writes)
}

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

func (r *Repository) createAdditionalDraftForOwner(_ context.Context, command competios.DraftOwnerCreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if now.IsZero() || competios.ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	owner := command.Principal
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	slot := draftSlot(owner, command.GameID)
	key := draftReceiptKey{slot: slot, commandID: command.CommandID}
	if receipt, exists := state.startReceipts[key]; exists {
		if err := validateReceipt(competios.DraftOwnerStartOrResumeDraftCommand{CommandID: command.CommandID, Principal: owner, GameID: command.GameID}, receipt, state.drafts); err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		if receipt.Action != competios.DraftCreationActionAdditional ||
			competios.ValidateStoredDraftCreationReceiptForOwner(owner, command.GameID, receipt) != nil {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrCommandConflict
		}
		draft := state.drafts[receipt.Receipt.Outcome.DraftID]
		scope, scopeErr := competios.DraftOwnerCreateAdditionalScope(command)
		if scopeErr != nil {
			return competios.StartOrResumeDraftOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, owner, scope); scopeErr != nil {
			return competios.StartOrResumeDraftOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *competios.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, owner, scope.GameID)
			if scopeErr != nil {
				return competios.StartOrResumeDraftOutcome{}, scopeErr
			}
		}
		if now.Before(draft.CreatedAt) || now.Before(draft.LastMutation) {
			return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
		}
		expiryWrites := make([]DraftFailurePoint, 0, 2)
		if expireDraft(state, draft, now, &expiryWrites) || draft.State == competios.DraftStateExpired {
			if len(expiryWrites) > 0 {
				if err := r.commitDraftState(state, expiryWrites); err != nil {
					return competios.StartOrResumeDraftOutcome{}, err
				}
			}
			return competios.StartOrResumeDraftOutcome{}, competios.ErrDraftExpired
		}
		writes := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
			return competios.StartOrResumeDraftOutcome{}, err
		}
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.StartOrResumeDraftOutcome{}, err
			}
		}
		outcome := receipt.Receipt.Outcome
		outcome.Replayed = true
		return competios.CloneStartOrResumeDraftOutcome(outcome), nil
	}
	if _, exists := state.drafts[command.DraftID]; exists {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
	}
	draft, err := competios.NewDraftForOwner(
		command.DraftID,
		owner,
		command.GameID,
		command.RulesetVersion,
		now.UTC(),
	)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	scope, err := competios.DraftOwnerCreateAdditionalScope(command)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, owner, scope); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	} else if scopeKnown {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, owner, scope.GameID)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	writes := []DraftFailurePoint{DraftFailureBeforeDraftWrite}
	state.drafts[draft.ID] = draft
	receipt, err := competios.NewDraftOwnerAdditionalCreationReceipt(
		command,
		draft,
		now,
	)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	state.startReceipts[key] = receipt
	appendWrite(&writes, DraftFailureBeforeStartReceiptWrite)
	if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	return competios.CloneStartOrResumeDraftOutcome(startOutcome(draft)), nil
}

func (r *Repository) GetPrimaryDraft(_ context.Context, principal competios.DraftPrincipal, gameID string, now time.Time) (*competios.Draft, error) {
	return r.getPrimaryDraftForOwner(competios.AuthenticatedDraftOwner(principal), gameID, now)
}

func (r *Repository) GetProvisionalPrimaryDraft(_ context.Context, principal competios.DraftOwner, gameID string, now time.Time) (*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.getPrimaryDraftForOwner(principal, gameID, now)
}

func (r *Repository) getPrimaryDraftForOwner(owner competios.DraftOwner, gameID string, now time.Time) (*competios.Draft, error) {
	if validatePrincipalAndNow(owner, now) != nil || gameID != "chess-raiders" {
		return nil, competios.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return nil, err
	}
	id, exists := state.primaryDrafts[draftSlot(owner, gameID)]
	if !exists {
		return nil, competios.ErrDraftNotFound
	}
	draft, found := state.drafts[id]
	if !found || !owns(owner, draft) || draft.GameID != gameID ||
		draft.Validate() != nil || draft.State != competios.DraftStateActive {
		return nil, competios.ErrInvalidDraft
	}
	writes := make([]DraftFailurePoint, 0, 2)
	if expireDraft(state, draft, now, &writes) {
		if err := r.commitDraftState(state, writes); err != nil {
			return nil, err
		}
		return nil, competios.ErrDraftNotFound
	}
	return competios.CloneDraft(draft)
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

func (r *Repository) getDraftRulesetPinForOwner(_ context.Context, principal competios.DraftOwner, id competios.DraftID) (string, error) {
	if competios.ValidateDraftOwner(principal) != nil || competios.ValidateDraftID(id) != nil {
		return "", competios.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	draft, exists := r.state.drafts[id]
	if !exists || !owns(principal, draft) {
		return "", competios.ErrDraftNotFound
	}
	if draft.Validate() != nil {
		return "", competios.ErrInvalidDraft
	}
	return draft.RulesetVersion, nil
}

// GetDraftCreationReceipt is deliberately read-only: it resolves an exact
// creation command without expiry projection, writes, or failure hooks.
func (r *Repository) GetDraftCreationReceipt(ctx context.Context, principal competios.DraftPrincipal, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	return r.getDraftCreationReceiptForOwner(ctx, competios.AuthenticatedDraftOwner(principal), gameID, action, commandID)
}

func (r *Repository) GetProvisionalDraftCreationReceipt(ctx context.Context, principal competios.DraftOwner, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	if !principal.IsProvisional() {
		return competios.DraftCreationReceipt{}, competios.ErrDraftNotFound
	}
	return r.getDraftCreationReceiptForOwner(ctx, principal, gameID, action, commandID)
}

func (r *Repository) getDraftCreationReceiptForOwner(_ context.Context, principal competios.DraftOwner, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	if competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" ||
		(commandID == "" || action != competios.DraftCreationActionStartOrResume && action != competios.DraftCreationActionAdditional) {
		return competios.DraftCreationReceipt{}, competios.ErrInvalidDraftCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	receipt, exists := r.state.startReceipts[draftReceiptKey{slot: draftSlot(principal, gameID), commandID: commandID}]
	if !exists || receipt.Action != action {
		return competios.DraftCreationReceipt{}, competios.ErrDraftNotFound
	}
	draft := r.state.drafts[receipt.Receipt.Outcome.DraftID]
	if draft == nil || !owns(principal, draft) ||
		competios.ValidateDraftCreationReceiptAgainstDraftForOwner(principal, gameID, receipt, draft) != nil {
		return competios.DraftCreationReceipt{}, competios.ErrInvalidDraft
	}
	snapshot, err := competios.DraftCreationSnapshotForOwner(principal, gameID, receipt, draft)
	if err != nil {
		return competios.DraftCreationReceipt{}, err
	}
	result := competios.CloneDraftCreationReceipt(receipt)
	result.Snapshot = snapshot
	return result, nil
}

// GetDraftMutationResult is the matching read-only historical result lookup.
// Legacy receipts without a separate result record are reconstructed from the
// immutable aggregate history but are never backfilled by this read.
func (r *Repository) GetDraftMutationResult(ctx context.Context, principal competios.DraftPrincipal, draftID competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	return r.getDraftMutationResultForOwner(ctx, competios.AuthenticatedDraftOwner(principal), draftID, commandID)
}

func (r *Repository) GetProvisionalDraftMutationResult(ctx context.Context, principal competios.DraftOwner, draftID competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	if !principal.IsProvisional() {
		return competios.DraftMutationResult{}, competios.ErrDraftNotFound
	}
	return r.getDraftMutationResultForOwner(ctx, principal, draftID, commandID)
}

func (r *Repository) getDraftMutationResultForOwner(_ context.Context, principal competios.DraftOwner, draftID competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	if competios.ValidateDraftOwner(principal) != nil || competios.ValidateDraftID(draftID) != nil || commandID == "" {
		return competios.DraftMutationResult{}, competios.ErrInvalidDraftCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	draft := r.state.drafts[draftID]
	if draft == nil || !owns(principal, draft) {
		return competios.DraftMutationResult{}, competios.ErrDraftNotFound
	}
	key := draftMutationResultKey{draftID: draftID, commandID: commandID}
	if result, exists := r.state.mutationResults[key]; exists {
		if competios.ValidateDraftMutationResult(draft, result) != nil {
			return competios.DraftMutationResult{}, competios.ErrInvalidDraft
		}
		return competios.CloneDraftMutationResult(result), nil
	}
	result, err := competios.NewDraftMutationResult(draft, commandID)
	if err != nil {
		return competios.DraftMutationResult{}, err
	}
	return result, nil
}

func (r *Repository) MakePrimaryDraft(_ context.Context, command competios.MakePrimaryDraftCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	if now.IsZero() || competios.ValidateMakePrimaryDraftCommand(command) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	target := state.drafts[command.Target]
	if !owns(owner, target) {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	slot := draftSlot(owner, target.GameID)
	writes := make([]DraftFailurePoint, 0, 5)
	if receipt, exists := state.primarySwitchReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}]; exists {
		if target.State == competios.DraftStateExpired {
			return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
		}
		current, err := currentPrimaryDraft(state, owner, target.GameID)
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if expireDraft(state, current, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
			return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
		}
		if expireDraft(state, target, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
			return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
		}
		if err := competios.ValidateDraftPrimarySwitchReceipt(command, receipt); err != nil {
			return competios.DraftMutationOutcome{}, competios.ErrCommandConflict
		}
		previousID, err := competios.DraftPrimarySwitchPreviousDraftID(receipt)
		if err != nil {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
		}
		var previous *competios.Draft
		if previousID != "" {
			previous = state.drafts[previousID]
		}
		if err := competios.ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, target, previous); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if err := validateStoredMutationResult(state, target, command.CommandID); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if previous != nil {
			if err := validateStoredMutationResult(state, previous, command.CommandID); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
		}
		scope, scopeErr := competios.DraftScopeFromPrimarySwitchReceipt(target.GameID, receipt)
		if scopeErr != nil {
			return competios.DraftMutationOutcome{}, scopeErr
		}
		if _, scopeErr := checkScopedCommand(state, owner, scope); scopeErr != nil {
			return competios.DraftMutationOutcome{}, scopeErr
		}
		_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{slot: slot, commandID: scope.CommandID}]
		var namespace *competios.DraftScopedCommandNamespace
		if !scopedLedgerExists {
			namespace, scopeErr = prepareScopedCommandNamespace(state, owner, scope.GameID)
			if scopeErr != nil {
				return competios.DraftMutationOutcome{}, scopeErr
			}
		}
		replayWrites := make([]DraftFailurePoint, 0, 1)
		if err := recordScopedCommand(&state, owner, scope, namespace, &replayWrites); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if len(replayWrites) > 0 {
			if err := r.commitDraftState(state, replayWrites); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
		}
		outcome := receipt.Outcome
		outcome.Replayed = true
		return competios.CloneDraftMutationOutcome(outcome), nil
	}
	if expireDraft(state, target, now, &writes) {
		if len(writes) > 0 {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
		}
		return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
	}
	if target.State == competios.DraftStateExpired {
		return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
	}
	if target.State != competios.DraftStateActive {
		return competios.DraftMutationOutcome{}, competios.ErrDraftClosed
	}
	currentID, hasCurrent := state.primaryDrafts[slot]
	if hasCurrent && currentID == target.ID {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	var previous *competios.Draft
	if hasCurrent {
		previous = state.drafts[currentID]
		if previous == nil {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
		} else if !owns(owner, previous) || previous.GameID != target.GameID {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
		} else if expireDraft(state, previous, now, &writes) || previous.State == competios.DraftStateExpired {
			// Expiry is committed with the target promotion. Do not advertise an
			// action that must first fail merely because its old slot expired.
			previous = nil
			hasCurrent = false
		} else if previous.State != competios.DraftStateActive {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
		}
	}
	previousID := competios.DraftID("")
	if hasCurrent {
		previousID = previous.ID
	}
	scope, err := competios.DraftMakePrimaryScope(command, target.GameID, previousID)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if scopeKnown, err := checkScopedCommand(state, owner, scope); err != nil {
		return competios.DraftMutationOutcome{}, err
	} else if scopeKnown {
		// A primary-switch outcome is scoped by its separate receipt. A lone
		// ledger entry must not be allowed to recreate that receipt.
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
	}
	namespace, err := prepareScopedCommandNamespace(state, owner, scope.GameID)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	result, err := target.RecordPrimarySwitchForOwner(command.CommandID, owner, command.ExpectedAggregateVersion, "draft.make-primary", previousID, now)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if hasCurrent {
		if _, err := previous.RecordPrimarySwitchForOwner(command.CommandID, owner, previous.AggregateVersion, "draft.relinquish-primary", target.ID, now); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
	}
	receipt, err := competios.NewDraftPrimarySwitchReceipt(command, previousID, result, now)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if err := recordMutationResult(&state, target, command.CommandID, &writes); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if hasCurrent {
		if err := recordMutationResult(&state, previous, command.CommandID, &writes); err != nil {
			return competios.DraftMutationOutcome{}, err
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
		return competios.DraftMutationOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	return competios.CloneDraftMutationOutcome(result), nil
}

func owns(principal competios.DraftOwner, draft *competios.Draft) bool {
	return draft != nil && principal.Equal(draft.EffectivePrincipal())
}

// currentPrimaryDraft treats the current primary slot as required authority
// while a historical command is replayed. Absence is corruption too: a switch
// receipt cannot re-create or bypass a slot that a later lifecycle transition
// legitimately removed.
func currentPrimaryDraft(state repositoryState, principal competios.DraftOwner, gameID string) (*competios.Draft, error) {
	id, exists := state.primaryDrafts[draftSlot(principal, gameID)]
	if !exists {
		return nil, competios.ErrInvalidDraft
	}
	draft, found := state.drafts[id]
	if !found || !owns(principal, draft) || draft.GameID != gameID ||
		draft.Validate() != nil || draft.State != competios.DraftStateActive {
		return nil, competios.ErrInvalidDraft
	}
	return draft, nil
}

func (r *Repository) recordStartReceipt(
	state repositoryState,
	command competios.DraftOwnerStartOrResumeDraftCommand,
	slot draftSlotKey,
	draft *competios.Draft,
	scope competios.DraftScopedCommand,
	namespace *competios.DraftScopedCommandNamespace,
	now time.Time,
	writes []DraftFailurePoint,
) (competios.StartOrResumeDraftOutcome, error) {
	receipt, err := competios.NewDraftOwnerCreationReceipt(
		command,
		draft,
		now,
	)
	if err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	outcome := startOutcome(draft)
	state.startReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}] = receipt
	appendWrite(&writes, DraftFailureBeforeStartReceiptWrite)
	if err := recordScopedCommand(&state, command.Principal, scope, namespace, &writes); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return competios.StartOrResumeDraftOutcome{}, err
	}
	return competios.CloneStartOrResumeDraftOutcome(outcome), nil
}

func (r *Repository) GetDraft(
	ctx context.Context,
	principal competios.DraftPrincipal,
	draftID competios.DraftID,
	now time.Time,
) (*competios.Draft, error) {
	return r.getDraftForOwner(ctx, competios.AuthenticatedDraftOwner(principal), draftID, now)
}

func (r *Repository) GetProvisionalDraft(
	ctx context.Context,
	principal competios.DraftOwner,
	draftID competios.DraftID,
	now time.Time,
) (*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.getDraftForOwner(ctx, principal, draftID, now)
}

func (r *Repository) getDraftForOwner(
	_ context.Context,
	principal competios.DraftOwner,
	draftID competios.DraftID,
	now time.Time,
) (*competios.Draft, error) {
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
		return nil, competios.ErrDraftNotFound
	}
	if !owns(principal, draft) {
		return nil, competios.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 2)
	expireDraft(state, draft, now, &writes)
	if len(writes) > 0 {
		if err := r.commitDraftState(state, writes); err != nil {
			return nil, err
		}
	}
	return competios.CloneDraft(draft)
}

func (r *Repository) ListDrafts(
	ctx context.Context,
	principal competios.DraftPrincipal,
	now time.Time,
) ([]*competios.Draft, error) {
	return r.listDraftsForOwner(ctx, competios.AuthenticatedDraftOwner(principal), now)
}

func (r *Repository) ListProvisionalDrafts(
	ctx context.Context,
	principal competios.DraftOwner,
	now time.Time,
) ([]*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.listDraftsForOwner(ctx, principal, now)
}

func (r *Repository) listDraftsForOwner(
	_ context.Context,
	principal competios.DraftOwner,
	now time.Time,
) ([]*competios.Draft, error) {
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
	owned := make([]*competios.Draft, 0)
	for _, draft := range state.drafts {
		if draft.Validate() != nil {
			return nil, competios.ErrInvalidDraft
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
	result := make([]*competios.Draft, 0, len(owned))
	for _, draft := range owned {
		clone, err := competios.CloneDraft(draft)
		if err != nil {
			return nil, err
		}
		result = append(result, clone)
	}
	return result, nil
}

func (r *Repository) UpdateDraft(
	_ context.Context,
	command competios.DraftUpdateCommand,
	now time.Time,
) (competios.DraftMutationOutcome, error) {
	return r.mutateDraft(competios.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.DraftUpdateScope(command, gameID)
	}, func(draft *competios.Draft) (competios.DraftMutationOutcome, error) {
		return draft.Update(command, now)
	})
}

func (r *Repository) UpdateProvisionalDraft(
	_ context.Context,
	command competios.ProvisionalDraftUpdateCommand,
	now time.Time,
) (competios.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	return r.mutateDraft(command.Principal, command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.ProvisionalDraftUpdateScope(command, gameID)
	}, func(draft *competios.Draft) (competios.DraftMutationOutcome, error) {
		return draft.UpdateProvisional(command, now)
	})
}

func (r *Repository) AbandonDraft(
	_ context.Context,
	command competios.DraftAbandonCommand,
	now time.Time,
) (competios.DraftMutationOutcome, error) {
	return r.mutateDraft(competios.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.DraftAbandonScope(command, gameID)
	}, func(draft *competios.Draft) (competios.DraftMutationOutcome, error) {
		return draft.Abandon(command, now)
	})
}

func (r *Repository) AbandonProvisionalDraft(
	_ context.Context,
	command competios.ProvisionalDraftAbandonCommand,
	now time.Time,
) (competios.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	return r.mutateDraft(command.Principal, command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.ProvisionalDraftAbandonScope(command, gameID)
	}, func(draft *competios.Draft) (competios.DraftMutationOutcome, error) {
		return draft.AbandonProvisional(command, now)
	})
}

func (r *Repository) mutateDraft(
	principal competios.DraftOwner,
	draftID competios.DraftID,
	now time.Time,
	newScope func(string) (competios.DraftScopedCommand, error),
	mutate func(*competios.Draft) (competios.DraftMutationOutcome, error),
) (competios.DraftMutationOutcome, error) {
	if mutate == nil || newScope == nil || validateRead(principal, draftID, now) != nil {
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	draft, exists := state.drafts[draftID]
	if !exists || draft.Validate() != nil {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	if !owns(principal, draft) {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 2)
	if draft.State == competios.DraftStateExpired {
		return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
	}
	if !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
			return competios.DraftMutationOutcome{}, competios.ErrDraftExpired
		}
		return competios.DraftMutationOutcome{}, competios.ErrDraftClosed
	}
	scope, err := newScope(draft.GameID)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, principal, scope)
	if err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if ledgerPresent {
		if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
			return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
		}
	}
	_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{
		slot:      draftSlot(principal, scope.GameID),
		commandID: scope.CommandID,
	}]
	var namespace *competios.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, principal, scope.GameID)
		if err != nil {
			return competios.DraftMutationOutcome{}, err
		}
	}
	if scopedLedgerExists {
		// Deterministic expiry has already been evaluated. Before that boundary,
		// a durable scoped ledger pins this to a pure historical read.
		outcome, mutationErr := mutate(draft)
		if mutationErr != nil {
			return competios.DraftMutationOutcome{}, mutationErr
		}
		if outcome.Replayed {
			if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
				return competios.DraftMutationOutcome{}, err
			}
			return competios.CloneDraftMutationOutcome(outcome), nil
		}
		return competios.DraftMutationOutcome{}, competios.ErrInvalidDraft
	}
	outcome, mutationErr := mutate(draft)
	if mutationErr != nil {
		return competios.DraftMutationOutcome{}, mutationErr
	}
	if outcome.Replayed {
		if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		// A matching aggregate receipt without a scoped ledger is legacy state.
		// Reserve the shared namespace once, without rewriting its aggregate.
		if err := recordScopedCommand(&state, principal, scope, namespace, &writes); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		if err := r.commitDraftState(state, writes); err != nil {
			return competios.DraftMutationOutcome{}, err
		}
		return competios.CloneDraftMutationOutcome(outcome), nil
	}
	if err := recordMutationResult(&state, draft, scope.CommandID, &writes); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	if err := recordScopedCommand(&state, principal, scope, namespace, &writes); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	if draft.State != competios.DraftStateActive {
		clearPrimarySlot(state, draft, &writes)
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	return competios.CloneDraftMutationOutcome(outcome), nil
}

func (r *Repository) SubmitDraft(
	_ context.Context,
	command competios.DraftSubmitCommand,
	now time.Time,
) (competios.DraftSubmissionOutcome, error) {
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	if validateRead(owner, command.Target, now) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	draft, exists := state.drafts[command.Target]
	if !exists || draft.Validate() != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
	}
	if !owns(owner, draft) {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 3)
	if draft.State == competios.DraftStateExpired {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftExpired
	}
	if !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
			return competios.DraftSubmissionOutcome{}, competios.ErrDraftExpired
		}
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftClosed
	}
	scope, err := competios.DraftSubmitScope(command, draft.GameID)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, owner, scope)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if ledgerPresent {
		if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraft
		}
	}
	_, scopedLedgerExists := state.scopedCommands[draftReceiptKey{
		slot:      draftSlot(owner, scope.GameID),
		commandID: scope.CommandID,
	}]
	var namespace *competios.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, owner, scope.GameID)
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
	}
	if scopedLedgerExists {
		// Expiry has already lost at this timestamp, so serving an authoritative
		// scoped command is read-only and cannot touch the draft or slot.
		submission, submitErr := draft.Submit(command, now)
		if submitErr != nil {
			return competios.DraftSubmissionOutcome{}, submitErr
		}
		if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
		competitionID := submission.Outcome.CompetitionID
		existing, exists := state.competitions[competitionID]
		if !exists || !submission.Outcome.Replayed ||
			state.competitionSourceDrafts[competitionID] != draft.ID ||
			validateCompetitionSource(state, competitionID, existing) != nil {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
		}
		return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{
			Replayed:      true,
			Draft:         submission.Outcome,
			CompetitionID: competitionID,
		}), nil
	}
	submission, submitErr := draft.Submit(command, now)
	if submitErr != nil {
		return competios.DraftSubmissionOutcome{}, submitErr
	}
	competitionID := submission.Outcome.CompetitionID
	if existing, exists := state.competitions[competitionID]; exists {
		if submission.Outcome.Replayed {
			if err := validateStoredMutationResult(state, draft, scope.CommandID); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
			if state.competitionSourceDrafts[competitionID] != draft.ID ||
				validateCompetitionSource(state, competitionID, existing) != nil {
				return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
			}
			// This is the one-time legacy aggregate-receipt migration. The scoped
			// record is intentionally the only changed durable state.
			if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
			if len(writes) > 0 {
				if err := r.commitDraftState(state, writes); err != nil {
					return competios.DraftSubmissionOutcome{}, err
				}
			}
			return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{
				Replayed:      true,
				Draft:         submission.Outcome,
				CompetitionID: competitionID,
			}), nil
		}
		if competios.ValidateCompetitionMatchesSubmittedDraft(draft, existing) != nil {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
		}
		return competios.DraftSubmissionOutcome{}, competios.ErrCompetitionAlreadyExists
	}
	competition, err := competios.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if err := competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if err := recordMutationResult(&state, draft, scope.CommandID, &writes); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if err := recordScopedCommand(&state, owner, scope, namespace, &writes); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	state.competitions[competition.ID] = competition
	state.competitionSourceDrafts[competition.ID] = draft.ID
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	appendWrite(&writes, DraftFailureBeforeCompetitionWrite)
	clearPrimarySlot(state, draft, &writes)
	if err := r.commitDraftState(state, writes); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{
		Draft:         submission.Outcome,
		CompetitionID: competition.ID,
	}), nil
}

func (r *Repository) ClaimAndSubmitDraft(
	_ context.Context,
	command competios.DraftClaimAndSubmitCommand,
	now time.Time,
) (competios.DraftSubmissionOutcome, error) {
	if now.IsZero() || competios.ValidateDraftClaimAndSubmitCommand(command) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraftCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, err := cloneState(r.state)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	draft := state.drafts[command.DraftID]
	if draft == nil || draft.Validate() != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
	}
	claimed := draft.OwnershipClaim != nil
	if claimed {
		if !command.Target.Equal(draft.EffectivePrincipal()) ||
			!command.Source.Equal(draft.SourcePrincipal()) {
			return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
		}
	} else if !command.Source.Equal(draft.SourcePrincipal()) {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 10)
	if draft.State == competios.DraftStateExpired {
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftExpired
	}
	if !claimed && !now.Before(draft.ExpiresAt) {
		if expireDraft(state, draft, now, &writes) {
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
			return competios.DraftSubmissionOutcome{}, competios.ErrDraftExpired
		}
		return competios.DraftSubmissionOutcome{}, competios.ErrDraftClosed
	}
	scope, err := competios.DraftClaimAndSubmitScope(command, draft)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	ledgerPresent, err := checkScopedCommand(state, command.Target, scope)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	ledgerKey := draftReceiptKey{
		slot:      draftSlot(command.Target, scope.GameID),
		commandID: scope.CommandID,
	}
	_, scopedLedgerExists := state.scopedCommands[ledgerKey]
	var namespace *competios.DraftScopedCommandNamespace
	if !scopedLedgerExists {
		namespace, err = prepareScopedCommandNamespace(state, command.Target, scope.GameID)
		if err != nil {
			return competios.DraftSubmissionOutcome{}, err
		}
	}
	if scopedLedgerExists || ledgerPresent {
		submission, submitErr := competios.ClaimAndSubmitDraft(draft, command, now)
		if submitErr != nil {
			return competios.DraftSubmissionOutcome{}, submitErr
		}
		if !submission.Outcome.Replayed ||
			validateStoredMutationResult(state, draft, command.CommandID) != nil {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraft
		}
		competition := state.competitions[submission.Outcome.CompetitionID]
		if competition == nil ||
			state.competitionSourceDrafts[competition.ID] != draft.ID ||
			competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
		}
		if !scopedLedgerExists {
			if err := recordScopedCommand(&state, command.Target, scope, namespace, &writes); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
			if err := r.commitDraftState(state, writes); err != nil {
				return competios.DraftSubmissionOutcome{}, err
			}
		}
		return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{
			Replayed:      true,
			Draft:         submission.Outcome,
			CompetitionID: competition.ID,
		}), nil
	}

	// The target slot is read and deliberately preserved. A corrupt target
	// slot fails closed before the ownership binding is staged.
	if targetPrimaryID, exists := state.primaryDrafts[draftSlot(command.Target, draft.GameID)]; exists {
		targetPrimary := state.drafts[targetPrimaryID]
		if targetPrimary == nil || targetPrimary.State != competios.DraftStateActive ||
			!owns(command.Target, targetPrimary) || targetPrimary.GameID != draft.GameID {
			return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraft
		}
	}
	appendWrite(&writes, DraftFailureBeforeClaimTargetPrimaryPreserve)
	sourceSlot := draftSlot(command.Source, draft.GameID)
	sourceSlotID, sourceSlotExists := state.primaryDrafts[sourceSlot]
	if !sourceSlotExists || sourceSlotID != draft.ID {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidDraft
	}
	submission, err := competios.ClaimAndSubmitDraft(draft, command, now)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	competition, err := competios.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
	if err != nil || competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
	}
	if _, exists := state.competitions[competition.ID]; exists {
		return competios.DraftSubmissionOutcome{}, competios.ErrCompetitionAlreadyExists
	}
	result, err := competios.NewDraftClaimMutationResult(draft, command.CommandID)
	if err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	state.mutationResults[draftMutationResultKey{draftID: draft.ID, commandID: command.CommandID}] = result
	appendWrite(&writes, DraftFailureBeforeMutationResultWrite)
	if err := recordScopedCommand(&state, command.Target, scope, namespace, &writes); err != nil {
		return competios.DraftSubmissionOutcome{}, err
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
		return competios.DraftSubmissionOutcome{}, err
	}
	return competios.CloneDraftSubmissionOutcome(competios.DraftSubmissionOutcome{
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

func draftSlot(principal competios.DraftOwner, gameID string) draftSlotKey {
	ownerKind := competios.DraftOwnerKind("")
	if principal.IsProvisional() {
		ownerKind = competios.DraftOwnerProvisional
	}
	return draftSlotKey{
		ownerKind:  ownerKind,
		subject:    principal.Subject,
		spaceID:    principal.SpaceID,
		contextRef: principal.ContextRef,
		gameID:     gameID,
	}
}

func principalFromDraftSlot(slot draftSlotKey) competios.DraftOwner {
	return competios.DraftOwner{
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
func checkScopedCommand(state repositoryState, principal competios.DraftOwner, scope competios.DraftScopedCommand) (bool, error) {
	return checkScopedCommandLegacy(state, principal, scope)
}

func checkScopedCommandLegacy(state repositoryState, principal competios.DraftOwner, scope competios.DraftScopedCommand) (bool, error) {
	if scope.Validate() != nil {
		return false, competios.ErrInvalidDraft
	}
	slot := draftSlot(principal, scope.GameID)
	namespace, sealed := state.scopedCommandNamespaces[slot]
	if sealed {
		if !validSealedScopedCommandNamespaceIdentity(namespace, principal, scope.GameID) {
			return false, competios.ErrInvalidDraft
		}
	}
	key := draftReceiptKey{slot: slot, commandID: scope.CommandID}
	if existing, found := state.scopedCommands[key]; found {
		if !existing.Matches(scope) {
			return true, competios.ErrCommandConflict
		}
		return true, nil
	}
	matched := false
	if receipt, found := state.startReceipts[key]; found {
		legacy, err := competios.DraftScopeFromCreationReceipt(scope.GameID, receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, competios.ErrCommandConflict
		}
		matched = true
	}
	if receipt, found := state.primarySwitchReceipts[key]; found {
		legacy, err := competios.DraftScopeFromPrimarySwitchReceipt(scope.GameID, receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, competios.ErrCommandConflict
		}
		matched = true
	}
	if sealed {
		if legacy, found := state.legacyScopedCommands[key]; found {
			if legacy.conflicting || !legacy.scope.Matches(scope) {
				return false, competios.ErrCommandConflict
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
			legacy, err := competios.DraftScopeFromAggregateReceipt(scope.GameID, receipt)
			if err != nil || !legacy.Matches(scope) {
				return false, competios.ErrCommandConflict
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
func prepareScopedCommandNamespace(state repositoryState, principal competios.DraftOwner, gameID string) (*competios.DraftScopedCommandNamespace, error) {
	slot := draftSlot(principal, gameID)
	if namespace, found := state.scopedCommandNamespaces[slot]; found {
		if !validSealedScopedCommandNamespaceIdentity(namespace, principal, gameID) {
			return nil, competios.ErrInvalidDraft
		}
		return nil, nil
	}
	legacyDrafts, err := collectOwnedGameDrafts(state, principal, gameID)
	if err != nil {
		return nil, err
	}
	if len(legacyDrafts) > competios.MaxSynchronousLegacyScopedCommandDrafts {
		return nil, competios.ErrDraftMigrationRequired
	}
	ids := make([]competios.DraftID, len(legacyDrafts))
	for index, draft := range legacyDrafts {
		ids[index] = draft.ID
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(principal, gameID, ids)
	if err != nil {
		return nil, err
	}
	return &namespace, nil
}

func collectOwnedGameDrafts(state repositoryState, principal competios.DraftOwner, gameID string) ([]*competios.Draft, error) {
	drafts := make([]*competios.Draft, 0)
	for _, draft := range state.drafts {
		if !owns(principal, draft) || draft.GameID != gameID {
			continue
		}
		if draft.Validate() != nil {
			return nil, competios.ErrInvalidDraft
		}
		drafts = append(drafts, draft)
	}
	sort.Slice(drafts, func(i, j int) bool { return drafts[i].ID < drafts[j].ID })
	return drafts, nil
}

func buildLegacyScopedCommandSummaries(
	state repositoryState,
	principal competios.DraftOwner,
	namespace competios.DraftScopedCommandNamespace,
	directCommandID string,
) (map[draftReceiptKey]legacyScopedCommandSummary, error) {
	if namespace.Validate() != nil || !namespace.MatchesOwner(principal, namespace.GameID) {
		return nil, competios.ErrInvalidDraft
	}
	slot := draftSlot(principal, namespace.GameID)
	summaries := make(map[draftReceiptKey]legacyScopedCommandSummary)
	for _, id := range namespace.LegacyDraftIDs {
		draft, found := state.drafts[id]
		if !found || !owns(principal, draft) || draft.GameID != namespace.GameID || draft.Validate() != nil {
			return nil, competios.ErrInvalidDraft
		}
		for commandID, receipt := range draft.CommandReceipts {
			if commandID == directCommandID || receipt.Action == "draft.relinquish-primary" {
				continue
			}
			scope, err := competios.DraftScopeFromAggregateReceipt(namespace.GameID, receipt)
			if err != nil || scope.CommandID != commandID {
				return nil, competios.ErrInvalidDraft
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
	principal competios.DraftOwner,
	scope competios.DraftScopedCommand,
	namespace *competios.DraftScopedCommandNamespace,
	writes *[]DraftFailurePoint,
) error {
	key := draftReceiptKey{slot: draftSlot(principal, scope.GameID), commandID: scope.CommandID}
	if existing, found := state.scopedCommands[key]; found {
		if !existing.Matches(scope) {
			return competios.ErrCommandConflict
		}
		return nil
	}
	slot := draftSlot(principal, scope.GameID)
	if existing, found := state.scopedCommandNamespaces[slot]; found {
		if !validSealedScopedCommandNamespaceIdentity(existing, principal, scope.GameID) {
			return competios.ErrInvalidDraft
		}
	} else {
		if namespace == nil || namespace.Validate() != nil || !namespace.MatchesOwner(principal, scope.GameID) {
			return competios.ErrInvalidDraft
		}
		for legacyKey := range state.legacyScopedCommands {
			if legacyKey.slot == slot {
				return competios.ErrInvalidDraft
			}
		}
		legacyCommands, err := buildLegacyScopedCommandSummaries(*state, principal, *namespace, scope.CommandID)
		if err != nil {
			return err
		}
		state.scopedCommandNamespaces[slot] = competios.CloneDraftScopedCommandNamespace(*namespace)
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
	namespace competios.DraftScopedCommandNamespace,
	principal competios.DraftOwner,
	gameID string,
) bool {
	return namespace.SchemaVersion == competios.DraftScopedCommandNamespaceSchemaVersion &&
		competios.ValidateDraftOwner(principal) == nil &&
		namespace.MatchesOwner(principal, gameID) &&
		gameID == "chess-raiders"
}

// recordMutationResult persists the response-only snapshot separately from
// the released M1 aggregate receipt/outcome structs. It is written atomically
// with the draft mutation and is never backfilled by a replay path.
func recordMutationResult(state *repositoryState, draft *competios.Draft, commandID string, writes *[]DraftFailurePoint) error {
	result, err := competios.NewDraftMutationResult(draft, commandID)
	if err != nil {
		return err
	}
	key := draftMutationResultKey{draftID: draft.ID, commandID: commandID}
	if existing, found := state.mutationResults[key]; found {
		if !sameDraftMutationResult(existing, result) {
			return competios.ErrInvalidDraft
		}
		return nil
	}
	state.mutationResults[key] = competios.CloneDraftMutationResult(result)
	appendWrite(writes, DraftFailureBeforeMutationResultWrite)
	return nil
}

// validateStoredMutationResult keeps public command retries fail-closed when
// their additive projection record exists. A missing record remains a valid
// pre-M2 compatibility case and is reconstructed only by the pure reader.
func validateStoredMutationResult(state repositoryState, draft *competios.Draft, commandID string) error {
	result, found := state.mutationResults[draftMutationResultKey{draftID: draft.ID, commandID: commandID}]
	if !found {
		return nil
	}
	if competios.ValidateDraftMutationResult(draft, result) != nil {
		return competios.ErrInvalidDraft
	}
	return nil
}

func sameDraftMutationResult(left, right competios.DraftMutationResult) bool {
	left = competios.CloneDraftMutationResult(left)
	right = competios.CloneDraftMutationResult(right)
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

func sameCompetitionSnapshot(left, right *competios.CompetitionOutcomeSnapshot) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func expireDraft(state repositoryState, draft *competios.Draft, now time.Time, writes *[]DraftFailurePoint) bool {
	if !draft.ExpireIfDue(now) {
		return false
	}
	appendWrite(writes, DraftFailureBeforeDraftWrite)
	clearPrimarySlot(state, draft, writes)
	return true
}

func clearPrimarySlot(state repositoryState, draft *competios.Draft, writes *[]DraftFailurePoint) {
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
		competitions:            make(map[competios.CompetitionID]*competios.Competition, len(source.competitions)),
		drafts:                  make(map[competios.DraftID]*competios.Draft, len(source.drafts)),
		competitionSourceDrafts: make(map[competios.CompetitionID]competios.DraftID, len(source.competitionSourceDrafts)),
		primaryDrafts:           make(map[draftSlotKey]competios.DraftID, len(source.primaryDrafts)),
		startReceipts:           make(map[draftReceiptKey]competios.DraftCreationReceipt, len(source.startReceipts)),
		mutationResults:         make(map[draftMutationResultKey]competios.DraftMutationResult, len(source.mutationResults)),
		primarySwitchReceipts:   make(map[draftReceiptKey]competios.DraftPrimarySwitchReceipt, len(source.primarySwitchReceipts)),
		scopedCommandNamespaces: make(map[draftSlotKey]competios.DraftScopedCommandNamespace, len(source.scopedCommandNamespaces)),
		legacyScopedCommands:    make(map[draftReceiptKey]legacyScopedCommandSummary, len(source.legacyScopedCommands)),
		scopedCommands:          make(map[draftReceiptKey]competios.DraftScopedCommand, len(source.scopedCommands)),
	}
	for id, competition := range source.competitions {
		clone, err := competios.CloneCompetition(competition)
		if err != nil {
			return repositoryState{}, err
		}
		state.competitions[id] = clone
	}
	for id, draft := range source.drafts {
		clone, err := competios.CloneDraft(draft)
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
		state.startReceipts[key] = competios.CloneDraftCreationReceipt(receipt)
	}
	for key, result := range source.mutationResults {
		state.mutationResults[key] = competios.CloneDraftMutationResult(result)
	}
	for key, receipt := range source.primarySwitchReceipts {
		receipt.CanonicalPayload = append(receipt.CanonicalPayload[:0:0], receipt.CanonicalPayload...)
		receipt.Outcome = competios.CloneDraftMutationOutcome(receipt.Outcome)
		state.primarySwitchReceipts[key] = receipt
	}
	for key, namespace := range source.scopedCommandNamespaces {
		state.scopedCommandNamespaces[key] = competios.CloneDraftScopedCommandNamespace(namespace)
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
			return competios.ErrInvalidCompetition
		}
		if err := validateCompetitionSource(state, competitionID, competition); err != nil {
			return err
		}
	}
	for _, draft := range state.drafts {
		if draft == nil || draft.Validate() != nil {
			return competios.ErrInvalidDraft
		}
		if draft.State == competios.DraftStateSubmitted && state.competitionSourceDrafts[draft.CompetitionID] != draft.ID {
			return competios.ErrInvalidCompetition
		}
	}
	for slot, draftID := range state.primaryDrafts {
		draft, exists := state.drafts[draftID]
		if !exists || draft.State != competios.DraftStateActive ||
			slot != draftSlot(draft.EffectivePrincipal(), draft.GameID) {
			return competios.ErrInvalidDraft
		}
	}
	for key, receipt := range state.startReceipts {
		command := competios.DraftOwnerStartOrResumeDraftCommand{
			CommandID: key.commandID,
			Principal: principalFromDraftSlot(key.slot),
			GameID:    key.slot.gameID,
		}
		if receipt.Receipt.CommandID != key.commandID || receipt.Receipt.Outcome.DraftID == "" {
			return competios.ErrInvalidDraft
		}
		if validateReceipt(command, receipt, state.drafts) != nil {
			return competios.ErrInvalidDraft
		}
	}
	for key, receipt := range state.primarySwitchReceipts {
		principal := principalFromDraftSlot(key.slot)
		authenticated, authErr := principal.AuthenticatedPrincipal()
		if authErr != nil {
			return competios.ErrInvalidDraft
		}
		previousID, err := competios.DraftPrimarySwitchPreviousDraftID(receipt)
		if err != nil {
			return competios.ErrInvalidDraft
		}
		var previous *competios.Draft
		if previousID != "" {
			previous = state.drafts[previousID]
		}
		if receipt.CommandID != key.commandID ||
			competios.ValidateStoredDraftPrimarySwitchReceipt(authenticated, receipt) != nil ||
			competios.ValidateDraftPrimarySwitchReceiptAgainstDrafts(competios.MakePrimaryDraftCommand{
				CommandID:                receipt.CommandID,
				Principal:                authenticated,
				Target:                   receipt.Target,
				ExpectedAggregateVersion: receipt.ExpectedAggregateVersion,
			}, receipt, state.drafts[receipt.Target], previous) != nil {
			return competios.ErrInvalidDraft
		}
	}
	for key, result := range state.mutationResults {
		draft := state.drafts[key.draftID]
		if draft == nil || result.CommandID != key.commandID || competios.ValidateDraftMutationResult(draft, result) != nil {
			return competios.ErrInvalidDraft
		}
	}
	for slot, namespace := range state.scopedCommandNamespaces {
		principal := principalFromDraftSlot(slot)
		if namespace.Validate() != nil || !namespace.MatchesOwner(principal, slot.gameID) {
			return competios.ErrInvalidDraft
		}
		for _, id := range namespace.LegacyDraftIDs {
			draft, found := state.drafts[id]
			if !found ||
				(!owns(principal, draft) && !principal.Equal(draft.SourcePrincipal())) ||
				draft.GameID != slot.gameID {
				return competios.ErrInvalidDraft
			}
		}
	}
	for key, summary := range state.legacyScopedCommands {
		principal := principalFromDraftSlot(key.slot)
		namespace, sealed := state.scopedCommandNamespaces[key.slot]
		if !sealed || !validSealedScopedCommandNamespaceIdentity(namespace, principal, key.slot.gameID) ||
			summary.scope.CommandID != key.commandID || summary.scope.GameID != key.slot.gameID ||
			summary.scope.Validate() != nil {
			return competios.ErrInvalidDraft
		}
	}
	for key, command := range state.scopedCommands {
		if command.CommandID != key.commandID || command.GameID != key.slot.gameID || command.Validate() != nil {
			return competios.ErrInvalidDraft
		}
		if err := validateScopedCommandSource(state, key, command); err != nil {
			return competios.ErrInvalidDraft
		}
	}
	return nil
}

func validateScopedCommandSource(
	state repositoryState,
	key draftReceiptKey,
	command competios.DraftScopedCommand,
) error {
	matched := false
	if receipt, found := state.startReceipts[key]; found {
		scope, err := competios.DraftScopeFromCreationReceipt(command.GameID, receipt)
		if err != nil || !scope.Matches(command) {
			return competios.ErrInvalidDraft
		}
		matched = true
	}
	if receipt, found := state.primarySwitchReceipts[key]; found {
		scope, err := competios.DraftScopeFromPrimarySwitchReceipt(command.GameID, receipt)
		if err != nil || !scope.Matches(command) {
			return competios.ErrInvalidDraft
		}
		matched = true
	}
	if draft := state.drafts[command.Target]; draft != nil {
		if claim := draft.OwnershipClaim; claim != nil && claim.CommandID == key.commandID {
			scope, err := competios.DraftClaimAndSubmitScope(competios.DraftClaimAndSubmitCommand{
				CommandID:                claim.CommandID,
				Source:                   claim.Source,
				Target:                   claim.Target,
				DraftID:                  draft.ID,
				ExpectedAggregateVersion: claim.ExpectedAggregateVersion,
			}, draft)
			if err != nil || !scope.Matches(command) {
				return competios.ErrInvalidDraft
			}
			matched = true
		}
		if receipt, found := draft.CommandReceipts[key.commandID]; found && receipt.Action != "draft.relinquish-primary" {
			scope, err := competios.DraftScopeFromAggregateReceipt(command.GameID, receipt)
			if err != nil || !scope.Matches(command) {
				return competios.ErrInvalidDraft
			}
			matched = true
		}
	}
	if !matched {
		return competios.ErrInvalidDraft
	}
	return nil
}

// validateCompetitionSource proves the durable submission join before a
// draft-derived competition can be observed or changed. Ordinary legacy
// Create records have no source draft; deterministic draft competition IDs do.
func validateCompetitionSource(state repositoryState, competitionID competios.CompetitionID, competition *competios.Competition) error {
	draftID, linked := state.competitionSourceDrafts[competitionID]
	if !linked {
		if competios.IsDraftCompetitionID(competitionID) {
			return competios.ErrInvalidCompetition
		}
		return nil
	}
	if competios.ValidateDraftID(draftID) != nil {
		return competios.ErrInvalidCompetition
	}
	draft := state.drafts[draftID]
	if err := competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
		return competios.ErrInvalidCompetition
	}
	return nil
}

func validateStart(command competios.DraftOwnerStartOrResumeDraftCommand, now time.Time) error {
	if now.IsZero() {
		return competios.ErrInvalidDraftCommand
	}
	return competios.ValidateDraftOwnerStartOrResumeDraftCommand(command)
}

func validatePrincipalAndNow(principal competios.DraftOwner, now time.Time) error {
	if now.IsZero() || competios.ValidateDraftOwner(principal) != nil {
		return competios.ErrInvalidDraftCommand
	}
	return nil
}

func validateRead(principal competios.DraftOwner, draftID competios.DraftID, now time.Time) error {
	if validatePrincipalAndNow(principal, now) != nil || competios.ValidateDraftID(draftID) != nil {
		return competios.ErrInvalidDraftCommand
	}
	return nil
}

func startOutcome(draft *competios.Draft) competios.StartOrResumeDraftOutcome {
	return competios.DraftStartOutcomeFor(draft)
}

func validateReceiptTarget(command competios.DraftOwnerStartOrResumeDraftCommand, receipt competios.DraftCreationReceipt, drafts map[competios.DraftID]*competios.Draft) error {
	outcome := receipt.Receipt.Outcome
	draft := drafts[outcome.DraftID]
	if outcome.DraftID == "" || draft == nil ||
		!command.Principal.Equal(draft.SourcePrincipal()) ||
		draft.GameID != command.GameID || outcome.AggregateVersion > draft.AggregateVersion ||
		outcome.ContentRevision > draft.ContentRevision ||
		receipt.Receipt.ProcessedAt.Before(draft.CreatedAt) || outcome.ExpiresAt.After(draft.ExpiresAt) {
		return competios.ErrInvalidDraft
	}
	return nil
}

func validateReceipt(command competios.DraftOwnerStartOrResumeDraftCommand, receipt competios.DraftCreationReceipt, drafts map[competios.DraftID]*competios.Draft) error {
	if err := validateReceiptTarget(command, receipt, drafts); err != nil {
		return err
	}
	if competios.ValidateStoredDraftCreationReceiptForOwner(command.Principal, command.GameID, receipt) != nil {
		return competios.ErrInvalidDraft
	}
	draft := drafts[receipt.Receipt.Outcome.DraftID]
	_, action, err := competios.DraftCreationCommandFromReceipt(command.GameID, receipt)
	if err != nil {
		return err
	}
	if action == competios.DraftCreationActionAdditional {
		return competios.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft)
	}
	return competios.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft)
}

var _ competios.Repository = (*Repository)(nil)
var _ competios.DraftRepository = (*Repository)(nil)
var _ competios.MultiDraftRepository = (*Repository)(nil)
var _ competios.ProvisionalDraftRepository = (*Repository)(nil)
var _ competios.DraftCommandResultReader = (*Repository)(nil)
