package competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
)

const (
	managedActionAcceptEntry      = "accept-entry"
	managedActionApproveEntry     = "approve-entry"
	managedActionRejectEntry      = "reject-entry"
	managedActionRevokeInvitation = "revoke-invitation"
)

// ManagedEnrollmentApplicationService is the additive application boundary for
// invitations, Team Space acceptance, and organiser decisions. It retains the
// released individual service as the authority for M4a open-individual flows.
type ManagedEnrollmentApplicationService struct {
	competitions        Repository
	individual          *IndividualEnrollmentApplicationService
	individualAuthority ManagedIndividualEnrollmentAuthority
	organiserAuthority  CompetitionOrganiserAuthority
	teamAuthority       TeamEnrollmentAuthority
	clock               CompetitionClock
}

var _ competioscontract.ManagedEnrollmentApplication = (*ManagedEnrollmentApplicationService)(nil)

func NewManagedEnrollmentApplicationService(
	competitions Repository,
	individualAuthority ManagedIndividualEnrollmentAuthority,
	organiserAuthority CompetitionOrganiserAuthority,
	teamAuthority TeamEnrollmentAuthority,
	clock CompetitionClock,
) (*ManagedEnrollmentApplicationService, error) {
	if competitions == nil ||
		individualAuthority == nil ||
		organiserAuthority == nil ||
		teamAuthority == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	individual, err := NewIndividualEnrollmentApplicationService(
		competitions,
		individualAuthority,
		clock,
	)
	if err != nil {
		return nil, err
	}
	return &ManagedEnrollmentApplicationService{
		competitions:        competitions,
		individual:          individual,
		individualAuthority: individualAuthority,
		organiserAuthority:  organiserAuthority,
		teamAuthority:       teamAuthority,
		clock:               clock,
	}, nil
}

func (s *ManagedEnrollmentApplicationService) GetCompetition(
	ctx context.Context,
	request competioscontract.GetCompetitionRequest,
) (competioscontract.CompetitionProjection, error) {
	if request.Purpose == competioscontract.ProjectionPurposePublic {
		return s.individual.GetCompetition(ctx, request)
	}
	if request.Purpose != competioscontract.ProjectionPurposeOrganiser {
		return competioscontract.CompetitionProjection{}, competioscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return competioscontract.CompetitionProjection{}, mapManagedEnrollmentError(err)
	}
	if _, err := s.resolveOrganiser(ctx, request.Caller, competition); err != nil {
		return competioscontract.CompetitionProjection{}, err
	}
	projection := projectCompetitionSnapshot(
		competitionOutcomeSnapshot(competition),
	)
	attempts, err := competition.ManagedEntryAttemptsSnapshot()
	if err != nil {
		return competioscontract.CompetitionProjection{},
			mapManagedEnrollmentError(err)
	}
	for _, attempt := range attempts {
		if !managedAttemptNeedsOrganiserAttention(attempt) {
			continue
		}
		projection.ApprovalQueue = append(
			projection.ApprovalQueue,
			projectManagedOrganiserQueueEntry(
				attempt,
				competition,
			),
		)
	}
	return projection, nil
}

func (s *ManagedEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request competioscontract.GetEntryRequest,
) (competioscontract.EntryProjection, error) {
	if request.EntryID == "" {
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return competioscontract.EntryProjection{}, mapManagedEnrollmentError(err)
	}
	attempt, index, snapshotErr :=
		competition.managedAttemptByEntryID(EntryID(request.EntryID))
	if snapshotErr != nil {
		return competioscontract.EntryProjection{},
			mapManagedEnrollmentError(snapshotErr)
	}
	if index < 0 {
		if request.Purpose == competioscontract.ProjectionPurposeParticipant {
			return s.individual.GetEntry(ctx, request)
		}
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	}
	switch request.Purpose {
	case competioscontract.ProjectionPurposeParticipant:
		if attempt.Kind != ParticipantKindIndividual {
			return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
		}
		identity, resolveErr := s.individual.resolveIdentity(ctx, request.Caller)
		if resolveErr != nil ||
			attempt.ParticipantID != ParticipantID(identity.UserID) {
			return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
		}
	case competioscontract.ProjectionPurposeTeamManager:
		if attempt.Kind != ParticipantKindTeam {
			return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
		}
		if _, resolveErr := s.resolveTeamManager(
			ctx,
			request.Caller,
			SpaceID(attempt.ParticipantID),
		); resolveErr != nil {
			return competioscontract.EntryProjection{}, resolveErr
		}
	case competioscontract.ProjectionPurposeOrganiser:
		// M4b exposes only the organiser attention queue on the competition
		// projection. Complete organiser entry detail belongs to M4c.
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	default:
		return competioscontract.EntryProjection{}, competioscontract.ErrNotFound
	}
	return projectManagedEntry(attempt, competition, request.Purpose), nil
}

func (s *ManagedEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command competioscontract.RequestEntryCommand,
) (competioscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	participantID, kind, selected, err := managedParticipantReference(
		command.Participant,
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil || current.Visibility != VisibilityPublic {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	if kind == ParticipantKindIndividual &&
		current.EnrollmentPolicy == EnrollmentPolicyOpen {
		attempts, snapshotErr := current.managedEntryAttemptsSnapshot()
		if snapshotErr != nil {
			return competioscontract.EntryOutcome{},
				mapManagedEnrollmentError(snapshotErr)
		}
		hasManagedHistory := false
		for _, attempt := range attempts {
			if attempt.EntryID == EntryID(command.EntryID) ||
				attempt.ParticipantID == participantID {
				hasManagedHistory = true
				break
			}
		}
		if !hasManagedHistory {
			return s.individual.RequestEntry(ctx, command)
		}
	}
	internal := managedEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  EntryID(command.EntryID),
		ParticipantID:            participantID,
		Kind:                     kind,
		Origin:                   ManagedEntryOriginRequest,
		SelectedMembers:          selected,
	}
	reservationRequest := managedAuthorityReservationRequest(
		command.EntryCommandBase,
	)
	if kind == ParticipantKindIndividual {
		reserved, reserveErr := s.reserveIndividual(
			ctx,
			command.Caller,
			reservationRequest,
			participantID,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		applyIndividualReservation(&internal, reserved)
	} else {
		reserved, reserveErr := s.reserveTeamProposal(
			ctx,
			command.Caller,
			SpaceID(participantID),
			reservationRequest,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		applyTeamReservation(&internal, reserved)
	}
	// Competition-fit details are protected application data. Resolve and
	// reserve the participant authority first so an unauthorised caller cannot
	// probe roster bounds or participant-kind compatibility by varying input.
	if !managedSelectedMembersFitCompetition(current, kind, selected) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	now := s.now()
	if kind == ParticipantKindIndividual {
		internal.AcceptedAt = now
	}
	if !current.validManagedAuthorityReservation(
		internal,
		managedEntryActionRequest,
		now,
	) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionRequest,
	); replayErr != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		purpose := competioscontract.ProjectionPurposeParticipant
		if kind == ParticipantKindTeam {
			purpose = ""
		}
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			if competition.Visibility != VisibilityPublic {
				return ErrCompetitionNotFound
			}
			mutationCommand := internal
			mutationNow := s.now()
			if kind == ParticipantKindIndividual {
				mutationCommand.AcceptedAt = mutationNow
			}
			var updateErr error
			outcome, updateErr = competition.requestManagedEntry(
				mutationCommand,
				mutationNow,
			)
			return updateErr
		},
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	purpose := competioscontract.ProjectionPurposeParticipant
	if kind == ParticipantKindTeam {
		purpose = ""
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func (s *ManagedEnrollmentApplicationService) InviteEntry(
	ctx context.Context,
	command competioscontract.InviteEntryCommand,
) (competioscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	participantID, kind, selected, err := managedParticipantReference(
		command.Participant,
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	reservedOrganiser, err := s.reserveOrganiser(
		ctx,
		command.Caller,
		current,
		managedAuthorityReservationRequest(command.EntryCommandBase),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	if !managedSelectedMembersFitCompetition(current, kind, selected) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	internal := managedEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  EntryID(command.EntryID),
		ParticipantID:            participantID,
		Kind:                     kind,
		Origin:                   ManagedEntryOriginInvitation,
		SelectedMembers:          selected,
	}
	applyOrganiserReservation(&internal, reservedOrganiser)
	now := s.now()
	if !current.validManagedAuthorityReservation(
		internal,
		managedEntryActionInvite,
		now,
	) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionInvite,
	); replayErr != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			competioscontract.ProjectionPurposeOrganiser,
		), nil
	}
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			mutationNow := s.now()
			var updateErr error
			outcome, updateErr = competition.inviteManagedEntry(
				internal,
				mutationNow,
			)
			return updateErr
		},
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(
		command.CompetitionID,
		outcome,
		competioscontract.ProjectionPurposeOrganiser,
	), nil
}

func (s *ManagedEnrollmentApplicationService) AcceptEntry(
	ctx context.Context,
	command competioscontract.AcceptEntryCommand,
) (competioscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	attempt, index, snapshotErr := current.managedAttemptForCommand(
		EntryID(command.EntryID),
		string(command.Metadata.CommandID),
		managedEntryActionAccept,
	)
	if snapshotErr != nil {
		attempt, index, err = current.managedAttemptByEntryID(
			EntryID(command.EntryID),
		)
		if err != nil {
			return competioscontract.EntryOutcome{},
				mapManagedEnrollmentError(err)
		}
	}
	if index < 0 {
		return competioscontract.EntryOutcome{}, competioscontract.ErrNotFound
	}
	internal := managedApplicationCommandForAttempt(
		command.EntryCommandBase,
		expected,
		attempt,
	)
	reservationRequest := managedAuthorityReservationRequest(
		command.EntryCommandBase,
	)
	purpose := competioscontract.ProjectionPurposeParticipant
	if attempt.Kind == ParticipantKindIndividual {
		reserved, reserveErr := s.reserveIndividual(
			ctx,
			command.Caller,
			reservationRequest,
			attempt.ParticipantID,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		applyIndividualReservation(&internal, reserved)
	} else {
		purpose = competioscontract.ProjectionPurposeTeamManager
		reserved, reserveErr := s.reserveTeamAcceptance(
			ctx,
			command.Caller,
			SpaceID(attempt.ParticipantID),
			rosterMemberIDs(attempt.SelectedMembers),
			reservationRequest,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		roster, rosterErr := canonicalRosterMembers(reserved.Roster)
		if rosterErr != nil {
			return competioscontract.EntryOutcome{},
				competioscontract.ErrInvalidTransition
		}
		applyTeamAcceptanceReservation(&internal, reserved)
		internal.AcceptedAt = reserved.AcceptedAt
		internal.AcceptedRoster = roster
	}
	if snapshotErr != nil {
		return competioscontract.EntryOutcome{},
			mapManagedEnrollmentError(snapshotErr)
	}
	now := s.now()
	if attempt.Kind == ParticipantKindIndividual {
		internal.AcceptedAt = now
	}
	if !current.validManagedAuthorityReservation(
		internal,
		managedEntryActionAccept,
		now,
	) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionAccept,
	); replayErr != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			mutationCommand := internal
			mutationNow := s.now()
			if attempt.Kind == ParticipantKindIndividual {
				mutationCommand.AcceptedAt = mutationNow
			}
			var updateErr error
			outcome, updateErr = competition.acceptManagedEntry(
				mutationCommand,
				mutationNow,
			)
			return updateErr
		},
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func (s *ManagedEnrollmentApplicationService) ApproveEntry(
	ctx context.Context,
	command competioscontract.ApproveEntryCommand,
) (competioscontract.EntryOutcome, error) {
	return s.mutateAsOrganiser(
		ctx,
		command.EntryCommandBase,
		managedEntryActionApprove,
		func(
			competition *Competition,
			internal managedEntryCommand,
			now time.Time,
		) (ManagedEntryMutationOutcome, error) {
			return competition.approveManagedEntry(internal, now)
		},
	)
}

func (s *ManagedEnrollmentApplicationService) RejectEntry(
	ctx context.Context,
	command competioscontract.RejectEntryCommand,
) (competioscontract.EntryOutcome, error) {
	return s.mutateAsOrganiser(
		ctx,
		command.EntryCommandBase,
		managedEntryActionReject,
		func(
			competition *Competition,
			internal managedEntryCommand,
			now time.Time,
		) (ManagedEntryMutationOutcome, error) {
			return competition.rejectManagedEntry(internal, now)
		},
	)
}

func (s *ManagedEnrollmentApplicationService) RevokeInvitation(
	ctx context.Context,
	command competioscontract.RevokeInvitationCommand,
) (competioscontract.EntryOutcome, error) {
	return s.mutateAsOrganiser(
		ctx,
		command.EntryCommandBase,
		managedEntryActionRevoke,
		func(
			competition *Competition,
			internal managedEntryCommand,
			now time.Time,
		) (ManagedEntryMutationOutcome, error) {
			return competition.revokeManagedInvitation(internal, now)
		},
	)
}

type managedOrganiserMutation func(
	*Competition,
	managedEntryCommand,
	time.Time,
) (ManagedEntryMutationOutcome, error)

func (s *ManagedEnrollmentApplicationService) mutateAsOrganiser(
	ctx context.Context,
	command competioscontract.EntryCommandBase,
	action string,
	mutate managedOrganiserMutation,
) (competioscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	reserved, err := s.reserveOrganiser(
		ctx,
		command.Caller,
		current,
		managedAuthorityReservationRequest(command),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	attempt, index, snapshotErr := current.managedAttemptForCommand(
		EntryID(command.EntryID),
		string(command.Metadata.CommandID),
		action,
	)
	if snapshotErr != nil {
		return competioscontract.EntryOutcome{},
			mapManagedEnrollmentError(snapshotErr)
	}
	if index < 0 {
		return competioscontract.EntryOutcome{}, competioscontract.ErrNotFound
	}
	internal := managedApplicationCommandForAttempt(command, expected, attempt)
	applyOrganiserReservation(&internal, reserved)
	now := s.now()
	if !current.validManagedAuthorityReservation(
		internal,
		action,
		now,
	) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		action,
	); replayErr != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			competioscontract.ProjectionPurposeOrganiser,
		), nil
	}
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			replayed, found, replayErr := competition.replayManagedEntryMutation(
				internal,
				action,
			)
			if replayErr != nil {
				return replayErr
			}
			if found {
				outcome = replayed
				return nil
			}
			if internal.ExpectedAggregateVersion != competition.Version {
				return &CompetitionStaleVersionError{
					CurrentAggregateVersion: competition.Version,
				}
			}
			liveAttempt, liveIndex, snapshotErr :=
				competition.managedAttemptByEntryID(
					EntryID(command.EntryID),
				)
			if snapshotErr != nil {
				return snapshotErr
			}
			if liveIndex < 0 ||
				liveAttempt.ParticipantID != attempt.ParticipantID ||
				liveAttempt.Kind != attempt.Kind ||
				!managedCommandMatchesAttempt(internal, liveAttempt) {
				return ErrEntryNotFound
			}
			mutationNow := s.now()
			var updateErr error
			outcome, updateErr = mutate(
				competition,
				internal,
				mutationNow,
			)
			return updateErr
		},
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(
		command.CompetitionID,
		outcome,
		competioscontract.ProjectionPurposeOrganiser,
	), nil
}

func (s *ManagedEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command competioscontract.WithdrawEntryCommand,
) (competioscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return competioscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	attempt, index, snapshotErr := current.managedAttemptForCommand(
		EntryID(command.EntryID),
		string(command.Metadata.CommandID),
		managedEntryActionWithdraw,
	)
	if snapshotErr != nil {
		attempt, index, err = current.managedAttemptByEntryID(
			EntryID(command.EntryID),
		)
		if err != nil {
			return competioscontract.EntryOutcome{},
				mapManagedEnrollmentError(err)
		}
	}
	if index < 0 {
		return s.individual.WithdrawEntry(ctx, command)
	}
	internal := managedApplicationCommandForAttempt(
		command.EntryCommandBase,
		expected,
		attempt,
	)
	reservationRequest := managedAuthorityReservationRequest(
		command.EntryCommandBase,
	)
	purpose := competioscontract.ProjectionPurposeParticipant
	if attempt.Kind == ParticipantKindIndividual {
		reserved, reserveErr := s.reserveIndividual(
			ctx,
			command.Caller,
			reservationRequest,
			attempt.ParticipantID,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		applyIndividualReservation(&internal, reserved)
	} else {
		purpose = competioscontract.ProjectionPurposeTeamManager
		reserved, reserveErr := s.reserveTeamManager(
			ctx,
			command.Caller,
			SpaceID(attempt.ParticipantID),
			reservationRequest,
		)
		if reserveErr != nil {
			return competioscontract.EntryOutcome{}, reserveErr
		}
		applyTeamReservation(&internal, reserved)
	}
	if snapshotErr != nil {
		return competioscontract.EntryOutcome{},
			mapManagedEnrollmentError(snapshotErr)
	}
	now := s.now()
	if !current.validManagedAuthorityReservation(
		internal,
		managedEntryActionWithdraw,
		now,
	) {
		return competioscontract.EntryOutcome{},
			competioscontract.ErrInvalidTransition
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionWithdraw,
	); replayErr != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			liveAttempt, liveIndex, snapshotErr :=
				competition.managedAttemptByEntryID(
					EntryID(command.EntryID),
				)
			if snapshotErr != nil {
				return snapshotErr
			}
			if liveIndex < 0 ||
				liveAttempt.ParticipantID != attempt.ParticipantID ||
				liveAttempt.Kind != attempt.Kind ||
				!managedCommandMatchesAttempt(internal, liveAttempt) {
				return ErrEntryNotFound
			}
			mutationNow := s.now()
			var updateErr error
			outcome, updateErr = competition.withdrawManagedEntry(
				internal,
				mutationNow,
			)
			return updateErr
		},
	)
	if err != nil {
		return competioscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func parseManagedEntryCommandBase(
	command competioscontract.EntryCommandBase,
) (int64, error) {
	expected, err := parseOpaqueVersion(
		command.Metadata.ExpectedAggregateVersion,
		'v',
	)
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.CompetitionID == "" ||
		command.EntryID == "" {
		return 0, competioscontract.ErrInvalidTransition
	}
	return expected, nil
}

func managedParticipantReference(
	participant competioscontract.ParticipantReference,
) (ParticipantID, ParticipantKind, []RosterMember, error) {
	switch participant.Kind {
	case competioscontract.ParticipantIndividual:
		if participant.UserID == "" ||
			participant.TeamSpaceID != "" ||
			len(participant.SelectedMemberIDs) != 0 {
			return "", "", nil, competioscontract.ErrInvalidTransition
		}
		return ParticipantID(participant.UserID),
			ParticipantKindIndividual,
			nil,
			nil
	case competioscontract.ParticipantTeam:
		if participant.TeamSpaceID == "" || participant.UserID != "" {
			return "", "", nil, competioscontract.ErrInvalidTransition
		}
		if len(participant.SelectedMemberIDs) > maxManagedSelectedMembers {
			return "", "", nil, competioscontract.ErrInvalidTransition
		}
		selected := make([]RosterMember, len(participant.SelectedMemberIDs))
		for index, memberID := range participant.SelectedMemberIDs {
			selected[index] = RosterMember{UserID: string(memberID)}
		}
		selected, err := canonicalRosterMembers(selected)
		if err != nil {
			return "", "", nil, competioscontract.ErrInvalidTransition
		}
		return ParticipantID(participant.TeamSpaceID),
			ParticipantKindTeam,
			selected,
			nil
	default:
		return "", "", nil, competioscontract.ErrInvalidTransition
	}
}

func canonicalRosterMembers(
	members []RosterMember,
) ([]RosterMember, error) {
	if len(members) > maxManagedSelectedMembers {
		return nil, ErrInvalidEntry
	}
	result := append([]RosterMember(nil), members...)
	sort.Slice(result, func(left, right int) bool {
		return result[left].UserID < result[right].UserID
	})
	for index, member := range result {
		if strings.TrimSpace(member.UserID) == "" ||
			(index > 0 && result[index-1].UserID == member.UserID) {
			return nil, ErrInvalidEntry
		}
	}
	return result, nil
}

func managedSelectedMembersFitCompetition(
	competition *Competition,
	kind ParticipantKind,
	selected []RosterMember,
) bool {
	if competition == nil || competition.ParticipantKind != kind {
		return false
	}
	return kind != ParticipantKindTeam ||
		len(selected) <= competition.RosterPolicy.MaxTeamMembers
}

func rosterMemberIDs(members []RosterMember) []string {
	result := make([]string, len(members))
	for index, member := range members {
		result[index] = member.UserID
	}
	return result
}

func managedApplicationCommandForAttempt(
	command competioscontract.EntryCommandBase,
	expected int64,
	attempt ManagedEntryAttempt,
) managedEntryCommand {
	return managedEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  attempt.EntryID,
		ParticipantID:            attempt.ParticipantID,
		Kind:                     attempt.Kind,
		Origin:                   attempt.Origin,
		InvitationCommandID:      attempt.InvitationCommandID,
		SelectedMembers:          append([]RosterMember(nil), attempt.SelectedMembers...),
	}
}

func managedAuthorityReservationRequest(
	command competioscontract.EntryCommandBase,
) EnrollmentAuthorityReservationRequest {
	return EnrollmentAuthorityReservationRequest{
		CommandID:     string(command.Metadata.CommandID),
		CompetitionID: CompetitionID(command.CompetitionID),
		EntryID:       EntryID(command.EntryID),
	}
}

func applyIndividualReservation(
	command *managedEntryCommand,
	reserved ReservedIndividualEnrollmentIdentity,
) {
	command.ActorUserID = reserved.UserID
	command.ActorRole = "self"
	command.AuthorityEvidenceID = reserved.EvidenceID
	command.AuthorityReservation =
		cloneEnrollmentAuthorityReservation(&reserved.Reservation)
}

func applyOrganiserReservation(
	command *managedEntryCommand,
	reserved ReservedCompetitionOrganiserIdentity,
) {
	command.ActorUserID = reserved.UserID
	command.ActorRole = reserved.Role
	command.AuthorityEvidenceID = reserved.EvidenceID
	command.AuthorityReservation =
		cloneEnrollmentAuthorityReservation(&reserved.Reservation)
}

func applyTeamReservation(
	command *managedEntryCommand,
	reserved ReservedTeamEnrollmentIdentity,
) {
	command.ActorUserID = reserved.UserID
	command.ActorRole = reserved.Role
	command.AuthorityEvidenceID = reserved.EvidenceID
	command.AuthorityReservation =
		cloneEnrollmentAuthorityReservation(&reserved.Reservation)
}

func applyTeamAcceptanceReservation(
	command *managedEntryCommand,
	reserved ReservedTeamEntryAcceptance,
) {
	command.ActorUserID = reserved.UserID
	command.ActorRole = reserved.Role
	command.AuthorityEvidenceID = reserved.EvidenceID
	command.AuthorityReservation =
		cloneEnrollmentAuthorityReservation(&reserved.Reservation)
}

func projectManagedEntry(
	attempt ManagedEntryAttempt,
	competition *Competition,
	purpose competioscontract.ProjectionPurpose,
) competioscontract.EntryProjection {
	return projectManagedAttempt(
		attempt,
		competition.Version,
		managedWaitlistPosition(competition, attempt),
		purpose,
	)
}

func projectManagedOrganiserQueueEntry(
	attempt ManagedEntryAttempt,
	competition *Competition,
) competioscontract.EntryProjection {
	projection := projectManagedAttempt(
		attempt,
		competition.Version,
		managedWaitlistPosition(competition, attempt),
		competioscontract.ProjectionPurposeOrganiser,
	)
	projection.InvitationID = ""
	projection.History = nil
	return projection
}

func projectManagedEntryOutcome(
	competitionID competioscontract.CompetitionID,
	outcome ManagedEntryMutationOutcome,
	purpose competioscontract.ProjectionPurpose,
) competioscontract.EntryOutcome {
	entry := projectManagedAttempt(
		outcome.Attempt,
		outcome.AggregateVersion,
		outcome.WaitlistPosition,
		purpose,
	)
	if purpose == competioscontract.ProjectionPurposeOrganiser {
		entry.InvitationID = ""
		entry.History = nil
	}
	return competioscontract.EntryOutcome{
		CompetitionID: competitionID,
		Entry:         entry,
		Replayed:      outcome.Replayed,
	}
}

func projectManagedAttempt(
	attempt ManagedEntryAttempt,
	aggregateVersion int64,
	waitlistPosition uint16,
	purpose competioscontract.ProjectionPurpose,
) competioscontract.EntryProjection {
	projection := competioscontract.EntryProjection{
		EntryID:          competioscontract.EntryID(attempt.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            managedEntryStateToContract(attempt.State),
		Participant: competioscontract.EntryParticipantProjection{
			ParticipantID: competioscontract.ParticipantID(attempt.ParticipantID),
			Kind:          participantKindToContract(attempt.Kind),
		},
		WaitlistPosition: waitlistPosition,
		History: make(
			[]competioscontract.EntryTransitionAuditProjection,
			len(attempt.History),
		),
	}
	if attempt.InvitationCommandID != "" {
		projection.InvitationID = managedInvitationID(attempt)
	}
	for index, transition := range attempt.History {
		projection.History[index] =
			competioscontract.EntryTransitionAuditProjection{
				CommandID: competioscontract.CommandID(
					transition.CommandID,
				),
				FromState: managedEntryStateToContract(
					transition.FromState,
				),
				ToState: managedEntryStateToContract(
					transition.ToState,
				),
				OccurredAt: transition.OccurredAt,
			}
	}
	projection.AvailableActions = managedAvailableActions(attempt, purpose)
	return projection
}

func managedAvailableActions(
	attempt ManagedEntryAttempt,
	purpose competioscontract.ProjectionPurpose,
) []string {
	switch purpose {
	case competioscontract.ProjectionPurposeParticipant:
		switch attempt.State {
		case ManagedEntryStateInvited:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case competioscontract.ProjectionPurposeTeamManager:
		switch attempt.State {
		case ManagedEntryStateAwaitingTeamAcceptance:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case competioscontract.ProjectionPurposeOrganiser:
		switch {
		case attempt.State == ManagedEntryStateAwaitingOrganiserApproval &&
			attempt.Origin == ManagedEntryOriginRequest:
			return []string{
				managedActionApproveEntry,
				managedActionRejectEntry,
			}
		case attempt.State == ManagedEntryStateAwaitingOrganiserApproval &&
			attempt.Origin == ManagedEntryOriginInvitation:
			return []string{managedActionApproveEntry}
		case attempt.Origin == ManagedEntryOriginInvitation &&
			(attempt.State == ManagedEntryStateInvited ||
				attempt.State == ManagedEntryStateAwaitingTeamAcceptance):
			return []string{managedActionRevokeInvitation}
		}
	}
	return nil
}

func managedInvitationID(
	attempt ManagedEntryAttempt,
) competioscontract.InvitationID {
	sum := sha256.Sum256([]byte(
		"competios:managed-invitation:v1\x00" +
			attempt.InvitationCommandID + "\x00" +
			string(attempt.EntryID) + "\x00" +
			string(attempt.ParticipantID),
	))
	return competioscontract.InvitationID(
		"mi_" + hex.EncodeToString(sum[:]),
	)
}

func managedAttemptNeedsOrganiserAttention(attempt ManagedEntryAttempt) bool {
	return len(managedAvailableActions(
		attempt,
		competioscontract.ProjectionPurposeOrganiser,
	)) > 0
}

func managedWaitlistPosition(
	competition *Competition,
	attempt ManagedEntryAttempt,
) uint16 {
	if attempt.State != ManagedEntryStateWaitlisted {
		return 0
	}
	index := entryIndex(competition.Waitlist, attempt.EntryID)
	if index < 0 || index >= int(^uint16(0)) {
		return 0
	}
	return uint16(index + 1)
}

func managedEntryStateToContract(
	state ManagedEntryState,
) competioscontract.EntryState {
	switch state {
	case ManagedEntryStateInvited:
		return competioscontract.EntryInvited
	case ManagedEntryStateAwaitingTeamAcceptance:
		return competioscontract.EntryAwaitingTeamAcceptance
	case ManagedEntryStateAwaitingOrganiserApproval:
		return competioscontract.EntryAwaitingOrganiserApproval
	case ManagedEntryStateEnrolled:
		return competioscontract.EntryEnrolled
	case ManagedEntryStateWaitlisted:
		return competioscontract.EntryWaitlisted
	case ManagedEntryStateRejected:
		return competioscontract.EntryRejected
	case ManagedEntryStateWithdrawn:
		return competioscontract.EntryWithdrawn
	default:
		return ""
	}
}

func mapManagedEnrollmentError(err error) error {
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
		errors.Is(err, ErrInvalidEntry),
		errors.Is(err, ErrCompetitionNotEnrolling),
		errors.Is(err, ErrDuplicateParticipant),
		errors.Is(err, ErrCompetitionFull),
		errors.Is(err, ErrEntryTransitionNotAllowed),
		errors.Is(err, ErrEnrollmentInvitationRequired):
		return competioscontract.ErrInvalidTransition
	default:
		return err
	}
}

func (s *ManagedEnrollmentApplicationService) reserveIndividual(
	ctx context.Context,
	caller competioscontract.CallerContext,
	request EnrollmentAuthorityReservationRequest,
	participantID ParticipantID,
) (ReservedIndividualEnrollmentIdentity, error) {
	if participantID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return ReservedIndividualEnrollmentIdentity{},
			competioscontract.ErrNotFound
	}
	reserved, err := s.individualAuthority.
		ReserveIndividualEnrollmentIdentity(ctx, caller, request)
	if err != nil ||
		strings.TrimSpace(reserved.UserID) == "" ||
		ParticipantID(reserved.UserID) != participantID ||
		strings.TrimSpace(reserved.EvidenceID) == "" ||
		!validReservedAuthorityIdentity(
			reserved.Reservation,
			request,
			reserved.UserID,
			"self",
			reserved.EvidenceID,
			EnrollmentAuthorityIndividualSelf,
			string(participantID),
		) {
		return ReservedIndividualEnrollmentIdentity{},
			competioscontract.ErrNotFound
	}
	reserved.Reservation = canonicalAuthorityReservation(
		reserved.Reservation,
	)
	return reserved, nil
}

func (s *ManagedEnrollmentApplicationService) reserveOrganiser(
	ctx context.Context,
	caller competioscontract.CallerContext,
	competition *Competition,
	request EnrollmentAuthorityReservationRequest,
) (ReservedCompetitionOrganiserIdentity, error) {
	if competition == nil || !validAuthenticatedEnrollmentCaller(caller) {
		return ReservedCompetitionOrganiserIdentity{},
			competioscontract.ErrNotFound
	}
	reserved, err := s.organiserAuthority.ReserveCompetitionOrganiser(
		ctx,
		caller,
		competition.OwnerSpaceID,
		request,
	)
	if err != nil ||
		strings.TrimSpace(reserved.UserID) == "" ||
		reserved.SpaceID != competition.OwnerSpaceID ||
		strings.TrimSpace(reserved.Role) == "" ||
		strings.TrimSpace(reserved.EvidenceID) == "" ||
		!validReservedAuthorityIdentity(
			reserved.Reservation,
			request,
			reserved.UserID,
			reserved.Role,
			reserved.EvidenceID,
			EnrollmentAuthorityOrganiser,
			string(competition.OwnerSpaceID),
		) {
		return ReservedCompetitionOrganiserIdentity{},
			competioscontract.ErrNotFound
	}
	reserved.Reservation = canonicalAuthorityReservation(
		reserved.Reservation,
	)
	return reserved, nil
}

func (s *ManagedEnrollmentApplicationService) reserveTeamProposal(
	ctx context.Context,
	caller competioscontract.CallerContext,
	teamSpaceID SpaceID,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return ReservedTeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	reserved, err := s.teamAuthority.ReserveTeamEntryProposal(
		ctx,
		caller,
		teamSpaceID,
		request,
	)
	if err != nil ||
		!validTeamEnrollmentIdentity(
			reserved.TeamEnrollmentIdentity,
			teamSpaceID,
		) ||
		!validReservedAuthorityIdentity(
			reserved.Reservation,
			request,
			reserved.UserID,
			reserved.Role,
			reserved.EvidenceID,
			EnrollmentAuthorityTeamProposal,
			string(teamSpaceID),
		) {
		return ReservedTeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	reserved.Reservation = canonicalAuthorityReservation(
		reserved.Reservation,
	)
	return reserved, nil
}

func (s *ManagedEnrollmentApplicationService) reserveTeamAcceptance(
	ctx context.Context,
	caller competioscontract.CallerContext,
	teamSpaceID SpaceID,
	selectedMemberIDs []string,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEntryAcceptance, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return ReservedTeamEntryAcceptance{}, competioscontract.ErrNotFound
	}
	reserved, err := s.teamAuthority.ReserveTeamEntryAcceptance(
		ctx,
		caller,
		teamSpaceID,
		append([]string(nil), selectedMemberIDs...),
		request,
	)
	if err != nil ||
		!validTeamEnrollmentIdentity(
			reserved.TeamEnrollmentIdentity,
			teamSpaceID,
		) ||
		reserved.AcceptedAt.IsZero() ||
		len(reserved.Roster) > maxManagedSelectedMembers ||
		!validReservedAuthorityIdentity(
			reserved.Reservation,
			request,
			reserved.UserID,
			reserved.Role,
			reserved.EvidenceID,
			EnrollmentAuthorityTeamAcceptance,
			string(teamSpaceID),
		) {
		return ReservedTeamEntryAcceptance{}, competioscontract.ErrNotFound
	}
	reserved.AcceptedAt = reserved.AcceptedAt.UTC()
	reserved.Roster = append([]RosterMember(nil), reserved.Roster...)
	reserved.Reservation = canonicalAuthorityReservation(
		reserved.Reservation,
	)
	return reserved, nil
}

func (s *ManagedEnrollmentApplicationService) reserveTeamManager(
	ctx context.Context,
	caller competioscontract.CallerContext,
	teamSpaceID SpaceID,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return ReservedTeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	reserved, err := s.teamAuthority.ReserveTeamEntryManager(
		ctx,
		caller,
		teamSpaceID,
		request,
	)
	if err != nil ||
		!validTeamEnrollmentIdentity(
			reserved.TeamEnrollmentIdentity,
			teamSpaceID,
		) ||
		!validReservedAuthorityIdentity(
			reserved.Reservation,
			request,
			reserved.UserID,
			reserved.Role,
			reserved.EvidenceID,
			EnrollmentAuthorityTeamManager,
			string(teamSpaceID),
		) {
		return ReservedTeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	reserved.Reservation = canonicalAuthorityReservation(
		reserved.Reservation,
	)
	return reserved, nil
}

func validReservedAuthorityIdentity(
	reservation EnrollmentAuthorityReservation,
	request EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision EnrollmentAuthorityDecision,
	scopeID string,
) bool {
	return request.CommandID != "" &&
		request.CompetitionID != "" &&
		request.EntryID != "" &&
		reservation.ProviderID != "" &&
		reservation.ReservationID != "" &&
		reservation.CommandID == request.CommandID &&
		reservation.SubjectUserID == userID &&
		reservation.ActorRole == role &&
		reservation.ScopeID == scopeID &&
		reservation.Decision == decision &&
		reservation.Revision != "" &&
		reservation.EvidenceID == evidenceID &&
		!reservation.ReservedAt.IsZero() &&
		!reservation.ExpiresAt.IsZero() &&
		reservation.ExpiresAt.After(reservation.ReservedAt) &&
		reservation.ExpiresAt.Sub(reservation.ReservedAt) <=
			maxManagedAuthorityReservationTTL
}

func canonicalAuthorityReservation(
	reservation EnrollmentAuthorityReservation,
) EnrollmentAuthorityReservation {
	reservation.ReservedAt = reservation.ReservedAt.UTC()
	reservation.ExpiresAt = reservation.ExpiresAt.UTC()
	return reservation
}

func (s *ManagedEnrollmentApplicationService) resolveOrganiser(
	ctx context.Context,
	caller competioscontract.CallerContext,
	competition *Competition,
) (CompetitionOrganiserIdentity, error) {
	if competition == nil || !validAuthenticatedEnrollmentCaller(caller) {
		return CompetitionOrganiserIdentity{}, competioscontract.ErrNotFound
	}
	identity, err := s.organiserAuthority.ResolveCompetitionOrganiser(
		ctx,
		caller,
		competition.OwnerSpaceID,
	)
	if err != nil ||
		strings.TrimSpace(identity.UserID) == "" ||
		identity.SpaceID != competition.OwnerSpaceID ||
		strings.TrimSpace(identity.Role) == "" ||
		strings.TrimSpace(identity.EvidenceID) == "" {
		return CompetitionOrganiserIdentity{}, competioscontract.ErrNotFound
	}
	return identity, nil
}

func (s *ManagedEnrollmentApplicationService) resolveTeamManager(
	ctx context.Context,
	caller competioscontract.CallerContext,
	teamSpaceID SpaceID,
) (TeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return TeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	identity, err := s.teamAuthority.ResolveTeamEntryManager(
		ctx,
		caller,
		teamSpaceID,
	)
	if err != nil || !validTeamEnrollmentIdentity(identity, teamSpaceID) {
		return TeamEnrollmentIdentity{}, competioscontract.ErrNotFound
	}
	return identity, nil
}

func validTeamEnrollmentIdentity(
	identity TeamEnrollmentIdentity,
	teamSpaceID SpaceID,
) bool {
	return strings.TrimSpace(identity.UserID) != "" &&
		identity.TeamSpaceID == teamSpaceID &&
		strings.TrimSpace(identity.Role) != "" &&
		strings.TrimSpace(identity.EvidenceID) != ""
}

func validAuthenticatedEnrollmentCaller(
	caller competioscontract.CallerContext,
) bool {
	return caller.Principal.Kind == competioscontract.PrincipalAuthenticated &&
		caller.Principal.ActorID != "" &&
		caller.Principal.Provisional == nil
}

func (s *ManagedEnrollmentApplicationService) now() time.Time {
	return s.clock().UTC()
}
