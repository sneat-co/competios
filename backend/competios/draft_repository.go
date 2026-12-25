package competios

import (
	"bytes"
	"context"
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

// forOwner returns the owner-aware form of the released command.
func (c StartOrResumeDraftCommand) forOwner() DraftOwnerStartOrResumeDraftCommand {
	return DraftOwnerStartOrResumeDraftCommand{
		CommandID:      c.CommandID,
		Principal:      AuthenticatedDraftOwner(c.Principal),
		GameID:         c.GameID,
		RulesetVersion: c.RulesetVersion,
		DraftID:        c.DraftID,
	}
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

func ProvisionalStartOrResumeDraftPayload(command ProvisionalStartOrResumeDraftCommand) (json.RawMessage, error) {
	return DraftOwnerStartOrResumeDraftPayload(command)
}

func DraftOwnerStartOrResumeDraftPayload(command DraftOwnerStartOrResumeDraftCommand) (json.RawMessage, error) {
	return canonicalDraftPayload(draftStartPayload{
		DraftID:        command.DraftID,
		RulesetVersion: command.RulesetVersion,
	})
}

func ProvisionalStartOrResumeDraftFingerprint(command ProvisionalStartOrResumeDraftCommand, payload []byte) (string, error) {
	return DraftOwnerStartOrResumeDraftFingerprint(command, payload)
}

func DraftOwnerStartOrResumeDraftFingerprint(command DraftOwnerStartOrResumeDraftCommand, payload []byte) (string, error) {
	return draftCreationFingerprintForOwner(command.Principal, command.GameID, draftStartOrResumeAction, payload)
}

func draftCreationFingerprintForOwner(principal DraftOwner, gameID, action string, payload []byte) (string, error) {
	return draftFingerprint(draftStartEnvelope{
		PrincipalSubject: principal.Subject,
		SpaceID:          principal.SpaceID,
		OwnerKind:        persistedDraftOwnerKind(principal),
		ContextRef:       principal.ContextRef,
		GameID:           gameID,
		Action:           action,
		Payload:          payload,
	})
}

// draftCreationRecord describes a creation command as its receipt stores it.
func draftCreationRecord(command DraftOwnerStartOrResumeDraftCommand, action DraftCreationAction) (payload json.RawMessage, fingerprint string) {
	payload, _ = DraftOwnerStartOrResumeDraftPayload(command)
	fingerprint, _ = draftCreationFingerprintForOwner(command.Principal, command.GameID, string(action), payload)
	return payload, fingerprint
}

func ValidateDraftStartReceipt(command StartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceipt(command.forOwner(), DraftCreationActionStartOrResume, receipt)
}

func ValidateDraftAdditionalReceipt(command CreateAdditionalDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceipt(StartOrResumeDraftCommand(command).forOwner(), DraftCreationActionAdditional, receipt)
}

func ValidateProvisionalDraftStartReceipt(command ProvisionalStartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	if !command.Principal.IsProvisional() {
		return ErrInvalidDraft
	}
	return ValidateDraftOwnerStartReceipt(command, receipt)
}

func ValidateDraftOwnerStartReceipt(command DraftOwnerStartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	return validateDraftCreationReceipt(command, DraftCreationActionStartOrResume, receipt)
}

func NewDraftPrimarySwitchReceipt(command MakePrimaryDraftCommand, previous DraftID, outcome DraftMutationOutcome, now time.Time) (DraftPrimarySwitchReceipt, error) {
	if now.IsZero() || ValidateMakePrimaryDraftCommand(command) != nil ||
		outcome.DraftID != command.Target || outcome.Replayed {
		return DraftPrimarySwitchReceipt{}, ErrInvalidDraftCommand
	}
	payload, _ := canonicalDraftPayload(draftPrimaryPayload{OtherDraftID: previous})
	receipt := DraftPrimarySwitchReceipt{
		CommandID:                command.CommandID,
		Fingerprint:              primarySwitchFingerprint(command, payload),
		Target:                   command.Target,
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		CanonicalPayload:         payload,
		Outcome:                  outcome,
		ProcessedAt:              now.UTC(),
	}
	if err := ValidateDraftPrimarySwitchReceipt(command, receipt); err != nil {
		return DraftPrimarySwitchReceipt{}, err
	}
	return receipt, nil
}

func primarySwitchFingerprint(command MakePrimaryDraftCommand, payload json.RawMessage) string {
	fingerprint, _ := draftCommandFingerprintFromCanonical(AuthenticatedDraftOwner(command.Principal), draftActionMakePrimary,
		command.Target, command.ExpectedAggregateVersion, payload)
	return fingerprint
}

func ValidateDraftPrimarySwitchReceipt(command MakePrimaryDraftCommand, receipt DraftPrimarySwitchReceipt) error {
	_, err := DraftPrimarySwitchPreviousDraftID(receipt)
	if err != nil || ValidateMakePrimaryDraftCommand(command) != nil ||
		receipt.CommandID != command.CommandID || receipt.Target != command.Target ||
		receipt.ExpectedAggregateVersion != command.ExpectedAggregateVersion ||
		receipt.Fingerprint != primarySwitchFingerprint(command, receipt.CanonicalPayload) ||
		receipt.ProcessedAt.IsZero() || receipt.Outcome.Replayed || receipt.Outcome.DraftID != command.Target {
		return ErrInvalidDraft
	}
	return nil
}

// DraftPrimarySwitchPreviousDraftID returns the prior-primary ID captured in a
// scoped switch receipt. Empty is valid and means the target replaced no
// active primary. The payload must be canonical even when the caller only
// needs this cross-aggregate link.
func DraftPrimarySwitchPreviousDraftID(receipt DraftPrimarySwitchReceipt) (DraftID, error) {
	payload, err := decodeCanonical[draftPrimaryPayload](receipt.CanonicalPayload)
	if err != nil || !validPrimarySwitch(draftActionMakePrimary, receipt.Target, payload.OtherDraftID) {
		return "", ErrInvalidDraft
	}
	return payload.OtherDraftID, nil
}

// ValidateDraftPrimarySwitchReceiptAgainstDraft binds the scoped receipt to
// the target aggregate's immutable local command history. A syntactically
// valid snapshot is insufficient: it must be the exact historical result of
// this target's make-primary receipt.
func ValidateDraftPrimarySwitchReceiptAgainstDraft(command MakePrimaryDraftCommand, receipt DraftPrimarySwitchReceipt, target *Draft) error {
	if ValidateDraftPrimarySwitchReceipt(command, receipt) != nil || target.Validate() != nil ||
		!AuthenticatedDraftOwner(command.Principal).Equal(target.SourcePrincipal()) {
		return ErrInvalidDraft
	}
	// The fingerprint binds the target, the version and the previous primary.
	local := target.CommandReceipts[command.CommandID]
	if local.Fingerprint != receipt.Fingerprint || !local.ProcessedAt.Equal(receipt.ProcessedAt) ||
		!sameMutationOutcome(local.Outcome, receipt.Outcome) {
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
	previousID, _ := DraftPrimarySwitchPreviousDraftID(receipt)
	if previousID == "" {
		if previous != nil {
			return ErrInvalidDraft
		}
		return nil
	}
	if previous.Validate() != nil || previous.ID != previousID || !previous.SourcePrincipal().Equal(target.SourcePrincipal()) {
		return ErrInvalidDraft
	}
	local := previous.CommandReceipts[command.CommandID]
	yielded, _ := canonicalDraftPayload(draftPrimaryPayload{OtherDraftID: target.ID})
	if local.Action != draftActionRelinquishPrimary || !bytes.Equal(local.CanonicalPayload, yielded) || !local.ProcessedAt.Equal(receipt.ProcessedAt) {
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

func validateDraftCreationReceipt(command DraftOwnerStartOrResumeDraftCommand, action DraftCreationAction, receipt DraftStartReceipt) error {
	payload, fingerprint := draftCreationRecord(command, action)
	if ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil || receipt.CommandID != command.CommandID ||
		receipt.Fingerprint != fingerprint || !bytes.Equal(receipt.CanonicalPayload, payload) ||
		receipt.ProcessedAt.IsZero() || receipt.Outcome.Replayed ||
		receipt.Outcome.DraftID == "" || receipt.Outcome.AggregateVersion < 1 ||
		receipt.Outcome.ContentRevision < 1 || receipt.Outcome.ExpiresAt.IsZero() {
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
	return ValidateStoredDraftCreationReceiptForOwner(principal, gameID, DraftCreationReceipt{Receipt: receipt})
}

// DraftStartCommandFromReceipt reconstructs the immutable start/additional
// payload without relying on a current primary slot or later draft state.
func DraftStartCommandFromReceipt(gameID string, receipt DraftStartReceipt) (command StartOrResumeDraftCommand, action string, err error) {
	payload, err := decodeCanonical[draftStartPayload](receipt.CanonicalPayload)
	if err != nil {
		return StartOrResumeDraftCommand{}, "", err
	}
	return StartOrResumeDraftCommand{
		CommandID:      receipt.CommandID,
		GameID:         gameID,
		RulesetVersion: payload.RulesetVersion,
		DraftID:        payload.DraftID,
	}, draftStartOrResumeAction, nil
}

// ValidateDraftStartReceiptAgainstDraft proves a scoped start/additional
// receipt is pinned to a reachable immutable version of its draft. It accepts
// the snapshot-less M1 encoding only when that version can be reconstructed.
func ValidateDraftStartReceiptAgainstDraft(command StartOrResumeDraftCommand, receipt DraftStartReceipt, draft *Draft) error {
	if err := ValidateDraftStartReceipt(command, receipt); err != nil {
		return err
	}
	return ValidateDraftCreationReceiptAgainstDraft(command.Principal, command.GameID, DraftCreationReceipt{Receipt: receipt}, draft)
}

// ValidateDraftAdditionalReceiptAgainstDraft is the action-specific companion
// for additional draft creation receipts.
func ValidateDraftAdditionalReceiptAgainstDraft(command CreateAdditionalDraftCommand, receipt DraftStartReceipt, draft *Draft) error {
	if err := ValidateDraftAdditionalReceipt(command, receipt); err != nil {
		return err
	}
	return ValidateDraftCreationReceiptAgainstDraft(command.Principal, command.GameID, DraftCreationReceipt{Action: DraftCreationActionAdditional, Receipt: receipt}, draft)
}

// NewDraftCreationReceipt captures the M2-only action and immutable snapshot
// beside, rather than inside, the published M1 start receipt and outcome.
func NewDraftCreationReceipt(
	command StartOrResumeDraftCommand,
	action DraftCreationAction,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	return newDraftCreationReceipt(command.forOwner(), action, draft, now)
}

func newDraftCreationReceipt(command DraftOwnerStartOrResumeDraftCommand, action DraftCreationAction, draft *Draft, now time.Time) (DraftCreationReceipt, error) {
	if draft == nil || now.IsZero() || !validDraftCreationAction(action) || ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	payload, fingerprint := draftCreationRecord(command, action)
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
	if err := ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, receipt, draft); err != nil {
		return DraftCreationReceipt{}, err
	}
	return receipt, nil
}

func validDraftCreationAction(action DraftCreationAction) bool {
	return action == DraftCreationActionStartOrResume || action == DraftCreationActionAdditional
}

func NewProvisionalDraftCreationReceipt(
	command ProvisionalStartOrResumeDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	if !command.Principal.IsProvisional() {
		return DraftCreationReceipt{}, ErrInvalidDraftCommand
	}
	return NewDraftOwnerCreationReceipt(command, draft, now)
}

func NewDraftOwnerCreationReceipt(
	command DraftOwnerStartOrResumeDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	return newDraftCreationReceipt(command, DraftCreationActionStartOrResume, draft, now)
}

func NewDraftOwnerAdditionalCreationReceipt(
	command DraftOwnerCreateAdditionalDraftCommand,
	draft *Draft,
	now time.Time,
) (DraftCreationReceipt, error) {
	return newDraftCreationReceipt(DraftOwnerStartOrResumeDraftCommand(command), DraftCreationActionAdditional, draft, now)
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
	if !validDraftCreationAction(action) {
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
		return err
	}
	owned := command.forOwner()
	owned.Principal = principal
	return validateDraftCreationReceipt(owned, action, receipt.Receipt)
}

// ValidateDraftCreationReceiptAgainstDraft validates both the M1 receipt and
// the additive snapshot against the immutable command history. A nil
// Snapshot is accepted only for origin/main compatibility records; callers
// can reconstruct it through DraftCreationSnapshot.
func ValidateDraftCreationReceiptAgainstDraft(principal DraftPrincipal, gameID string, receipt DraftCreationReceipt, draft *Draft) error {
	return ValidateDraftCreationReceiptAgainstDraftForOwner(AuthenticatedDraftOwner(principal), gameID, receipt, draft)
}

func ValidateDraftCreationReceiptAgainstDraftForOwner(principal DraftOwner, gameID string, receipt DraftCreationReceipt, draft *Draft) error {
	_, err := DraftCreationSnapshotForOwner(principal, gameID, receipt, draft)
	return err
}

// DraftCreationSnapshot returns the immutable historical snapshot for a
// creation receipt. It never substitutes the draft's current lifecycle state.
func DraftCreationSnapshot(principal DraftPrincipal, gameID string, receipt DraftCreationReceipt, draft *Draft) (*DraftOutcomeSnapshot, error) {
	return DraftCreationSnapshotForOwner(AuthenticatedDraftOwner(principal), gameID, receipt, draft)
}

func DraftCreationSnapshotForOwner(principal DraftOwner, gameID string, receipt DraftCreationReceipt, draft *Draft) (*DraftOutcomeSnapshot, error) {
	if err := ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt); err != nil {
		return nil, err
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, receipt.Receipt.Outcome)
	if err != nil || !principal.Equal(draft.SourcePrincipal()) ||
		receipt.Snapshot != nil && !reflect.DeepEqual(receipt.Snapshot, snapshot) {
		return nil, ErrInvalidDraft
	}
	return snapshot, nil
}

// NewDraftMutationResult captures an immutable snapshot for one aggregate
// command in a separate additive record. The aggregate receipt remains the
// canonical command history; this result is its durable projection.
func NewDraftMutationResult(draft *Draft, commandID string) (DraftMutationResult, error) {
	versions, err := draft.history()
	if err != nil || ValidateDraftCommandID(commandID) != nil {
		return DraftMutationResult{}, ErrInvalidDraft
	}
	receipt, exists := draft.CommandReceipts[commandID]
	if !exists {
		return DraftMutationResult{}, ErrDraftNotFound
	}
	return draftMutationResult(versions, commandID, receipt.Action, receipt.Outcome), nil
}

// draftMutationResult projects what a command of a valid history did.
func draftMutationResult(versions []DraftOutcomeSnapshot, commandID, action string, outcome DraftMutationOutcome) DraftMutationResult {
	result := DraftMutationResult{CommandID: commandID, Action: action, Outcome: outcome, Snapshot: &versions[outcome.AggregateVersion-1]}
	if outcome.State == DraftStateSubmitted {
		result.CompetitionSnapshot = result.Snapshot.createdCompetition()
	}
	return result
}

// NewDraftClaimMutationResult captures the immutable result of the terminal
// ownership-claim receipt, which intentionally lives outside the provisional
// aggregate's pre-claim CommandReceipts.
func NewDraftClaimMutationResult(draft *Draft, commandID string) (DraftMutationResult, error) {
	versions, err := draft.history()
	if err != nil || draft.OwnershipClaim == nil || draft.OwnershipClaim.CommandID != commandID {
		return DraftMutationResult{}, ErrDraftNotFound
	}
	return draftMutationResult(versions, commandID, draftActionClaimAndSubmit, draft.OwnershipClaim.Outcome), nil
}

// ValidateDraftMutationResult proves a separately stored result is exactly
// the historical effect of its aggregate-local receipt, including the
// immutable submission competition projection when applicable.
func ValidateDraftMutationResult(draft *Draft, result DraftMutationResult) error {
	recorded := NewDraftMutationResult
	if result.Action == draftActionClaimAndSubmit {
		recorded = NewDraftClaimMutationResult
	}
	expected, err := recorded(draft, result.CommandID)
	if err != nil || !reflect.DeepEqual(expected, result) {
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
	input.CreatedAt = input.CreatedAt.UTC()
	return NewCompetitionGenesisCandidate(input, commandID)
}

// ValidateCompetitionMatchesSubmittedDraft verifies the durable join made by a
// draft submission. Competition.Validate alone intentionally permits normal
// lifecycle changes, but it cannot prove that a competition bearing a draft's
// deterministic ID was created from that draft's immutable terms.
func ValidateCompetitionMatchesSubmittedDraft(draft *Draft, competition *Competition) error {
	versions, err := draft.history()
	if err != nil || draft.State != DraftStateSubmitted || competition == nil || competition.Validate() != nil {
		return ErrInvalidCompetition
	}
	return validateCompetitionAgainstSubmittedInput(competition, versions[len(versions)-1].competitionInput(), draft.submissionCommandID())
}

func validateCompetitionAgainstSubmittedInput(competition *Competition, input NewCompetitionInput, commandID string) error {
	if competition.ID != input.ID || competition.Name != input.Name || competition.OwnerSpaceID != input.OwnerSpaceID ||
		competition.GameID != input.GameID || competition.RulesetVersion != input.RulesetVersion ||
		competition.ParticipantKind != input.ParticipantKind || competition.Visibility != input.Visibility ||
		competition.EnrollmentPolicy != input.EnrollmentPolicy || competition.Format != input.Format ||
		competition.RosterPolicy != input.RosterPolicy || competition.LeagueSpaceID != "" ||
		competition.PostLockWithdrawalPolicy != PostLockWithdrawalPolicyForfeit ||
		!competition.CreatedAt.Equal(input.CreatedAt) {
		return ErrInvalidCompetition
	}

	created := competition.ProcessedCommands[commandID]
	outcome, err := replayOutcome[CreateCompetitionOutcome](&created)
	if err != nil || created.Action != createCompetitionAction || created.PayloadHash != commandPayloadHash(createCompetitionAction, input) ||
		created.PreviousAggregateVersion != 0 || created.ReservedAggregateVersion != 0 ||
		created.AggregateVersion != 1 || !created.ProcessedAt.Equal(input.CreatedAt) ||
		outcome.CompetitionID != competition.ID {
		return ErrInvalidCompetition
	}
	return nil
}
