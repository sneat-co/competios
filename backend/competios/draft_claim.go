package competios

import (
	"encoding/json"
	"reflect"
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

func draftClaimCanonicalPayload(command DraftClaimAndSubmitCommand, draft *Draft) (json.RawMessage, error) {
	if ValidateDraftClaimAndSubmitCommand(command) != nil || draft == nil ||
		draft.ID != command.DraftID || draft.GameID != chessRaidersGameID ||
		!command.Source.Equal(draft.SourcePrincipal()) ||
		validateDraftContent(draft.Content) != nil {
		return nil, ErrInvalidDraftCommand
	}
	return canonicalDraftPayload(draftClaimPayload{
		Source:           canonicalDraftPrincipal(command.Source),
		Target:           canonicalDraftPrincipal(command.Target),
		CompetitionID:    DraftCompetitionID(draft.ID),
		Title:            draft.Content.Title,
		GameID:           draft.GameID,
		RulesetVersion:   draft.RulesetVersion,
		ParticipantKind:  draft.Content.ParticipantKind,
		Visibility:       draft.Content.Visibility,
		EnrollmentPolicy: draft.Content.EnrollmentPolicy,
		Format:           draft.Content.Format,
		RosterPolicy:     draft.Content.RosterPolicy,
		SeedingPolicy:    draft.Content.SeedingPolicy,
		SchedulingPolicy: draft.Content.SchedulingPolicy,
		EconomicMode:     draft.Content.EconomicMode,
	})
}

func DraftClaimAndSubmitScope(command DraftClaimAndSubmitCommand, draft *Draft) (DraftScopedCommand, error) {
	if ValidateDraftClaimAndSubmitCommand(command) != nil || draft == nil {
		return DraftScopedCommand{}, ErrInvalidDraftCommand
	}
	if draft.OwnershipClaim != nil {
		claim := draft.OwnershipClaim
		if claim.CommandID != command.CommandID ||
			claim.ExpectedAggregateVersion != command.ExpectedAggregateVersion ||
			!claim.Source.Equal(command.Source) || !claim.Target.Equal(command.Target) {
			return DraftScopedCommand{}, ErrCommandConflict
		}
		return draftScopedCommand(
			command.CommandID,
			draft.GameID,
			draftActionClaimAndSubmit,
			draft.ID,
			claim.Fingerprint,
		)
	}
	payload, err := draftClaimCanonicalPayload(command, draft)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(
		command.Target,
		draftActionClaimAndSubmit,
		command.DraftID,
		command.ExpectedAggregateVersion,
		payload,
	)
	if err != nil {
		return DraftScopedCommand{}, err
	}
	return draftScopedCommand(
		command.CommandID,
		draft.GameID,
		draftActionClaimAndSubmit,
		draft.ID,
		fingerprint,
	)
}

func ClaimAndSubmitDraft(draft *Draft, command DraftClaimAndSubmitCommand, now time.Time) (DraftSubmission, error) {
	if draft == nil {
		return DraftSubmission{}, ErrDraftNotFound
	}
	if ValidateDraftClaimAndSubmitCommand(command) != nil || now.IsZero() ||
		!command.Source.Equal(draft.SourcePrincipal()) {
		return DraftSubmission{}, ErrDraftNotFound
	}
	if claim := draft.OwnershipClaim; claim != nil {
		if claim.CommandID != command.CommandID ||
			claim.ExpectedAggregateVersion != command.ExpectedAggregateVersion ||
			!claim.Source.Equal(command.Source) || !claim.Target.Equal(command.Target) {
			return DraftSubmission{}, ErrCommandConflict
		}
		if err := draft.Validate(); err != nil {
			return DraftSubmission{}, ErrInvalidDraft
		}
		scope, err := DraftClaimAndSubmitScope(command, draft)
		if err != nil || scope.Fingerprint != claim.Fingerprint {
			return DraftSubmission{}, ErrInvalidDraft
		}
		outcome := CloneDraftMutationOutcome(claim.Outcome)
		outcome.Replayed = true
		return DraftSubmission{Outcome: outcome}, nil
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
	if draft.State != DraftStateActive || !draft.SourcePrincipal().IsProvisional() {
		return DraftSubmission{}, draftStateError(draft.State)
	}
	if err := draft.Validate(); err != nil {
		return DraftSubmission{}, err
	}
	payload, err := draftClaimCanonicalPayload(command, draft)
	if err != nil {
		return DraftSubmission{}, err
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(
		command.Target,
		draftActionClaimAndSubmit,
		command.DraftID,
		command.ExpectedAggregateVersion,
		payload,
	)
	if err != nil {
		return DraftSubmission{}, err
	}
	input := NewCompetitionInput{
		ID:               DraftCompetitionID(draft.ID),
		Name:             draft.Content.Title,
		OwnerSpaceID:     command.Target.SpaceID,
		GameID:           draft.GameID,
		RulesetVersion:   draft.RulesetVersion,
		ParticipantKind:  draft.Content.ParticipantKind,
		Visibility:       draft.Content.Visibility,
		EnrollmentPolicy: draft.Content.EnrollmentPolicy,
		Format:           draft.Content.Format,
		RosterPolicy:     draft.Content.RosterPolicy,
		CreatedAt:        now.UTC(),
	}
	if _, err := NewCompetitionFromDraftSubmission(input, command.CommandID); err != nil {
		return DraftSubmission{}, err
	}
	draft.State = DraftStateSubmitted
	draft.CompetitionID = input.ID
	draft.AggregateVersion++
	draft.ContentRevision++
	draft.LastMutation = now.UTC()
	outcome := draft.mutationOutcome()
	draft.OwnershipClaim = &DraftOwnershipClaim{
		CommandID:                command.CommandID,
		Source:                   canonicalDraftPrincipal(command.Source),
		Target:                   canonicalDraftPrincipal(command.Target),
		Fingerprint:              fingerprint,
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		CanonicalPayload:         append(json.RawMessage(nil), payload...),
		Outcome:                  persistedDraftMutationOutcome(outcome),
		ClaimedAt:                now.UTC(),
	}
	if err := draft.Validate(); err != nil {
		return DraftSubmission{}, err
	}
	return DraftSubmission{Outcome: outcome, CompetitionInput: input}, nil
}

func validateDraftOwnershipClaim(
	draft *Draft,
	claim *DraftOwnershipClaim,
	content DraftContent,
	aggregateVersion int64,
	contentRevision int64,
	lastMutation time.Time,
	expiresAt time.Time,
) error {
	if draft == nil || claim == nil ||
		ValidateDraftCommandID(claim.CommandID) != nil ||
		ValidateDraftOwner(claim.Source) != nil || !claim.Source.IsProvisional() ||
		ValidateDraftOwner(claim.Target) != nil || !claim.Target.IsAuthenticated() ||
		!claim.Source.Equal(draft.SourcePrincipal()) ||
		claim.ExpectedAggregateVersion != aggregateVersion ||
		claim.ClaimedAt.IsZero() || claim.ClaimedAt.Before(lastMutation) ||
		!claim.ClaimedAt.Before(expiresAt) ||
		!validCommandHash(claim.Fingerprint) ||
		len(claim.CanonicalPayload) == 0 || !json.Valid(claim.CanonicalPayload) ||
		claim.Outcome.Replayed || claim.Outcome.DraftID != draft.ID ||
		claim.Outcome.State != DraftStateSubmitted ||
		claim.Outcome.CompetitionID != DraftCompetitionID(draft.ID) ||
		claim.Outcome.AggregateVersion != aggregateVersion+1 ||
		claim.Outcome.ContentRevision != contentRevision+1 ||
		!claim.Outcome.ExpiresAt.Equal(expiresAt) {
		return ErrInvalidDraft
	}
	command := DraftClaimAndSubmitCommand{
		CommandID:                claim.CommandID,
		Source:                   claim.Source,
		Target:                   claim.Target,
		DraftID:                  draft.ID,
		ExpectedAggregateVersion: aggregateVersion,
	}
	copyForPayload := *draft
	copyForPayload.Content = content
	copyForPayload.OwnershipClaim = nil
	payload, err := draftClaimCanonicalPayload(command, &copyForPayload)
	if err != nil || !reflect.DeepEqual(payload, claim.CanonicalPayload) {
		return ErrInvalidDraft
	}
	fingerprint, err := draftCommandFingerprintFromCanonical(
		claim.Target,
		draftActionClaimAndSubmit,
		draft.ID,
		aggregateVersion,
		payload,
	)
	if err != nil || fingerprint != claim.Fingerprint {
		return ErrInvalidDraft
	}
	return nil
}
