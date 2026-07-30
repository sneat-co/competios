package matchups_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

type managedOrganiserAuthority struct {
	mu       sync.Mutex
	identity matchups.CompetitionOrganiserIdentity
	calls    int
	denyAt   int
}

func (a *managedOrganiserAuthority) ResolveCompetitionOrganiser(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.CompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.denyAt > 0 && a.calls >= a.denyAt {
		return matchups.CompetitionOrganiserIdentity{}, errors.New("revoked")
	}
	return a.identity, nil
}

type managedTeamAuthority struct {
	mu              sync.Mutex
	proposal        matchups.TeamEnrollmentIdentity
	acceptance      matchups.TeamEntryAcceptance
	manager         matchups.TeamEnrollmentIdentity
	proposalCalls   int
	acceptanceCalls int
	managerCalls    int
	denyProposalAt  int
}

func (a *managedTeamAuthority) ResolveTeamEntryProposal(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.proposalCalls++
	if a.denyProposalAt > 0 && a.proposalCalls >= a.denyProposalAt {
		return matchups.TeamEnrollmentIdentity{}, errors.New("revoked")
	}
	return a.proposal, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryAcceptance(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
	_ []string,
) (matchups.TeamEntryAcceptance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.acceptanceCalls++
	return a.acceptance, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryManager(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.managerCalls++
	return a.manager, nil
}

func managedCaller(actorID string) matchupscontract.CallerContext {
	return matchupscontract.CallerContext{
		Principal: matchupscontract.NewAuthenticatedPrincipal(
			matchupscontract.ActorID(actorID),
		),
	}
}

func newManagedCompetition(
	t *testing.T,
	kind matchups.ParticipantKind,
	visibility matchups.Visibility,
	policy matchups.EnrollmentPolicy,
) (*memoryrepo.Repository, *matchups.Competition) {
	t.Helper()
	competition, err := matchups.NewCompetitionFromDraftSubmission(
		matchups.NewCompetitionInput{
			ID:               "managed-application-cup",
			Name:             "Managed application cup",
			OwnerSpaceID:     "organiser-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  kind,
			Visibility:       visibility,
			EnrollmentPolicy: policy,
			Format: matchups.Format{
				Kind:           matchups.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			RosterPolicy: matchups.RosterPolicy{
				MinTeamMembers: 1,
				MaxTeamMembers: 3,
			},
			CreatedAt: time.Date(2026, 7, 30, 8, 0, 0, 0, time.UTC),
		},
		"submit-managed-application-cup",
	)
	if err != nil {
		t.Fatal(err)
	}
	repository := memoryrepo.New()
	if err := repository.Create(context.Background(), competition); err != nil {
		t.Fatal(err)
	}
	return repository, competition
}

func newManagedApplication(
	t *testing.T,
	repository matchups.Repository,
	individual *individualAuthority,
	organiser *managedOrganiserAuthority,
	team *managedTeamAuthority,
) *matchups.ManagedEnrollmentApplicationService {
	t.Helper()
	now := time.Date(2026, 7, 30, 9, 0, 0, 0, time.UTC)
	service, err := matchups.NewManagedEnrollmentApplicationService(
		repository,
		individual,
		organiser,
		team,
		func() time.Time {
			now = now.Add(time.Minute)
			return now
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func managedAuthorities() (
	*individualAuthority,
	*managedOrganiserAuthority,
	*managedTeamAuthority,
) {
	individual := &individualAuthority{
		identities: map[matchupscontract.ActorID]matchups.IndividualEnrollmentIdentity{
			"individual": {
				UserID:     "individual-user",
				EvidenceID: "individual-evidence",
			},
		},
	}
	organiser := &managedOrganiserAuthority{
		identity: matchups.CompetitionOrganiserIdentity{
			UserID:     "organiser-user",
			SpaceID:    "organiser-space",
			Role:       "admin",
			EvidenceID: "organiser-evidence",
		},
	}
	teamIdentity := matchups.TeamEnrollmentIdentity{
		UserID:      "captain-user",
		TeamSpaceID: "team-space",
		Role:        "captain",
		EvidenceID:  "team-evidence",
	}
	team := &managedTeamAuthority{
		proposal: matchups.TeamEnrollmentIdentity{
			UserID:      "delegate-user",
			TeamSpaceID: "team-space",
			Role:        "delegate",
			EvidenceID:  "proposal-evidence",
		},
		acceptance: matchups.TeamEntryAcceptance{
			TeamEnrollmentIdentity: teamIdentity,
			AcceptedAt: time.Date(
				2026,
				7,
				30,
				8,
				30,
				0,
				0,
				time.UTC,
			),
			Roster: []matchups.RosterMember{
				{UserID: "member-b"},
				{UserID: "member-a"},
			},
		},
		manager: teamIdentity,
	}
	return individual, organiser, team
}

func TestManagedTeamEnrollmentSeparatesProposalAcceptanceAndApproval(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	tracking := &updateCountingRepository{Repository: repository}
	service := newManagedApplication(t, tracking, individual, organiser, team)
	ctx := context.Background()
	competitionID := matchupscontract.CompetitionID(competition.ID)

	request := matchupscontract.RequestEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("team-delegate"),
			CompetitionID: competitionID,
			EntryID:       "team-entry",
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "request-team-entry",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: matchupscontract.ParticipantReference{
			Kind:        matchupscontract.ParticipantTeam,
			TeamSpaceID: "team-space",
			SelectedMemberIDs: []matchupscontract.UserID{
				"member-b",
				"member-a",
			},
		},
	}
	requested, err := service.RequestEntry(ctx, request)
	if err != nil ||
		requested.Entry.State != matchupscontract.EntryAwaitingTeamAcceptance ||
		len(requested.Entry.AvailableActions) != 0 {
		t.Fatalf("requested Team entry = %#v, %v", requested, err)
	}

	managerView, err := service.GetEntry(ctx, matchupscontract.GetEntryRequest{
		Caller:        managedCaller("team-captain"),
		CompetitionID: competitionID,
		EntryID:       requested.Entry.EntryID,
		Purpose:       matchupscontract.ProjectionPurposeTeamManager,
	})
	if err != nil ||
		len(managerView.AvailableActions) != 2 ||
		managerView.AvailableActions[0] != "accept-entry" {
		t.Fatalf("Team manager projection = %#v, %v", managerView, err)
	}

	team.mu.Lock()
	originalManager := team.manager
	team.manager.TeamSpaceID = "other-team"
	team.mu.Unlock()
	if _, err := service.GetEntry(ctx, matchupscontract.GetEntryRequest{
		Caller:        managedCaller("other-team-manager"),
		CompetitionID: competitionID,
		EntryID:       requested.Entry.EntryID,
		Purpose:       matchupscontract.ProjectionPurposeTeamManager,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("other Team manager read = %v, want not found", err)
	}
	team.mu.Lock()
	team.manager = originalManager
	team.mu.Unlock()

	accepted, err := service.AcceptEntry(ctx, matchupscontract.AcceptEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       requested.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "accept-team-entry",
				ExpectedAggregateVersion: requested.Entry.AggregateVersion,
			},
		},
	})
	if err != nil ||
		accepted.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval ||
		len(accepted.Entry.AvailableActions) != 1 ||
		accepted.Entry.AvailableActions[0] != "withdraw-entry" {
		t.Fatalf("accepted Team entry = %#v, %v", accepted, err)
	}

	public, err := service.GetCompetition(ctx, matchupscontract.GetCompetitionRequest{
		Caller: matchupscontract.CallerContext{
			Principal: matchupscontract.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       matchupscontract.ProjectionPurposePublic,
	})
	if err != nil || len(public.ApprovalQueue) != 0 ||
		len(public.Entries) != 0 || public.EnrolledCount != 0 {
		t.Fatalf("public projection = %#v, %v", public, err)
	}
	organiserView, err := service.GetCompetition(
		ctx,
		matchupscontract.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			Purpose:       matchupscontract.ProjectionPurposeOrganiser,
		},
	)
	if err != nil || len(organiserView.ApprovalQueue) != 1 ||
		len(organiserView.ApprovalQueue[0].AvailableActions) != 2 {
		t.Fatalf("organiser queue = %#v, %v", organiserView, err)
	}

	approve := matchupscontract.ApproveEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       accepted.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "approve-team-entry",
				ExpectedAggregateVersion: accepted.Entry.AggregateVersion,
			},
		},
	}
	approved, err := service.ApproveEntry(ctx, approve)
	if err != nil || approved.Entry.State != matchupscontract.EntryEnrolled {
		t.Fatalf("approved Team entry = %#v, %v", approved, err)
	}

	organiser.mu.Lock()
	organiser.identity.Role = "owner"
	organiser.identity.EvidenceID = "rotated-organiser-evidence"
	organiser.mu.Unlock()
	replayed, err := service.ApproveEntry(ctx, approve)
	if err != nil || !replayed.Replayed ||
		replayed.Entry.AggregateVersion != approved.Entry.AggregateVersion {
		t.Fatalf("approval replay after evidence rotation = %#v, %v", replayed, err)
	}
	tracking.mu.Lock()
	updates := tracking.updates
	tracking.mu.Unlock()
	if updates != 3 {
		t.Fatalf("repository updates = %d, want request, accept and approve only", updates)
	}

	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Validate() != nil ||
		len(stored.Entries) != 1 ||
		len(stored.Entries[0].Roster) != 2 ||
		stored.Entries[0].Roster[0].UserID != "member-a" ||
		stored.Entries[0].Roster[1].UserID != "member-b" ||
		stored.Entries[0].Acceptance.EvidenceID != "team-evidence" ||
		len(stored.ManagedEntryAttempts) != 1 ||
		stored.ManagedEntryAttempts[0].History[2].AuthorityEvidenceID !=
			"organiser-evidence" {
		t.Fatalf("stored Team acceptance = %#v, %v", stored, err)
	}

	withdraw := matchupscontract.WithdrawEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       approved.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "withdraw-team-entry",
				ExpectedAggregateVersion: approved.Entry.AggregateVersion,
			},
		},
	}
	withdrawn, err := service.WithdrawEntry(ctx, withdraw)
	if err != nil || withdrawn.Entry.State != matchupscontract.EntryWithdrawn {
		t.Fatalf("withdrawn Team entry = %#v, %v", withdrawn, err)
	}
	team.mu.Lock()
	team.manager.Role = "manager"
	team.manager.EvidenceID = "rotated-team-evidence"
	team.mu.Unlock()
	replayedWithdraw, err := service.WithdrawEntry(ctx, withdraw)
	if err != nil || !replayedWithdraw.Replayed ||
		replayedWithdraw.Entry.AggregateVersion !=
			withdrawn.Entry.AggregateVersion {
		t.Fatalf(
			"Team withdrawal replay after evidence rotation = %#v, %v",
			replayedWithdraw,
			err,
		)
	}
	tracking.mu.Lock()
	updates = tracking.updates
	tracking.mu.Unlock()
	if updates != 4 {
		t.Fatalf("repository updates after withdrawal = %d, want four", updates)
	}
}

func TestManagedEnrollmentRechecksAuthorityInsideRepositoryMutation(t *testing.T) {
	t.Run("Team proposal", func(t *testing.T) {
		repository, competition := newManagedCompetition(
			t,
			matchups.ParticipantKindTeam,
			matchups.VisibilityPublic,
			matchups.EnrollmentPolicyOpen,
		)
		individual, organiser, team := managedAuthorities()
		team.denyProposalAt = 2
		service := newManagedApplication(t, repository, individual, organiser, team)
		_, err := service.RequestEntry(
			context.Background(),
			matchupscontract.RequestEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("team-delegate"),
					CompetitionID: matchupscontract.CompetitionID(competition.ID),
					EntryID:       "team-entry",
					Metadata: matchupscontract.CommandMetadata{
						CommandID:                "request-team-entry",
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: matchupscontract.ParticipantReference{
					Kind:        matchupscontract.ParticipantTeam,
					TeamSpaceID: "team-space",
				},
			},
		)
		if !errors.Is(err, matchupscontract.ErrNotFound) {
			t.Fatalf("revoked Team proposal = %v, want not found", err)
		}
		stored, getErr := repository.Get(context.Background(), competition.ID)
		if getErr != nil || stored.Version != 1 ||
			len(stored.ManagedEntryAttempts) != 0 {
			t.Fatalf("revoked proposal mutated competition = %#v, %v", stored, getErr)
		}
	})

	t.Run("organiser invitation", func(t *testing.T) {
		repository, competition := newManagedCompetition(
			t,
			matchups.ParticipantKindIndividual,
			matchups.VisibilityUnlisted,
			matchups.EnrollmentPolicyInviteOnly,
		)
		individual, organiser, team := managedAuthorities()
		organiser.denyAt = 2
		service := newManagedApplication(t, repository, individual, organiser, team)
		_, err := service.InviteEntry(
			context.Background(),
			matchupscontract.InviteEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: matchupscontract.CompetitionID(competition.ID),
					EntryID:       "individual-entry",
					Metadata: matchupscontract.CommandMetadata{
						CommandID:                "invite-individual",
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: matchupscontract.ParticipantReference{
					Kind:   matchupscontract.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
		if !errors.Is(err, matchupscontract.ErrNotFound) {
			t.Fatalf("revoked organiser invitation = %v, want not found", err)
		}
		stored, getErr := repository.Get(context.Background(), competition.ID)
		if getErr != nil || stored.Version != 1 ||
			len(stored.ManagedEntryAttempts) != 0 {
			t.Fatalf("revoked invitation mutated competition = %#v, %v", stored, getErr)
		}
	})
}

func TestManagedIndividualInvitationBypassesRequestApprovalAfterAcceptance(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindIndividual,
		matchups.VisibilityUnlisted,
		matchups.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := matchupscontract.CompetitionID(competition.ID)
	invited, err := service.InviteEntry(
		ctx,
		matchupscontract.InviteEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       "individual-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "invite-individual",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:   matchupscontract.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil || invited.Entry.State != matchupscontract.EntryInvited ||
		invited.Entry.InvitationID != "invite-individual" {
		t.Fatalf("individual invitation = %#v, %v", invited, err)
	}
	if _, err := service.GetCompetition(ctx, matchupscontract.GetCompetitionRequest{
		Caller: matchupscontract.CallerContext{
			Principal: matchupscontract.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       matchupscontract.ProjectionPurposePublic,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("unlisted public read = %v, want not found", err)
	}
	organiserView, err := service.GetCompetition(
		ctx,
		matchupscontract.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			Purpose:       matchupscontract.ProjectionPurposeOrganiser,
		},
	)
	if err != nil || len(organiserView.ApprovalQueue) != 1 ||
		organiserView.ApprovalQueue[0].AvailableActions[0] !=
			"revoke-invitation" {
		t.Fatalf("unlisted organiser queue = %#v, %v", organiserView, err)
	}
	accepted, err := service.AcceptEntry(
		ctx,
		matchupscontract.AcceptEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       invited.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "accept-individual",
					ExpectedAggregateVersion: invited.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil || accepted.Entry.State != matchupscontract.EntryEnrolled ||
		len(accepted.Entry.History) != 2 {
		t.Fatalf("accepted invited individual = %#v, %v", accepted, err)
	}
}

func TestManagedIndividualRequestsCanBeRejectedReappliedAndWithdrawn(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindIndividual,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := matchupscontract.CompetitionID(competition.ID)

	request := func(
		commandID string,
		version matchupscontract.AggregateVersion,
	) (matchupscontract.EntryOutcome, error) {
		return service.RequestEntry(
			ctx,
			matchupscontract.RequestEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("individual"),
					CompetitionID: competitionID,
					EntryID:       "individual-entry",
					Metadata: matchupscontract.CommandMetadata{
						CommandID:                matchupscontract.CommandID(commandID),
						ExpectedAggregateVersion: version,
					},
				},
				Participant: matchupscontract.ParticipantReference{
					Kind:   matchupscontract.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
	}
	first, err := request("request-individual", "v1")
	if err != nil ||
		first.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval {
		t.Fatalf("approval request = %#v, %v", first, err)
	}
	if _, err := service.GetEntry(ctx, matchupscontract.GetEntryRequest{
		Caller:        managedCaller("individual"),
		CompetitionID: competitionID,
		EntryID:       first.Entry.EntryID,
		Purpose:       matchupscontract.ProjectionPurposePublic,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("unsupported entry purpose = %v, want not found", err)
	}

	reject := matchupscontract.RejectEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "reject-individual",
				ExpectedAggregateVersion: first.Entry.AggregateVersion,
			},
		},
	}
	rejected, err := service.RejectEntry(ctx, reject)
	if err != nil || rejected.Entry.State != matchupscontract.EntryRejected {
		t.Fatalf("rejected request = %#v, %v", rejected, err)
	}
	replayedReject, err := service.RejectEntry(ctx, reject)
	if err != nil || !replayedReject.Replayed {
		t.Fatalf("rejected request replay = %#v, %v", replayedReject, err)
	}

	reapplied, err := request(
		"reapply-individual",
		rejected.Entry.AggregateVersion,
	)
	if err != nil ||
		reapplied.Entry.State !=
			matchupscontract.EntryAwaitingOrganiserApproval ||
		len(reapplied.Entry.History) != 3 {
		t.Fatalf("reapplied request = %#v, %v", reapplied, err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		matchupscontract.WithdrawEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       reapplied.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "withdraw-pending-individual",
					ExpectedAggregateVersion: reapplied.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil ||
		withdrawn.Entry.State != matchupscontract.EntryWithdrawn ||
		len(withdrawn.Entry.AvailableActions) != 0 {
		t.Fatalf("withdrawn pending request = %#v, %v", withdrawn, err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Validate() != nil ||
		len(stored.ManagedEntryAttempts) != 1 ||
		stored.ManagedEntryAttempts[0].State !=
			matchups.ManagedEntryStateWithdrawn {
		t.Fatalf("stored rejected/reapplied lifecycle = %#v, %v", stored, err)
	}
}

func TestManagedInvitationCanBeRevokedReissuedAndWithdrawn(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindIndividual,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyInviteOnly,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := matchupscontract.CompetitionID(competition.ID)
	invite := func(
		commandID string,
		version matchupscontract.AggregateVersion,
	) (matchupscontract.EntryOutcome, error) {
		return service.InviteEntry(
			ctx,
			matchupscontract.InviteEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: competitionID,
					EntryID:       "individual-entry",
					Metadata: matchupscontract.CommandMetadata{
						CommandID:                matchupscontract.CommandID(commandID),
						ExpectedAggregateVersion: version,
					},
				},
				Participant: matchupscontract.ParticipantReference{
					Kind:   matchupscontract.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
	}
	first, err := invite("invite-individual", "v1")
	if err != nil {
		t.Fatal(err)
	}
	revoke := matchupscontract.RevokeInvitationCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "revoke-individual",
				ExpectedAggregateVersion: first.Entry.AggregateVersion,
			},
		},
	}
	revoked, err := service.RevokeInvitation(ctx, revoke)
	if err != nil || revoked.Entry.State != matchupscontract.EntryRejected {
		t.Fatalf("revoked invitation = %#v, %v", revoked, err)
	}
	replayed, err := service.RevokeInvitation(ctx, revoke)
	if err != nil || !replayed.Replayed {
		t.Fatalf("revoked invitation replay = %#v, %v", replayed, err)
	}
	reissued, err := invite(
		"reissue-individual",
		revoked.Entry.AggregateVersion,
	)
	if err != nil || reissued.Entry.State != matchupscontract.EntryInvited ||
		len(reissued.Entry.History) != 3 {
		t.Fatalf("reissued invitation = %#v, %v", reissued, err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		matchupscontract.WithdrawEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       reissued.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "withdraw-invitation",
					ExpectedAggregateVersion: reissued.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil || withdrawn.Entry.State != matchupscontract.EntryWithdrawn {
		t.Fatalf("withdrawn invitation = %#v, %v", withdrawn, err)
	}
}
