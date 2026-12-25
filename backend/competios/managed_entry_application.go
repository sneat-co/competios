package competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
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

var _ contract4competios.ManagedEnrollmentApplication = (*ManagedEnrollmentApplicationService)(nil)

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
	request contract4competios.GetCompetitionRequest,
) (contract4competios.CompetitionProjection, error) {
	if request.Purpose == contract4competios.ProjectionPurposePublic {
		return s.individual.GetCompetition(ctx, request)
	}
	if request.Purpose != contract4competios.ProjectionPurposeOrganiser {
		return contract4competios.CompetitionProjection{}, contract4competios.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return contract4competios.CompetitionProjection{}, mapEnrollmentError(err)
	}
	if _, err := s.resolveOrganiser(ctx, request.Caller, competition); err != nil {
		return contract4competios.CompetitionProjection{}, err
	}
	projection := projectCompetitionSnapshot(
		competitionOutcomeSnapshot(competition),
	)
	attempts, err := competition.ManagedEntryAttemptsSnapshot()
	if err != nil {
		return contract4competios.CompetitionProjection{},
			mapEnrollmentError(err)
	}
	for _, attempt := range attempts {
		if !managedAttemptNeedsOrganiserAttention(attempt) {
			continue
		}
		projection.ApprovalQueue = append(
			projection.ApprovalQueue,
			projectManagedAttempt(
				attempt,
				competition.Version,
				0,
				contract4competios.ProjectionPurposeOrganiser,
			),
		)
	}
	return projection, nil
}

func (s *ManagedEnrollmentApplicationService) GetEntry(
	ctx context.Context,
	request contract4competios.GetEntryRequest,
) (contract4competios.EntryProjection, error) {
	if request.EntryID == "" {
		return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
	}
	competition, err := s.competitions.Get(
		ctx,
		CompetitionID(request.CompetitionID),
	)
	if err != nil {
		return contract4competios.EntryProjection{}, mapEnrollmentError(err)
	}
	attempt, index, err := competition.managedAttemptByEntryID(EntryID(request.EntryID))
	if err != nil {
		return contract4competios.EntryProjection{}, mapEnrollmentError(err)
	}
	if index < 0 {
		if request.Purpose == contract4competios.ProjectionPurposeParticipant {
			return s.individual.GetEntry(ctx, request)
		}
		return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
	}
	switch request.Purpose {
	case contract4competios.ProjectionPurposeParticipant:
		if attempt.Kind != ParticipantKindPerson {
			return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
		}
		identity, resolveErr := s.individual.resolveIdentity(ctx, request.Caller)
		if resolveErr != nil ||
			attempt.ParticipantID != ParticipantID(identity.UserID) {
			return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
		}
	case contract4competios.ProjectionPurposeTeamManager:
		if attempt.Kind != ParticipantKindTeam {
			return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
		}
		if _, resolveErr := s.resolveTeamManager(
			ctx,
			request.Caller,
			SpaceID(attempt.ParticipantID),
		); resolveErr != nil {
			return contract4competios.EntryProjection{}, resolveErr
		}
	default:
		// M4b exposes only the organiser attention queue on the competition
		// projection. Complete organiser entry detail belongs to M4c.
		return contract4competios.EntryProjection{}, contract4competios.ErrNotFound
	}
	return projectManagedAttempt(
		attempt,
		competition.Version,
		uint16(entryIndex(competition.Waitlist, attempt.EntryID)+1),
		request.Purpose,
	), nil
}

func (s *ManagedEnrollmentApplicationService) RequestEntry(
	ctx context.Context,
	command contract4competios.RequestEntryCommand,
) (contract4competios.EntryOutcome, error) {
	internal, current, err := s.startAttempt(ctx, command.EntryCommandBase, command.Participant, ManagedEntryOriginRequest)
	if err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	if current.Visibility != VisibilityPublic {
		return contract4competios.EntryOutcome{}, contract4competios.ErrNotFound
	}
	if internal.Kind == ParticipantKindPerson &&
		current.EnrollmentPolicy == EnrollmentPolicyOpen {
		attempts, err := current.managedEntryAttemptsSnapshot()
		if err != nil {
			return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
		}
		if !slices.ContainsFunc(attempts, func(attempt ManagedEntryAttempt) bool {
			return attempt.EntryID == internal.EntryID || attempt.ParticipantID == internal.ParticipantID
		}) {
			return s.individual.RequestEntry(ctx, command)
		}
	}
	return s.mutate(ctx, command.EntryCommandBase, current, internal, managedEntryActionRequest,
		func(competition *Competition, internal managedEntryCommand, now time.Time) (ManagedEntryMutationOutcome, error) {
			if competition.Visibility != VisibilityPublic {
				return ManagedEntryMutationOutcome{}, ErrCompetitionNotFound
			}
			return competition.requestManagedEntry(internal, now)
		},
	)
}

func (s *ManagedEnrollmentApplicationService) InviteEntry(
	ctx context.Context,
	command contract4competios.InviteEntryCommand,
) (contract4competios.EntryOutcome, error) {
	internal, current, err := s.startAttempt(ctx, command.EntryCommandBase, command.Participant, ManagedEntryOriginInvitation)
	if err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	return s.mutate(ctx, command.EntryCommandBase, current, internal, managedEntryActionInvite, (*Competition).inviteManagedEntry)
}

func (s *ManagedEnrollmentApplicationService) startAttempt(
	ctx context.Context,
	command contract4competios.EntryCommandBase,
	participant contract4competios.ParticipantReference,
	origin ManagedEntryOrigin,
) (managedEntryCommand, *Competition, error) {
	expected, err := parseManagedEntryCommandBase(command)
	if err != nil {
		return managedEntryCommand{}, nil, err
	}
	participantID, kind, selected, err := managedParticipantReference(participant)
	if err != nil {
		return managedEntryCommand{}, nil, err
	}
	current, err := s.competitions.Get(ctx, CompetitionID(command.CompetitionID))
	if err != nil {
		return managedEntryCommand{}, nil, mapEnrollmentError(err)
	}
	return managedEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  EntryID(command.EntryID),
		ParticipantID:            participantID,
		Kind:                     kind,
		Origin:                   origin,
		SelectedMembers:          selected,
	}, current, nil
}

func (s *ManagedEnrollmentApplicationService) AcceptEntry(
	ctx context.Context,
	command contract4competios.AcceptEntryCommand,
) (contract4competios.EntryOutcome, error) {
	return s.changeAttempt(ctx, command.EntryCommandBase, managedEntryActionAccept, (*Competition).acceptManagedEntry, nil)
}

func (s *ManagedEnrollmentApplicationService) ApproveEntry(
	ctx context.Context,
	command contract4competios.ApproveEntryCommand,
) (contract4competios.EntryOutcome, error) {
	return s.changeAttempt(ctx, command.EntryCommandBase, managedEntryActionApprove, (*Competition).approveManagedEntry, nil)
}

func (s *ManagedEnrollmentApplicationService) RejectEntry(
	ctx context.Context,
	command contract4competios.RejectEntryCommand,
) (contract4competios.EntryOutcome, error) {
	return s.changeAttempt(ctx, command.EntryCommandBase, managedEntryActionReject, (*Competition).rejectManagedEntry, nil)
}

func (s *ManagedEnrollmentApplicationService) RevokeInvitation(
	ctx context.Context,
	command contract4competios.RevokeInvitationCommand,
) (contract4competios.EntryOutcome, error) {
	return s.changeAttempt(ctx, command.EntryCommandBase, managedEntryActionRevoke, (*Competition).revokeManagedInvitation, nil)
}

func (s *ManagedEnrollmentApplicationService) WithdrawEntry(
	ctx context.Context,
	command contract4competios.WithdrawEntryCommand,
) (contract4competios.EntryOutcome, error) {
	return s.changeAttempt(ctx, command.EntryCommandBase, managedEntryActionWithdraw, (*Competition).withdrawManagedEntry,
		func() (contract4competios.EntryOutcome, error) { return s.individual.WithdrawEntry(ctx, command) },
	)
}

type managedEntryMutation func(
	*Competition,
	managedEntryCommand,
	time.Time,
) (ManagedEntryMutationOutcome, error)

// changeAttempt runs a command on an existing attempt. An entry that has no
// managed attempt belongs to the released individual flow, where the action
// has one.
func (s *ManagedEnrollmentApplicationService) changeAttempt(
	ctx context.Context,
	command contract4competios.EntryCommandBase,
	action string,
	mutation managedEntryMutation,
	released func() (contract4competios.EntryOutcome, error),
) (contract4competios.EntryOutcome, error) {
	expected, err := parseManagedEntryCommandBase(command)
	if err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	current, err := s.competitions.Get(ctx, CompetitionID(command.CompetitionID))
	if err != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	attempt, found, lookupErr := current.managedAttemptForCommand(
		EntryID(command.EntryID),
		string(command.Metadata.CommandID),
		action,
	)
	decision, _ := managedAuthorityDecisionAndScope(action, attempt.Kind, attempt.ParticipantID, current.OwnerSpaceID)
	if !found && decision != EnrollmentAuthorityOrganiser {
		if lookupErr != nil && !errors.Is(lookupErr, ErrCommandConflict) {
			return contract4competios.EntryOutcome{}, mapEnrollmentError(lookupErr)
		}
		if released != nil {
			return released()
		}
		return contract4competios.EntryOutcome{}, contract4competios.ErrNotFound
	}
	internal := managedEntryCommand{
		CommandID:                string(command.Metadata.CommandID),
		ExpectedAggregateVersion: expected,
		EntryID:                  attempt.EntryID,
		ParticipantID:            attempt.ParticipantID,
		Kind:                     attempt.Kind,
		Origin:                   attempt.Origin,
		InvitationCommandID:      attempt.InvitationCommandID,
		SelectedMembers:          cloneRosterMembers(attempt.SelectedMembers),
	}
	// Only an authorised caller learns that the lookup failed.
	if err := s.authorise(ctx, command, current, &internal, action); err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	if lookupErr != nil || !found {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(lookupErr)
	}
	return s.mutateAuthorised(ctx, command, current, internal, action, mutation)
}

func (s *ManagedEnrollmentApplicationService) mutate(
	ctx context.Context,
	command contract4competios.EntryCommandBase,
	current *Competition,
	internal managedEntryCommand,
	action string,
	mutation managedEntryMutation,
) (contract4competios.EntryOutcome, error) {
	if err := s.authorise(ctx, command, current, &internal, action); err != nil {
		return contract4competios.EntryOutcome{}, err
	}
	// Competition-fit details are protected application data. Resolve and
	// reserve the participant authority first so an unauthorised caller cannot
	// probe roster bounds or participant-kind compatibility by varying input.
	if internal.Kind != current.ParticipantKind ||
		internal.Kind == ParticipantKindTeam && len(internal.SelectedMembers) > current.RosterPolicy.MaxTeamMembers {
		return contract4competios.EntryOutcome{}, contract4competios.ErrInvalidTransition
	}
	return s.mutateAuthorised(ctx, command, current, internal, action, mutation)
}

func (s *ManagedEnrollmentApplicationService) mutateAuthorised(
	ctx context.Context,
	command contract4competios.EntryCommandBase,
	current *Competition,
	internal managedEntryCommand,
	action string,
	mutation managedEntryMutation,
) (contract4competios.EntryOutcome, error) {
	if !current.validManagedAuthorityReservation(internal, action, s.now()) {
		return contract4competios.EntryOutcome{}, contract4competios.ErrInvalidTransition
	}
	outcome, replayed, err := current.replayManagedEntryMutation(internal, action)
	if err == nil && !replayed {
		_, err = s.competitions.Update(
			ctx,
			CompetitionID(command.CompetitionID),
			func(competition *Competition) error {
				// A command that has lost its race is stale, even if its
				// authority expired while the store retried.
				if _, processed := competition.ProcessedCommands[internal.CommandID]; !processed &&
					competition.Version != internal.ExpectedAggregateVersion {
					return &CompetitionStaleVersionError{CurrentAggregateVersion: competition.Version}
				}
				now := s.now()
				if internal.Kind == ParticipantKindPerson &&
					(action == managedEntryActionRequest || action == managedEntryActionAccept) {
					internal.AcceptedAt = now
				}
				var mutationErr error
				outcome, mutationErr = mutation(competition, internal, now)
				return mutationErr
			},
		)
	}
	if err != nil {
		return contract4competios.EntryOutcome{}, mapEnrollmentError(err)
	}
	return contract4competios.EntryOutcome{
		CompetitionID: command.CompetitionID,
		Entry: projectManagedAttempt(
			outcome.Attempt,
			outcome.AggregateVersion,
			outcome.WaitlistPosition,
			managedOutcomePurpose(internal, action),
		),
		Replayed: outcome.Replayed,
	}, nil
}

// managedOutcomePurpose returns for whom the outcome of an action is
// projected. Proposing a Team gives no authority to manage its entry.
func managedOutcomePurpose(command managedEntryCommand, action string) contract4competios.ProjectionPurpose {
	switch decision, _ := managedAuthorityDecisionAndScope(action, command.Kind, command.ParticipantID, ""); decision {
	case EnrollmentAuthorityOrganiser:
		return contract4competios.ProjectionPurposeOrganiser
	case EnrollmentAuthorityIndividualSelf:
		return contract4competios.ProjectionPurposeParticipant
	case EnrollmentAuthorityTeamProposal:
		return ""
	default:
		return contract4competios.ProjectionPurposeTeamManager
	}
}

func parseManagedEntryCommandBase(
	command contract4competios.EntryCommandBase,
) (int64, error) {
	expected, err := parseOpaqueVersion(
		command.Metadata.ExpectedAggregateVersion,
		'v',
	)
	if err != nil ||
		command.Metadata.CommandID == "" ||
		command.CompetitionID == "" ||
		command.EntryID == "" {
		return 0, contract4competios.ErrInvalidTransition
	}
	return expected, nil
}

func managedParticipantReference(
	participant contract4competios.ParticipantReference,
) (ParticipantID, ParticipantKind, []RosterMember, error) {
	switch participant.Kind {
	case contract4competios.ParticipantIndividual:
		if participant.UserID == "" ||
			participant.TeamSpaceID != "" ||
			len(participant.SelectedMemberIDs) != 0 {
			return "", "", nil, contract4competios.ErrInvalidTransition
		}
		return ParticipantID(participant.UserID),
			ParticipantKindPerson,
			nil,
			nil
	case contract4competios.ParticipantTeam:
		if participant.TeamSpaceID == "" || participant.UserID != "" {
			return "", "", nil, contract4competios.ErrInvalidTransition
		}
		selected := make([]RosterMember, len(participant.SelectedMemberIDs))
		for index, memberID := range participant.SelectedMemberIDs {
			selected[index] = RosterMember{UserID: string(memberID)}
		}
		selected, err := canonicalRosterMembers(selected)
		if err != nil {
			return "", "", nil, contract4competios.ErrInvalidTransition
		}
		return ParticipantID(participant.TeamSpaceID),
			ParticipantKindTeam,
			selected,
			nil
	default:
		return "", "", nil, contract4competios.ErrInvalidTransition
	}
}

func canonicalRosterMembers(
	members []RosterMember,
) ([]RosterMember, error) {
	if len(members) > maxManagedSelectedMembers {
		return nil, ErrInvalidEntry
	}
	result := append([]RosterMember(nil), members...)
	slices.SortFunc(result, func(left, right RosterMember) int {
		return strings.Compare(left.UserID, right.UserID)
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

func projectManagedAttempt(
	attempt ManagedEntryAttempt,
	aggregateVersion int64,
	waitlistPosition uint16,
	purpose contract4competios.ProjectionPurpose,
) contract4competios.EntryProjection {
	projection := contract4competios.EntryProjection{
		EntryID:          contract4competios.EntryID(attempt.EntryID),
		AggregateVersion: opaqueAggregateVersion(aggregateVersion),
		ContentRevision:  opaqueContentRevision(aggregateVersion),
		State:            managedEntryStateToContract(attempt.State),
		Participant: contract4competios.EntryParticipantProjection{
			ParticipantID: contract4competios.ParticipantID(attempt.ParticipantID),
			Kind:          participantKindToContract(attempt.Kind),
		},
		WaitlistPosition: waitlistPosition,
		History: make(
			[]contract4competios.EntryTransitionAuditProjection,
			len(attempt.History),
		),
	}
	if attempt.InvitationCommandID != "" {
		projection.InvitationID = managedInvitationID(attempt)
	}
	for index, transition := range attempt.History {
		projection.History[index] =
			contract4competios.EntryTransitionAuditProjection{
				CommandID: contract4competios.CommandID(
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
	if purpose == contract4competios.ProjectionPurposeOrganiser {
		projection.InvitationID = ""
		projection.History = nil
	}
	return projection
}

func managedAvailableActions(
	attempt ManagedEntryAttempt,
	purpose contract4competios.ProjectionPurpose,
) []string {
	switch purpose {
	case contract4competios.ProjectionPurposeParticipant:
		switch attempt.State {
		case ManagedEntryStateInvited:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case contract4competios.ProjectionPurposeTeamManager:
		switch attempt.State {
		case ManagedEntryStateAwaitingTeamAcceptance:
			return []string{managedActionAcceptEntry, entryActionWithdraw}
		case ManagedEntryStateAwaitingOrganiserApproval,
			ManagedEntryStateEnrolled,
			ManagedEntryStateWaitlisted:
			return []string{entryActionWithdraw}
		}
	case contract4competios.ProjectionPurposeOrganiser:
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
) contract4competios.InvitationID {
	sum := sha256.Sum256([]byte(
		"competios:managed-invitation:v1\x00" +
			attempt.InvitationCommandID + "\x00" +
			string(attempt.EntryID) + "\x00" +
			string(attempt.ParticipantID),
	))
	return contract4competios.InvitationID(
		"mi_" + hex.EncodeToString(sum[:]),
	)
}

func managedAttemptNeedsOrganiserAttention(attempt ManagedEntryAttempt) bool {
	return len(managedAvailableActions(
		attempt,
		contract4competios.ProjectionPurposeOrganiser,
	)) > 0
}

func managedEntryStateToContract(
	state ManagedEntryState,
) contract4competios.EntryState {
	switch state {
	case ManagedEntryStateInvited:
		return contract4competios.EntryInvited
	case ManagedEntryStateAwaitingTeamAcceptance:
		return contract4competios.EntryAwaitingTeamAcceptance
	case ManagedEntryStateAwaitingOrganiserApproval:
		return contract4competios.EntryAwaitingOrganiserApproval
	case ManagedEntryStateEnrolled:
		return contract4competios.EntryEnrolled
	case ManagedEntryStateWaitlisted:
		return contract4competios.EntryWaitlisted
	case ManagedEntryStateRejected:
		return contract4competios.EntryRejected
	case ManagedEntryStateWithdrawn:
		return contract4competios.EntryWithdrawn
	default:
		return ""
	}
}

// reservedAuthority is the answer of any enrolment authority to a reservation.
type reservedAuthority struct {
	userID      string
	role        string
	evidenceID  string
	scopeID     string
	reservation EnrollmentAuthorityReservation
	acceptedAt  time.Time
	roster      []RosterMember
}

func reservedTeamAuthority(identity TeamEnrollmentIdentity, reservation EnrollmentAuthorityReservation) reservedAuthority {
	return reservedAuthority{
		userID:      identity.UserID,
		role:        identity.Role,
		evidenceID:  identity.EvidenceID,
		scopeID:     string(identity.TeamSpaceID),
		reservation: reservation,
	}
}

// authorise reserves the authority that an action needs and records it in the
// command.
func (s *ManagedEnrollmentApplicationService) authorise(
	ctx context.Context,
	base contract4competios.EntryCommandBase,
	competition *Competition,
	command *managedEntryCommand,
	action string,
) error {
	request := EnrollmentAuthorityReservationRequest{
		CommandID:     command.CommandID,
		CompetitionID: CompetitionID(base.CompetitionID),
		EntryID:       EntryID(base.EntryID),
	}
	decision, scopeID := managedAuthorityDecisionAndScope(action, command.Kind, command.ParticipantID, competition.OwnerSpaceID)
	var reserved reservedAuthority
	var err error
	if decision == EnrollmentAuthorityTeamAcceptance {
		reserved, err = s.reserveTeamAcceptance(ctx, base.Caller, SpaceID(scopeID), rosterMemberIDs(command.SelectedMembers), request)
	} else {
		reserved, err = reserveAuthority(base.Caller, request, decision, scopeID, func() (reservedAuthority, error) {
			switch decision {
			case EnrollmentAuthorityIndividualSelf:
				reserved, err := s.individualAuthority.ReserveIndividualEnrollmentIdentity(ctx, base.Caller, request)
				return reservedAuthority{
					userID:      reserved.UserID,
					role:        "self",
					evidenceID:  reserved.EvidenceID,
					scopeID:     reserved.UserID,
					reservation: reserved.Reservation,
				}, err
			case EnrollmentAuthorityOrganiser:
				reserved, err := s.organiserAuthority.ReserveCompetitionOrganiser(ctx, base.Caller, competition.OwnerSpaceID, request)
				return reservedAuthority{
					userID:      reserved.UserID,
					role:        reserved.Role,
					evidenceID:  reserved.EvidenceID,
					scopeID:     string(reserved.SpaceID),
					reservation: reserved.Reservation,
				}, err
			case EnrollmentAuthorityTeamProposal:
				reserved, err := s.teamAuthority.ReserveTeamEntryProposal(ctx, base.Caller, SpaceID(scopeID), request)
				return reservedTeamAuthority(reserved.TeamEnrollmentIdentity, reserved.Reservation), err
			default:
				reserved, err := s.teamAuthority.ReserveTeamEntryManager(ctx, base.Caller, SpaceID(scopeID), request)
				return reservedTeamAuthority(reserved.TeamEnrollmentIdentity, reserved.Reservation), err
			}
		})
	}
	if err != nil {
		return err
	}
	command.ActorUserID = reserved.userID
	command.ActorRole = reserved.role
	command.AuthorityEvidenceID = reserved.evidenceID
	command.AuthorityReservation = &reserved.reservation
	command.AcceptedAt = reserved.acceptedAt
	command.AcceptedRoster = reserved.roster
	return nil
}

// reserveAuthority admits only a reservation that answers exactly this request.
// Every refusal looks the same to the caller.
func reserveAuthority(
	caller contract4competios.CallerContext,
	request EnrollmentAuthorityReservationRequest,
	decision EnrollmentAuthorityDecision,
	scopeID string,
	reserve func() (reservedAuthority, error),
) (reservedAuthority, error) {
	if scopeID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return reservedAuthority{}, contract4competios.ErrNotFound
	}
	reserved, err := reserve()
	if err != nil ||
		strings.TrimSpace(reserved.userID) == "" ||
		strings.TrimSpace(reserved.role) == "" ||
		strings.TrimSpace(reserved.evidenceID) == "" ||
		reserved.scopeID != scopeID ||
		!validReservedAuthorityIdentity(
			reserved.reservation,
			request,
			reserved.userID,
			reserved.role,
			reserved.evidenceID,
			decision,
			scopeID,
		) {
		return reservedAuthority{}, contract4competios.ErrNotFound
	}
	reserved.reservation = canonicalAuthorityReservation(reserved.reservation)
	return reserved, nil
}

func (s *ManagedEnrollmentApplicationService) reserveTeamAcceptance(
	ctx context.Context,
	caller contract4competios.CallerContext,
	teamSpaceID SpaceID,
	selectedMemberIDs []string,
	request EnrollmentAuthorityReservationRequest,
) (reservedAuthority, error) {
	reserved, err := reserveAuthority(caller, request, EnrollmentAuthorityTeamAcceptance, string(teamSpaceID), func() (reservedAuthority, error) {
		acceptance, err := s.teamAuthority.ReserveTeamEntryAcceptance(ctx, caller, teamSpaceID, selectedMemberIDs, request)
		reserved := reservedTeamAuthority(acceptance.TeamEnrollmentIdentity, acceptance.Reservation)
		reserved.acceptedAt = acceptance.AcceptedAt.UTC()
		reserved.roster = acceptance.Roster
		return reserved, err
	})
	if err != nil || reserved.acceptedAt.IsZero() || len(reserved.roster) > maxManagedSelectedMembers {
		return reservedAuthority{}, contract4competios.ErrNotFound
	}
	if reserved.roster, err = canonicalRosterMembers(reserved.roster); err != nil {
		return reservedAuthority{}, contract4competios.ErrInvalidTransition
	}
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
	caller contract4competios.CallerContext,
	competition *Competition,
) (CompetitionOrganiserIdentity, error) {
	if competition == nil || !validAuthenticatedEnrollmentCaller(caller) {
		return CompetitionOrganiserIdentity{}, contract4competios.ErrNotFound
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
		return CompetitionOrganiserIdentity{}, contract4competios.ErrNotFound
	}
	return identity, nil
}

func (s *ManagedEnrollmentApplicationService) resolveTeamManager(
	ctx context.Context,
	caller contract4competios.CallerContext,
	teamSpaceID SpaceID,
) (TeamEnrollmentIdentity, error) {
	if teamSpaceID == "" || !validAuthenticatedEnrollmentCaller(caller) {
		return TeamEnrollmentIdentity{}, contract4competios.ErrNotFound
	}
	identity, err := s.teamAuthority.ResolveTeamEntryManager(
		ctx,
		caller,
		teamSpaceID,
	)
	if err != nil || !validTeamEnrollmentIdentity(identity, teamSpaceID) {
		return TeamEnrollmentIdentity{}, contract4competios.ErrNotFound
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
	caller contract4competios.CallerContext,
) bool {
	return caller.Principal.Kind == contract4competios.PrincipalAuthenticated &&
		caller.Principal.ActorID != "" &&
		caller.Principal.Provisional == nil
}

func (s *ManagedEnrollmentApplicationService) now() time.Time {
	return s.clock().UTC()
}
