package matchups

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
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

var _ matchupscontract.IndividualEnrollmentApplication = (*IndividualEnrollmentApplicationService)(nil)

func (s *IndividualEnrollmentApplicationService) GetCompetition(
	ctx context.Context,
	request matchupscontract.GetCompetitionRequest,
) (matchupscontract.CompetitionProjection, error) {
	if request.Purpose != matchupscontract.ProjectionPurposePublic ||
		!validPublicCompetitionCaller(request.Caller) {
		return matchupscontract.CompetitionProjection{}, matchupscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil || competition.Visibility != VisibilityPublic {
		return matchupscontract.CompetitionProjection{}, mapIndividualEnrollmentError(err)
	}
	return projectCompetitionSnapshot(competitionOutcomeSnapshot(competition)), nil
}

func (s *IndividualEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request matchupscontract.GetEntryRequest,
) (matchupscontract.EntryProjection, error) {
	identity, err := s.resolveIdentity(ctx, request.Caller)
	if err != nil {
		return matchupscontract.EntryProjection{}, err
	}
	if request.Purpose != matchupscontract.ProjectionPurposeParticipant ||
		request.EntryID == "" {
		return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(ctx, CompetitionID(request.CompetitionID))
	if err != nil {
		return matchupscontract.EntryProjection{}, mapIndividualEnrollmentError(err)
	}
	snapshot, err := competition.EntryLifecycleSnapshot(EntryID(request.EntryID))
	if err != nil || snapshot.ParticipantID != ParticipantID(identity.UserID) {
		return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
	}
	return projectIndividualEntry(
		snapshot,
		competition.Version,
		competition.Status == CompetitionStatusEnrolling,
	), nil
}

func (s *IndividualEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command matchupscontract.RequestEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.EntryID == "" ||
		command.Participant.Kind != matchupscontract.ParticipantIndividual ||
		command.Participant.UserID != matchupscontract.UserID(identity.UserID) ||
		command.Participant.TeamSpaceID != "" ||
		len(command.Participant.SelectedMemberIDs) != 0 {
		return matchupscontract.EntryOutcome{}, matchupscontract.ErrInvalidTransition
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(replayErr)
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, true), nil
}

func (s *IndividualEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command matchupscontract.WithdrawEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	identity, err := s.resolveIdentity(ctx, command.Caller)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil || command.Metadata.CommandID == "" || command.EntryID == "" {
		return matchupscontract.EntryOutcome{}, matchupscontract.ErrInvalidTransition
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	snapshot, err := current.EntryLifecycleSnapshot(internal.EntryID)
	if err != nil || snapshot.ParticipantID != internal.ParticipantID {
		return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(replayErr)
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
		return matchupscontract.EntryOutcome{}, mapIndividualEnrollmentError(err)
	}
	return projectIndividualEntryOutcome(command.CompetitionID, outcome, false), nil
}

func (s *IndividualEnrollmentApplicationService) resolveIdentity(
	ctx context.Context,
	caller matchupscontract.CallerContext,
) (IndividualEnrollmentIdentity, error) {
	identity, err := s.authority.ResolveIndividualEnrollmentIdentity(ctx, caller)
	if err != nil ||
		caller.Principal.Kind != matchupscontract.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		caller.Principal.Provisional != nil ||
		strings.TrimSpace(identity.UserID) == "" ||
		strings.TrimSpace(identity.EvidenceID) == "" {
		return IndividualEnrollmentIdentity{}, matchupscontract.ErrNotFound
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
) matchupscontract.EntryProjection {
	projection := matchupscontract.EntryProjection{
		EntryID:          matchupscontract.EntryID(snapshot.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            entryStateToContract(snapshot.State),
		Participant: matchupscontract.EntryParticipantProjection{
			ParticipantID: matchupscontract.ParticipantID(snapshot.ParticipantID),
			Kind:          participantKindToContract(snapshot.Kind),
		},
		WaitlistPosition: snapshot.WaitlistPosition,
		History:          make([]matchupscontract.EntryTransitionAuditProjection, len(snapshot.History)),
	}
	for index, transition := range snapshot.History {
		projection.History[index] = matchupscontract.EntryTransitionAuditProjection{
			CommandID:  matchupscontract.CommandID(transition.CommandID),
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
	competitionID matchupscontract.CompetitionID,
	outcome IndividualEntryMutationOutcome,
	withdrawAvailable bool,
) matchupscontract.EntryOutcome {
	return matchupscontract.EntryOutcome{
		CompetitionID: competitionID,
		Entry: projectIndividualEntry(
			outcome.Entry,
			outcome.AggregateVersion,
			withdrawAvailable,
		),
		Replayed: outcome.Replayed,
	}
}

func entryStateToContract(state EntryLifecycleState) matchupscontract.EntryState {
	switch state {
	case EntryLifecycleEnrolled:
		return matchupscontract.EntryEnrolled
	case EntryLifecycleWaitlisted:
		return matchupscontract.EntryWaitlisted
	case EntryLifecycleWithdrawn:
		return matchupscontract.EntryWithdrawn
	default:
		return ""
	}
}

func validPublicCompetitionCaller(caller matchupscontract.CallerContext) bool {
	switch caller.Principal.Kind {
	case matchupscontract.PrincipalAnonymous:
		return caller.Principal.ActorID == "" &&
			caller.Principal.Provisional == nil
	case matchupscontract.PrincipalAuthenticated:
		return caller.Principal.ActorID != "" &&
			caller.Principal.Provisional == nil
	case matchupscontract.PrincipalProvisional:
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
		return matchupscontract.ErrNotFound
	}
	var stale *CompetitionStaleVersionError
	if errors.As(err, &stale) {
		return &matchupscontract.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(
				stale.CurrentAggregateVersion,
			),
		}
	}
	switch {
	case errors.Is(err, ErrCompetitionNotFound),
		errors.Is(err, ErrEntryNotFound):
		return matchupscontract.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return matchupscontract.ErrCommandConflict
	case errors.Is(err, ErrInvalidCommand),
		errors.Is(err, ErrInvalidCompetition),
		errors.Is(err, ErrCompetitionNotEnrolling),
		errors.Is(err, ErrDuplicateParticipant),
		errors.Is(err, ErrCompetitionFull):
		return matchupscontract.ErrInvalidTransition
	default:
		return err
	}
}
