package competios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

const (
	draftActionUpdate            = "draft.update"
	draftActionAbandon           = "draft.abandon"
	draftActionSubmit            = "draft.submit"
	draftActionMakePrimary       = "draft.make-primary"
	draftActionRelinquishPrimary = "draft.relinquish-primary"
)

type draftPrimaryPayload struct {
	// Empty means there was no active prior primary: an expired or missing slot
	// is replaced atomically by the active target.
	OtherDraftID DraftID `json:"otherDraftID,omitempty"`
}

type draftCommandEnvelope struct {
	PrincipalSubject         string          `json:"principalSubject"`
	SpaceID                  SpaceID         `json:"spaceID"`
	OwnerKind                DraftOwnerKind  `json:"ownerKind,omitempty"`
	ContextRef               string          `json:"contextRef,omitempty"`
	Action                   string          `json:"action"`
	Target                   DraftID         `json:"target"`
	ExpectedAggregateVersion int64           `json:"expectedAggregateVersion"`
	Payload                  json.RawMessage `json:"payload"`
}

// DraftCommandFingerprint deliberately includes the trusted caller context,
// target and version in addition to the action and canonical payload. This is
// stronger than the competition aggregate's historical payload-only hash.
func DraftCommandFingerprint(principal DraftPrincipal, action string, target DraftID, expectedVersion int64, payload any) (string, error) {
	return DraftOwnerCommandFingerprint(AuthenticatedDraftOwner(principal), action, target, expectedVersion, payload)
}

// DraftOwnerCommandFingerprint is the additive M3 owner-aware fingerprint
// helper. Authenticated callers retain DraftCommandFingerprint's released
// DraftPrincipal signature and byte-for-byte envelope.
func DraftOwnerCommandFingerprint(principal DraftOwner, action string, target DraftID, expectedVersion int64, payload any) (string, error) {
	if ValidateDraftOwner(principal) != nil || action == "" ||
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

func draftCommandFingerprintFromCanonical(principal DraftOwner, action string, target DraftID, expectedVersion int64, canonicalPayload json.RawMessage) (string, error) {
	return draftFingerprint(draftCommandEnvelope{
		PrincipalSubject:         principal.Subject,
		SpaceID:                  principal.SpaceID,
		OwnerKind:                persistedDraftOwnerKind(principal),
		ContextRef:               principal.ContextRef,
		Action:                   action,
		Target:                   target,
		ExpectedAggregateVersion: expectedVersion,
		Payload:                  canonicalPayload,
	})
}

// draftFingerprint fails only for an envelope whose payload is not JSON. No
// receipt or scope with the empty fingerprint is valid, so callers that check
// one of those next may ignore the error.
func draftFingerprint(envelope any) (string, error) {
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// draftCommand is one command on an existing Draft by the owner who created it.
type draftCommand struct {
	id              string
	owner           DraftOwner
	target          DraftID
	expectedVersion int64
	action          string
	payload         any
}

// execute runs a command once: it answers a repeated command from its receipt,
// and otherwise lets change edit the active Draft at the version that the caller
// saw, and records what came of it. A failed command changes nothing, except
// that a Draft whose time is up expires.
func (d *Draft) execute(command draftCommand, now time.Time, change func() error) (DraftMutationOutcome, error) {
	// Authorisation must precede every lifecycle mutation. A caller that cannot
	// see a draft cannot use an expiry boundary to mutate it.
	if d == nil || !command.owner.Equal(d.SourcePrincipal()) {
		return DraftMutationOutcome{}, ErrDraftNotFound
	}
	if now.IsZero() || now.Before(d.CreatedAt) || now.Before(d.LastMutation) {
		return DraftMutationOutcome{}, ErrInvalidDraftCommand
	}
	if d.ExpireIfDue(now) || d.State == DraftStateExpired {
		return DraftMutationOutcome{}, ErrDraftExpired
	}
	payload, err := canonicalDraftPayload(command.payload)
	if err != nil || ValidateDraftOwner(command.owner) != nil || ValidateDraftCommandID(command.id) != nil ||
		ValidateDraftID(command.target) != nil || command.target != d.ID || command.expectedVersion < 1 {
		return DraftMutationOutcome{}, ErrInvalidDraftCommand
	}
	fingerprint, _ := draftCommandFingerprintFromCanonical(command.owner, command.action, command.target, command.expectedVersion, payload)
	// The fingerprint binds the action, the target and the version too.
	if previous, repeated := d.CommandReceipts[command.id]; repeated {
		if previous.Fingerprint != fingerprint {
			return DraftMutationOutcome{}, ErrCommandConflict
		}
		return replayDraftOutcome(previous.Outcome), nil
	}
	if err = d.checkExpectedVersion(command.expectedVersion); err != nil {
		return DraftMutationOutcome{}, err
	}
	if d.State != DraftStateActive {
		return DraftMutationOutcome{}, draftStateError(d.State)
	}
	if err = change(); err != nil {
		return DraftMutationOutcome{}, err
	}
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	outcome := d.mutationOutcome()
	if d.CommandReceipts == nil {
		d.CommandReceipts = make(map[string]DraftCommandReceipt)
	}
	d.CommandReceipts[command.id] = DraftCommandReceipt{
		CommandID:                command.id,
		Fingerprint:              fingerprint,
		Action:                   command.action,
		Target:                   command.target,
		ExpectedAggregateVersion: command.expectedVersion,
		CanonicalPayload:         payload,
		Outcome:                  outcome,
		ProcessedAt:              now.UTC(),
	}
	return outcome, nil
}

func (d *Draft) checkExpectedVersion(expected int64) error {
	if expected != d.AggregateVersion {
		return &DraftStaleVersionError{CurrentAggregateVersion: d.AggregateVersion}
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

func (d *Draft) outcomeSnapshot() *DraftOutcomeSnapshot {
	snapshot := &DraftOutcomeSnapshot{
		DraftID:          d.ID,
		GameID:           d.GameID,
		RulesetVersion:   d.RulesetVersion,
		Content:          d.Content,
		State:            d.State,
		CompetitionID:    d.CompetitionID,
		AggregateVersion: d.AggregateVersion,
		ContentRevision:  d.ContentRevision,
		CreatedAt:        d.CreatedAt,
		LastMutation:     d.LastMutation,
		ExpiresAt:        d.ExpiresAt,
	}
	snapshot.setOwner(d.EffectivePrincipal())
	return snapshot
}

func (s *DraftOutcomeSnapshot) setOwner(owner DraftOwner) {
	s.OwnerKind, s.OwnerSpaceID, s.OwnerContextRef = persistedDraftOwnerKind(owner), owner.SpaceID, owner.ContextRef
}

func (s *DraftOutcomeSnapshot) mutationOutcome() DraftMutationOutcome {
	return DraftMutationOutcome{
		DraftID:          s.DraftID,
		State:            s.State,
		CompetitionID:    s.CompetitionID,
		AggregateVersion: s.AggregateVersion,
		ContentRevision:  s.ContentRevision,
		ExpiresAt:        s.ExpiresAt,
	}
}

func sameMutationOutcome(left, right DraftMutationOutcome) bool {
	return left.DraftID == right.DraftID && left.State == right.State && left.CompetitionID == right.CompetitionID &&
		left.AggregateVersion == right.AggregateVersion && left.ContentRevision == right.ContentRevision &&
		left.ExpiresAt.Equal(right.ExpiresAt)
}

func sameStartOutcome(left, right StartOrResumeDraftOutcome) bool {
	return left.DraftID == right.DraftID && left.AggregateVersion == right.AggregateVersion &&
		left.ContentRevision == right.ContentRevision && left.ExpiresAt.Equal(right.ExpiresAt)
}

// competitionInput returns the terms of the Competition that this submitted
// version creates.
func (s *DraftOutcomeSnapshot) competitionInput() NewCompetitionInput {
	return NewCompetitionInput{
		ID:               s.CompetitionID,
		Name:             s.Content.Title,
		OwnerSpaceID:     s.OwnerSpaceID,
		GameID:           s.GameID,
		RulesetVersion:   s.RulesetVersion,
		ParticipantKind:  s.Content.ParticipantKind,
		Visibility:       s.Content.Visibility,
		EnrollmentPolicy: s.Content.EnrollmentPolicy,
		Format:           s.Content.Format,
		RosterPolicy:     s.Content.RosterPolicy,
		CreatedAt:        s.LastMutation.UTC(),
	}
}

// DraftOutcomeSnapshotAt reconstructs one immutable historical projection
// from genesis and the append-only command receipts. It is deliberately used
// for compatibility records that predate persisted response snapshots; callers
// must never substitute a later aggregate projection for that receipt.
func DraftOutcomeSnapshotAt(draft *Draft, version int64) (*DraftOutcomeSnapshot, error) {
	versions, err := draft.history()
	if err != nil || version < 1 || version > int64(len(versions)) {
		return nil, ErrInvalidDraft
	}
	return &versions[version-1], nil
}

// ReconstructDraftStartOutcomeSnapshot validates a start receipt's pinned
// version against a loaded aggregate and returns that historical projection.
// Snapshot-less Milestone 1 records are therefore safe to replay without
// projecting a later update, switch or submission.
func ReconstructDraftStartOutcomeSnapshot(draft *Draft, outcome StartOrResumeDraftOutcome) (*DraftOutcomeSnapshot, error) {
	snapshot, err := DraftOutcomeSnapshotAt(draft, outcome.AggregateVersion)
	if err != nil || !sameStartOutcome(outcome, StartOrResumeDraftOutcome{
		DraftID:          snapshot.DraftID,
		AggregateVersion: snapshot.AggregateVersion,
		ContentRevision:  snapshot.ContentRevision,
		ExpiresAt:        snapshot.ExpiresAt,
	}) {
		return nil, ErrInvalidDraft
	}
	return snapshot, nil
}

// createdCompetition is the immutable projection of the Competition that this
// submitted version created. It must never be replaced by that Competition's
// later lifecycle state.
func (s *DraftOutcomeSnapshot) createdCompetition() *CompetitionOutcomeSnapshot {
	return &CompetitionOutcomeSnapshot{
		CompetitionID:    s.CompetitionID,
		OwnerSpaceID:     s.OwnerSpaceID,
		AggregateVersion: 1,
		State:            CompetitionStatusEnrolling,
		Title:            s.Content.Title,
		GameID:           s.GameID,
		RulesetVersion:   s.RulesetVersion,
		ParticipantKind:  s.Content.ParticipantKind,
		Visibility:       s.Content.Visibility,
		EnrollmentPolicy: s.Content.EnrollmentPolicy,
		Format:           s.Content.Format,
	}
}

// submissionCommandID returns the only command that can have submitted a valid
// Draft: a claim, or the recorded submission.
func (d *Draft) submissionCommandID() string {
	if d.OwnershipClaim != nil {
		return d.OwnershipClaim.CommandID
	}
	commandID := ""
	for id, receipt := range d.CommandReceipts {
		if receipt.Action == draftActionSubmit {
			commandID = id
		}
	}
	return commandID
}

func replayDraftOutcome(outcome DraftMutationOutcome) DraftMutationOutcome {
	outcome.Replayed = true
	return outcome
}

func (d *Draft) Update(command DraftUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	return d.updateForOwner(
		command.CommandID,
		AuthenticatedDraftOwner(command.Principal),
		command.Target,
		command.ExpectedAggregateVersion,
		command.Patch,
		now,
	)
}

func (d *Draft) UpdateProvisional(command ProvisionalDraftUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return DraftMutationOutcome{}, ErrDraftNotFound
	}
	return d.updateForOwner(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, command.Patch, now)
}

func (d *Draft) updateForOwner(commandID string, owner DraftOwner, target DraftID, expectedVersion int64, patch DraftPatch, now time.Time) (DraftMutationOutcome, error) {
	command := draftCommand{id: commandID, owner: owner, target: target, expectedVersion: expectedVersion, action: draftActionUpdate, payload: patch}
	return d.execute(command, now, func() error {
		content := d.Content
		if err := applyDraftPatch(&content, patch); err != nil {
			return err
		}
		d.Content, d.ExpiresAt = content, now.UTC().Add(draftExpiry)
		return nil
	})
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
	return d.abandonForOwner(
		command.CommandID,
		AuthenticatedDraftOwner(command.Principal),
		command.Target,
		command.ExpectedAggregateVersion,
		now,
	)
}

func (d *Draft) AbandonProvisional(command ProvisionalDraftAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return DraftMutationOutcome{}, ErrDraftNotFound
	}
	return d.abandonForOwner(command.CommandID, command.Principal, command.Target, command.ExpectedAggregateVersion, now)
}

func (d *Draft) abandonForOwner(commandID string, owner DraftOwner, target DraftID, expectedVersion int64, now time.Time) (DraftMutationOutcome, error) {
	command := draftCommand{id: commandID, owner: owner, target: target, expectedVersion: expectedVersion, action: draftActionAbandon, payload: struct{}{}}
	return d.execute(command, now, func() error {
		d.State = DraftStateAbandoned
		return nil
	})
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
	versions, err := d.history()
	if err != nil {
		return NewCompetitionInput{}, err
	}
	submitted := versions[len(versions)-1].next(DraftStateSubmitted)
	submitted.LastMutation = now
	input := submitted.competitionInput()
	if _, err = NewCompetition(input); err != nil {
		return NewCompetitionInput{}, err
	}
	return input, nil
}

func (d *Draft) Submit(command DraftSubmitCommand, now time.Time) (DraftSubmission, error) {
	var input NewCompetitionInput
	outcome, err := d.execute(draftCommand{
		id: command.CommandID, owner: AuthenticatedDraftOwner(command.Principal), target: command.Target,
		expectedVersion: command.ExpectedAggregateVersion, action: draftActionSubmit, payload: struct{}{},
	}, now, func() (err error) {
		if input, err = d.PrepareSubmission(now); err == nil {
			d.State, d.CompetitionID = DraftStateSubmitted, input.ID
		}
		return err
	})
	return DraftSubmission{Outcome: outcome, CompetitionInput: input}, err
}

func competitionOutcomeSnapshot(competition *Competition) *CompetitionOutcomeSnapshot {
	return &CompetitionOutcomeSnapshot{
		CompetitionID:    competition.ID,
		OwnerSpaceID:     competition.OwnerSpaceID,
		AggregateVersion: competition.Version,
		State:            competition.Status,
		Title:            competition.Name,
		GameID:           competition.GameID,
		RulesetVersion:   competition.RulesetVersion,
		ParticipantKind:  competition.ParticipantKind,
		Visibility:       competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy,
		Format:           competition.Format,
		EnrolledCount:    len(competition.Entries),
		WaitlistedCount:  len(competition.Waitlist),
	}
}

// RecordPrimarySwitch records either side of an already-authorised atomic slot
// switch. Repository code owns loading both aggregates and the slot; keeping
// the receipt in each aggregate makes both projection-visible version bumps
// reconstructible and replay-safe.
func (d *Draft) RecordPrimarySwitch(commandID string, principal DraftPrincipal, expectedVersion int64, action string, other DraftID, now time.Time) (DraftMutationOutcome, error) {
	return d.RecordPrimarySwitchForOwner(
		commandID,
		AuthenticatedDraftOwner(principal),
		expectedVersion,
		action,
		other,
		now,
	)
}

func (d *Draft) RecordPrimarySwitchForOwner(commandID string, principal DraftOwner, expectedVersion int64, action string, other DraftID, now time.Time) (DraftMutationOutcome, error) {
	if action != draftActionMakePrimary && action != draftActionRelinquishPrimary {
		return DraftMutationOutcome{}, ErrInvalidDraftCommand
	}
	command := draftCommand{id: commandID, owner: principal, target: d.ID, expectedVersion: expectedVersion, action: action, payload: draftPrimaryPayload{OtherDraftID: other}}
	return d.execute(command, now, func() error {
		if !validPrimarySwitch(action, d.ID, other) {
			return ErrInvalidDraft
		}
		d.ExpiresAt = now.UTC().Add(draftExpiry)
		return nil
	})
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
