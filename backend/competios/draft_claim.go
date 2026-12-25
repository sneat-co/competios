package competios

import (
	"bytes"
	"encoding/json"
	"time"
)

const draftActionClaimAndSubmit = "draft.claim-and-submit"

// DraftClaimAndSubmitCommand contains two trusted contexts resolved through
// independent application ports. Source is server-validated provisional
// ownership; Target is the authenticated actor and authorised Space.
type DraftClaimAndSubmitCommand struct {
	CommandID                string
	Source                   DraftOwner
	Target                   DraftOwner
	DraftID                  DraftID
	ExpectedAggregateVersion int64
}

type draftClaimPayload struct {
	Source           DraftOwner            `json:"source"`
	Target           DraftOwner            `json:"target"`
	CompetitionID    CompetitionID         `json:"competitionID"`
	Title            string                `json:"title"`
	GameID           string                `json:"gameID"`
	RulesetVersion   string                `json:"rulesetVersion"`
	ParticipantKind  ParticipantKind       `json:"participantKind"`
	Visibility       Visibility            `json:"visibility"`
	EnrollmentPolicy EnrollmentPolicy      `json:"enrollmentPolicy"`
	Format           Format                `json:"format"`
	RosterPolicy     RosterPolicy          `json:"rosterPolicy"`
	SeedingPolicy    DraftSeedingPolicy    `json:"seedingPolicy"`
	SchedulingPolicy DraftSchedulingPolicy `json:"schedulingPolicy"`
	EconomicMode     EconomicMode          `json:"economicMode"`
}

func ValidateDraftClaimAndSubmitCommand(command DraftClaimAndSubmitCommand) error {
	if ValidateDraftCommandID(command.CommandID) != nil ||
		ValidateDraftOwner(command.Source) != nil || !command.Source.IsProvisional() ||
		ValidateDraftOwner(command.Target) != nil || !command.Target.IsAuthenticated() ||
		ValidateDraftID(command.DraftID) != nil || command.ExpectedAggregateVersion < 1 {
		return ErrInvalidDraftCommand
	}
	return nil
}

// draftClaimRecord describes the claim of one version of a Draft.
func draftClaimRecord(command DraftClaimAndSubmitCommand, version *DraftOutcomeSnapshot) (payload json.RawMessage, fingerprint string) {
	payload, _ = canonicalDraftPayload(draftClaimPayload{
		Source:           canonicalDraftPrincipal(command.Source),
		Target:           canonicalDraftPrincipal(command.Target),
		CompetitionID:    DraftCompetitionID(version.DraftID),
		Title:            version.Content.Title,
		GameID:           version.GameID,
		RulesetVersion:   version.RulesetVersion,
		ParticipantKind:  version.Content.ParticipantKind,
		Visibility:       version.Content.Visibility,
		EnrollmentPolicy: version.Content.EnrollmentPolicy,
		Format:           version.Content.Format,
		RosterPolicy:     version.Content.RosterPolicy,
		SeedingPolicy:    version.Content.SeedingPolicy,
		SchedulingPolicy: version.Content.SchedulingPolicy,
		EconomicMode:     version.Content.EconomicMode,
	})
	fingerprint, _ = draftCommandFingerprintFromCanonical(command.Target, draftActionClaimAndSubmit, command.DraftID, command.ExpectedAggregateVersion, payload)
	return payload, fingerprint
}

// claimed returns the version that a claim at the given time creates.
func (s *DraftOutcomeSnapshot) claimed(target DraftOwner, at time.Time) *DraftOutcomeSnapshot {
	next := s.next(DraftStateSubmitted)
	next.setOwner(target)
	next.LastMutation = at
	return next
}

// records tells whether the claim is the result of the command.
func (c *DraftOwnershipClaim) records(command DraftClaimAndSubmitCommand) bool {
	return c.CommandID == command.CommandID && c.ExpectedAggregateVersion == command.ExpectedAggregateVersion &&
		c.Source.Equal(command.Source) && c.Target.Equal(command.Target)
}

func DraftClaimAndSubmitScope(command DraftClaimAndSubmitCommand, draft *Draft) (DraftScopedCommand, error) {
	if ValidateDraftClaimAndSubmitCommand(command) != nil || draft == nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	if claim := draft.OwnershipClaim; claim != nil {
		if !claim.records(command) {
			return DraftScopedCommand{}, ErrCommandConflict
		}
		return draftScopedCommand(command.CommandID, draft.GameID, draftActionClaimAndSubmit, draft.ID, claim.Fingerprint)
	}
	if draft.ID != command.DraftID || draft.GameID != chessRaidersGameID ||
		!command.Source.Equal(draft.SourcePrincipal()) || validateDraftContent(draft.Content) != nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	_, fingerprint := draftClaimRecord(command, draft.outcomeSnapshot())
	return draftScopedCommand(command.CommandID, draft.GameID, draftActionClaimAndSubmit, draft.ID, fingerprint)
}

func ClaimAndSubmitDraft(draft *Draft, command DraftClaimAndSubmitCommand, now time.Time) (DraftSubmission, error) {
	if draft == nil || ValidateDraftClaimAndSubmitCommand(command) != nil || now.IsZero() ||
		!command.Source.Equal(draft.SourcePrincipal()) {
		return DraftSubmission{}, ErrDraftNotFound
	}
	if claim := draft.OwnershipClaim; claim != nil {
		if !claim.records(command) {
			return DraftSubmission{}, ErrCommandConflict
		}
		if err := draft.Validate(); err != nil {
			return DraftSubmission{}, err
		}
		return DraftSubmission{Outcome: replayDraftOutcome(claim.Outcome)}, nil
	}
	if _, exists := draft.CommandReceipts[command.CommandID]; exists {
		return DraftSubmission{}, ErrCommandConflict
	}
	if now.Before(draft.CreatedAt) || now.Before(draft.LastMutation) {
		return DraftSubmission{}, ErrInvalidDraftCommand
	}
	if draft.ExpireIfDue(now) || draft.State == DraftStateExpired {
		return DraftSubmission{}, ErrDraftExpired
	}
	if err := draft.checkExpectedVersion(command.ExpectedAggregateVersion); err != nil {
		return DraftSubmission{}, err
	}
	if draft.State != DraftStateActive {
		return DraftSubmission{}, draftStateError(draft.State)
	}
	versions, err := draft.history()
	if err != nil {
		return DraftSubmission{}, err
	}
	current := &versions[len(versions)-1]
	payload, fingerprint := draftClaimRecord(command, current)
	claimed := current.claimed(command.Target, now.UTC())
	draft.State, draft.CompetitionID = claimed.State, claimed.CompetitionID
	draft.AggregateVersion, draft.ContentRevision = claimed.AggregateVersion, claimed.ContentRevision
	draft.LastMutation = claimed.LastMutation
	outcome := draft.mutationOutcome()
	draft.OwnershipClaim = &DraftOwnershipClaim{
		CommandID:                command.CommandID,
		Source:                   canonicalDraftPrincipal(command.Source),
		Target:                   canonicalDraftPrincipal(command.Target),
		Fingerprint:              fingerprint,
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		CanonicalPayload:         payload,
		Outcome:                  outcome,
		ClaimedAt:                claimed.LastMutation,
	}
	return DraftSubmission{Outcome: outcome, CompetitionInput: claimed.competitionInput()}, nil
}

// replayClaim returns the version that the claim created and reports whether
// the claim is valid.
func (s *DraftOutcomeSnapshot) replayClaim(source DraftOwner, claim DraftOwnershipClaim) (*DraftOutcomeSnapshot, bool) {
	command := DraftClaimAndSubmitCommand{
		CommandID:                claim.CommandID,
		Source:                   claim.Source,
		Target:                   claim.Target,
		DraftID:                  s.DraftID,
		ExpectedAggregateVersion: claim.ExpectedAggregateVersion,
	}
	payload, fingerprint := draftClaimRecord(command, s)
	next := s.claimed(claim.Target, claim.ClaimedAt)
	return next, ValidateDraftClaimAndSubmitCommand(command) == nil && claim.Source.Equal(source) &&
		claim.ExpectedAggregateVersion == s.AggregateVersion && s.State == DraftStateActive &&
		!claim.ClaimedAt.Before(s.LastMutation) && claim.ClaimedAt.Before(s.ExpiresAt) &&
		claim.Fingerprint == fingerprint && bytes.Equal(claim.CanonicalPayload, payload) &&
		!claim.Outcome.Replayed && sameMutationOutcome(claim.Outcome, next.mutationOutcome())
}
