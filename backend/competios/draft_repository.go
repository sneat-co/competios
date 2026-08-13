package competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"time"
)

const (
	draftStartOrResumeAction    = "draft.start-or-resume"
	draftCreateAdditionalAction = "draft.create-additional"
	maxDraftKeyComponent        = 128
)

// DraftRepository persists the authenticated core draft lifecycle. It is kept
// separate from Repository so existing competition adapters remain source
// compatible while adapters add the atomic multi-record draft operations.
type DraftRepository interface {
	StartOrResumeDraft(context.Context, StartOrResumeDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
	GetDraft(context.Context, DraftPrincipal, DraftID, time.Time) (*Draft, error)
	ListDrafts(context.Context, DraftPrincipal, time.Time) ([]*Draft, error)
	UpdateDraft(context.Context, DraftUpdateCommand, time.Time) (DraftMutationOutcome, error)
	AbandonDraft(context.Context, DraftAbandonCommand, time.Time) (DraftMutationOutcome, error)
	SubmitDraft(context.Context, DraftSubmitCommand, time.Time) (DraftSubmissionOutcome, error)
}

// DraftRulesetPinReader is a pure historical-pin read. It does not project
// expiry, change a slot, commit a transaction, or invoke a post-commit
// response hook. Keeping it separate preserves the published Milestone 1
// DraftRepository method set.
type DraftRulesetPinReader interface {
	GetDraftRulesetPin(context.Context, DraftPrincipal, DraftID) (string, error)
}

// MultiDraftRepository is the additive Milestone 2 repository capability.
// Keeping it separate preserves the published Milestone 1 DraftRepository
// method set for external adapters and fakes.
type MultiDraftRepository interface {
	DraftRepository
	DraftRulesetPinReader
	DraftCommandResultReader
	CreateAdditionalDraft(context.Context, CreateAdditionalDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
	MakePrimaryDraft(context.Context, MakePrimaryDraftCommand, time.Time) (DraftMutationOutcome, error)
	GetPrimaryDraft(context.Context, DraftPrincipal, string, time.Time) (*Draft, error)
}

// ProvisionalDraftRepository is the additive Milestone 3 persistence
// capability. Its distinct methods preserve every released authenticated
// repository signature and prevent provisional callers from reaching direct
// submit or authenticated multi-draft operations.
type ProvisionalDraftRepository interface {
	MultiDraftRepository
	StartOrResumeProvisionalDraft(context.Context, ProvisionalStartOrResumeDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
	CreateAdditionalProvisionalDraft(context.Context, ProvisionalCreateAdditionalDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
	GetProvisionalDraft(context.Context, DraftOwner, DraftID, time.Time) (*Draft, error)
	ListProvisionalDrafts(context.Context, DraftOwner, time.Time) ([]*Draft, error)
	GetProvisionalPrimaryDraft(context.Context, DraftOwner, string, time.Time) (*Draft, error)
	UpdateProvisionalDraft(context.Context, ProvisionalDraftUpdateCommand, time.Time) (DraftMutationOutcome, error)
	AbandonProvisionalDraft(context.Context, ProvisionalDraftAbandonCommand, time.Time) (DraftMutationOutcome, error)
	GetProvisionalDraftRulesetPin(context.Context, DraftOwner, DraftID) (string, error)
	GetProvisionalDraftCreationReceipt(context.Context, DraftOwner, string, DraftCreationAction, string) (DraftCreationReceipt, error)
	GetProvisionalDraftMutationResult(context.Context, DraftOwner, DraftID, string) (DraftMutationResult, error)
	ClaimAndSubmitDraft(context.Context, DraftClaimAndSubmitCommand, time.Time) (DraftSubmissionOutcome, error)
}

// DraftOwnerStartOrResumeDraftCommand is the additive M3 owner-aware creation
// command. Its owner is resolved by a trusted application authority.
type DraftOwnerStartOrResumeDraftCommand struct {
	CommandID      string
	Principal      DraftOwner
	GameID         string
	RulesetVersion string
	DraftID        DraftID
}

type ProvisionalStartOrResumeDraftCommand = DraftOwnerStartOrResumeDraftCommand

type DraftOwnerCreateAdditionalDraftCommand struct {
	CommandID      string
	Principal      DraftOwner
	GameID         string
	RulesetVersion string
	DraftID        DraftID
}

type ProvisionalCreateAdditionalDraftCommand = DraftOwnerCreateAdditionalDraftCommand

// CreateAdditionalDraftCommand creates a distinct active draft without
// changing the normal start/resume slot. DraftID is deterministic at the
// application boundary from trusted principal, game and command ID.
type CreateAdditionalDraftCommand struct {
	CommandID      string
	Principal      DraftPrincipal
	GameID         string
	RulesetVersion string
	DraftID        DraftID
}

// MakePrimaryDraftCommand moves the authenticated principal's sole active
// resume slot to Target. The target version is the only caller precondition;
// any previous primary is loaded and changed atomically by the repository.
type MakePrimaryDraftCommand struct {
	CommandID                string
	Principal                DraftPrincipal
	Target                   DraftID
	ExpectedAggregateVersion int64
}

// StartOrResumeDraftCommand contains only trusted identity/context and draft
// terms. There are deliberately no caller-supplied roles or authority proofs.
type StartOrResumeDraftCommand struct {
	CommandID      string
	Principal      DraftPrincipal
	GameID         string
	RulesetVersion string
	DraftID        DraftID
}

type StartOrResumeDraftOutcome struct {
	Replayed         bool
	DraftID          DraftID
	AggregateVersion int64
	ContentRevision  int64
	ExpiresAt        time.Time
}

type DraftSubmissionOutcome struct {
	Replayed      bool
	Draft         DraftMutationOutcome
	CompetitionID CompetitionID
}

// DraftStartReceipt is repository-level durable state: a start/resume command
// has no pre-existing aggregate in which to place its receipt.
type DraftStartReceipt struct {
	CommandID        string                    `json:"commandID"`
	Fingerprint      string                    `json:"fingerprint"`
	CanonicalPayload json.RawMessage           `json:"canonicalPayload"`
	Outcome          StartOrResumeDraftOutcome `json:"outcome"`
	ProcessedAt      time.Time                 `json:"processedAt"`
}

// DraftPrimarySwitchReceipt is scoped by principal and game at rest because a
// primary switch touches two aggregates. Aggregate-local receipts alone cannot
// prevent a command ID from being reused later against a third draft.
type DraftPrimarySwitchReceipt struct {
	CommandID                string               `json:"commandID"`
	Fingerprint              string               `json:"fingerprint"`
	Target                   DraftID              `json:"target"`
	ExpectedAggregateVersion int64                `json:"expectedAggregateVersion"`
	CanonicalPayload         json.RawMessage      `json:"canonicalPayload"`
	Outcome                  DraftMutationOutcome `json:"outcome"`
	ProcessedAt              time.Time            `json:"processedAt"`
}

type draftStartPayload struct {
	DraftID        DraftID `json:"draftID"`
	RulesetVersion string  `json:"rulesetVersion"`
}

type draftStartEnvelope struct {
	PrincipalSubject string          `json:"principalSubject"`
	SpaceID          SpaceID         `json:"spaceID"`
	OwnerKind        DraftOwnerKind  `json:"ownerKind,omitempty"`
	ContextRef       string          `json:"contextRef,omitempty"`
	GameID           string          `json:"gameID"`
	Action           string          `json:"action"`
	Payload          json.RawMessage `json:"payload"`
}

func ValidateDraftPrincipal(principal DraftPrincipal) error {
	if !validSafeID(principal.Subject, maxDraftKeyComponent) ||
		!validSafeID(string(principal.SpaceID), maxDraftKeyComponent) {
		return ErrInvalidDraftCommand
	}
	return nil
}

// ValidateDraftOwner validates the additive owner-aware M3 identity shape.
func ValidateDraftOwner(principal DraftOwner) error {
	if !validSafeID(principal.Subject, maxDraftKeyComponent) {
		return ErrInvalidDraftCommand
	}
	switch normalizedDraftOwnerKind(principal.Kind) {
	case DraftOwnerAuthenticated:
		if !validSafeID(string(principal.SpaceID), maxDraftKeyComponent) ||
			principal.ContextRef != "" {
			return ErrInvalidDraftCommand
		}
	case DraftOwnerProvisional:
		hasSpace := principal.SpaceID != ""
		hasContext := principal.ContextRef != ""
		if hasSpace == hasContext ||
			hasSpace && !validSafeID(string(principal.SpaceID), maxDraftKeyComponent) ||
			hasContext && !validSafeID(principal.ContextRef, maxDraftKeyComponent) {
			return ErrInvalidDraftCommand
		}
	default:
		return ErrInvalidDraftCommand
	}
	return nil
}

func validateDraftRulesetVersion(version string) error {
	if len(version) == 0 || len(version) > maxDraftKeyComponent {
		return ErrInvalidDraft
	}
	for _, runeValue := range version {
		if runeValue <= ' ' || runeValue == '\x7f' {
			return ErrInvalidDraft
		}
	}
	return nil
}

func ValidateStartOrResumeDraftCommand(command StartOrResumeDraftCommand) error {
	if ValidateDraftCommandID(command.CommandID) != nil ||
		ValidateDraftPrincipal(command.Principal) != nil ||
		ValidateDraftID(command.DraftID) != nil ||
		command.GameID != chessRaidersGameID ||
		validateDraftRulesetVersion(command.RulesetVersion) != nil {
		return ErrInvalidDraftCommand
	}
	return nil
}

func ValidateProvisionalStartOrResumeDraftCommand(command ProvisionalStartOrResumeDraftCommand) error {
	if !command.Principal.IsProvisional() {
		return ErrInvalidDraftCommand
	}
	return ValidateDraftOwnerStartOrResumeDraftCommand(command)
}

func ValidateDraftOwnerStartOrResumeDraftCommand(command DraftOwnerStartOrResumeDraftCommand) error {
	if ValidateDraftCommandID(command.CommandID) != nil ||
		ValidateDraftOwner(command.Principal) != nil ||
		ValidateDraftID(command.DraftID) != nil ||
		command.GameID != chessRaidersGameID ||
		validateDraftRulesetVersion(command.RulesetVersion) != nil {
		return ErrInvalidDraftCommand
	}
	return nil
}

func ValidateCreateAdditionalDraftCommand(command CreateAdditionalDraftCommand) error {
	return ValidateStartOrResumeDraftCommand(StartOrResumeDraftCommand(command))
}

func ValidateDraftOwnerCreateAdditionalDraftCommand(command DraftOwnerCreateAdditionalDraftCommand) error {
	return ValidateDraftOwnerStartOrResumeDraftCommand(DraftOwnerStartOrResumeDraftCommand(command))
}

func ValidateProvisionalCreateAdditionalDraftCommand(command ProvisionalCreateAdditionalDraftCommand) error {
	if !command.Principal.IsProvisional() {
		return ErrInvalidDraftCommand
	}
	return ValidateDraftOwnerCreateAdditionalDraftCommand(command)
}

func ValidateMakePrimaryDraftCommand(command MakePrimaryDraftCommand) error {
	if ValidateDraftCommandID(command.CommandID) != nil ||
		ValidateDraftPrincipal(command.Principal) != nil ||
		ValidateDraftID(command.Target) != nil || command.ExpectedAggregateVersion < 1 {
		return ErrInvalidDraftCommand
	}
	return nil
}

func StartOrResumeDraftPayload(command StartOrResumeDraftCommand) (json.RawMessage, error) {
	return canonicalDraftPayload(draftStartPayload{
		DraftID:        command.DraftID,
		RulesetVersion: command.RulesetVersion,
	})
}

func ProvisionalStartOrResumeDraftPayload(command ProvisionalStartOrResumeDraftCommand) (json.RawMessage, error) {
	return DraftOwnerStartOrResumeDraftPayload(command)
}

func DraftOwnerStartOrResumeDraftPayload(command DraftOwnerStartOrResumeDraftCommand) (json.RawMessage, error) {
	return canonicalDraftPayload(draftStartPayload{
		DraftID:        command.DraftID,
		RulesetVersion: command.RulesetVersion,
	})
}

func CreateAdditionalDraftPayload(command CreateAdditionalDraftCommand) (json.RawMessage, error) {
	return StartOrResumeDraftPayload(StartOrResumeDraftCommand(command))
}

func DraftOwnerCreateAdditionalDraftPayload(command DraftOwnerCreateAdditionalDraftCommand) (json.RawMessage, error) {
	return DraftOwnerStartOrResumeDraftPayload(DraftOwnerStartOrResumeDraftCommand(command))
}

func StartOrResumeDraftFingerprint(command StartOrResumeDraftCommand, payload []byte) (string, error) {
	return draftCreationFingerprintForOwner(
		AuthenticatedDraftOwner(command.Principal),
		command.GameID,
		draftStartOrResumeAction,
		payload,
	)
}

func CreateAdditionalDraftFingerprint(command CreateAdditionalDraftCommand, payload []byte) (string, error) {
	return draftCreationFingerprintForOwner(
		AuthenticatedDraftOwner(command.Principal),
		command.GameID,
		draftCreateAdditionalAction,
		payload,
	)
}

func DraftOwnerCreateAdditionalDraftFingerprint(command DraftOwnerCreateAdditionalDraftCommand, payload []byte) (string, error) {
	return draftCreationFingerprintForOwner(command.Principal, command.GameID, draftCreateAdditionalAction, payload)
}

func ProvisionalStartOrResumeDraftFingerprint(command ProvisionalStartOrResumeDraftCommand, payload []byte) (string, error) {
	return DraftOwnerStartOrResumeDraftFingerprint(command, payload)
}

func DraftOwnerStartOrResumeDraftFingerprint(command DraftOwnerStartOrResumeDraftCommand, payload []byte) (string, error) {
	return draftCreationFingerprintForOwner(command.Principal, command.GameID, draftStartOrResumeAction, payload)
}

func draftCreationFingerprintForOwner(principal DraftOwner, gameID, action string, payload []byte) (string, error) {
	envelope, err := json.Marshal(draftStartEnvelope{
		PrincipalSubject: principal.Subject,
		SpaceID:          principal.SpaceID,
		OwnerKind:        persistedDraftOwnerKind(principal),
		ContextRef:       principal.ContextRef,
		GameID:           gameID,
		Action:           action,
		Payload:          payload,
	})
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
	sum := sha256.Sum256(envelope)
	return hex.EncodeToString(sum[:]), nil
}

func ValidateDraftStartReceipt(command StartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceiptForOwner(
		command.CommandID,
		AuthenticatedDraftOwner(command.Principal),
		command.GameID,
		command.RulesetVersion,
		command.DraftID,
		draftStartOrResumeAction,
		receipt,
	)
}

func ValidateDraftAdditionalReceipt(command CreateAdditionalDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceiptForOwner(
		command.CommandID,
		AuthenticatedDraftOwner(command.Principal),
		command.GameID,
		command.RulesetVersion,
		command.DraftID,
		draftCreateAdditionalAction,
		receipt,
	)
}

func ValidateProvisionalDraftStartReceipt(command ProvisionalStartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	if !command.Principal.IsProvisional() {
		return ErrInvalidDraft
	}
	return ValidateDraftOwnerStartReceipt(command, receipt)
}

func ValidateDraftOwnerStartReceipt(command DraftOwnerStartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceiptForOwner(
		command.CommandID,
		command.Principal,
		command.GameID,
		command.RulesetVersion,
		command.DraftID,
		draftStartOrResumeAction,
		receipt,
	)
}

func NewDraftPrimarySwitchReceipt(command MakePrimaryDraftCommand, previous DraftID, outcome DraftMutationOutcome, now time.Time) (DraftPrimarySwitchReceipt, error) {
	if now.IsZero() || ValidateMakePrimaryDraftCommand(command) != nil ||
		outcome.DraftID != command.Target || outcome.Replayed {
		return DraftPrimarySwitchReceipt{}, ErrInvalidDraftCommand
	}
	payload, err := canonicalDraftPayload(draftPrimaryPayload{OtherDraftID: previous})
	if err != nil {
		return DraftPrimarySwitchReceipt{}, ErrInvalidDraftCommand
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(
		AuthenticatedDraftOwner(command.Principal),
		draftActionMakePrimary,
		command.Target,
		command.ExpectedAggregateVersion,
		payload,
	)
	if err != nil {
		return DraftPrimarySwitchReceipt{}, ErrInvalidDraftCommand
	}
	receipt := DraftPrimarySwitchReceipt{
		CommandID:                command.CommandID,
		Fingerprint:              fingerprint,
		Target:                   command.Target,
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		CanonicalPayload:         payload,
		Outcome:                  CloneDraftMutationOutcome(outcome),
		ProcessedAt:              now.UTC(),
	}
	if err := ValidateDraftPrimarySwitchReceipt(command, receipt); err != nil {
		return DraftPrimarySwitchReceipt{}, err
	}
	return receipt, nil
}

func ValidateDraftPrimarySwitchReceipt(command MakePrimaryDraftCommand, receipt DraftPrimarySwitchReceipt) error {
	if ValidateMakePrimaryDraftCommand(command) != nil ||
		receipt.CommandID != command.CommandID || receipt.Target != command.Target ||
		receipt.ExpectedAggregateVersion != command.ExpectedAggregateVersion ||
		!validCommandHash(receipt.Fingerprint) || !json.Valid(receipt.CanonicalPayload) ||
		receipt.ProcessedAt.IsZero() || receipt.Outcome.Replayed ||
		receipt.Outcome.DraftID != command.Target {
		return ErrInvalidDraft
	}
	previous, err := DraftPrimarySwitchPreviousDraftID(receipt)
	if err != nil || previous == command.Target {
		return ErrInvalidDraft
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(
		AuthenticatedDraftOwner(command.Principal),
		draftActionMakePrimary,
		command.Target,
		command.ExpectedAggregateVersion,
		receipt.CanonicalPayload,
	)
	if err != nil || fingerprint != receipt.Fingerprint {
		return ErrInvalidDraft
	}
	return nil
}

// DraftPrimarySwitchPreviousDraftID returns the prior-primary ID captured in a
// scoped switch receipt. Empty is valid and means the target replaced no
// active primary. The payload must be canonical even when the caller only
// needs this cross-aggregate link.
func DraftPrimarySwitchPreviousDraftID(receipt DraftPrimarySwitchReceipt) (DraftID, error) {
	var payload draftPrimaryPayload
	if err := json.Unmarshal(receipt.CanonicalPayload, &payload); err != nil ||
		(ValidateDraftID(payload.OtherDraftID) != nil && payload.OtherDraftID != "") ||
		payload.OtherDraftID == receipt.Target {
		return "", ErrInvalidDraft
	}
	canonical, err := canonicalDraftPayload(payload)
	if err != nil || !reflect.DeepEqual(canonical, receipt.CanonicalPayload) {
		return "", ErrInvalidDraft
	}
	return payload.OtherDraftID, nil
}

// ValidateDraftPrimarySwitchReceiptAgainstDraft binds the scoped receipt to
// the target aggregate's immutable local command history. A syntactically
// valid snapshot is insufficient: it must be the exact historical result of
// this target's make-primary receipt.
func ValidateDraftPrimarySwitchReceiptAgainstDraft(command MakePrimaryDraftCommand, receipt DraftPrimarySwitchReceipt, target *Draft) error {
	if ValidateDraftPrimarySwitchReceipt(command, receipt) != nil || target == nil || target.Validate() != nil ||
		target.ID != command.Target || target.OwnerSubject != command.Principal.Subject || target.OwnerSpaceID != command.Principal.SpaceID {
		return ErrInvalidDraft
	}
	local, exists := target.CommandReceipts[command.CommandID]
	if !exists || local.CommandID != command.CommandID || local.Action != draftActionMakePrimary ||
		local.Target != command.Target || local.ExpectedAggregateVersion != command.ExpectedAggregateVersion ||
		local.Fingerprint != receipt.Fingerprint || !reflect.DeepEqual(local.CanonicalPayload, receipt.CanonicalPayload) ||
		!local.ProcessedAt.Equal(receipt.ProcessedAt) ||
		!reflect.DeepEqual(local.Outcome, persistedDraftMutationOutcome(receipt.Outcome)) {
		return ErrInvalidDraft
	}
	if _, err := ReconstructDraftMutationOutcomeSnapshot(target, receipt.Outcome); err != nil {
		return ErrInvalidDraft
	}
	return nil
}

// ValidateDraftPrimarySwitchReceiptAgainstDrafts proves both sides of a
// history-pinned primary switch. When the scoped receipt names a prior primary,
// that aggregate must retain the matching relinquish receipt cross-linked to
// the promoted target at the same timestamp. A missing prior side is corrupt
// history, never a target-only replay.
func ValidateDraftPrimarySwitchReceiptAgainstDrafts(
	command MakePrimaryDraftCommand,
	receipt DraftPrimarySwitchReceipt,
	target *Draft,
	previous *Draft,
) error {
	if ValidateDraftPrimarySwitchReceiptAgainstDraft(command, receipt, target) != nil {
		return ErrInvalidDraft
	}
	previousID, err := DraftPrimarySwitchPreviousDraftID(receipt)
	if err != nil {
		return ErrInvalidDraft
	}
	if previousID == "" {
		if previous != nil {
			return ErrInvalidDraft
		}
		return nil
	}
	if previous == nil || previous.Validate() != nil || previous.ID != previousID ||
		previous.OwnerSubject != command.Principal.Subject ||
		previous.OwnerSpaceID != command.Principal.SpaceID ||
		previous.GameID != target.GameID {
		return ErrInvalidDraft
	}
	local, exists := previous.CommandReceipts[command.CommandID]
	if !exists || local.CommandID != command.CommandID ||
		local.Action != draftActionRelinquishPrimary || local.Target != previous.ID ||
		!local.ProcessedAt.Equal(receipt.ProcessedAt) {
		return ErrInvalidDraft
	}
	expectedPayload, err := canonicalDraftPayload(draftPrimaryPayload{OtherDraftID: target.ID})
	if err != nil || !reflect.DeepEqual(local.CanonicalPayload, expectedPayload) {
		return ErrInvalidDraft
	}
	expectedFingerprint, err := draftCommandFingerprintFromCanonical(
		AuthenticatedDraftOwner(command.Principal),
		draftActionRelinquishPrimary,
		previous.ID,
		local.ExpectedAggregateVersion,
		expectedPayload,
	)
	if err != nil || local.Fingerprint != expectedFingerprint {
		return ErrInvalidDraft
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(previous, local.Outcome)
	if err != nil || snapshot.State != DraftStateActive || snapshot.CompetitionID != "" ||
		!snapshot.LastMutation.Equal(receipt.ProcessedAt) {
		return ErrInvalidDraft
	}
	return nil
}

func ValidateStoredDraftPrimarySwitchReceipt(principal DraftPrincipal, receipt DraftPrimarySwitchReceipt) error {
	return ValidateDraftPrimarySwitchReceipt(MakePrimaryDraftCommand{
		CommandID:                receipt.CommandID,
		Principal:                principal,
		Target:                   receipt.Target,
		ExpectedAggregateVersion: receipt.ExpectedAggregateVersion,
	}, receipt)
}

func validateDraftCreationReceiptForOwner(
	commandID string,
	principal DraftOwner,
	gameID, rulesetVersion string,
	draftID DraftID,
	action string,
	receipt DraftStartReceipt,
) error {
	if ValidateDraftCommandID(commandID) != nil ||
		ValidateDraftOwner(principal) != nil ||
		ValidateDraftID(draftID) != nil ||
		gameID != chessRaidersGameID ||
		validateDraftRulesetVersion(rulesetVersion) != nil {
		return ErrInvalidDraft
	}
	payload, err := canonicalDraftPayload(draftStartPayload{
		DraftID:        draftID,
		RulesetVersion: rulesetVersion,
	})
	if err != nil || receipt.CommandID != commandID ||
		!validCommandHash(receipt.Fingerprint) ||
		!json.Valid(receipt.CanonicalPayload) ||
		string(receipt.CanonicalPayload) != string(payload) ||
		receipt.ProcessedAt.IsZero() || receipt.Outcome.Replayed ||
		receipt.Outcome.DraftID == "" || receipt.Outcome.AggregateVersion < 1 ||
		receipt.Outcome.ContentRevision < 1 || receipt.Outcome.ExpiresAt.IsZero() {
		return ErrInvalidDraft
	}
	fingerprint, err := draftCreationFingerprintForOwner(principal, gameID, action, payload)
	if err != nil || fingerprint != receipt.Fingerprint {
		return ErrInvalidDraft
	}
	return nil
}

func validateDraftOutcomeSnapshot(snapshot *DraftOutcomeSnapshot, outcome DraftMutationOutcome) error {
	if snapshot == nil || snapshot.State != outcome.State || snapshot.CompetitionID != outcome.CompetitionID ||
		validateDraftOutcomeSnapshotFields(snapshot, outcome.DraftID, outcome.AggregateVersion, outcome.ContentRevision, outcome.ExpiresAt) != nil {
		return ErrInvalidDraft
	}
	return nil
}

func validateDraftOutcomeSnapshotFields(snapshot *DraftOutcomeSnapshot, draftID DraftID, aggregateVersion, contentRevision int64, expiresAt time.Time) error {
	if snapshot == nil || snapshot.DraftID != draftID ||
		snapshot.AggregateVersion != aggregateVersion ||
		snapshot.ContentRevision != contentRevision ||
		!snapshot.ExpiresAt.Equal(expiresAt) ||
		ValidateDraftID(snapshot.DraftID) != nil ||
		ValidateDraftOwner(DraftOwner{
			Kind:       snapshot.OwnerKind,
			Subject:    "snapshot",
			SpaceID:    snapshot.OwnerSpaceID,
			ContextRef: snapshot.OwnerContextRef,
		}) != nil ||
		snapshot.GameID != chessRaidersGameID || validateDraftRulesetVersion(snapshot.RulesetVersion) != nil ||
		snapshot.CreatedAt.IsZero() || snapshot.LastMutation.IsZero() ||
		snapshot.LastMutation.Before(snapshot.CreatedAt) ||
		validateDraftContent(snapshot.Content) != nil {
		return ErrInvalidDraft
	}
	return nil
}

func validateCompetitionOutcomeSnapshot(snapshot *CompetitionOutcomeSnapshot, outcome DraftMutationOutcome) error {
	if snapshot == nil || outcome.State != DraftStateSubmitted ||
		snapshot.CompetitionID == "" || snapshot.CompetitionID != outcome.CompetitionID ||
		snapshot.OwnerSpaceID == "" || snapshot.AggregateVersion < 1 ||
		snapshot.State != CompetitionStatusEnrolling || snapshot.Title == "" ||
		snapshot.GameID != chessRaidersGameID || validateDraftRulesetVersion(snapshot.RulesetVersion) != nil ||
		(snapshot.ParticipantKind != ParticipantKindPerson && snapshot.ParticipantKind != ParticipantKindTeam && snapshot.ParticipantKind != ParticipantKindProviderEntity) ||
		(snapshot.Visibility != VisibilityPublic && snapshot.Visibility != VisibilityUnlisted) ||
		(snapshot.EnrollmentPolicy != EnrollmentPolicyOpen && snapshot.EnrollmentPolicy != EnrollmentPolicyApprovalRequired && snapshot.EnrollmentPolicy != EnrollmentPolicyInviteOnly) ||
		snapshot.EnrolledCount != 0 || snapshot.WaitlistedCount != 0 {
		return ErrInvalidDraft
	}
	if _, err := snapshot.Format.RequiredEntries(); err != nil {
		return ErrInvalidDraft
	}
	return nil
}

// DraftStartOutcomeFor captures the immutable semantic result of a draft
// creation/resume receipt. Adapters use it instead of rebuilding the outcome
// from a later aggregate read.
func DraftStartOutcomeFor(draft *Draft) StartOrResumeDraftOutcome {
	if draft == nil {
		return StartOrResumeDraftOutcome{}
	}
	return StartOrResumeDraftOutcome{
		DraftID:          draft.ID,
		AggregateVersion: draft.AggregateVersion,
		ContentRevision:  draft.ContentRevision,
		ExpiresAt:        draft.ExpiresAt,
	}
}

// ValidateStoredDraftStartReceipt validates a persisted receipt without a
// caller command. It reconstructs the immutable candidate payload first, then
// verifies the principal/context-bound fingerprint and outcome shape.
func ValidateStoredDraftStartReceipt(principal DraftPrincipal, gameID string, receipt DraftStartReceipt) error {
	return ValidateStoredDraftStartReceiptForOwner(AuthenticatedDraftOwner(principal), gameID, receipt)
}

func ValidateStoredDraftStartReceiptForOwner(principal DraftOwner, gameID string, receipt DraftStartReceipt) error {
	command, _, err := DraftStartCommandFromReceipt(gameID, receipt)
	if err != nil {
		return ErrInvalidDraft
	}
	return validateDraftCreationReceiptForOwner(
		command.CommandID,
		principal,
		command.GameID,
		command.RulesetVersion,
		command.DraftID,
		draftStartOrResumeAction,
		receipt,
	)
}

// DraftStartCommandFromReceipt reconstructs the immutable start/additional
// payload without relying on a current primary slot or later draft state.
func DraftStartCommandFromReceipt(gameID string, receipt DraftStartReceipt) (command StartOrResumeDraftCommand, action string, err error) {
	var payload draftStartPayload
	if err := json.Unmarshal(receipt.CanonicalPayload, &payload); err != nil {
		return StartOrResumeDraftCommand{}, "", ErrInvalidDraft
	}
	canonical, err := canonicalDraftPayload(payload)
	if err != nil || string(canonical) != string(receipt.CanonicalPayload) {
		return StartOrResumeDraftCommand{}, "", ErrInvalidDraft
	}
	action = draftStartOrResumeAction
	command = StartOrResumeDraftCommand{
		CommandID:      receipt.CommandID,
		GameID:         gameID,
		RulesetVersion: payload.RulesetVersion,
		DraftID:        payload.DraftID,
	}
	return command, action, nil
}

// ValidateDraftStartReceiptAgainstDraft proves a scoped start/additional
// receipt is pinned to a reachable immutable version of its draft. It accepts
// the snapshot-less M1 encoding only when that version can be reconstructed.
func ValidateDraftStartReceiptAgainstDraft(command StartOrResumeDraftCommand, receipt DraftStartReceipt, draft *Draft) error {
	if ValidateDraftStartReceipt(command, receipt) != nil {
		return ErrInvalidDraft
	}
	return validateDraftStartReceiptHistory(AuthenticatedDraftOwner(command.Principal), command.GameID, receipt, draft)
}

func validateDraftStartReceiptHistory(principal DraftOwner, gameID string, receipt DraftStartReceipt, draft *Draft) error {
	if draft == nil || draft.ID != receipt.Outcome.DraftID ||
		draft.OwnerSubject != principal.Subject || draft.OwnerSpaceID != principal.SpaceID || draft.GameID != gameID {
		return ErrInvalidDraft
	}
	if err := draft.Validate(); err != nil {
		return ErrInvalidDraft
	}
	_, err := ReconstructDraftStartOutcomeSnapshot(draft, receipt.Outcome)
	return err
}

// ValidateDraftAdditionalReceiptAgainstDraft is the action-specific companion
// for additional draft creation receipts.
func ValidateDraftAdditionalReceiptAgainstDraft(command CreateAdditionalDraftCommand, receipt DraftStartReceipt, draft *Draft) error {
	if ValidateDraftAdditionalReceipt(command, receipt) != nil {
		return ErrInvalidDraft
	}
	return validateDraftStartReceiptHistory(AuthenticatedDraftOwner(command.Principal), command.GameID, receipt, draft)
}

// NewDraftCreationReceipt captures the M2-only action and immutable snapshot
// beside, rather than inside, the published M1 start receipt and outcome.
func NewDraftCreationReceipt(
	command StartOrResumeDraftCommand,
	action DraftCreationAction,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	if draft == nil || now.IsZero() || action != DraftCreationActionStartOrResume && action != DraftCreationActionAdditional {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	var (
		payload     json.RawMessage
		fingerprint string
		err         error
	)
	switch action {
	case DraftCreationActionStartOrResume:
		if ValidateStartOrResumeDraftCommand(command) != nil {
			return DraftCreationReceipt{}, ErrInvalidDraftCommand
		}
		payload, err = StartOrResumeDraftPayload(command)
		if err == nil {
			fingerprint, err = StartOrResumeDraftFingerprint(command, payload)
		}
	case DraftCreationActionAdditional:
		additional := CreateAdditionalDraftCommand(command)
		if ValidateCreateAdditionalDraftCommand(additional) != nil {
			return DraftCreationReceipt{}, ErrInvalidDraftCommand
		}
		payload, err = CreateAdditionalDraftPayload(additional)
		if err == nil {
			fingerprint, err = CreateAdditionalDraftFingerprint(additional, payload)
		}
	}
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	receipt := DraftCreationReceipt{
		Action: action,
		Receipt: DraftStartReceipt{
			CommandID:        command.CommandID,
			Fingerprint:      fingerprint,
			CanonicalPayload: payload,
			Outcome:          DraftStartOutcomeFor(draft),
			ProcessedAt:      now.UTC(),
		},
		Snapshot: draft.outcomeSnapshot(),
	}
	if err := ValidateDraftCreationReceiptAgainstDraft(command.Principal, command.GameID, receipt, draft); err != nil {
		return DraftCreationReceipt{}, err
	}
	return CloneDraftCreationReceipt(receipt), nil
}

func NewProvisionalDraftCreationReceipt(
	command ProvisionalStartOrResumeDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	if ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	return NewDraftOwnerCreationReceipt(command, draft, now)
}

func NewDraftOwnerCreationReceipt(
	command DraftOwnerStartOrResumeDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	if draft == nil || now.IsZero() || ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	payload, err := DraftOwnerStartOrResumeDraftPayload(command)
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	fingerprint, err := DraftOwnerStartOrResumeDraftFingerprint(command, payload)
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	receipt := DraftCreationReceipt{
		Action: DraftCreationActionStartOrResume,
		Receipt: DraftStartReceipt{
			CommandID:        command.CommandID,
			Fingerprint:      fingerprint,
			CanonicalPayload: payload,
			Outcome:          DraftStartOutcomeFor(draft),
			ProcessedAt:      now.UTC(),
		},
		Snapshot: draft.outcomeSnapshot(),
	}
	if err := ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft); err != nil {
		return DraftCreationReceipt{}, err
	}
	return CloneDraftCreationReceipt(receipt), nil
}

func NewDraftOwnerAdditionalCreationReceipt(
	command DraftOwnerCreateAdditionalDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	if draft == nil || now.IsZero() || ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	payload, err := DraftOwnerCreateAdditionalDraftPayload(command)
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	fingerprint, err := DraftOwnerCreateAdditionalDraftFingerprint(command, payload)
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	receipt := DraftCreationReceipt{
		Action: DraftCreationActionAdditional,
		Receipt: DraftStartReceipt{
			CommandID:        command.CommandID,
			Fingerprint:      fingerprint,
			CanonicalPayload: payload,
			Outcome:          DraftStartOutcomeFor(draft),
			ProcessedAt:      now.UTC(),
		},
		Snapshot: draft.outcomeSnapshot(),
	}
	if err := ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft); err != nil {
		return DraftCreationReceipt{}, err
	}
	return CloneDraftCreationReceipt(receipt), nil
}

// DraftCreationCommandFromReceipt reconstructs a creation command and its
// M2 action from an additive envelope without consulting a current slot.
func DraftCreationCommandFromReceipt(gameID string, receipt DraftCreationReceipt) (command StartOrResumeDraftCommand, action DraftCreationAction, err error) {
	command, _, err = DraftStartCommandFromReceipt(gameID, receipt.Receipt)
	if err != nil {
		return StartOrResumeDraftCommand{}, "", err
	}
	action = receipt.Action
	if action == "" {
		// Origin/main records were only start/resume receipts. Keeping this
		// compatibility default is safe because their fingerprint pins it.
		action = DraftCreationActionStartOrResume
	}
	if action != DraftCreationActionStartOrResume && action != DraftCreationActionAdditional {
		return StartOrResumeDraftCommand{}, "", ErrInvalidDraft
	}
	return command, action, nil
}

// ValidateStoredDraftCreationReceipt validates a durable creation envelope
// before it is used for an application replay or scoped command lookup.
func ValidateStoredDraftCreationReceipt(principal DraftPrincipal, gameID string, receipt DraftCreationReceipt) error {
	return ValidateStoredDraftCreationReceiptForOwner(AuthenticatedDraftOwner(principal), gameID, receipt)
}

func ValidateStoredDraftCreationReceiptForOwner(principal DraftOwner, gameID string, receipt DraftCreationReceipt) error {
	command, action, err := DraftCreationCommandFromReceipt(gameID, receipt)
	if err != nil {
		return ErrInvalidDraft
	}
	if action != DraftCreationActionStartOrResume && action != DraftCreationActionAdditional {
		return ErrInvalidDraft
	}
	return validateDraftCreationReceiptForOwner(
		command.CommandID,
		principal,
		command.GameID,
		command.RulesetVersion,
		command.DraftID,
		string(action),
		receipt.Receipt,
	)
}

// ValidateDraftCreationReceiptAgainstDraft validates both the M1 receipt and
// the additive snapshot against the immutable command history. A nil
// Snapshot is accepted only for origin/main compatibility records; callers
// can reconstruct it through DraftCreationSnapshot.
func ValidateDraftCreationReceiptAgainstDraft(principal DraftPrincipal, gameID string, receipt DraftCreationReceipt, draft *Draft) error {
	return ValidateDraftCreationReceiptAgainstDraftForOwner(AuthenticatedDraftOwner(principal), gameID, receipt, draft)
}

func ValidateDraftCreationReceiptAgainstDraftForOwner(principal DraftOwner, gameID string, receipt DraftCreationReceipt, draft *Draft) error {
	if ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) != nil || draft == nil {
		return ErrInvalidDraft
	}
	command, _, err := DraftCreationCommandFromReceipt(gameID, receipt)
	if err != nil {
		return ErrInvalidDraft
	}
	if validateDraftStartReceiptHistory(principal, command.GameID, receipt.Receipt, draft) != nil {
		return ErrInvalidDraft
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, receipt.Receipt.Outcome)
	if err != nil || receipt.Snapshot != nil && !reflect.DeepEqual(receipt.Snapshot, snapshot) {
		return ErrInvalidDraft
	}
	return nil
}

// DraftCreationSnapshot returns the immutable historical snapshot for a
// creation receipt. It never substitutes the draft's current lifecycle state.
func DraftCreationSnapshot(principal DraftPrincipal, gameID string, receipt DraftCreationReceipt, draft *Draft) (*DraftOutcomeSnapshot, error) {
	return DraftCreationSnapshotForOwner(AuthenticatedDraftOwner(principal), gameID, receipt, draft)
}

func DraftCreationSnapshotForOwner(principal DraftOwner, gameID string, receipt DraftCreationReceipt, draft *Draft) (*DraftOutcomeSnapshot, error) {
	if ValidateDraftCreationReceiptAgainstDraftForOwner(principal, gameID, receipt, draft) != nil {
		return nil, ErrInvalidDraft
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, receipt.Receipt.Outcome)
	if err != nil {
		return nil, ErrInvalidDraft
	}
	return CloneDraftOutcomeSnapshot(snapshot), nil
}

// NewDraftMutationResult captures an immutable snapshot for one aggregate
// command in a separate additive record. The aggregate receipt remains the
// canonical command history; this result is its durable projection.
func NewDraftMutationResult(draft *Draft, commandID string) (DraftMutationResult, error) {
	if draft == nil || ValidateDraftCommandID(commandID) != nil || draft.Validate() != nil {
		return DraftMutationResult{}, ErrInvalidDraft
	}
	receipt, exists := draft.CommandReceipts[commandID]
	if !exists {
		return DraftMutationResult{}, ErrDraftNotFound
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, receipt.Outcome)
	if err != nil {
		return DraftMutationResult{}, ErrInvalidDraft
	}
	result := DraftMutationResult{
		CommandID: commandID,
		Action:    receipt.Action,
		Outcome:   CloneDraftMutationOutcome(receipt.Outcome),
		Snapshot:  snapshot,
	}
	if receipt.Action == draftActionSubmit {
		competition, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, receipt.Outcome)
		if err != nil {
			return DraftMutationResult{}, ErrInvalidDraft
		}
		result.CompetitionSnapshot = competition
	}
	if err := ValidateDraftMutationResult(draft, result); err != nil {
		return DraftMutationResult{}, err
	}
	return CloneDraftMutationResult(result), nil
}

// NewDraftClaimMutationResult captures the immutable result of the terminal
// ownership-claim receipt, which intentionally lives outside the provisional
// aggregate's pre-claim CommandReceipts.
func NewDraftClaimMutationResult(draft *Draft, commandID string) (DraftMutationResult, error) {
	if draft == nil || draft.Validate() != nil || draft.OwnershipClaim == nil ||
		draft.OwnershipClaim.CommandID != commandID {
		return DraftMutationResult{}, ErrDraftNotFound
	}
	claim := draft.OwnershipClaim
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, claim.Outcome)
	if err != nil {
		return DraftMutationResult{}, ErrInvalidDraft
	}
	competition, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, claim.Outcome)
	if err != nil {
		return DraftMutationResult{}, ErrInvalidDraft
	}
	result := DraftMutationResult{
		CommandID:           commandID,
		Action:              draftActionClaimAndSubmit,
		Outcome:             CloneDraftMutationOutcome(claim.Outcome),
		Snapshot:            snapshot,
		CompetitionSnapshot: competition,
	}
	if err := ValidateDraftMutationResult(draft, result); err != nil {
		return DraftMutationResult{}, err
	}
	return CloneDraftMutationResult(result), nil
}

// ValidateDraftMutationResult proves a separately stored result is exactly
// the historical effect of its aggregate-local receipt, including the
// immutable submission competition projection when applicable.
func ValidateDraftMutationResult(draft *Draft, result DraftMutationResult) error {
	if draft == nil || draft.Validate() != nil || ValidateDraftCommandID(result.CommandID) != nil ||
		result.Action == "" || result.Outcome.Replayed || result.Outcome.DraftID != draft.ID {
		return ErrInvalidDraft
	}
	var expectedOutcome DraftMutationOutcome
	if result.Action == draftActionClaimAndSubmit {
		if draft.OwnershipClaim == nil ||
			draft.OwnershipClaim.CommandID != result.CommandID {
			return ErrInvalidDraft
		}
		expectedOutcome = draft.OwnershipClaim.Outcome
	} else {
		receipt, exists := draft.CommandReceipts[result.CommandID]
		if !exists || receipt.Action != result.Action {
			return ErrInvalidDraft
		}
		expectedOutcome = receipt.Outcome
	}
	if !reflect.DeepEqual(expectedOutcome, result.Outcome) {
		return ErrInvalidDraft
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, result.Outcome)
	if err != nil || validateDraftOutcomeSnapshot(result.Snapshot, result.Outcome) != nil ||
		!reflect.DeepEqual(snapshot, result.Snapshot) {
		return ErrInvalidDraft
	}
	if result.Action == draftActionSubmit || result.Action == draftActionClaimAndSubmit {
		competition, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, result.Outcome)
		if err != nil || validateCompetitionOutcomeSnapshot(result.CompetitionSnapshot, result.Outcome) != nil ||
			!reflect.DeepEqual(competition, result.CompetitionSnapshot) {
			return ErrInvalidDraft
		}
	} else if result.CompetitionSnapshot != nil {
		return ErrInvalidDraft
	}
	return nil
}

// NewCompetitionFromDraftSubmission constructs the competition record that is
// committed with a submitted draft. Its create receipt is canonical: it binds
// the complete immutable input, is the first processed command, and shares the
// submission timestamp with CreatedAt.
func NewCompetitionFromDraftSubmission(input NewCompetitionInput, commandID string) (*Competition, error) {
	if ValidateDraftCommandID(commandID) != nil || input.CreatedAt.IsZero() {
		return nil, ErrInvalidCommand
	}
	competition, err := NewCompetition(input)
	if err != nil {
		return nil, err
	}
	hash, processed, err := competition.checkCommand(commandID, "create-competition", input)
	if err != nil || processed != nil {
		if err == nil {
			err = ErrInvalidCommand
		}
		return nil, err
	}
	if err := competition.recordCommand(
		commandID,
		"create-competition",
		hash,
		CreateCompetitionOutcome{CompetitionID: competition.ID},
		input.CreatedAt.UTC(),
	); err != nil {
		return nil, err
	}
	if err := competition.Validate(); err != nil {
		return nil, err
	}
	return competition, nil
}

// ValidateCompetitionMatchesSubmittedDraft verifies the durable join made by a
// draft submission. Competition.Validate alone intentionally permits normal
// lifecycle changes, but it cannot prove that a competition bearing a draft's
// deterministic ID was created from that draft's immutable terms.
func ValidateCompetitionMatchesSubmittedDraft(draft *Draft, competition *Competition) error {
	if draft == nil || competition == nil || draft.Validate() != nil || competition.Validate() != nil ||
		draft.State != DraftStateSubmitted || draft.CompetitionID != DraftCompetitionID(draft.ID) ||
		competition.ID != draft.CompetitionID {
		return ErrInvalidCompetition
	}

	if claim := draft.OwnershipClaim; claim != nil {
		if claim.Outcome.Replayed ||
			claim.Outcome.State != DraftStateSubmitted ||
			claim.Outcome.CompetitionID != competition.ID ||
			claim.ClaimedAt.IsZero() {
			return ErrInvalidCompetition
		}
		input := NewCompetitionInput{
			ID:               draft.CompetitionID,
			Name:             draft.Content.Title,
			OwnerSpaceID:     claim.Target.SpaceID,
			GameID:           draft.GameID,
			RulesetVersion:   draft.RulesetVersion,
			ParticipantKind:  draft.Content.ParticipantKind,
			Visibility:       draft.Content.Visibility,
			EnrollmentPolicy: draft.Content.EnrollmentPolicy,
			Format:           draft.Content.Format,
			RosterPolicy:     draft.Content.RosterPolicy,
			CreatedAt:        claim.ClaimedAt.UTC(),
		}
		if validateCompetitionAgainstSubmittedInput(competition, input, claim.CommandID) != nil {
			return ErrInvalidCompetition
		}
		return nil
	}
	var submitReceipt *DraftCommandReceipt
	for _, receipt := range draft.CommandReceipts {
		if receipt.Action != draftActionSubmit {
			continue
		}
		if submitReceipt != nil {
			return ErrInvalidCompetition
		}
		candidate := receipt
		submitReceipt = &candidate
	}
	if submitReceipt == nil || submitReceipt.Outcome.Replayed ||
		submitReceipt.Outcome.State != DraftStateSubmitted ||
		submitReceipt.Outcome.CompetitionID != competition.ID ||
		submitReceipt.ProcessedAt.IsZero() {
		return ErrInvalidCompetition
	}

	input := NewCompetitionInput{
		ID:               draft.CompetitionID,
		Name:             draft.Content.Title,
		OwnerSpaceID:     draft.OwnerSpaceID,
		GameID:           draft.GameID,
		RulesetVersion:   draft.RulesetVersion,
		ParticipantKind:  draft.Content.ParticipantKind,
		Visibility:       draft.Content.Visibility,
		EnrollmentPolicy: draft.Content.EnrollmentPolicy,
		Format:           draft.Content.Format,
		RosterPolicy:     draft.Content.RosterPolicy,
		CreatedAt:        submitReceipt.ProcessedAt.UTC(),
	}
	return validateCompetitionAgainstSubmittedInput(competition, input, submitReceipt.CommandID)
}

func validateCompetitionAgainstSubmittedInput(competition *Competition, input NewCompetitionInput, commandID string) error {
	if competition == nil || competition.Name != input.Name || competition.OwnerSpaceID != input.OwnerSpaceID ||
		competition.GameID != input.GameID || competition.RulesetVersion != input.RulesetVersion ||
		competition.ParticipantKind != input.ParticipantKind || competition.Visibility != input.Visibility ||
		competition.EnrollmentPolicy != input.EnrollmentPolicy || competition.Format != input.Format ||
		competition.RosterPolicy != input.RosterPolicy || competition.LeagueSpaceID != "" ||
		competition.PostLockWithdrawalPolicy != PostLockWithdrawalPolicyForfeit ||
		!competition.CreatedAt.Equal(input.CreatedAt) {
		return ErrInvalidCompetition
	}

	createReceipt, exists := competition.ProcessedCommands[commandID]
	if !exists || createReceipt.Action != "create-competition" ||
		createReceipt.PreviousAggregateVersion != 0 || createReceipt.ReservedAggregateVersion != 0 ||
		createReceipt.AggregateVersion != 1 || !createReceipt.ProcessedAt.Equal(input.CreatedAt) {
		return ErrInvalidCompetition
	}
	hash, err := commandPayloadHash("create-competition", input)
	if err != nil || createReceipt.PayloadHash != hash {
		return ErrInvalidCompetition
	}
	outcome, err := replayOutcome[CreateCompetitionOutcome](&createReceipt)
	if err != nil || outcome.Replayed || outcome.CompetitionID != competition.ID {
		return ErrInvalidCompetition
	}
	return nil
}
