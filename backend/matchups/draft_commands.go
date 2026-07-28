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
	if principal.Subject == "" || principal.SpaceID == "" || action == "" || target == "" || expectedVersion < 1 {
		return "", ErrInvalidDraftCommand
	}
	canonicalPayload, err := json.Marshal(payload)
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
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

func (d *Draft) checkDraftCommand(commandID string, principal DraftPrincipal, target DraftID, expectedVersion int64, action string, payload any, now time.Time) (string, *DraftCommandReceipt, error) {
	// Authorisation must precede replay, conflict and stale-version details.
	if d == nil || principal.Subject != d.OwnerSubject || principal.SpaceID != d.OwnerSpaceID {
		return "", nil, ErrDraftNotFound
	}
	if commandID == "" || target == "" || target != d.ID || expectedVersion < 1 || now.IsZero() {
		return "", nil, ErrInvalidDraftCommand
	}
	fingerprint, err := DraftCommandFingerprint(principal, action, target, expectedVersion, payload)
	if err != nil {
		return "", nil, err
	}
	if previous, ok := d.CommandReceipts[commandID]; ok {
		if previous.Fingerprint != fingerprint || previous.Action != action || previous.Target != target ||
			previous.ExpectedAggregateVersion != expectedVersion {
			return "", nil, ErrCommandConflict
		}
		replay := previous
		return fingerprint, &replay, nil
	}
	return fingerprint, nil, nil
}

func (d *Draft) checkExpectedVersion(expected int64) error {
	if expected != d.AggregateVersion {
		return &DraftStaleVersionError{CurrentAggregateVersion: d.AggregateVersion}
	}
	return nil
}

func (d *Draft) recordDraftCommand(commandID, fingerprint, action string, target DraftID, expectedVersion int64, outcome DraftMutationOutcome, now time.Time) error {
	if commandID == "" || fingerprint == "" || target != d.ID || expectedVersion < 1 {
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
	fingerprint, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionUpdate, command.Patch, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if d.ExpireIfDue(now) {
		return DraftMutationOutcome{}, ErrDraftExpired
	}
	if d.State == DraftStateExpired {
		return DraftMutationOutcome{}, ErrDraftExpired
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
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionUpdate, command.Target, command.ExpectedAggregateVersion, outcome, now); err != nil {
		return DraftMutationOutcome{}, err
	}
	return outcome, nil
}

func UpdateDraft(draft *Draft, command DraftUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	return draft.Update(command, now)
}

func applyDraftPatch(content *DraftContent, patch DraftPatch) error {
	if patch.Title != nil {
		content.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.ParticipantKind != nil {
		content.ParticipantKind = *patch.ParticipantKind
	}
	if patch.Visibility != nil {
		content.Visibility = *patch.Visibility
	}
	if patch.EnrollmentPolicy != nil {
		content.EnrollmentPolicy = *patch.EnrollmentPolicy
	}
	if patch.Format != nil {
		content.Format = *patch.Format
	}
	if patch.RosterPolicy != nil {
		content.RosterPolicy = *patch.RosterPolicy
	}
	if patch.SeedingPolicy != nil {
		content.SeedingPolicy = *patch.SeedingPolicy
	}
	if patch.SchedulingPolicy != nil {
		content.SchedulingPolicy = *patch.SchedulingPolicy
	}
	if patch.EconomicMode != nil {
		content.EconomicMode = *patch.EconomicMode
	}
	return validateDraftContent(*content)
}

func (d *Draft) Abandon(command DraftAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	fingerprint, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionAbandon, struct{}{}, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if d.ExpireIfDue(now) {
		return DraftMutationOutcome{}, ErrDraftExpired
	}
	if d.State == DraftStateExpired {
		return DraftMutationOutcome{}, ErrDraftExpired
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
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionAbandon, command.Target, command.ExpectedAggregateVersion, outcome, now); err != nil {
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
	fingerprint, receipt, err := d.checkDraftCommand(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, draftActionSubmit, struct{}{}, now)
	if err != nil {
		return DraftSubmission{}, err
	}
	if receipt != nil {
		return DraftSubmission{Outcome: replayDraftOutcome(receipt)}, nil
	}
	if d.ExpireIfDue(now) {
		return DraftSubmission{}, ErrDraftExpired
	}
	if d.State == DraftStateExpired {
		return DraftSubmission{}, ErrDraftExpired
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
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionSubmit, command.Target, command.ExpectedAggregateVersion, outcome, now); err != nil {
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
