package matchups

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

const (
	draftActionUpdate  = "draft.update"
	draftActionAbandon = "draft.abandon"
	draftActionSubmit  = "draft.submit"
)

type draftCommandEnvelope struct {
	PrincipalSubject         string          `json:"principalSubject"`
	SpaceID                  SpaceID         `json:"spaceID"`
	Action                   string          `json:"action"`
	Target                   DraftID         `json:"target"`
	ExpectedAggregateVersion int64           `json:"expectedAggregateVersion"`
	Payload                  json.RawMessage `json:"payload"`
}

// DraftCommandFingerprint deliberately includes the trusted caller context,
// target and version in addition to the action and canonical payload. This is
// stronger than the competition aggregate's historical payload-only hash.
func DraftCommandFingerprint(principal DraftPrincipal, action string, target DraftID, expectedVersion int64, payload any) (string, error) {
	if ValidateDraftPrincipal(principal) != nil || action == "" ||
		ValidateDraftID(target) != nil || expectedVersion < 1 {
		return "", ErrInvalidDraftCommand
	}
	canonicalPayload, err := canonicalDraftPayload(payload)
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
	return draftCommandFingerprintFromCanonical(principal, action, target, expectedVersion, canonicalPayload)
}

func canonicalDraftPayload(payload any) (json.RawMessage, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInvalidDraftCommand
	}
	return json.RawMessage(encoded), nil
}

func draftCommandFingerprintFromCanonical(principal DraftPrincipal, action string, target DraftID, expectedVersion int64, canonicalPayload json.RawMessage) (string, error) {
	envelope, err := json.Marshal(draftCommandEnvelope{
		PrincipalSubject:         principal.Subject,
		SpaceID:                  principal.SpaceID,
		Action:                   action,
		Target:                   target,
		ExpectedAggregateVersion: expectedVersion,
		Payload:                  canonicalPayload,
	})
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
	sum := sha256.Sum256(envelope)
	return hex.EncodeToString(sum[:]), nil
}

func (d *Draft) checkDraftCommand(commandID string, principal DraftPrincipal, target DraftID, expectedVersion int64, action string, payload any, now time.Time) (string, json.RawMessage, *DraftCommandReceipt, error) {
	if d == nil {
		return "", nil, nil, ErrDraftNotFound
	}
	if now.IsZero() {
		return "", nil, nil, ErrInvalidDraftCommand
	}
	// Authorisation must precede every lifecycle mutation. A caller that cannot
	// see a draft cannot use an expiry boundary to mutate it.
	if principal.Subject != d.OwnerSubject || principal.SpaceID != d.OwnerSpaceID {
		return "", nil, nil, ErrDraftNotFound
	}
	if now.Before(d.CreatedAt) || now.Before(d.LastMutation) {
		return "", nil, nil, ErrInvalidDraftCommand
	}
	expiredNow := d.ExpireIfDue(now)
	if expiredNow || d.State == DraftStateExpired {
		return "", nil, nil, ErrDraftExpired
	}
	if ValidateDraftPrincipal(principal) != nil || ValidateDraftCommandID(commandID) != nil || ValidateDraftID(target) != nil ||
		target != d.ID || expectedVersion < 1 {
		return "", nil, nil, ErrInvalidDraftCommand
	}
	canonicalPayload, err := canonicalDraftPayload(payload)
	if err != nil {
		return "", nil, nil, err
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(principal, action, target, expectedVersion, canonicalPayload)
	if err != nil {
		return "", nil, nil, err
	}
	if previous, ok := d.CommandReceipts[commandID]; ok {
		if previous.Fingerprint != fingerprint || previous.Action != action || previous.Target != target ||
			previous.ExpectedAggregateVersion != expectedVersion {
			return "", nil, nil, ErrCommandConflict
		}
		replay := previous
		return fingerprint, canonicalPayload, &replay, nil
	}
	return fingerprint, canonicalPayload, nil, nil
}

func (d *Draft) checkExpectedVersion(expected int64) error {
	if expected != d.AggregateVersion {
		return &DraftStaleVersionError{CurrentAggregateVersion: d.AggregateVersion}
	}
	return nil
}

func (d *Draft) recordDraftCommand(commandID, fingerprint, action string, target DraftID, expectedVersion int64, canonicalPayload json.RawMessage, outcome DraftMutationOutcome, now time.Time) error {
	if ValidateDraftCommandID(commandID) != nil || !validCommandHash(fingerprint) ||
		ValidateDraftID(target) != nil || target != d.ID || expectedVersion < 1 ||
		len(canonicalPayload) == 0 || !json.Valid(canonicalPayload) {
		return ErrInvalidDraftCommand
	}
	if d.CommandReceipts == nil {
		d.CommandReceipts = make(map[string]DraftCommandReceipt)
	}
	d.CommandReceipts[commandID] = DraftCommandReceipt{
		CommandID:                commandID,
		Fingerprint:              fingerprint,
		Action:                   action,
		Target:                   target,
		ExpectedAggregateVersion: expectedVersion,
		CanonicalPayload:         append(json.RawMessage(nil), canonicalPayload...),
		Outcome:                  outcome,
		ProcessedAt:              now.UTC(),
	}
	return nil
}

func (d *Draft) mutationOutcome() DraftMutationOutcome {
	return DraftMutationOutcome{
		DraftID:          d.ID,
		State:            d.State,
		CompetitionID:    d.CompetitionID,
		AggregateVersion: d.AggregateVersion,
		ContentRevision:  d.ContentRevision,
		ExpiresAt:        d.ExpiresAt,
	}
}

func replayDraftOutcome(receipt *DraftCommandReceipt) DraftMutationOutcome {
	outcome := receipt.Outcome
	outcome.Replayed = true
	return outcome
}

func (d *Draft) Update(command DraftUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionUpdate, command.Patch, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if err := d.checkExpectedVersion(command.ExpectedAggregateVersion); err != nil {
		return DraftMutationOutcome{}, err
	}
	if d.State != DraftStateActive {
		return DraftMutationOutcome{}, draftStateError(d.State)
	}
	content := d.Content
	if err := applyDraftPatch(&content, command.Patch); err != nil {
		return DraftMutationOutcome{}, err
	}
	d.Content = content
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	d.ExpiresAt = d.LastMutation.Add(draftExpiry)
	outcome := d.mutationOutcome()
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionUpdate, command.Target, command.ExpectedAggregateVersion, canonicalPayload, outcome, now); err != nil {
		return DraftMutationOutcome{}, err
	}
	return outcome, nil
}

func UpdateDraft(draft *Draft, command DraftUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	return draft.Update(command, now)
}

func applyDraftPatch(content *DraftContent, patch DraftPatch) error {
	if patch.EconomicMode != nil {
		if *patch.EconomicMode != EconomicModeFree {
			return ErrEconomicModeUnavailable
		}
		return ErrInvalidDraft
	}
	if patch.ParticipantKind != nil || patch.Format != nil || patch.RosterPolicy != nil ||
		patch.SeedingPolicy != nil || patch.SchedulingPolicy != nil {
		return ErrInvalidDraft
	}
	if patch.Title == nil && patch.Visibility == nil && patch.EnrollmentPolicy == nil {
		return ErrInvalidDraft
	}
	if patch.Title != nil {
		content.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.Visibility != nil {
		content.Visibility = *patch.Visibility
	}
	if patch.EnrollmentPolicy != nil {
		content.EnrollmentPolicy = *patch.EnrollmentPolicy
	}
	return validateDraftContent(*content)
}

func (d *Draft) Abandon(command DraftAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionAbandon, struct{}{}, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if err := d.checkExpectedVersion(command.ExpectedAggregateVersion); err != nil {
		return DraftMutationOutcome{}, err
	}
	if d.State != DraftStateActive {
		return DraftMutationOutcome{}, draftStateError(d.State)
	}
	d.State = DraftStateAbandoned
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	outcome := d.mutationOutcome()
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionAbandon, command.Target, command.ExpectedAggregateVersion, canonicalPayload, outcome, now); err != nil {
		return DraftMutationOutcome{}, err
	}
	return outcome, nil
}

func AbandonDraft(draft *Draft, command DraftAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	return draft.Abandon(command, now)
}

func (d *Draft) PrepareSubmission(now time.Time) (NewCompetitionInput, error) {
	if d == nil {
		return NewCompetitionInput{}, ErrDraftNotFound
	}
	d.ExpireIfDue(now)
	if d.State != DraftStateActive {
		return NewCompetitionInput{}, draftStateError(d.State)
	}
	if err := d.Validate(); err != nil {
		return NewCompetitionInput{}, err
	}
	input := NewCompetitionInput{
		ID:               DraftCompetitionID(d.ID),
		Name:             d.Content.Title,
		OwnerSpaceID:     d.OwnerSpaceID,
		GameID:           d.GameID,
		RulesetVersion:   d.RulesetVersion,
		ParticipantKind:  d.Content.ParticipantKind,
		Visibility:       d.Content.Visibility,
		EnrollmentPolicy: d.Content.EnrollmentPolicy,
		Format:           d.Content.Format,
		RosterPolicy:     d.Content.RosterPolicy,
		CreatedAt:        now.UTC(),
	}
	if _, err := NewCompetition(input); err != nil {
		return NewCompetitionInput{}, err
	}
	return input, nil
}

func (d *Draft) Submit(command DraftSubmitCommand, now time.Time) (DraftSubmission, error) {
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionSubmit, struct{}{}, now)
	if err != nil {
		return DraftSubmission{}, err
	}
	if receipt != nil {
		return DraftSubmission{Outcome: replayDraftOutcome(receipt)}, nil
	}
	if err := d.checkExpectedVersion(command.ExpectedAggregateVersion); err != nil {
		return DraftSubmission{}, err
	}
	if d.State != DraftStateActive {
		return DraftSubmission{}, draftStateError(d.State)
	}
	input, err := d.PrepareSubmission(now)
	if err != nil {
		return DraftSubmission{}, err
	}
	d.State = DraftStateSubmitted
	d.CompetitionID = input.ID
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	outcome := d.mutationOutcome()
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionSubmit, command.Target, command.ExpectedAggregateVersion, canonicalPayload, outcome, now); err != nil {
		return DraftSubmission{}, err
	}
	return DraftSubmission{Outcome: outcome, CompetitionInput: input}, nil
}

func SubmitDraft(draft *Draft, command DraftSubmitCommand, now time.Time) (DraftSubmission, error) {
	return draft.Submit(command, now)
}

func draftStateError(state DraftState) error {
	if state == DraftStateExpired {
		return ErrDraftExpired
	}
	if state == DraftStateSubmitted || state == DraftStateAbandoned {
		return ErrDraftClosed
	}
	return ErrInvalidDraft
}
