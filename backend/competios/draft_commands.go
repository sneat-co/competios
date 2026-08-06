package competios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"sort"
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
	if ValidateDraftPrincipal(principal) != nil {
		return "", ErrInvalidDraftCommand
	}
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
	envelope, err := json.Marshal(draftCommandEnvelope{
		PrincipalSubject:         principal.Subject,
		SpaceID:                  principal.SpaceID,
		OwnerKind:                persistedDraftOwnerKind(principal),
		ContextRef:               principal.ContextRef,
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

func (d *Draft) checkDraftCommand(commandID string, principal DraftOwner, target DraftID, expectedVersion int64, action string, payload any, now time.Time) (string, json.RawMessage, *DraftCommandReceipt, error) {
	if d == nil {
		return "", nil, nil, ErrDraftNotFound
	}
	if now.IsZero() {
		return "", nil, nil, ErrInvalidDraftCommand
	}
	// Authorisation must precede every lifecycle mutation. A caller that cannot
	// see a draft cannot use an expiry boundary to mutate it.
	if !principal.Equal(d.SourcePrincipal()) {
		return "", nil, nil, ErrDraftNotFound
	}
	if now.Before(d.CreatedAt) || now.Before(d.LastMutation) {
		return "", nil, nil, ErrInvalidDraftCommand
	}
	expiredNow := d.ExpireIfDue(now)
	if expiredNow || d.State == DraftStateExpired {
		return "", nil, nil, ErrDraftExpired
	}
	if ValidateDraftOwner(principal) != nil || ValidateDraftCommandID(commandID) != nil || ValidateDraftID(target) != nil ||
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
		Outcome:                  persistedDraftMutationOutcome(outcome),
		ProcessedAt:              now.UTC(),
	}
	return nil
}

// Snapshots are response data, not aggregate event payload. They are kept in
// additive command-result records so this released M1 outcome stays stable.
func persistedDraftMutationOutcome(outcome DraftMutationOutcome) DraftMutationOutcome {
	return CloneDraftMutationOutcome(outcome)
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
	if d == nil {
		return nil
	}
	owner := d.EffectivePrincipal()
	return &DraftOutcomeSnapshot{
		DraftID:          d.ID,
		OwnerKind:        persistedDraftOwnerKind(owner),
		OwnerSpaceID:     owner.SpaceID,
		OwnerContextRef:  owner.ContextRef,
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
}

func (d *Draft) outcomeSnapshotAt(version int64) (*DraftOutcomeSnapshot, error) {
	if d == nil || version < 1 || version > d.AggregateVersion {
		return nil, ErrInvalidDraft
	}
	content := d.Genesis.DefaultContent
	state := DraftStateActive
	competitionID := CompetitionID("")
	lastMutation := d.Genesis.CreatedAt
	expiresAt := d.Genesis.CreatedAt.Add(draftExpiry)
	if version == 1 {
		return d.snapshotFromHistoricalState(content, state, competitionID, 1, 1, lastMutation, expiresAt), nil
	}
	receipts := make([]DraftCommandReceipt, 0, len(d.CommandReceipts))
	for _, receipt := range d.CommandReceipts {
		receipts = append(receipts, receipt)
	}
	sort.Slice(receipts, func(i, j int) bool {
		return receipts[i].Outcome.AggregateVersion < receipts[j].Outcome.AggregateVersion
	})
	aggregateVersion, contentRevision := int64(1), int64(1)
	for _, receipt := range receipts {
		if receipt.ExpectedAggregateVersion != aggregateVersion || receipt.Outcome.AggregateVersion != aggregateVersion+1 ||
			receipt.Outcome.ContentRevision != contentRevision+1 {
			return nil, ErrInvalidDraft
		}
		switch receipt.Action {
		case draftActionUpdate:
			patch, err := decodeCanonicalDraftPatch(receipt.CanonicalPayload)
			if err != nil || applyDraftPatch(&content, patch) != nil {
				return nil, ErrInvalidDraft
			}
			lastMutation = receipt.ProcessedAt
			expiresAt = receipt.ProcessedAt.Add(draftExpiry)
		case draftActionAbandon:
			state = DraftStateAbandoned
			lastMutation = receipt.ProcessedAt
		case draftActionSubmit:
			state = DraftStateSubmitted
			competitionID = DraftCompetitionID(d.ID)
			lastMutation = receipt.ProcessedAt
		case draftActionMakePrimary, draftActionRelinquishPrimary:
			lastMutation = receipt.ProcessedAt
			expiresAt = receipt.ProcessedAt.Add(draftExpiry)
		default:
			return nil, ErrInvalidDraft
		}
		aggregateVersion++
		contentRevision++
		if aggregateVersion == version {
			return d.snapshotFromHistoricalState(content, state, competitionID, aggregateVersion, contentRevision, lastMutation, expiresAt), nil
		}
	}
	if d.OwnershipClaim != nil && version == aggregateVersion+1 {
		claim := d.OwnershipClaim
		if validateDraftOwnershipClaim(
			d,
			claim,
			content,
			aggregateVersion,
			contentRevision,
			lastMutation,
			expiresAt,
		) != nil {
			return nil, ErrInvalidDraft
		}
		return draftSnapshotForPrincipal(
			d,
			claim.Target,
			content,
			DraftStateSubmitted,
			DraftCompetitionID(d.ID),
			version,
			contentRevision+1,
			claim.ClaimedAt,
			expiresAt,
		), nil
	}
	if d.State == DraftStateExpired && version == aggregateVersion+1 {
		return d.snapshotFromHistoricalState(content, DraftStateExpired, competitionID, version, contentRevision+1, lastMutation, expiresAt), nil
	}
	return nil, ErrInvalidDraft
}

// DraftOutcomeSnapshotAt reconstructs one immutable historical projection
// from genesis and the append-only command receipts. It is deliberately used
// for compatibility records that predate persisted response snapshots; callers
// must never substitute a later aggregate projection for that receipt.
func DraftOutcomeSnapshotAt(draft *Draft, version int64) (*DraftOutcomeSnapshot, error) {
	return draft.outcomeSnapshotAt(version)
}

// ReconstructDraftStartOutcomeSnapshot validates a start receipt's pinned
// version against a loaded aggregate and returns that historical projection.
// Snapshot-less Milestone 1 records are therefore safe to replay without
// projecting a later update, switch or submission.
func ReconstructDraftStartOutcomeSnapshot(draft *Draft, outcome StartOrResumeDraftOutcome) (*DraftOutcomeSnapshot, error) {
	if draft == nil || draft.Validate() != nil || outcome.DraftID != draft.ID || outcome.AggregateVersion < 1 || outcome.ContentRevision < 1 || outcome.ExpiresAt.IsZero() {
		return nil, ErrInvalidDraft
	}
	snapshot, err := draft.outcomeSnapshotAt(outcome.AggregateVersion)
	if err != nil || snapshot.ContentRevision != outcome.ContentRevision || !snapshot.ExpiresAt.Equal(outcome.ExpiresAt) {
		return nil, ErrInvalidDraft
	}
	return snapshot, nil
}

// ReconstructDraftMutationOutcomeSnapshot applies the same history-pinned
// rule to aggregate-local receipts that predate stored response snapshots.
func ReconstructDraftMutationOutcomeSnapshot(draft *Draft, outcome DraftMutationOutcome) (*DraftOutcomeSnapshot, error) {
	if draft == nil || draft.Validate() != nil || outcome.DraftID != draft.ID || outcome.AggregateVersion < 1 || outcome.ContentRevision < 1 || outcome.ExpiresAt.IsZero() {
		return nil, ErrInvalidDraft
	}
	snapshot, err := draft.outcomeSnapshotAt(outcome.AggregateVersion)
	if err != nil || snapshot.State != outcome.State || snapshot.CompetitionID != outcome.CompetitionID ||
		snapshot.ContentRevision != outcome.ContentRevision || !snapshot.ExpiresAt.Equal(outcome.ExpiresAt) {
		return nil, ErrInvalidDraft
	}
	return snapshot, nil
}

// ReconstructDraftSubmissionCompetitionSnapshot rebuilds the immutable
// competition projection created by a historical submit receipt. It is the
// compatibility path for M1 receipts that predate CompetitionSnapshot and
// must never substitute the competition aggregate's later lifecycle state.
func ReconstructDraftSubmissionCompetitionSnapshot(draft *Draft, outcome DraftMutationOutcome) (*CompetitionOutcomeSnapshot, error) {
	draftSnapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, outcome)
	if err != nil || draftSnapshot.State != DraftStateSubmitted ||
		draftSnapshot.CompetitionID == "" || draftSnapshot.CompetitionID != outcome.CompetitionID {
		return nil, ErrInvalidDraft
	}
	if claim := draft.OwnershipClaim; claim != nil {
		if !reflect.DeepEqual(claim.Outcome, persistedDraftMutationOutcome(outcome)) ||
			!claim.ClaimedAt.Equal(draftSnapshot.LastMutation) {
			return nil, ErrInvalidDraft
		}
		input := NewCompetitionInput{
			ID:               draftSnapshot.CompetitionID,
			Name:             draftSnapshot.Content.Title,
			OwnerSpaceID:     claim.Target.SpaceID,
			GameID:           draftSnapshot.GameID,
			RulesetVersion:   draftSnapshot.RulesetVersion,
			ParticipantKind:  draftSnapshot.Content.ParticipantKind,
			Visibility:       draftSnapshot.Content.Visibility,
			EnrollmentPolicy: draftSnapshot.Content.EnrollmentPolicy,
			Format:           draftSnapshot.Content.Format,
			RosterPolicy:     draftSnapshot.Content.RosterPolicy,
			CreatedAt:        claim.ClaimedAt.UTC(),
		}
		competition, err := NewCompetitionFromDraftSubmission(input, claim.CommandID)
		if err != nil {
			return nil, ErrInvalidDraft
		}
		return competitionOutcomeSnapshot(competition), nil
	}
	var submitReceipt *DraftCommandReceipt
	for _, receipt := range draft.CommandReceipts {
		if receipt.Action != draftActionSubmit ||
			receipt.Outcome.AggregateVersion != outcome.AggregateVersion {
			continue
		}
		if submitReceipt != nil {
			return nil, ErrInvalidDraft
		}
		candidate := receipt
		submitReceipt = &candidate
	}
	if submitReceipt == nil || submitReceipt.Outcome.DraftID != outcome.DraftID ||
		submitReceipt.Outcome.State != outcome.State ||
		submitReceipt.Outcome.CompetitionID != outcome.CompetitionID ||
		submitReceipt.Outcome.AggregateVersion != outcome.AggregateVersion ||
		submitReceipt.Outcome.ContentRevision != outcome.ContentRevision ||
		!submitReceipt.Outcome.ExpiresAt.Equal(outcome.ExpiresAt) ||
		!submitReceipt.ProcessedAt.Equal(draftSnapshot.LastMutation) {
		return nil, ErrInvalidDraft
	}
	input := NewCompetitionInput{
		ID:               draftSnapshot.CompetitionID,
		Name:             draftSnapshot.Content.Title,
		OwnerSpaceID:     draftSnapshot.OwnerSpaceID,
		GameID:           draftSnapshot.GameID,
		RulesetVersion:   draftSnapshot.RulesetVersion,
		ParticipantKind:  draftSnapshot.Content.ParticipantKind,
		Visibility:       draftSnapshot.Content.Visibility,
		EnrollmentPolicy: draftSnapshot.Content.EnrollmentPolicy,
		Format:           draftSnapshot.Content.Format,
		RosterPolicy:     draftSnapshot.Content.RosterPolicy,
		CreatedAt:        submitReceipt.ProcessedAt.UTC(),
	}
	competition, err := NewCompetitionFromDraftSubmission(input, submitReceipt.CommandID)
	if err != nil {
		return nil, ErrInvalidDraft
	}
	snapshot := competitionOutcomeSnapshot(competition)
	return snapshot, nil
}

func (d *Draft) snapshotFromHistoricalState(content DraftContent, state DraftState, competitionID CompetitionID, aggregateVersion, contentRevision int64, lastMutation, expiresAt time.Time) *DraftOutcomeSnapshot {
	return draftSnapshotForPrincipal(
		d,
		d.SourcePrincipal(),
		content,
		state,
		competitionID,
		aggregateVersion,
		contentRevision,
		lastMutation,
		expiresAt,
	)
}

func draftSnapshotForPrincipal(d *Draft, owner DraftOwner, content DraftContent, state DraftState, competitionID CompetitionID, aggregateVersion, contentRevision int64, lastMutation, expiresAt time.Time) *DraftOutcomeSnapshot {
	return &DraftOutcomeSnapshot{
		DraftID:          d.ID,
		OwnerKind:        persistedDraftOwnerKind(owner),
		OwnerSpaceID:     owner.SpaceID,
		OwnerContextRef:  owner.ContextRef,
		GameID:           d.GameID,
		RulesetVersion:   d.RulesetVersion,
		Content:          content,
		State:            state,
		CompetitionID:    competitionID,
		AggregateVersion: aggregateVersion,
		ContentRevision:  contentRevision,
		CreatedAt:        d.CreatedAt,
		LastMutation:     lastMutation,
		ExpiresAt:        expiresAt,
	}
}

func replayDraftOutcome(receipt *DraftCommandReceipt) DraftMutationOutcome {
	outcome := CloneDraftMutationOutcome(receipt.Outcome)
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
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(commandID, owner, target, expectedVersion, draftActionUpdate, patch, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if err := d.checkExpectedVersion(expectedVersion); err != nil {
		return DraftMutationOutcome{}, err
	}
	if d.State != DraftStateActive {
		return DraftMutationOutcome{}, draftStateError(d.State)
	}
	content := d.Content
	if err := applyDraftPatch(&content, patch); err != nil {
		return DraftMutationOutcome{}, err
	}
	d.Content = content
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	d.ExpiresAt = d.LastMutation.Add(draftExpiry)
	outcome := d.mutationOutcome()
	if err := d.recordDraftCommand(commandID, fingerprint, draftActionUpdate, target, expectedVersion, canonicalPayload, outcome, now); err != nil {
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
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(commandID, owner, target, expectedVersion, draftActionAbandon, struct{}{}, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if err := d.checkExpectedVersion(expectedVersion); err != nil {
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
	if err := d.recordDraftCommand(commandID, fingerprint, draftActionAbandon, target, expectedVersion, canonicalPayload, outcome, now); err != nil {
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
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(command.CommandID, AuthenticatedDraftOwner(command.Principal), command.Target, command.ExpectedAggregateVersion, draftActionSubmit, struct{}{}, now)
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
	if _, err := NewCompetitionFromDraftSubmission(input, command.CommandID); err != nil {
		return DraftSubmission{}, err
	}
	if err := d.recordDraftCommand(command.CommandID, fingerprint, draftActionSubmit, command.Target, command.ExpectedAggregateVersion, canonicalPayload, outcome, now); err != nil {
		return DraftSubmission{}, err
	}
	return DraftSubmission{Outcome: outcome, CompetitionInput: input}, nil
}

func competitionOutcomeSnapshot(competition *Competition) *CompetitionOutcomeSnapshot {
	if competition == nil {
		return nil
	}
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
	fingerprint, canonicalPayload, receipt, err := d.checkDraftCommand(commandID, principal, d.ID, expectedVersion, action, draftPrimaryPayload{OtherDraftID: other}, now)
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	if receipt != nil {
		return replayDraftOutcome(receipt), nil
	}
	if err := d.checkExpectedVersion(expectedVersion); err != nil {
		return DraftMutationOutcome{}, err
	}
	if d.State != DraftStateActive ||
		(ValidateDraftID(other) != nil && other != "") || other == d.ID ||
		(action == draftActionRelinquishPrimary && other == "") {
		return DraftMutationOutcome{}, draftStateError(d.State)
	}
	d.AggregateVersion++
	d.ContentRevision++
	d.LastMutation = now.UTC()
	d.ExpiresAt = d.LastMutation.Add(draftExpiry)
	outcome := d.mutationOutcome()
	if err := d.recordDraftCommand(commandID, fingerprint, action, d.ID, expectedVersion, canonicalPayload, outcome, now); err != nil {
		return DraftMutationOutcome{}, err
	}
	return outcome, nil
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
