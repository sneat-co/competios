package matchups

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

type managedOrganiserAuthorityStub struct {
	identity CompetitionOrganiserIdentity
	err      error
}

func (s managedOrganiserAuthorityStub) ResolveCompetitionOrganiser(
	context.Context,
	matchupscontract.CallerContext,
	SpaceID,
) (CompetitionOrganiserIdentity, error) {
	return s.identity, s.err
}

type managedTeamAuthorityStub struct {
	proposal   TeamEnrollmentIdentity
	acceptance TeamEntryAcceptance
	manager    TeamEnrollmentIdentity
	err        error
}

func (s managedTeamAuthorityStub) ResolveTeamEntryProposal(
	context.Context,
	matchupscontract.CallerContext,
	SpaceID,
) (TeamEnrollmentIdentity, error) {
	return s.proposal, s.err
}

func (s managedTeamAuthorityStub) ResolveTeamEntryAcceptance(
	context.Context,
	matchupscontract.CallerContext,
	SpaceID,
	[]string,
) (TeamEntryAcceptance, error) {
	return s.acceptance, s.err
}

func (s managedTeamAuthorityStub) ResolveTeamEntryManager(
	context.Context,
	matchupscontract.CallerContext,
	SpaceID,
) (TeamEnrollmentIdentity, error) {
	return s.manager, s.err
}

func TestManagedEnrollmentApplicationRequiresEveryAuthorityPort(t *testing.T) {
	repository := &entryApplicationRepositoryStub{}
	individual := entryApplicationAuthorityStub{}
	organiser := managedOrganiserAuthorityStub{}
	team := managedTeamAuthorityStub{}
	tests := []struct {
		name       string
		repository Repository
		individual IndividualEnrollmentAuthority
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
	caller := matchupscontract.CallerContext{
		Principal: matchupscontract.NewAuthenticatedPrincipal("actor"),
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
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("mismatched organiser error = %v", err)
	}
	if _, err := service.resolveTeamAcceptance(
		ctx,
		caller,
		"team-space",
		nil,
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("zero-time team acceptance error = %v", err)
	}
	if _, err := service.resolveTeamManager(
		ctx,
		caller,
		"team-space",
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("manager without evidence error = %v", err)
	}
}

func TestManagedEnrollmentAuthorityRejectsNonAuthenticatedCallers(t *testing.T) {
	service := &ManagedEnrollmentApplicationService{
		organiserAuthority: managedOrganiserAuthorityStub{},
		teamAuthority:      managedTeamAuthorityStub{},
	}
	competition := &Competition{OwnerSpaceID: "owner-space"}
	for _, caller := range []matchupscontract.CallerContext{
		{Principal: matchupscontract.NewAnonymousPrincipal()},
		{Principal: matchupscontract.NewProvisionalTelegramPrincipal(
			"bot",
			"user-ref",
		)},
	} {
		if _, err := service.resolveOrganiser(
			context.Background(),
			caller,
			competition,
		); !errors.Is(err, matchupscontract.ErrNotFound) {
			t.Errorf("organiser for %q error = %v", caller.Principal.Kind, err)
		}
	}
}

func TestManagedParticipantReferenceCanonicalisesSelectedMembers(t *testing.T) {
	participantID, kind, selected, err := managedParticipantReference(
		matchupscontract.ParticipantReference{
			Kind:        matchupscontract.ParticipantTeam,
			TeamSpaceID: "team-space",
			SelectedMemberIDs: []matchupscontract.UserID{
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
	for _, participant := range []matchupscontract.ParticipantReference{
		{
			Kind:              matchupscontract.ParticipantIndividual,
			UserID:            "user",
			SelectedMemberIDs: []matchupscontract.UserID{"user"},
		},
		{
			Kind:              matchupscontract.ParticipantTeam,
			TeamSpaceID:       "team",
			SelectedMemberIDs: []matchupscontract.UserID{"member", "member"},
		},
	} {
		if _, _, _, err := managedParticipantReference(
			participant,
		); !errors.Is(err, matchupscontract.ErrInvalidTransition) {
			t.Errorf("invalid participant %+v error = %v", participant, err)
		}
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
		matchupscontract.ProjectionPurposeParticipant,
	)
	if participant.InvitationID != "invite" ||
		participant.State != matchupscontract.EntryInvited ||
		len(participant.AvailableActions) != 2 ||
		participant.AvailableActions[0] != managedActionAcceptEntry ||
		len(participant.History) != 1 {
		t.Fatalf("participant projection = %+v", participant)
	}
	organiser := projectManagedAttempt(
		attempt,
		2,
		0,
		matchupscontract.ProjectionPurposeOrganiser,
	)
	if len(organiser.AvailableActions) != 1 ||
		organiser.AvailableActions[0] != managedActionRevokeInvitation {
		t.Fatalf("organiser projection = %+v", organiser)
	}
	attempt.Origin = ManagedEntryOriginRequest
	attempt.InvitationCommandID = ""
	attempt.State = ManagedEntryStateAwaitingOrganiserApproval
	attempt.History[0].ToState = ManagedEntryStateAwaitingOrganiserApproval
	organiser = projectManagedAttempt(
		attempt,
		3,
		0,
		matchupscontract.ProjectionPurposeOrganiser,
	)
	if len(organiser.AvailableActions) != 2 ||
		organiser.AvailableActions[0] != managedActionApproveEntry ||
		organiser.AvailableActions[1] != managedActionRejectEntry {
		t.Fatalf("approval projection = %+v", organiser)
	}
}
