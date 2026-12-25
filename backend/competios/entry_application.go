package competios

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const entryActionWithdraw = "withdraw-entry"

// IndividualEnrollmentApplicationService is the additive M4a application
// boundary for open individual competitions. Later team and organiser slices
// use separate capabilities so unsupported transitions remain unavailable.
type IndividualEnrollmentApplicationService struct {
	competitions Repository
	authority    IndividualEnrollmentAuthority
	clock        CompetitionClock
}

func NewIndividualEnrollmentApplicationService(
	competitions Repository,
	authority IndividualEnrollmentAuthority,
	clock CompetitionClock,
) (*IndividualEnrollmentApplicationService, error) {
	if competitions == nil || authority == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	return &IndividualEnrollmentApplicationService{
		competitions: competitions,
		authority:    authority,
		clock:        clock,
	}, nil
}

var _ contract4competios.IndividualEnrollmentApplication = (*IndividualEnrollmentApplicationService)(nil)

func (s *IndividualEnrollmentApplicationService) GetCompetition(
	ctx context.Context,
	request contract4competios.GetCompetitionRequest,
) (contract4competios.CompetitionProjection, error) {
	if request.Purpose != contract4competios.ProjectionPurposePublic ||
		!validPublicCompetitionCaller(request.Caller) {
		return contract4competios.CompetitionProjection{}, contract4competios.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil || competition.Visibility != VisibilityPublic {
		return contract4competios.CompetitionProjection{}, mapEnrollmentError(err)
	}
	return projectCompetitionSnapshot(competitionOutcomeSnapshot(competition)), nil
}

func (s *IndividualEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request contract4competios.GetEntryRequest,
) (contract4competios.EntryProjection, error) {
	identity, err := s.resolveIdentity(ctx, request.Caller)
	if err != nil {
		return contract4competios.EntryProjection{}, err
	}
	if request.Purpose != contract4competios.ProjectionPurposeParticipant ||
		request.EntryID == "" {
		return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil {
		return contract4competios.EntryProjection{}, mapEnrollmentError(err)
	}
	snapshot, err := competition.EntryLifecycleSnapshot(EntryID(request.EntryID))
	if err != nil || snapshot.ParticipantID != ParticipantID(identity.UserID) {
		return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
	}
	return projectIndividualEntry(
		snapshot,
		competition.Version,
		competition.Status == CompetitionStatusEnrolling,
	), nil
}

func (s *IndividualEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command contract4competios.RequestEntryCommand,
) (contract4competios.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.EntryID == "" ||
		command.Participant.Kind != contract4competios.ParticipantIndividual ||
		command.Participant.UserID != contract4competios.UserID(identity.UserID) ||
		command.Participant.TeamSpaceID != "" ||
		len(command.Participant.SelectedMemberIDs) != 0 {
		return contract4competios.EntryOutcome{}, contract4competios.ErrInvalidTransition
	}
	internal := requestIndividualEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  EntryID(command.EntryID),
		ParticipantID:            ParticipantID(identity.UserID),
		ActorUserID:              identity.UserID,
		AuthorityEvidenceID:      identity.EvidenceID,
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil || current.Visibility != VisibilityPublic {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	if replayed, found, replayErr := current.replayIndividualEntryMutation(
		internal.CommandID,
		entryActionRequestIndividual,
		individualEntryCommandPayload{
			ExpectedAggregateVersion: internal.ExpectedAggregateVersion,
			EntryID:                  internal.EntryID,
			ParticipantID:            internal.ParticipantID,
			ActorUserID:              internal.ActorUserID,
		},
	); replayErr != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(replayErr)
	} else if found {
		return projectIndividualEntryOutcome(command.CompetitionID, replayed, true), nil
	}
	now := s.now()
	var outcome IndividualEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			if competition.Visibility != VisibilityPublic {
				return ErrCompetitionNotFound
			}
			var updateErr error
			outcome, updateErr = competition.requestIndividualEntry(internal, now)
			return updateErr
		},
	)
	if err != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, true), nil
}

func (s *IndividualEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command contract4competios.WithdrawEntryCommand,
) (contract4competios.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil || command.Metadata.CommandID == "" || command.EntryID == "" {
		return contract4competios.EntryOutcome{}, contract4competios.ErrInvalidTransition
	}
	internal := withdrawIndividualEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  EntryID(command.EntryID),
		ParticipantID:            ParticipantID(identity.UserID),
		ActorUserID:              identity.UserID,
		AuthorityEvidenceID:      identity.EvidenceID,
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	snapshot, err := current.EntryLifecycleSnapshot(internal.EntryID)
	if err != nil || snapshot.ParticipantID != internal.ParticipantID {
		return contract4competios.EntryOutcome{}, contract4competios.ErrNotFound
	}
	if replayed, found, replayErr := current.replayIndividualEntryMutation(
		internal.CommandID,
		entryActionWithdrawIndividual,
		individualEntryCommandPayload{
			ExpectedAggregateVersion: internal.ExpectedAggregateVersion,
			EntryID:                  internal.EntryID,
			ParticipantID:            internal.ParticipantID,
			ActorUserID:              internal.ActorUserID,
		},
	); replayErr != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(replayErr)
	} else if found {
		return projectIndividualEntryOutcome(command.CompetitionID, replayed, false), nil
	}
	now := s.now()
	var outcome IndividualEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			current, snapshotErr := competition.EntryLifecycleSnapshot(EntryID(command.EntryID))
			if snapshotErr != nil || current.ParticipantID != ParticipantID(identity.UserID) {
				return ErrEntryNotFound
			}
			var updateErr error
			outcome, updateErr = competition.withdrawIndividualEntry(internal, now)
			return updateErr
		},
	)
	if err != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, false), nil
}

func (s *IndividualEnrollmentApplicationService) resolveIdentity(
	ctx context.Context,
	caller contract4competios.CallerContext,
) (IndividualEnrollmentIdentity, error) {
	identity, err := s.authority.ResolveIndividualEnrollmentIdentity(ctx, caller)
	if err != nil ||
		caller.Principal.Kind != contract4competios.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		caller.Principal.Provisional != nil ||
		strings.TrimSpace(identity.UserID) == "" ||
		strings.TrimSpace(identity.EvidenceID) == "" {
		return IndividualEnrollmentIdentity{}, contract4competios.ErrNotFound
	}
	return identity, nil
}

func (s *IndividualEnrollmentApplicationService) now() time.Time {
	return s.clock().UTC()
}

func projectIndividualEntry(
	snapshot EntryLifecycleSnapshot,
	aggregateVersion int64,
	withdrawAvailable bool,
) contract4competios.EntryProjection {
	projection := contract4competios.EntryProjection{
		EntryID:          contract4competios.EntryID(snapshot.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            entryStateToContract(snapshot.State),
		Participant: contract4competios.EntryParticipantProjection{
			ParticipantID: contract4competios.ParticipantID(snapshot.ParticipantID),
			Kind:          participantKindToContract(snapshot.Kind),
		},
		WaitlistPosition: snapshot.WaitlistPosition,
		History:          make([]contract4competios.EntryTransitionAuditProjection, len(snapshot.History)),
	}
	for index, transition := range snapshot.History {
		projection.History[index] = contract4competios.EntryTransitionAuditProjection{
			CommandID:  contract4competios.CommandID(transition.CommandID),
			FromState:  entryStateToContract(transition.FromState),
			ToState:    entryStateToContract(transition.ToState),
			OccurredAt: transition.OccurredAt,
		}
	}
	if withdrawAvailable &&
		(snapshot.State == EntryLifecycleEnrolled ||
			snapshot.State == EntryLifecycleWaitlisted) {
		projection.AvailableActions = []string{entryActionWithdraw}
	}
	return projection
}

func projectIndividualEntryOutcome(
	competitionID contract4competios.CompetitionID,
	outcome IndividualEntryMutationOutcome,
	withdrawAvailable bool,
) contract4competios.EntryOutcome {
	return contract4competios.EntryOutcome{
		CompetitionID: competitionID,
		Entry: projectIndividualEntry(
			outcome.Entry,
			outcome.AggregateVersion,
			withdrawAvailable,
		),
		Replayed: outcome.Replayed,
	}
}

func entryStateToContract(state EntryLifecycleState) contract4competios.EntryState {
	switch state {
	case EntryLifecycleEnrolled:
		return contract4competios.EntryEnrolled
	case EntryLifecycleWaitlisted:
		return contract4competios.EntryWaitlisted
	case EntryLifecycleWithdrawn:
		return contract4competios.EntryWithdrawn
	default:
		return ""
	}
}

func validPublicCompetitionCaller(caller contract4competios.CallerContext) bool {
	switch caller.Principal.Kind {
	case contract4competios.PrincipalAnonymous:
		return caller.Principal.ActorID == "" &&
			caller.Principal.Provisional == nil
	case contract4competios.PrincipalAuthenticated:
		return caller.Principal.ActorID != "" &&
			caller.Principal.Provisional == nil
	case contract4competios.PrincipalProvisional:
		return caller.Principal.ActorID == "" &&
			caller.Principal.Provisional != nil &&
			caller.Principal.Provisional.BotProfileID != "" &&
			caller.Principal.Provisional.TelegramUserRef != ""
	default:
		return false
	}
}

func mapEnrollmentError(err error) error {
	if err == nil {
		return contract4competios.ErrNotFound
	}
	var stale *CompetitionStaleVersionError
	if errors.As(err, &stale) {
		return &contract4competios.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(
				stale.CurrentAggregateVersion,
			),
		}
	}
	switch {
	case errors.Is(err, ErrCompetitionNotFound),
		errors.Is(err, ErrEntryNotFound):
		return contract4competios.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return contract4competios.ErrCommandConflict
	case errors.Is(err, ErrInvalidCommand),
		errors.Is(err, ErrInvalidCompetition),
		errors.Is(err, ErrInvalidEntry),
		errors.Is(err, ErrCompetitionNotEnrolling),
		errors.Is(err, ErrDuplicateParticipant),
		errors.Is(err, ErrCompetitionFull),
		errors.Is(err, ErrEntryTransitionNotAllowed),
		errors.Is(err, ErrEnrollmentInvitationRequired):
		return contract4competios.ErrInvalidTransition
	default:
		return err
	}
}
