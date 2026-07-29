package matchups

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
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
	individualAuthority IndividualEnrollmentAuthority
	organiserAuthority  CompetitionOrganiserAuthority
	teamAuthority       TeamEnrollmentAuthority
	clock               CompetitionClock
}

var _ matchupscontract.ManagedEnrollmentApplication = (*ManagedEnrollmentApplicationService)(nil)

func NewManagedEnrollmentApplicationService(
	competitions Repository,
	individualAuthority IndividualEnrollmentAuthority,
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
	request matchupscontract.GetCompetitionRequest,
) (matchupscontract.CompetitionProjection, error) {
	if request.Purpose == matchupscontract.ProjectionPurposePublic {
		return s.individual.GetCompetition(ctx, request)
	}
	if request.Purpose != matchupscontract.ProjectionPurposeOrganiser {
		return matchupscontract.CompetitionProjection{}, matchupscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return matchupscontract.CompetitionProjection{}, mapManagedEnrollmentError(err)
	}
	if _, err := s.resolveOrganiser(ctx, request.Caller, competition); err != nil {
		return matchupscontract.CompetitionProjection{}, err
	}
	projection := projectCompetitionSnapshot(
		competitionOutcomeSnapshot(competition),
	)
	for _, attempt := range competition.ManagedEntryAttempts {
		if !managedAttemptNeedsOrganiserAttention(attempt) {
			continue
		}
		projection.ApprovalQueue = append(
			projection.ApprovalQueue,
			projectManagedEntry(
				attempt,
				competition,
				matchupscontract.ProjectionPurposeOrganiser,
			),
		)
	}
	return projection, nil
}

func (s *ManagedEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request matchupscontract.GetEntryRequest,
) (matchupscontract.EntryProjection, error) {
	if request.EntryID == "" {
		return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return matchupscontract.EntryProjection{}, mapManagedEnrollmentError(err)
	}
	attempt, index := competition.managedAttemptByEntryID(EntryID(request.EntryID))
	if index < 0 {
		if request.Purpose == matchupscontract.ProjectionPurposeParticipant {
			return s.individual.GetEntry(ctx, request)
		}
		return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
	}
	switch request.Purpose {
	case matchupscontract.ProjectionPurposeParticipant:
		if attempt.Kind != ParticipantKindIndividual {
			return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
		}
		identity, resolveErr := s.individual.resolveIdentity(ctx, request.Caller)
		if resolveErr != nil ||
			attempt.ParticipantID != ParticipantID(identity.UserID) {
			return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
		}
	case matchupscontract.ProjectionPurposeTeamManager:
		if attempt.Kind != ParticipantKindTeam {
			return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
		}
		if _, resolveErr := s.resolveTeamManager(
			ctx,
			request.Caller,
			SpaceID(attempt.ParticipantID),
		); resolveErr != nil {
			return matchupscontract.EntryProjection{}, resolveErr
		}
	case matchupscontract.ProjectionPurposeOrganiser:
		if _, resolveErr := s.resolveOrganiser(
			ctx,
			request.Caller,
			competition,
		); resolveErr != nil {
			return matchupscontract.EntryProjection{}, resolveErr
		}
	default:
		return matchupscontract.EntryProjection{}, matchupscontract.ErrNotFound
	}
	return projectManagedEntry(attempt, competition, request.Purpose), nil
}

func (s *ManagedEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command matchupscontract.RequestEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	participantID, kind, selected, err := managedParticipantReference(
		command.Participant,
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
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
	if kind == ParticipantKindIndividual {
		identity, resolveErr := s.individual.resolveIdentity(ctx, command.Caller)
		if resolveErr != nil || ParticipantID(identity.UserID) != participantID {
			return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
		}
		internal.ActorUserID = identity.UserID
		internal.ActorRole = "self"
		internal.AuthorityEvidenceID = identity.EvidenceID
	} else {
		identity, resolveErr := s.resolveTeamProposal(
			ctx,
			command.Caller,
			SpaceID(participantID),
		)
		if resolveErr != nil {
			return matchupscontract.EntryOutcome{}, resolveErr
		}
		applyTeamIdentity(&internal, identity)
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil || current.Visibility != VisibilityPublic {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	if kind == ParticipantKindIndividual &&
		current.EnrollmentPolicy == EnrollmentPolicyOpen {
		return s.individual.RequestEntry(ctx, command)
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionRequest,
	); replayErr != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		purpose := matchupscontract.ProjectionPurposeParticipant
		if kind == ParticipantKindTeam {
			purpose = ""
		}
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	now := s.now()
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			if competition.Visibility != VisibilityPublic {
				return ErrCompetitionNotFound
			}
			updateCommand := internal
			if kind == ParticipantKindIndividual {
				identity, resolveErr := s.individual.resolveIdentity(
					ctx,
					command.Caller,
				)
				if resolveErr != nil ||
					ParticipantID(identity.UserID) != participantID {
					return ErrEntryNotFound
				}
				updateCommand.ActorUserID = identity.UserID
				updateCommand.ActorRole = "self"
				updateCommand.AuthorityEvidenceID = identity.EvidenceID
				updateCommand.AcceptedAt = now
			} else {
				identity, resolveErr := s.resolveTeamProposal(
					ctx,
					command.Caller,
					SpaceID(participantID),
				)
				if resolveErr != nil {
					return ErrEntryNotFound
				}
				applyTeamIdentity(&updateCommand, identity)
			}
			var updateErr error
			outcome, updateErr = competition.requestManagedEntry(
				updateCommand,
				now,
			)
			return updateErr
		},
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	purpose := matchupscontract.ProjectionPurposeParticipant
	if kind == ParticipantKindTeam {
		purpose = ""
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func (s *ManagedEnrollmentApplicationService) InviteEntry(
	ctx context.Context,
	command matchupscontract.InviteEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	participantID, kind, selected, err := managedParticipantReference(
		command.Participant,
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	organiser, err := s.resolveOrganiser(ctx, command.Caller, current)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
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
	applyOrganiserIdentity(&internal, organiser)
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionInvite,
	); replayErr != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			matchupscontract.ProjectionPurposeOrganiser,
		), nil
	}
	now := s.now()
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			identity, resolveErr := s.resolveOrganiser(
				ctx,
				command.Caller,
				competition,
			)
			if resolveErr != nil {
				return ErrCompetitionNotFound
			}
			updateCommand := internal
			applyOrganiserIdentity(&updateCommand, identity)
			var updateErr error
			outcome, updateErr = competition.inviteManagedEntry(
				updateCommand,
				now,
			)
			return updateErr
		},
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(
		command.CompetitionID,
		outcome,
		matchupscontract.ProjectionPurposeOrganiser,
	), nil
}

func (s *ManagedEnrollmentApplicationService) AcceptEntry(
	ctx context.Context,
	command matchupscontract.AcceptEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	attempt, index := current.managedAttemptByEntryID(EntryID(command.EntryID))
	if index < 0 {
		return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
	}
	internal := managedApplicationCommandForAttempt(
		command.EntryCommandBase,
		expected,
		attempt,
	)
	purpose := matchupscontract.ProjectionPurposeParticipant
	if attempt.Kind == ParticipantKindIndividual {
		identity, resolveErr := s.individual.resolveIdentity(ctx, command.Caller)
		if resolveErr != nil ||
			ParticipantID(identity.UserID) != attempt.ParticipantID {
			return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
		}
		internal.ActorUserID = identity.UserID
		internal.ActorRole = "self"
		internal.AuthorityEvidenceID = identity.EvidenceID
	} else {
		purpose = matchupscontract.ProjectionPurposeTeamManager
		identity, resolveErr := s.resolveTeamManager(
			ctx,
			command.Caller,
			SpaceID(attempt.ParticipantID),
		)
		if resolveErr != nil {
			return matchupscontract.EntryOutcome{}, resolveErr
		}
		applyTeamIdentity(&internal, identity)
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionAccept,
	); replayErr != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	now := s.now()
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			liveAttempt, liveIndex := competition.managedAttemptByEntryID(
				EntryID(command.EntryID),
			)
			if liveIndex < 0 ||
				liveAttempt.ParticipantID != attempt.ParticipantID ||
				liveAttempt.Kind != attempt.Kind {
				return ErrEntryNotFound
			}
			updateCommand := managedApplicationCommandForAttempt(
				command.EntryCommandBase,
				expected,
				liveAttempt,
			)
			if liveAttempt.Kind == ParticipantKindIndividual {
				identity, resolveErr := s.individual.resolveIdentity(
					ctx,
					command.Caller,
				)
				if resolveErr != nil ||
					ParticipantID(identity.UserID) != liveAttempt.ParticipantID {
					return ErrEntryNotFound
				}
				updateCommand.ActorUserID = identity.UserID
				updateCommand.ActorRole = "self"
				updateCommand.AuthorityEvidenceID = identity.EvidenceID
				updateCommand.AcceptedAt = now
			} else {
				acceptance, resolveErr := s.resolveTeamAcceptance(
					ctx,
					command.Caller,
					SpaceID(liveAttempt.ParticipantID),
					rosterMemberIDs(liveAttempt.SelectedMembers),
				)
				if resolveErr != nil || acceptance.AcceptedAt.After(now) {
					return ErrEntryNotFound
				}
				roster, rosterErr := canonicalRosterMembers(
					acceptance.Roster,
				)
				if rosterErr != nil {
					return ErrInvalidEntry
				}
				applyTeamIdentity(
					&updateCommand,
					acceptance.TeamEnrollmentIdentity,
				)
				updateCommand.AcceptedAt = acceptance.AcceptedAt
				updateCommand.AcceptedRoster = roster
			}
			var updateErr error
			outcome, updateErr = competition.acceptManagedEntry(
				updateCommand,
				now,
			)
			return updateErr
		},
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func (s *ManagedEnrollmentApplicationService) ApproveEntry(
	ctx context.Context,
	command matchupscontract.ApproveEntryCommand,
) (matchupscontract.EntryOutcome, error) {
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
	command matchupscontract.RejectEntryCommand,
) (matchupscontract.EntryOutcome, error) {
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
	command matchupscontract.RevokeInvitationCommand,
) (matchupscontract.EntryOutcome, error) {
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
	command matchupscontract.EntryCommandBase,
	action string,
	mutate managedOrganiserMutation,
) (matchupscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	attempt, index := current.managedAttemptByEntryID(EntryID(command.EntryID))
	if index < 0 {
		return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
	}
	identity, err := s.resolveOrganiser(ctx, command.Caller, current)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	internal := managedApplicationCommandForAttempt(command, expected, attempt)
	applyOrganiserIdentity(&internal, identity)
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		action,
	); replayErr != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			matchupscontract.ProjectionPurposeOrganiser,
		), nil
	}
	now := s.now()
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			liveAttempt, liveIndex := competition.managedAttemptByEntryID(
				EntryID(command.EntryID),
			)
			if liveIndex < 0 ||
				liveAttempt.ParticipantID != attempt.ParticipantID ||
				liveAttempt.Kind != attempt.Kind {
				return ErrEntryNotFound
			}
			liveIdentity, resolveErr := s.resolveOrganiser(
				ctx,
				command.Caller,
				competition,
			)
			if resolveErr != nil {
				return ErrCompetitionNotFound
			}
			updateCommand := managedApplicationCommandForAttempt(
				command,
				expected,
				liveAttempt,
			)
			applyOrganiserIdentity(&updateCommand, liveIdentity)
			var updateErr error
			outcome, updateErr = mutate(
				competition,
				updateCommand,
				now,
			)
			return updateErr
		},
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(
		command.CompetitionID,
		outcome,
		matchupscontract.ProjectionPurposeOrganiser,
	), nil
}

func (s *ManagedEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command matchupscontract.WithdrawEntryCommand,
) (matchupscontract.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command.EntryCommandBase)
	if err != nil {
		return matchupscontract.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(
		ctx,
		CompetitionID(command.CompetitionID),
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	attempt, index := current.managedAttemptByEntryID(EntryID(command.EntryID))
	if index < 0 {
		return s.individual.WithdrawEntry(ctx, command)
	}
	internal := managedApplicationCommandForAttempt(
		command.EntryCommandBase,
		expected,
		attempt,
	)
	purpose := matchupscontract.ProjectionPurposeParticipant
	if attempt.Kind == ParticipantKindIndividual {
		identity, resolveErr := s.individual.resolveIdentity(ctx, command.Caller)
		if resolveErr != nil ||
			ParticipantID(identity.UserID) != attempt.ParticipantID {
			return matchupscontract.EntryOutcome{}, matchupscontract.ErrNotFound
		}
		internal.ActorUserID = identity.UserID
		internal.ActorRole = "self"
		internal.AuthorityEvidenceID = identity.EvidenceID
	} else {
		purpose = matchupscontract.ProjectionPurposeTeamManager
		identity, resolveErr := s.resolveTeamManager(
			ctx,
			command.Caller,
			SpaceID(attempt.ParticipantID),
		)
		if resolveErr != nil {
			return matchupscontract.EntryOutcome{}, resolveErr
		}
		applyTeamIdentity(&internal, identity)
	}
	if replayed, found, replayErr := current.replayManagedEntryMutation(
		internal,
		managedEntryActionWithdraw,
	); replayErr != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(replayErr)
	} else if found {
		return projectManagedEntryOutcome(
			command.CompetitionID,
			replayed,
			purpose,
		), nil
	}
	now := s.now()
	var outcome ManagedEntryMutationOutcome
	_, err = s.competitions.Update(
		ctx,
		CompetitionID(command.CompetitionID),
		func(competition *Competition) error {
			liveAttempt, liveIndex := competition.managedAttemptByEntryID(
				EntryID(command.EntryID),
			)
			if liveIndex < 0 ||
				liveAttempt.ParticipantID != attempt.ParticipantID ||
				liveAttempt.Kind != attempt.Kind {
				return ErrEntryNotFound
			}
			updateCommand := managedApplicationCommandForAttempt(
				command.EntryCommandBase,
				expected,
				liveAttempt,
			)
			if liveAttempt.Kind == ParticipantKindIndividual {
				identity, resolveErr := s.individual.resolveIdentity(
					ctx,
					command.Caller,
				)
				if resolveErr != nil ||
					ParticipantID(identity.UserID) != liveAttempt.ParticipantID {
					return ErrEntryNotFound
				}
				updateCommand.ActorUserID = identity.UserID
				updateCommand.ActorRole = "self"
				updateCommand.AuthorityEvidenceID = identity.EvidenceID
			} else {
				identity, resolveErr := s.resolveTeamManager(
					ctx,
					command.Caller,
					SpaceID(liveAttempt.ParticipantID),
				)
				if resolveErr != nil {
					return ErrEntryNotFound
				}
				applyTeamIdentity(&updateCommand, identity)
			}
			var updateErr error
			outcome, updateErr = competition.withdrawManagedEntry(
				updateCommand,
				now,
			)
			return updateErr
		},
	)
	if err != nil {
		return matchupscontract.EntryOutcome{}, mapManagedEnrollmentError(err)
	}
	return projectManagedEntryOutcome(command.CompetitionID, outcome, purpose), nil
}

func parseManagedEntryCommandBase(
	command matchupscontract.EntryCommandBase,
) (int64, error) {
	expected, err := parseOpaqueVersion(
		command.Metadata.ExpectedAggregateVersion,
		'v',
	)
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.CompetitionID == "" ||
		command.EntryID == "" {
		return 0, matchupscontract.ErrInvalidTransition
	}
	return expected, nil
}

func managedParticipantReference(
	participant matchupscontract.ParticipantReference,
) (ParticipantID, ParticipantKind, []RosterMember, error) {
	switch participant.Kind {
	case matchupscontract.ParticipantIndividual:
		if participant.UserID == "" ||
			participant.TeamSpaceID != "" ||
			len(participant.SelectedMemberIDs) != 0 {
			return "", "", nil, matchupscontract.ErrInvalidTransition
		}
		return ParticipantID(participant.UserID),
			ParticipantKindIndividual,
			nil,
			nil
	case matchupscontract.ParticipantTeam:
		if participant.TeamSpaceID == "" || participant.UserID != "" {
			return "", "", nil, matchupscontract.ErrInvalidTransition
		}
		selected := make([]RosterMember, len(participant.SelectedMemberIDs))
		for index, memberID := range participant.SelectedMemberIDs {
			selected[index] = RosterMember{UserID: string(memberID)}
		}
		selected, err := canonicalRosterMembers(selected)
		if err != nil {
			return "", "", nil, matchupscontract.ErrInvalidTransition
		}
		return ParticipantID(participant.TeamSpaceID),
			ParticipantKindTeam,
			selected,
			nil
	default:
		return "", "", nil, matchupscontract.ErrInvalidTransition
	}
}

func canonicalRosterMembers(
	members []RosterMember,
) ([]RosterMember, error) {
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

func rosterMemberIDs(members []RosterMember) []string {
	result := make([]string, len(members))
	for index, member := range members {
		result[index] = member.UserID
	}
	return result
}

func managedApplicationCommandForAttempt(
	command matchupscontract.EntryCommandBase,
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

func applyOrganiserIdentity(
	command *managedEntryCommand,
	identity CompetitionOrganiserIdentity,
) {
	command.ActorUserID = identity.UserID
	command.ActorRole = identity.Role
	command.AuthorityEvidenceID = identity.EvidenceID
}

func applyTeamIdentity(
	command *managedEntryCommand,
	identity TeamEnrollmentIdentity,
) {
	command.ActorUserID = identity.UserID
	command.ActorRole = identity.Role
	command.AuthorityEvidenceID = identity.EvidenceID
}

func projectManagedEntry(
	attempt ManagedEntryAttempt,
	competition *Competition,
	purpose matchupscontract.ProjectionPurpose,
) matchupscontract.EntryProjection {
	return projectManagedAttempt(
		attempt,
		competition.Version,
		managedWaitlistPosition(competition, attempt),
		purpose,
	)
}

func projectManagedEntryOutcome(
	competitionID matchupscontract.CompetitionID,
	outcome ManagedEntryMutationOutcome,
	purpose matchupscontract.ProjectionPurpose,
) matchupscontract.EntryOutcome {
	return matchupscontract.EntryOutcome{
		CompetitionID: competitionID,
		Entry: projectManagedAttempt(
			outcome.Attempt,
			outcome.AggregateVersion,
			outcome.WaitlistPosition,
			purpose,
		),
		Replayed: outcome.Replayed,
	}
}

func projectManagedAttempt(
	attempt ManagedEntryAttempt,
	aggregateVersion int64,
	waitlistPosition uint16,
	purpose matchupscontract.ProjectionPurpose,
) matchupscontract.EntryProjection {
	projection := matchupscontract.EntryProjection{
		EntryID:          matchupscontract.EntryID(attempt.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            managedEntryStateToContract(attempt.State),
		Participant: matchupscontract.EntryParticipantProjection{
			ParticipantID: matchupscontract.ParticipantID(attempt.ParticipantID),
			Kind:          participantKindToContract(attempt.Kind),
		},
		WaitlistPosition: waitlistPosition,
		History: make(
			[]matchupscontract.EntryTransitionAuditProjection,
			len(attempt.History),
		),
	}
	if attempt.InvitationCommandID != "" {
		projection.InvitationID = matchupscontract.InvitationID(
			attempt.InvitationCommandID,
		)
	}
	for index, transition := range attempt.History {
		projection.History[index] =
			matchupscontract.EntryTransitionAuditProjection{
				CommandID: matchupscontract.CommandID(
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
	purpose matchupscontract.ProjectionPurpose,
) []string {
	switch purpose {
	case matchupscontract.ProjectionPurposeParticipant:
		switch attempt.State {
		case ManagedEntryStateInvited:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case matchupscontract.ProjectionPurposeTeamManager:
		switch attempt.State {
		case ManagedEntryStateAwaitingTeamAcceptance:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case matchupscontract.ProjectionPurposeOrganiser:
		switch {
		case attempt.Origin == ManagedEntryOriginRequest &&
			attempt.State == ManagedEntryStateAwaitingOrganiserApproval:
			return []string{
				managedActionApproveEntry,
				managedActionRejectEntry,
			}
		case attempt.Origin == ManagedEntryOriginInvitation &&
			(attempt.State == ManagedEntryStateInvited ||
				attempt.State == ManagedEntryStateAwaitingTeamAcceptance):
			return []string{managedActionRevokeInvitation}
		}
	}
	return nil
}

func managedAttemptNeedsOrganiserAttention(attempt ManagedEntryAttempt) bool {
	return len(managedAvailableActions(
		attempt,
		matchupscontract.ProjectionPurposeOrganiser,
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
) matchupscontract.EntryState {
	switch state {
	case ManagedEntryStateInvited:
		return matchupscontract.EntryInvited
	case ManagedEntryStateAwaitingTeamAcceptance:
		return matchupscontract.EntryAwaitingTeamAcceptance
	case ManagedEntryStateAwaitingOrganiserApproval:
		return matchupscontract.EntryAwaitingOrganiserApproval
	case ManagedEntryStateEnrolled:
		return matchupscontract.EntryEnrolled
	case ManagedEntryStateWaitlisted:
		return matchupscontract.EntryWaitlisted
	case ManagedEntryStateRejected:
		return matchupscontract.EntryRejected
	case ManagedEntryStateWithdrawn:
		return matchupscontract.EntryWithdrawn
	default:
		return ""
	}
}

func mapManagedEnrollmentError(err error) error {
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
		errors.Is(err, ErrInvalidEntry),
		errors.Is(err, ErrCompetitionNotEnrolling),
		errors.Is(err, ErrDuplicateParticipant),
		errors.Is(err, ErrCompetitionFull),
		errors.Is(err, ErrEntryTransitionNotAllowed),
		errors.Is(err, ErrEnrollmentInvitationRequired):
		return matchupscontract.ErrInvalidTransition
	default:
		return err
	}
}

func (s *ManagedEnrollmentApplicationService) resolveOrganiser(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	competition *Competition,
) (CompetitionOrganiserIdentity, error) {
	if competition == nil || !validAuthenticatedEnrollmentCaller(caller) {
		return CompetitionOrganiserIdentity{}, matchupscontract.ErrNotFound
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
		return CompetitionOrganiserIdentity{}, matchupscontract.ErrNotFound
	}
	return identity, nil
}

func (s *ManagedEnrollmentApplicationService) resolveTeamProposal(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	teamSpaceID SpaceID,
) (TeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return TeamEnrollmentIdentity{}, matchupscontract.ErrNotFound
	}
	identity, err := s.teamAuthority.ResolveTeamEntryProposal(
		ctx,
		caller,
		teamSpaceID,
	)
	if err != nil || !validTeamEnrollmentIdentity(identity, teamSpaceID) {
		return TeamEnrollmentIdentity{}, matchupscontract.ErrNotFound
	}
	return identity, nil
}

func (s *ManagedEnrollmentApplicationService) resolveTeamAcceptance(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	teamSpaceID SpaceID,
	selectedMemberIDs []string,
) (TeamEntryAcceptance, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return TeamEntryAcceptance{}, matchupscontract.ErrNotFound
	}
	acceptance, err := s.teamAuthority.ResolveTeamEntryAcceptance(
		ctx,
		caller,
		teamSpaceID,
		append([]string(nil), selectedMemberIDs...),
	)
	if err != nil ||
		!validTeamEnrollmentIdentity(
			acceptance.TeamEnrollmentIdentity,
			teamSpaceID,
		) ||
		acceptance.AcceptedAt.IsZero() {
		return TeamEntryAcceptance{}, matchupscontract.ErrNotFound
	}
	acceptance.AcceptedAt = acceptance.AcceptedAt.UTC()
	acceptance.Roster = append([]RosterMember(nil), acceptance.Roster...)
	return acceptance, nil
}

func (s *ManagedEnrollmentApplicationService) resolveTeamManager(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	teamSpaceID SpaceID,
) (TeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return TeamEnrollmentIdentity{}, matchupscontract.ErrNotFound
	}
	identity, err := s.teamAuthority.ResolveTeamEntryManager(
		ctx,
		caller,
		teamSpaceID,
	)
	if err != nil || !validTeamEnrollmentIdentity(identity, teamSpaceID) {
		return TeamEnrollmentIdentity{}, matchupscontract.ErrNotFound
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
	caller matchupscontract.CallerContext,
) bool {
	return caller.Principal.Kind == matchupscontract.PrincipalAuthenticated &&
		caller.Principal.ActorID != "" &&
		caller.Principal.Provisional == nil
}

func (s *ManagedEnrollmentApplicationService) now() time.Time {
	return s.clock().UTC()
}
