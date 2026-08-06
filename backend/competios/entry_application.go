package competios

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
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

var _ competioscontract.IndividualEnrollmentApplication = (*IndividualEnrollmentApplicationService)(nil)

func (s *IndividualEnrollmentApplicationService) GetCompetition(
	ctx context.Context,
	request competioscontract.GetCompetitionRequest,
) (competioscontract.CompetitionProjection, error) {
	if request.Purpose != competioscontract.ProjectionPurposePublic ||
		!validPublicCompetitionCaller(request.Caller) {
		return competioscontract.CompetitionProjection{}, competioscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil || competition.Visibility != VisibilityPublic {
		return competioscontract.CompetitionProjection{}, mapIndividualEnrollmentError(err)
	}
	return projectCompetitionSnapshot(competitionOutcomeSnapshot(competition)), nil
}

func (s *IndividualEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request competioscontract.GetEntryRequest,
) (competioscontract.EntryProjection, error) {
	identity, err := s.resolveIdentity(ctx, request.Caller)
	if err != nil {
		return competioscontract.EntryProjection{}, err
	}
	if request.Purpose != competioscontract.ProjectionPurposeParticipant ||
		request.EntryID == "" {
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil {
		return competioscontract.EntryProjection{}, mapIndividualEnrollmentError(err)
	}
	snapshot, err := competition.EntryLifecycleSnapshot(EntryID(request.EntryID))
	if err != nil || snapshot.ParticipantID != ParticipantID(identity.UserID) {
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	}
	return projectIndividualEntry(
		snapshot,
		competition.Version,
		competition.Status == CompetitionStatusEnrolling,
	), nil
}

func (s *IndividualEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command competioscontract.RequestEntryCommand,
) (competioscontract.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.EntryID == "" ||
		command.Participant.Kind != competioscontract.ParticipantIndividual ||
		command.Participant.UserID != competioscontract.UserID(identity.UserID) ||
		command.Participant.TeamSpaceID != "" ||
		len(command.Participant.SelectedMemberIDs) != 0 {
		return competioscontract.EntryOutcome{}, competioscontract.ErrInvalidTransition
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(replayErr)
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, true), nil
}

func (s *IndividualEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command competioscontract.WithdrawEntryCommand,
) (competioscontract.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil || command.Metadata.CommandID == "" || command.EntryID == "" {
		return competioscontract.EntryOutcome{}, competioscontract.ErrInvalidTransition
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	snapshot, err := current.EntryLifecycleSnapshot(internal.EntryID)
	if err != nil || snapshot.ParticipantID != internal.ParticipantID {
		return competioscontract.EntryOutcome{}, competioscontract.ErrNotFound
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(replayErr)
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
		return competioscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, false), nil
}

func (s *IndividualEnrollmentApplicationService) resolveIdentity(
	ctx context.Context,
	caller competioscontract.CallerContext,
) (IndividualEnrollmentIdentity, error) {
	identity, err := s.authority.ResolveIndividualEnrollmentIdentity(ctx, caller)
	if err != nil ||
		caller.Principal.Kind != competioscontract.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		caller.Principal.Provisional != nil ||
		strings.TrimSpace(identity.UserID) == "" ||
		strings.TrimSpace(identity.EvidenceID) == "" {
		return IndividualEnrollmentIdentity{}, competioscontract.ErrNotFound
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
) competioscontract.EntryProjection {
	projection := competioscontract.EntryProjection{
		EntryID:          competioscontract.EntryID(snapshot.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            entryStateToContract(snapshot.State),
		Participant: competioscontract.EntryParticipantProjection{
			ParticipantID: competioscontract.ParticipantID(snapshot.ParticipantID),
			Kind:          participantKindToContract(snapshot.Kind),
		},
		WaitlistPosition: snapshot.WaitlistPosition,
		History:          make([]competioscontract.EntryTransitionAuditProjection, len(snapshot.History)),
	}
	for index, transition := range snapshot.History {
		projection.History[index] = competioscontract.EntryTransitionAuditProjection{
			CommandID:  competioscontract.CommandID(transition.CommandID),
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
	competitionID competioscontract.CompetitionID,
	outcome IndividualEntryMutationOutcome,
	withdrawAvailable bool,
) competioscontract.EntryOutcome {
	return competioscontract.EntryOutcome{
		CompetitionID: competitionID,
		Entry: projectIndividualEntry(
			outcome.Entry,
			outcome.AggregateVersion,
			withdrawAvailable,
		),
		Replayed: outcome.Replayed,
	}
}

func entryStateToContract(state EntryLifecycleState) competioscontract.EntryState {
	switch state {
	case EntryLifecycleEnrolled:
		return competioscontract.EntryEnrolled
	case EntryLifecycleWaitlisted:
		return competioscontract.EntryWaitlisted
	case EntryLifecycleWithdrawn:
		return competioscontract.EntryWithdrawn
	default:
		return ""
	}
}

func validPublicCompetitionCaller(caller competioscontract.CallerContext) bool {
	switch caller.Principal.Kind {
	case competioscontract.PrincipalAnonymous:
		return caller.Principal.ActorID == "" &&
			caller.Principal.Provisional == nil
	case competioscontract.PrincipalAuthenticated:
		return caller.Principal.ActorID != "" &&
			caller.Principal.Provisional == nil
	case competioscontract.PrincipalProvisional:
		return caller.Principal.ActorID == "" &&
			caller.Principal.Provisional != nil &&
			caller.Principal.Provisional.BotProfileID != "" &&
			caller.Principal.Provisional.TelegramUserRef != ""
	default:
		return false
	}
}

func mapIndividualEnrollmentError(err error) error {
	if err == nil {
		return competioscontract.ErrNotFound
	}
	var stale *CompetitionStaleVersionError
	if errors.As(err, &stale) {
		return &competioscontract.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(
				stale.CurrentAggregateVersion,
			),
		}
	}
	switch {
	case errors.Is(err, ErrCompetitionNotFound),
		errors.Is(err, ErrEntryNotFound):
		return competioscontract.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return competioscontract.ErrCommandConflict
	case errors.Is(err, ErrInvalidCommand),
		errors.Is(err, ErrInvalidCompetition),
		errors.Is(err, ErrCompetitionNotEnrolling),
		errors.Is(err, ErrDuplicateParticipant),
		errors.Is(err, ErrCompetitionFull):
		return competioscontract.ErrInvalidTransition
	default:
		return err
	}
}
