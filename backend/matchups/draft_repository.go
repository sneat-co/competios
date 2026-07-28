package matchups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

const (
	draftStartOrResumeAction = "draft.start-or-resume"
	maxDraftKeyComponent     = 128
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

type draftStartPayload struct {
	DraftID        DraftID `json:"draftID"`
	RulesetVersion string  `json:"rulesetVersion"`
}

type draftStartEnvelope struct {
	PrincipalSubject string          `json:"principalSubject"`
	SpaceID          SpaceID         `json:"spaceID"`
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

func StartOrResumeDraftPayload(command StartOrResumeDraftCommand) (json.RawMessage, error) {
	return canonicalDraftPayload(draftStartPayload{
		DraftID:        command.DraftID,
		RulesetVersion: command.RulesetVersion,
	})
}

func StartOrResumeDraftFingerprint(command StartOrResumeDraftCommand, payload []byte) (string, error) {
	envelope, err := json.Marshal(draftStartEnvelope{
		PrincipalSubject: command.Principal.Subject,
		SpaceID:          command.Principal.SpaceID,
		GameID:           command.GameID,
		Action:           draftStartOrResumeAction,
		Payload:          payload,
	})
	if err != nil {
		return "", ErrInvalidDraftCommand
	}
	sum := sha256.Sum256(envelope)
	return hex.EncodeToString(sum[:]), nil
}

func ValidateDraftStartReceipt(command StartOrResumeDraftCommand, receipt DraftStartReceipt) error {
	if ValidateStartOrResumeDraftCommand(command) != nil {
		return ErrInvalidDraft
	}
	payload, err := StartOrResumeDraftPayload(command)
	if err != nil || receipt.CommandID != command.CommandID ||
		!validCommandHash(receipt.Fingerprint) ||
		!json.Valid(receipt.CanonicalPayload) ||
		string(receipt.CanonicalPayload) != string(payload) ||
		receipt.ProcessedAt.IsZero() || receipt.Outcome.Replayed ||
		receipt.Outcome.DraftID == "" || receipt.Outcome.AggregateVersion < 1 ||
		receipt.Outcome.ContentRevision < 1 || receipt.Outcome.ExpiresAt.IsZero() {
		return ErrInvalidDraft
	}
	fingerprint, err := StartOrResumeDraftFingerprint(command, payload)
	if err != nil || fingerprint != receipt.Fingerprint {
		return ErrInvalidDraft
	}
	return nil
}

// ValidateStoredDraftStartReceipt validates a persisted receipt without a
// caller command. It reconstructs the immutable candidate payload first, then
// verifies the principal/context-bound fingerprint and outcome shape.
func ValidateStoredDraftStartReceipt(principal DraftPrincipal, gameID string, receipt DraftStartReceipt) error {
	var payload draftStartPayload
	if err := json.Unmarshal(receipt.CanonicalPayload, &payload); err != nil {
		return ErrInvalidDraft
	}
	canonical, err := canonicalDraftPayload(payload)
	if err != nil || string(canonical) != string(receipt.CanonicalPayload) {
		return ErrInvalidDraft
	}
	return ValidateDraftStartReceipt(StartOrResumeDraftCommand{
		CommandID:      receipt.CommandID,
		Principal:      principal,
		GameID:         gameID,
		RulesetVersion: payload.RulesetVersion,
		DraftID:        payload.DraftID,
	}, receipt)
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
	if competition.Name != input.Name || competition.OwnerSpaceID != input.OwnerSpaceID ||
		competition.GameID != input.GameID || competition.RulesetVersion != input.RulesetVersion ||
		competition.ParticipantKind != input.ParticipantKind || competition.Visibility != input.Visibility ||
		competition.EnrollmentPolicy != input.EnrollmentPolicy || competition.Format != input.Format ||
		competition.RosterPolicy != input.RosterPolicy || competition.LeagueSpaceID != "" ||
		competition.PostLockWithdrawalPolicy != PostLockWithdrawalPolicyForfeit ||
		!competition.CreatedAt.Equal(input.CreatedAt) {
		return ErrInvalidCompetition
	}

	createReceipt, exists := competition.ProcessedCommands[submitReceipt.CommandID]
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
