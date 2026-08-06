package competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
)

type managedOrganiserAuthorityStub struct {
	identity CompetitionOrganiserIdentity
	err      error
}

func (s managedOrganiserAuthorityStub) ResolveCompetitionOrganiser(
	context.Context,
	competioscontract.CallerContext,
	SpaceID,
) (CompetitionOrganiserIdentity, error) {
	return s.identity, s.err
}

func (s managedOrganiserAuthorityStub) ReserveCompetitionOrganiser(
	_ context.Context,
	_ competioscontract.CallerContext,
	spaceID SpaceID,
	request EnrollmentAuthorityReservationRequest,
) (ReservedCompetitionOrganiserIdentity, error) {
	return ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: s.identity,
		Reservation: managedApplicationTestReservation(
			request,
			s.identity.UserID,
			s.identity.Role,
			s.identity.EvidenceID,
			EnrollmentAuthorityOrganiser,
			string(spaceID),
		),
	}, s.err
}

type managedTeamAuthorityStub struct {
	proposal   TeamEnrollmentIdentity
	acceptance TeamEntryAcceptance
	manager    TeamEnrollmentIdentity
	err        error
}

func (s managedTeamAuthorityStub) ResolveTeamEntryProposal(
	context.Context,
	competioscontract.CallerContext,
	SpaceID,
) (TeamEnrollmentIdentity, error) {
	return s.proposal, s.err
}

func (s managedTeamAuthorityStub) ReserveTeamEntryProposal(
	_ context.Context,
	_ competioscontract.CallerContext,
	teamID SpaceID,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEnrollmentIdentity, error) {
	return ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: s.proposal,
		Reservation: managedApplicationTestReservation(
			request,
			s.proposal.UserID,
			s.proposal.Role,
			s.proposal.EvidenceID,
			EnrollmentAuthorityTeamProposal,
			string(teamID),
		),
	}, s.err
}

func (s managedTeamAuthorityStub) ResolveTeamEntryAcceptance(
	context.Context,
	competioscontract.CallerContext,
	SpaceID,
	[]string,
) (TeamEntryAcceptance, error) {
	return s.acceptance, s.err
}

func (s managedTeamAuthorityStub) ReserveTeamEntryAcceptance(
	_ context.Context,
	_ competioscontract.CallerContext,
	teamID SpaceID,
	_ []string,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEntryAcceptance, error) {
	return ReservedTeamEntryAcceptance{
		TeamEntryAcceptance: s.acceptance,
		Reservation: managedApplicationTestReservation(
			request,
			s.acceptance.UserID,
			s.acceptance.Role,
			s.acceptance.EvidenceID,
			EnrollmentAuthorityTeamAcceptance,
			string(teamID),
		),
	}, s.err
}

func (s managedTeamAuthorityStub) ResolveTeamEntryManager(
	context.Context,
	competioscontract.CallerContext,
	SpaceID,
) (TeamEnrollmentIdentity, error) {
	return s.manager, s.err
}

func (s managedTeamAuthorityStub) ReserveTeamEntryManager(
	_ context.Context,
	_ competioscontract.CallerContext,
	teamID SpaceID,
	request EnrollmentAuthorityReservationRequest,
) (ReservedTeamEnrollmentIdentity, error) {
	return ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: s.manager,
		Reservation: managedApplicationTestReservation(
			request,
			s.manager.UserID,
			s.manager.Role,
			s.manager.EvidenceID,
			EnrollmentAuthorityTeamManager,
			string(teamID),
		),
	}, s.err
}

func managedApplicationTestReservation(
	request EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision EnrollmentAuthorityDecision,
	scopeID string,
) EnrollmentAuthorityReservation {
	reservedAt := time.Date(2026, 7, 30, 8, 30, 0, 0, time.UTC)
	return EnrollmentAuthorityReservation{
		ProviderID:    "test-authority",
		ReservationID: "reservation-" + request.CommandID,
		CommandID:     request.CommandID,
		SubjectUserID: userID,
		ActorRole:     role,
		ScopeID:       scopeID,
		Decision:      decision,
		Revision:      "revision-1",
		EvidenceID:    evidenceID,
		ReservedAt:    reservedAt,
		ExpiresAt:     reservedAt.Add(5 * time.Minute),
	}
}

func TestManagedEnrollmentApplicationRequiresEveryAuthorityPort(t *testing.T) {
	repository := &entryApplicationRepositoryStub{}
	individual := entryApplicationAuthorityStub{}
	organiser := managedOrganiserAuthorityStub{}
	team := managedTeamAuthorityStub{}
	tests := []struct {
		name       string
		repository Repository
		individual ManagedIndividualEnrollmentAuthority
		organiser  CompetitionOrganiserAuthority
		team       TeamEnrollmentAuthority
	}{
		{"repository", nil, individual, organiser, team},
		{"individual", repository, nil, organiser, team},
		{"organiser", repository, individual, nil, team},
		{"team", repository, individual, organiser, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if service, err := NewManagedEnrollmentApplicationService(
				test.repository,
				test.individual,
				test.organiser,
				test.team,
				nil,
			); !errors.Is(err, ErrPortNotConfigured) || service != nil {
				t.Fatalf("constructor = %#v, %v", service, err)
			}
		})
	}
}

func TestManagedEnrollmentAuthoritySnapshotsFailClosed(t *testing.T) {
	caller := competioscontract.CallerContext{
		Principal: competioscontract.NewAuthenticatedPrincipal("actor"),
	}
	competition := &Competition{OwnerSpaceID: "owner-space"}
	validTeam := TeamEnrollmentIdentity{
		UserID:      "manager",
		TeamSpaceID: "team-space",
		Role:        "captain",
		EvidenceID:  "team-evidence",
	}
	service := &ManagedEnrollmentApplicationService{
		organiserAuthority: managedOrganiserAuthorityStub{
			identity: CompetitionOrganiserIdentity{
				UserID:     "organiser",
				SpaceID:    "other-space",
				Role:       "admin",
				EvidenceID: "organiser-evidence",
			},
		},
		teamAuthority: managedTeamAuthorityStub{
			proposal: validTeam,
			acceptance: TeamEntryAcceptance{
				TeamEnrollmentIdentity: validTeam,
				AcceptedAt:             time.Time{},
			},
			manager: TeamEnrollmentIdentity{
				UserID:      validTeam.UserID,
				TeamSpaceID: validTeam.TeamSpaceID,
				Role:        validTeam.Role,
			},
		},
	}
	ctx := context.Background()
	if _, err := service.resolveOrganiser(
		ctx,
		caller,
		competition,
	); !errors.Is(err, competioscontract.ErrNotFound) {
		t.Fatalf("mismatched organiser error = %v", err)
	}
	if _, err := service.reserveTeamAcceptance(
		ctx,
		caller,
		"team-space",
		nil,
		EnrollmentAuthorityReservationRequest{
			CommandID:     "accept-entry",
			CompetitionID: "competition",
			EntryID:       "entry",
		},
	); !errors.Is(err, competioscontract.ErrNotFound) {
		t.Fatalf("zero-time team acceptance error = %v", err)
	}
	if _, err := service.resolveTeamManager(
		ctx,
		caller,
		"team-space",
	); !errors.Is(err, competioscontract.ErrNotFound) {
		t.Fatalf("manager without evidence error = %v", err)
	}
}

func TestManagedEnrollmentAuthorityRejectsNonAuthenticatedCallers(t *testing.T) {
	service := &ManagedEnrollmentApplicationService{
		organiserAuthority: managedOrganiserAuthorityStub{},
		teamAuthority:      managedTeamAuthorityStub{},
	}
	competition := &Competition{OwnerSpaceID: "owner-space"}
	for _, caller := range []competioscontract.CallerContext{
		{Principal: competioscontract.NewAnonymousPrincipal()},
		{Principal: competioscontract.NewProvisionalTelegramPrincipal(
			"bot",
			"user-ref",
		)},
	} {
		if _, err := service.resolveOrganiser(
			context.Background(),
			caller,
			competition,
		); !errors.Is(err, competioscontract.ErrNotFound) {
			t.Errorf("organiser for %q error = %v", caller.Principal.Kind, err)
		}
	}
}

func TestManagedParticipantReferenceCanonicalisesSelectedMembers(t *testing.T) {
	participantID, kind, selected, err := managedParticipantReference(
		competioscontract.ParticipantReference{
			Kind:        competioscontract.ParticipantTeam,
			TeamSpaceID: "team-space",
			SelectedMemberIDs: []competioscontract.UserID{
				"member-b",
				"member-a",
			},
		},
	)
	if err != nil ||
		participantID != "team-space" ||
		kind != ParticipantKindTeam ||
		len(selected) != 2 ||
		selected[0].UserID != "member-a" ||
		selected[1].UserID != "member-b" {
		t.Fatalf(
			"managed participant = %q, %q, %+v, %v",
			participantID,
			kind,
			selected,
			err,
		)
	}
	for _, participant := range []competioscontract.ParticipantReference{
		{
			Kind:              competioscontract.ParticipantIndividual,
			UserID:            "user",
			SelectedMemberIDs: []competioscontract.UserID{"user"},
		},
		{
			Kind:              competioscontract.ParticipantTeam,
			TeamSpaceID:       "team",
			SelectedMemberIDs: []competioscontract.UserID{"member", "member"},
		},
		{
			Kind:        competioscontract.ParticipantTeam,
			TeamSpaceID: "team",
			SelectedMemberIDs: make(
				[]competioscontract.UserID,
				maxManagedSelectedMembers+1,
			),
		},
	} {
		if _, _, _, err := managedParticipantReference(
			participant,
		); !errors.Is(err, competioscontract.ErrInvalidTransition) {
			t.Errorf("invalid participant %+v error = %v", participant, err)
		}
	}
	if _, err := canonicalRosterMembers(
		make([]RosterMember, maxManagedSelectedMembers+1),
	); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("oversized trusted roster error = %v", err)
	}
}

func TestManagedProjectionExposesOnlyPurposeActions(t *testing.T) {
	now := time.Date(2026, 7, 30, 1, 0, 0, 0, time.UTC)
	attempt := ManagedEntryAttempt{
		EntryID:             "entry",
		ParticipantID:       "user",
		Kind:                ParticipantKindIndividual,
		Origin:              ManagedEntryOriginInvitation,
		InvitationCommandID: "invite",
		State:               ManagedEntryStateInvited,
		History: []ManagedEntryTransition{{
			CommandID:           "invite",
			ActorUserID:         "organiser",
			ActorRole:           "admin",
			AuthorityEvidenceID: "private-evidence",
			ToState:             ManagedEntryStateInvited,
			OccurredAt:          now,
		}},
	}
	participant := projectManagedAttempt(
		attempt,
		2,
		0,
		competioscontract.ProjectionPurposeParticipant,
	)
	if participant.InvitationID == "" ||
		participant.InvitationID == "invite" ||
		participant.State != competioscontract.EntryInvited ||
		len(participant.AvailableActions) != 2 ||
		participant.AvailableActions[0] != managedActionAcceptEntry ||
		len(participant.History) != 1 {
		t.Fatalf("participant projection = %+v", participant)
	}
	organiser := projectManagedAttempt(
		attempt,
		2,
		0,
		competioscontract.ProjectionPurposeOrganiser,
	)
	if len(organiser.AvailableActions) != 1 ||
		organiser.AvailableActions[0] != managedActionRevokeInvitation {
		t.Fatalf("organiser projection = %+v", organiser)
	}
	boundID := managedInvitationID(attempt)
	if participant.InvitationID != boundID {
		t.Fatalf(
			"invitation ID = %q, want bound ID %q",
			participant.InvitationID,
			boundID,
		)
	}
	attempt.Origin = ManagedEntryOriginRequest
	attempt.InvitationCommandID = ""
	attempt.State = ManagedEntryStateAwaitingOrganiserApproval
	attempt.History[0].ToState = ManagedEntryStateAwaitingOrganiserApproval
	organiser = projectManagedAttempt(
		attempt,
		3,
		0,
		competioscontract.ProjectionPurposeOrganiser,
	)
	if len(organiser.AvailableActions) != 2 ||
		organiser.AvailableActions[0] != managedActionApproveEntry ||
		organiser.AvailableActions[1] != managedActionRejectEntry {
		t.Fatalf("approval projection = %+v", organiser)
	}

	attempt.Origin = ManagedEntryOriginInvitation
	attempt.InvitationCommandID = "invite"
	organiser = projectManagedAttempt(
		attempt,
		3,
		0,
		competioscontract.ProjectionPurposeOrganiser,
	)
	if len(organiser.AvailableActions) != 1 ||
		organiser.AvailableActions[0] != managedActionApproveEntry ||
		!managedAttemptNeedsOrganiserAttention(attempt) {
		t.Fatalf("accepted Team invitation projection = %+v", organiser)
	}
	competition := &Competition{
		Version: 3,
	}
	queue := projectManagedOrganiserQueueEntry(attempt, competition)
	if len(queue.History) != 0 || queue.InvitationID != "" ||
		len(queue.AvailableActions) != 1 {
		t.Fatalf("minimal organiser queue projection = %+v", queue)
	}
}

func TestManagedInvitationIDBindsCommandEntryAndParticipant(t *testing.T) {
	base := ManagedEntryAttempt{
		InvitationCommandID: "invite",
		EntryID:             "entry",
		ParticipantID:       "participant",
	}
	first := managedInvitationID(base)
	if first == "" || first == "invite" ||
		first != managedInvitationID(base) {
		t.Fatalf("stable invitation ID = %q", first)
	}
	base.EntryID = "other-entry"
	if managedInvitationID(base) == first {
		t.Fatal("invitation ID did not bind entry ID")
	}
}
