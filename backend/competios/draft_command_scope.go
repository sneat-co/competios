package competios

import "sort"

// DraftScopedCommandNamespacePageSize is the persistence page size for the
// immutable pre-ledger draft set. The namespace format itself supports
// multiple pages; the separate synchronous-migration limit below protects a
// user request and does not constrain an offline pre-sealed namespace.
const DraftScopedCommandNamespacePageSize = 256

// MaxLegacyScopedCommandDrafts is retained as the M2 test-fixture boundary
// name. It is a page size, not a maximum supported owner history.
const MaxLegacyScopedCommandDrafts = DraftScopedCommandNamespacePageSize

// MaxSynchronousLegacyScopedCommandDrafts bounds the one-time online M1-to-M2
// namespace seal performed in a user request. Larger persisted owners remain
// valid, but must be pre-sealed by an offline migration while the documented
// draft-write fence is closed; pretending to migrate them synchronously would
// exceed realistic request deadlines and memory.
const MaxSynchronousLegacyScopedCommandDrafts = 2 * DraftScopedCommandNamespacePageSize

// DraftScopedCommandNamespaceSchemaVersion identifies the immutable sealed
// compatibility set used while moving an owner from aggregate-local command
// receipts to the shared command ledger.
const DraftScopedCommandNamespaceSchemaVersion = 1

// DraftScopedCommandNamespace freezes the complete set of pre-ledger drafts
// whose aggregate-local receipts may still occupy a principal/Space/game
// command ID. Once sealed, every newer command is represented by the direct
// DraftScopedCommand ledger and need not expand this historical set.
//
// It deliberately repeats the natural key fields even though persistence uses
// a hashed key. A copied or collided record therefore fails closed before it
// can hide a legacy command-ID conflict.
type DraftScopedCommandNamespace struct {
	SchemaVersion  int            `json:"schemaVersion"`
	OwnerKind      DraftOwnerKind `json:"ownerKind,omitempty"`
	Subject        string         `json:"subject"`
	SpaceID        SpaceID        `json:"spaceID,omitempty"`
	ContextRef     string         `json:"contextRef,omitempty"`
	GameID         string         `json:"gameID"`
	LegacyDraftIDs []DraftID      `json:"legacyDraftIDs"`
}

// NewDraftScopedCommandNamespace returns the canonical, immutable migration
// seal for a principal/Space/game namespace. The supplied IDs are sorted so a
// repeated transaction attempt produces identical durable data.
func NewDraftScopedCommandNamespace(
	principal DraftPrincipal,
	gameID string,
	legacyDraftIDs []DraftID,
) (DraftScopedCommandNamespace, error) {
	return NewDraftScopedCommandNamespaceForOwner(
		AuthenticatedDraftOwner(principal),
		gameID,
		legacyDraftIDs,
	)
}

func NewDraftScopedCommandNamespaceForOwner(
	principal DraftOwner,
	gameID string,
	legacyDraftIDs []DraftID,
) (DraftScopedCommandNamespace, error) {
	namespace := DraftScopedCommandNamespace{
		SchemaVersion:  DraftScopedCommandNamespaceSchemaVersion,
		OwnerKind:      persistedDraftOwnerKind(principal),
		Subject:        principal.Subject,
		SpaceID:        principal.SpaceID,
		ContextRef:     principal.ContextRef,
		GameID:         gameID,
		LegacyDraftIDs: append(make([]DraftID, 0, len(legacyDraftIDs)), legacyDraftIDs...),
	}
	sort.Slice(namespace.LegacyDraftIDs, func(i, j int) bool {
		return namespace.LegacyDraftIDs[i] < namespace.LegacyDraftIDs[j]
	})
	if err := namespace.Validate(); err != nil {
		return DraftScopedCommandNamespace{}, err
	}
	return namespace, nil
}

func (n DraftScopedCommandNamespace) Validate() error {
	if n.SchemaVersion != DraftScopedCommandNamespaceSchemaVersion ||
		ValidateDraftOwner(DraftOwner{
			Kind:       n.OwnerKind,
			Subject:    n.Subject,
			SpaceID:    n.SpaceID,
			ContextRef: n.ContextRef,
		}) != nil ||
		n.GameID != chessRaidersGameID {
		return ErrInvalidDraft
	}
	for index, id := range n.LegacyDraftIDs {
		if ValidateDraftID(id) != nil || (index > 0 && n.LegacyDraftIDs[index-1] >= id) {
			return ErrInvalidDraft
		}
	}
	return nil
}

func (n DraftScopedCommandNamespace) Matches(principal DraftPrincipal, gameID string) bool {
	return n.MatchesOwner(AuthenticatedDraftOwner(principal), gameID)
}

func (n DraftScopedCommandNamespace) MatchesOwner(principal DraftOwner, gameID string) bool {
	return normalizedDraftOwnerKind(n.OwnerKind) == normalizedDraftOwnerKind(principal.Kind) &&
		n.Subject == principal.Subject && n.SpaceID == principal.SpaceID &&
		n.ContextRef == principal.ContextRef && n.GameID == gameID
}

// CloneDraftScopedCommandNamespace returns a value whose ID list does not
// alias its source.
func CloneDraftScopedCommandNamespace(namespace DraftScopedCommandNamespace) DraftScopedCommandNamespace {
	namespace.LegacyDraftIDs = append(make([]DraftID, 0, len(namespace.LegacyDraftIDs)), namespace.LegacyDraftIDs...)
	return namespace
}

// DraftScopedCommand is the durable command namespace entry for one trusted
// principal, Space and game. It deliberately contains only the semantic
// identity of a command; each operation keeps its full receipt in the
// aggregate or specialised receipt store that owns its outcome.
//
// Keeping this small record separate lets start, additional-draft, primary
// switch and aggregate-local mutations share one namespace without changing
// their established receipt shapes.
type DraftScopedCommand struct {
	CommandID   string  `json:"commandID"`
	GameID      string  `json:"gameID"`
	Action      string  `json:"action"`
	Target      DraftID `json:"target"`
	Fingerprint string  `json:"fingerprint"`
}

func (c DraftScopedCommand) Validate() error {
	if ValidateDraftCommandID(c.CommandID) != nil || c.GameID != chessRaidersGameID ||
		ValidateDraftID(c.Target) != nil || !validCommandHash(c.Fingerprint) {
		return ErrInvalidDraft
	}
	switch c.Action {
	case draftStartOrResumeAction, draftCreateAdditionalAction,
		draftActionUpdate, draftActionAbandon, draftActionSubmit,
		draftActionMakePrimary, draftActionClaimAndSubmit:
		return nil
	default:
		return ErrInvalidDraft
	}
}

func (c DraftScopedCommand) Matches(other DraftScopedCommand) bool {
	return c.CommandID == other.CommandID && c.GameID == other.GameID &&
		c.Action == other.Action && c.Target == other.Target && c.Fingerprint == other.Fingerprint
}

func DraftStartOrResumeScope(command StartOrResumeDraftCommand) (DraftScopedCommand, error) {
	if ValidateStartOrResumeDraftCommand(command) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	payload, err := StartOrResumeDraftPayload(command)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	fingerprint, err := StartOrResumeDraftFingerprint(command, payload)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, command.GameID, draftStartOrResumeAction, command.DraftID, fingerprint)
}

func ProvisionalDraftStartOrResumeScope(command ProvisionalStartOrResumeDraftCommand) (DraftScopedCommand, error) {
	if ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return DraftOwnerStartOrResumeScope(command)
}

func DraftOwnerStartOrResumeScope(command DraftOwnerStartOrResumeDraftCommand) (DraftScopedCommand, error) {
	if ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	payload, err := DraftOwnerStartOrResumeDraftPayload(command)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	fingerprint, err := DraftOwnerStartOrResumeDraftFingerprint(command, payload)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, command.GameID, draftStartOrResumeAction, command.DraftID, fingerprint)
}

func DraftCreateAdditionalScope(command CreateAdditionalDraftCommand) (DraftScopedCommand, error) {
	if ValidateCreateAdditionalDraftCommand(command) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	payload, err := CreateAdditionalDraftPayload(command)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	fingerprint, err := CreateAdditionalDraftFingerprint(command, payload)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, command.GameID, draftCreateAdditionalAction, command.DraftID, fingerprint)
}

func DraftOwnerCreateAdditionalScope(command DraftOwnerCreateAdditionalDraftCommand) (DraftScopedCommand, error) {
	if ValidateDraftOwnerCreateAdditionalDraftCommand(command) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	payload, err := DraftOwnerCreateAdditionalDraftPayload(command)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	fingerprint, err := DraftOwnerCreateAdditionalDraftFingerprint(command, payload)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, command.GameID, draftCreateAdditionalAction, command.DraftID, fingerprint)
}

// DraftMakePrimaryScope builds the namespace entry after the transaction has
// read the current primary slot. The previous-primary ID is part of the
// idempotency fingerprint, so deriving it before that read would weaken the
// command identity.
func DraftMakePrimaryScope(command MakePrimaryDraftCommand, gameID string, previous DraftID) (DraftScopedCommand, error) {
	if ValidateMakePrimaryDraftCommand(command) != nil || gameID != chessRaidersGameID ||
		(ValidateDraftID(previous) != nil && previous != "") || previous == command.Target {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	payload, err := canonicalDraftPayload(draftPrimaryPayload{OtherDraftID: previous})
	if err != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(AuthenticatedDraftOwner(command.Principal), draftActionMakePrimary, command.Target, command.ExpectedAggregateVersion, payload)
	if err != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionMakePrimary, command.Target, fingerprint)
}

func DraftUpdateScope(command DraftUpdateCommand, gameID string) (DraftScopedCommand, error) {
	fingerprint, err := DraftCommandFingerprint(command.Principal, draftActionUpdate, command.Target, command.ExpectedAggregateVersion, command.Patch)
	if err != nil || gameID != chessRaidersGameID {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionUpdate, command.Target, fingerprint)
}

func ProvisionalDraftUpdateScope(command ProvisionalDraftUpdateCommand, gameID string) (DraftScopedCommand, error) {
	if !command.Principal.IsProvisional() {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return DraftOwnerUpdateScope(command, gameID)
}

func DraftOwnerUpdateScope(command DraftOwnerUpdateCommand, gameID string) (DraftScopedCommand, error) {
	fingerprint, err := DraftOwnerCommandFingerprint(command.Principal, draftActionUpdate, command.Target, command.ExpectedAggregateVersion, command.Patch)
	if err != nil || gameID != chessRaidersGameID {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionUpdate, command.Target, fingerprint)
}

func DraftAbandonScope(command DraftAbandonCommand, gameID string) (DraftScopedCommand, error) {
	fingerprint, err := DraftCommandFingerprint(command.Principal, draftActionAbandon, command.Target, command.ExpectedAggregateVersion, struct{}{})
	if err != nil || gameID != chessRaidersGameID {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionAbandon, command.Target, fingerprint)
}

func ProvisionalDraftAbandonScope(command ProvisionalDraftAbandonCommand, gameID string) (DraftScopedCommand, error) {
	if !command.Principal.IsProvisional() {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return DraftOwnerAbandonScope(command, gameID)
}

func DraftOwnerAbandonScope(command DraftOwnerAbandonCommand, gameID string) (DraftScopedCommand, error) {
	fingerprint, err := DraftOwnerCommandFingerprint(command.Principal, draftActionAbandon, command.Target, command.ExpectedAggregateVersion, struct{}{})
	if err != nil || gameID != chessRaidersGameID {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionAbandon, command.Target, fingerprint)
}

func DraftSubmitScope(command DraftSubmitCommand, gameID string) (DraftScopedCommand, error) {
	fingerprint, err := DraftCommandFingerprint(command.Principal, draftActionSubmit, command.Target, command.ExpectedAggregateVersion, struct{}{})
	if err != nil || gameID != chessRaidersGameID {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	return draftScopedCommand(command.CommandID, gameID, draftActionSubmit, command.Target, fingerprint)
}

func draftScopedCommand(commandID, gameID, action string, target DraftID, fingerprint string) (DraftScopedCommand, error) {
	command := DraftScopedCommand{CommandID: commandID, GameID: gameID, Action: action, Target: target, Fingerprint: fingerprint}
	if err := command.Validate(); err != nil {
		return DraftScopedCommand{}, err
	}
	return command, nil
}

func DraftScopeFromStartReceipt(gameID string, receipt DraftStartReceipt) (DraftScopedCommand, error) {
	command, _, err := DraftStartCommandFromReceipt(gameID, receipt)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, gameID, draftStartOrResumeAction, command.DraftID, receipt.Fingerprint)
}

// DraftScopeFromCreationReceipt preserves the explicit M2 creation action in
// an additive envelope while DraftStartReceipt remains the released M1 shape.
func DraftScopeFromCreationReceipt(gameID string, receipt DraftCreationReceipt) (DraftScopedCommand, error) {
	command, action, err := DraftCreationCommandFromReceipt(gameID, receipt)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(command.CommandID, gameID, string(action), command.DraftID, receipt.Receipt.Fingerprint)
}

func DraftScopeFromPrimarySwitchReceipt(gameID string, receipt DraftPrimarySwitchReceipt) (DraftScopedCommand, error) {
	return draftScopedCommand(receipt.CommandID, gameID, draftActionMakePrimary, receipt.Target, receipt.Fingerprint)
}

func DraftScopeFromAggregateReceipt(gameID string, receipt DraftCommandReceipt) (DraftScopedCommand, error) {
	if receipt.Action == draftActionRelinquishPrimary {
		return DraftScopedCommand{}, ErrDraftNotFound
	}
	return draftScopedCommand(receipt.CommandID, gameID, receipt.Action, receipt.Target, receipt.Fingerprint)
}
