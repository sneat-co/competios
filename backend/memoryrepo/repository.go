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
	_ context.Context,
	command competios.StartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	return r.startOrResumeDraftForOwner(competios.DraftOwnerStartOrResumeDraftCommand{
		CommandID:      command.CommandID,
		Principal:      competios.AuthenticatedDraftOwner(command.Principal),
		GameID:         command.GameID,
		RulesetVersion: command.RulesetVersion,
		DraftID:        command.DraftID,
	}, now)
}

func (r *Repository) StartOrResumeProvisionalDraft(
	_ context.Context,
	command competios.ProvisionalStartOrResumeDraftCommand,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	if competios.ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return r.startOrResumeDraftForOwner(command, now)
}

func (r *Repository) CreateAdditionalDraft(_ context.Context, command competios.CreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	return r.createAdditionalDraftForOwner(competios.DraftOwnerCreateAdditionalDraftCommand{
		CommandID: command.CommandID, Principal: competios.AuthenticatedDraftOwner(command.Principal),
		GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (r *Repository) CreateAdditionalProvisionalDraft(_ context.Context, command competios.ProvisionalCreateAdditionalDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if competios.ValidateProvisionalCreateAdditionalDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return r.createAdditionalDraftForOwner(command, now)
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

func owns(principal competios.DraftOwner, draft *competios.Draft) bool {
	return draft != nil && principal.Equal(draft.EffectivePrincipal())
}

func (r *Repository) GetDraft(
	_ context.Context,
	principal competios.DraftPrincipal,
	draftID competios.DraftID,
	now time.Time,
) (*competios.Draft, error) {
	return r.getDraftForOwner(competios.AuthenticatedDraftOwner(principal), draftID, now)
}

func (r *Repository) GetProvisionalDraft(
	_ context.Context,
	principal competios.DraftOwner,
	draftID competios.DraftID,
	now time.Time,
) (*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.getDraftForOwner(principal, draftID, now)
}

func (r *Repository) ListDrafts(
	_ context.Context,
	principal competios.DraftPrincipal,
	now time.Time,
) ([]*competios.Draft, error) {
	return r.listDraftsForOwner(competios.AuthenticatedDraftOwner(principal), now)
}

func (r *Repository) ListProvisionalDrafts(
	_ context.Context,
	principal competios.DraftOwner,
	now time.Time,
) ([]*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.listDraftsForOwner(principal, now)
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

// prepareScopedCommandNamespace snapshots the complete pre-command legacy set
// of an unsealed namespace, and the receipts its drafts already hold. It is
// intentionally pure: callers attach it to the first successful direct-ledger
// write only, so rejected/conflicting commands cannot seal a namespace
// accidentally. It returns nil for a namespace that is sealed.
func prepareScopedCommandNamespace(state repositoryState, principal competios.DraftOwner, direct competios.DraftScopedCommand) (*competios.DraftScopedCommandNamespace, map[draftReceiptKey]legacyScopedCommandSummary, error) {
	slot := draftSlot(principal, direct.GameID)
	if _, sealed := state.scopedCommandNamespaces[slot]; sealed {
		return nil, nil, nil
	}
	for key := range state.legacyScopedCommands {
		if key.slot == slot {
			return nil, nil, competios.ErrInvalidDraft
		}
	}
	drafts, err := collectOwnedGameDrafts(state, principal, direct.GameID)
	if err != nil {
		return nil, nil, err
	}
	if len(drafts) > competios.MaxSynchronousLegacyScopedCommandDrafts {
		return nil, nil, competios.ErrDraftMigrationRequired
	}
	ids := make([]competios.DraftID, len(drafts))
	summaries := make(map[draftReceiptKey]legacyScopedCommandSummary)
	for index, draft := range drafts {
		ids[index] = draft.ID
		for commandID, receipt := range draft.CommandReceipts {
			if commandID == direct.CommandID || receipt.Action == "draft.relinquish-primary" {
				continue
			}
			scope, err := competios.DraftScopeFromAggregateReceipt(direct.GameID, receipt)
			if err != nil {
				return nil, nil, competios.ErrInvalidDraft
			}
			key := draftReceiptKey{slot: slot, commandID: commandID}
			if existing, found := summaries[key]; found {
				existing.conflicting = existing.conflicting || !existing.scope.Matches(scope)
				summaries[key] = existing
				continue
			}
			summaries[key] = legacyScopedCommandSummary{scope: scope}
		}
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(principal, direct.GameID, ids)
	return &namespace, summaries, err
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
		if receipt.Receipt.CommandID != key.commandID ||
			validateReceipt(principalFromDraftSlot(key.slot), key.slot.gameID, receipt, state.drafts) != nil {
			return competios.ErrInvalidDraft
		}
	}
	for key, receipt := range state.primarySwitchReceipts {
		principal := principalFromDraftSlot(key.slot)
		authenticated, authErr := principal.AuthenticatedPrincipal()
		if authErr != nil {
			return competios.ErrInvalidDraft
		}
		previous, err := state.switchedFrom(receipt)
		if err != nil || receipt.CommandID != key.commandID ||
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

// validateReceipt proves that a stored creation receipt belongs to the owner
// and still describes the draft it created.
func validateReceipt(owner competios.DraftOwner, gameID string, receipt competios.DraftCreationReceipt, drafts map[competios.DraftID]*competios.Draft) error {
	outcome := receipt.Receipt.Outcome
	draft := drafts[outcome.DraftID]
	if draft == nil || !owner.Equal(draft.SourcePrincipal()) ||
		draft.GameID != gameID || outcome.AggregateVersion > draft.AggregateVersion ||
		outcome.ContentRevision > draft.ContentRevision ||
		receipt.Receipt.ProcessedAt.Before(draft.CreatedAt) || outcome.ExpiresAt.After(draft.ExpiresAt) ||
		competios.ValidateStoredDraftCreationReceiptForOwner(owner, gameID, receipt) != nil {
		return competios.ErrInvalidDraft
	}
	return competios.ValidateDraftCreationReceiptAgainstDraftForOwner(owner, gameID, receipt, draft)
}

// switchedFrom returns the draft that a primary switch relieved, or nil if the
// slot was empty.
func (state repositoryState) switchedFrom(receipt competios.DraftPrimarySwitchReceipt) (*competios.Draft, error) {
	id, err := competios.DraftPrimarySwitchPreviousDraftID(receipt)
	return state.drafts[id], err
}

var _ competios.Repository = (*Repository)(nil)
var _ competios.DraftRepository = (*Repository)(nil)
var _ competios.MultiDraftRepository = (*Repository)(nil)
var _ competios.ProvisionalDraftRepository = (*Repository)(nil)
var _ competios.DraftCommandResultReader = (*Repository)(nil)
