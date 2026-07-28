package memoryrepo

import (
	"context"
	"encoding/json"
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
	DraftFailureBeforeDraftWrite        DraftFailurePoint = "before-write:draft"
	DraftFailureBeforePrimarySlotWrite  DraftFailurePoint = "before-write:primary-slot"
	DraftFailureBeforeStartReceiptWrite DraftFailurePoint = "before-write:start-receipt"
	DraftFailureBeforeCompetitionWrite  DraftFailurePoint = "before-write:competition"
	DraftFailureBeforeCommit            DraftFailurePoint = "before-commit"
	DraftFailureResponseAfterCommit     DraftFailurePoint = "response-after-commit"
)

type DraftFailureHook func(DraftFailurePoint) error

type draftSlotKey struct {
	subject string
	spaceID matchups.SpaceID
	gameID  string
}

type draftReceiptKey struct {
	slot      draftSlotKey
	commandID string
}

type repositoryState struct {
	competitions            map[matchups.CompetitionID]*matchups.Competition
	drafts                  map[matchups.DraftID]*matchups.Draft
	competitionSourceDrafts map[matchups.CompetitionID]matchups.DraftID
	primaryDrafts           map[draftSlotKey]matchups.DraftID
	startReceipts           map[draftReceiptKey]matchups.DraftStartReceipt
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
			startReceipts:           make(map[draftReceiptKey]matchups.DraftStartReceipt),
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
	committed, err := matchups.CloneCompetition(candidate)
	if err != nil {
		return nil, err
	}
	r.state.competitions[competitionID] = committed
	return matchups.CloneCompetition(committed)
}

func (r *Repository) StartOrResumeDraft(
	_ context.Context,
	command matchups.StartOrResumeDraftCommand,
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
		if err := validateReceipt(matchups.StartOrResumeDraftCommand{
			CommandID: command.CommandID,
			Principal: command.Principal,
			GameID:    command.GameID,
		}, receipt, state.drafts); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		if err := matchups.ValidateDraftStartReceipt(command, receipt); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrCommandConflict
		}
		target := state.drafts[receipt.Outcome.DraftID]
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
		outcome := receipt.Outcome
		outcome.Replayed = true
		return outcome, nil
	}

	writes := make([]DraftFailurePoint, 0, 3)
	if existingID, exists := state.primaryDrafts[slot]; exists {
		draft, found := state.drafts[existingID]
		if !found || draft.Validate() != nil {
			return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
		}
		if draft.OwnerSubject != command.Principal.Subject || draft.OwnerSpaceID != command.Principal.SpaceID ||
			draft.GameID != command.GameID {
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
			return r.recordStartReceipt(state, canonicalCommand, slot, draft, now, writes)
		}
	}
	if existing, exists := state.drafts[command.DraftID]; exists && existing != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraft
	}
	draft, err := matchups.NewDraft(matchups.NewDraftInput{
		ID:             command.DraftID,
		OwnerSubject:   command.Principal.Subject,
		OwnerSpaceID:   command.Principal.SpaceID,
		GameID:         command.GameID,
		RulesetVersion: command.RulesetVersion,
		CreatedAt:      now.UTC(),
	})
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	state.drafts[draft.ID] = draft
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	state.primaryDrafts[slot] = draft.ID
	appendWrite(&writes, DraftFailureBeforePrimarySlotWrite)
	return r.recordStartReceipt(state, command, slot, draft, now, writes)
}

func (r *Repository) recordStartReceipt(
	state repositoryState,
	command matchups.StartOrResumeDraftCommand,
	slot draftSlotKey,
	draft *matchups.Draft,
	now time.Time,
	writes []DraftFailurePoint,
) (matchups.StartOrResumeDraftOutcome, error) {
	payload, err := startPayload(command)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	fingerprint, err := startFingerprint(command, payload)
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	outcome := startOutcome(draft)
	state.startReceipts[draftReceiptKey{slot: slot, commandID: command.CommandID}] = matchups.DraftStartReceipt{
		CommandID:        command.CommandID,
		Fingerprint:      fingerprint,
		CanonicalPayload: payload,
		Outcome:          outcome,
		ProcessedAt:      now.UTC(),
	}
	appendWrite(&writes, DraftFailureBeforeStartReceiptWrite)
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	return outcome, nil
}

func (r *Repository) GetDraft(
	_ context.Context,
	principal matchups.DraftPrincipal,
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
	if principal.Subject != draft.OwnerSubject || principal.SpaceID != draft.OwnerSpaceID {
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
	_ context.Context,
	principal matchups.DraftPrincipal,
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
		if draft.OwnerSubject != principal.Subject || draft.OwnerSpaceID != principal.SpaceID {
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
	return r.mutateDraft(command.Principal, command.Target, now, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.Update(command, now)
	})
}

func (r *Repository) AbandonDraft(
	_ context.Context,
	command matchups.DraftAbandonCommand,
	now time.Time,
) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(command.Principal, command.Target, now, func(draft *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return draft.Abandon(command, now)
	})
}

func (r *Repository) mutateDraft(
	principal matchups.DraftPrincipal,
	draftID matchups.DraftID,
	now time.Time,
	mutate func(*matchups.Draft) (matchups.DraftMutationOutcome, error),
) (matchups.DraftMutationOutcome, error) {
	if mutate == nil || validateRead(principal, draftID, now) != nil {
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
	if principal.Subject != draft.OwnerSubject || principal.SpaceID != draft.OwnerSpaceID {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 2)
	expired := expireDraft(state, draft, now, &writes)
	outcome, mutationErr := mutate(draft)
	if mutationErr != nil {
		if expired {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftMutationOutcome{}, err
			}
		}
		return matchups.DraftMutationOutcome{}, mutationErr
	}
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	if draft.State != matchups.DraftStateActive {
		clearPrimarySlot(state, draft, &writes)
	}
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	return outcome, nil
}

func (r *Repository) SubmitDraft(
	_ context.Context,
	command matchups.DraftSubmitCommand,
	now time.Time,
) (matchups.DraftSubmissionOutcome, error) {
	if validateRead(command.Principal, command.Target, now) != nil {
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
	if command.Principal.Subject != draft.OwnerSubject || command.Principal.SpaceID != draft.OwnerSpaceID {
		return matchups.DraftSubmissionOutcome{}, matchups.ErrDraftNotFound
	}
	writes := make([]DraftFailurePoint, 0, 3)
	expired := expireDraft(state, draft, now, &writes)
	submission, submitErr := draft.Submit(command, now)
	if submitErr != nil {
		if expired {
			if err := r.commitDraftState(state, writes); err != nil {
				return matchups.DraftSubmissionOutcome{}, err
			}
		}
		return matchups.DraftSubmissionOutcome{}, submitErr
	}
	competitionID := submission.Outcome.CompetitionID
	if existing, exists := state.competitions[competitionID]; exists {
		if matchups.ValidateCompetitionMatchesSubmittedDraft(draft, existing) != nil {
			return matchups.DraftSubmissionOutcome{}, matchups.ErrInvalidCompetition
		}
		if submission.Outcome.Replayed {
			return matchups.DraftSubmissionOutcome{
				Replayed:      true,
				Draft:         submission.Outcome,
				CompetitionID: competitionID,
			}, nil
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
	state.competitions[competition.ID] = competition
	state.competitionSourceDrafts[competition.ID] = draft.ID
	appendWrite(&writes, DraftFailureBeforeDraftWrite)
	appendWrite(&writes, DraftFailureBeforeCompetitionWrite)
	clearPrimarySlot(state, draft, &writes)
	if err := r.commitDraftState(state, writes); err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	return matchups.DraftSubmissionOutcome{
		Draft:         submission.Outcome,
		CompetitionID: competition.ID,
	}, nil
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

func draftSlot(principal matchups.DraftPrincipal, gameID string) draftSlotKey {
	return draftSlotKey{subject: principal.Subject, spaceID: principal.SpaceID, gameID: gameID}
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
	slot := draftSlot(matchups.DraftPrincipal{Subject: draft.OwnerSubject, SpaceID: draft.OwnerSpaceID}, draft.GameID)
	if state.primaryDrafts[slot] == draft.ID {
		delete(state.primaryDrafts, slot)
		appendWrite(writes, DraftFailureBeforePrimarySlotWrite)
	}
}

func appendWrite(writes *[]DraftFailurePoint, point DraftFailurePoint) {
	for _, existing := range *writes {
		if existing == point {
			return
		}
	}
	*writes = append(*writes, point)
}

func cloneState(source repositoryState) (repositoryState, error) {
	state := repositoryState{
		competitions:            make(map[matchups.CompetitionID]*matchups.Competition, len(source.competitions)),
		drafts:                  make(map[matchups.DraftID]*matchups.Draft, len(source.drafts)),
		competitionSourceDrafts: make(map[matchups.CompetitionID]matchups.DraftID, len(source.competitionSourceDrafts)),
		primaryDrafts:           make(map[draftSlotKey]matchups.DraftID, len(source.primaryDrafts)),
		startReceipts:           make(map[draftReceiptKey]matchups.DraftStartReceipt, len(source.startReceipts)),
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
		receipt.CanonicalPayload = append(receipt.CanonicalPayload[:0:0], receipt.CanonicalPayload...)
		state.startReceipts[key] = receipt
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
			slot != draftSlot(matchups.DraftPrincipal{Subject: draft.OwnerSubject, SpaceID: draft.OwnerSpaceID}, draft.GameID) {
			return matchups.ErrInvalidDraft
		}
	}
	for key, receipt := range state.startReceipts {
		command := matchups.StartOrResumeDraftCommand{
			CommandID: key.commandID,
			Principal: matchups.DraftPrincipal{Subject: key.slot.subject, SpaceID: key.slot.spaceID},
			GameID:    key.slot.gameID,
		}
		if receipt.CommandID != key.commandID || receipt.Outcome.DraftID == "" ||
			validateReceipt(command, receipt, state.drafts) != nil {
			return matchups.ErrInvalidDraft
		}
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

func validateStart(command matchups.StartOrResumeDraftCommand, now time.Time) error {
	if now.IsZero() {
		return matchups.ErrInvalidDraftCommand
	}
	return matchups.ValidateStartOrResumeDraftCommand(command)
}

func validatePrincipalAndNow(principal matchups.DraftPrincipal, now time.Time) error {
	if now.IsZero() || matchups.ValidateDraftPrincipal(principal) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

func validateRead(principal matchups.DraftPrincipal, draftID matchups.DraftID, now time.Time) error {
	if validatePrincipalAndNow(principal, now) != nil || matchups.ValidateDraftID(draftID) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

// The domain keeps start receipt hashing private to avoid exposing a generic
// receipt map. These helpers use the same canonical wire representation.
func startPayload(command matchups.StartOrResumeDraftCommand) ([]byte, error) {
	if command.CommandID == "" {
		return nil, matchups.ErrInvalidDraftCommand
	}
	return jsonMarshal(struct {
		DraftID        matchups.DraftID `json:"draftID"`
		RulesetVersion string           `json:"rulesetVersion"`
	}{command.DraftID, command.RulesetVersion})
}

func startFingerprint(command matchups.StartOrResumeDraftCommand, payload []byte) (string, error) {
	return matchups.StartOrResumeDraftFingerprint(command, payload)
}

func startOutcome(draft *matchups.Draft) matchups.StartOrResumeDraftOutcome {
	return matchups.StartOrResumeDraftOutcome{
		DraftID:          draft.ID,
		AggregateVersion: draft.AggregateVersion,
		ContentRevision:  draft.ContentRevision,
		ExpiresAt:        draft.ExpiresAt,
	}
}

func validateReceiptTarget(command matchups.StartOrResumeDraftCommand, receipt matchups.DraftStartReceipt, drafts map[matchups.DraftID]*matchups.Draft) error {
	draft := drafts[receipt.Outcome.DraftID]
	if receipt.Outcome.DraftID == "" || draft == nil ||
		draft.OwnerSubject != command.Principal.Subject || draft.OwnerSpaceID != command.Principal.SpaceID ||
		draft.GameID != command.GameID || receipt.Outcome.AggregateVersion > draft.AggregateVersion ||
		receipt.Outcome.ContentRevision > draft.ContentRevision ||
		receipt.ProcessedAt.Before(draft.CreatedAt) || receipt.Outcome.ExpiresAt.After(draft.ExpiresAt) {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func validateReceipt(command matchups.StartOrResumeDraftCommand, receipt matchups.DraftStartReceipt, drafts map[matchups.DraftID]*matchups.Draft) error {
	if err := validateReceiptTarget(command, receipt, drafts); err != nil {
		return err
	}
	return matchups.ValidateStoredDraftStartReceipt(command.Principal, command.GameID, receipt)
}

func jsonMarshal(value any) ([]byte, error) {
	// Kept as a small wrapper so receipt construction remains visibly canonical.
	return json.Marshal(value)
}

var _ matchups.Repository = (*Repository)(nil)
var _ matchups.DraftRepository = (*Repository)(nil)
