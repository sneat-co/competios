package matchups_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

type managedOrganiserAuthority struct {
	mu           sync.Mutex
	identity     matchups.CompetitionOrganiserIdentity
	calls        int
	reserveCalls int
	reserveErr   error
	inMutation   func() bool
	insideCalls  int
}

func (a *managedOrganiserAuthority) ResolveCompetitionOrganiser(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.CompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.calls++
	return a.identity, nil
}

func (a *managedOrganiserAuthority) ReserveCompetitionOrganiser(
	_ context.Context,
	_ matchupscontract.CallerContext,
	spaceID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedCompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.reserveCalls++
	if a.reserveErr != nil {
		return matchups.ReservedCompetitionOrganiserIdentity{}, a.reserveErr
	}
	return matchups.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: a.identity,
		Reservation: managedExternalReservation(
			request,
			a.identity.UserID,
			a.identity.Role,
			a.identity.EvidenceID,
			matchups.EnrollmentAuthorityOrganiser,
			string(spaceID),
		),
	}, nil
}

func (a *managedOrganiserAuthority) recordInsideMutation() {
	if a.inMutation != nil && a.inMutation() {
		a.insideCalls++
	}
}

type managedTeamAuthority struct {
	mu                     sync.Mutex
	proposal               matchups.TeamEnrollmentIdentity
	acceptance             matchups.TeamEntryAcceptance
	manager                matchups.TeamEnrollmentIdentity
	proposalCalls          int
	acceptanceCalls        int
	managerCalls           int
	proposalReserveCalls   int
	acceptanceReserveCalls int
	managerReserveCalls    int
	proposalReserveErr     error
	acceptanceErr          error
	managerReserveErr      error
	inMutation             func() bool
	insideCalls            int
}

func (a *managedTeamAuthority) ResolveTeamEntryProposal(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.proposalCalls++
	return a.proposal, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryProposal(
	_ context.Context,
	_ matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.proposalReserveCalls++
	if a.proposalReserveErr != nil {
		return matchups.ReservedTeamEnrollmentIdentity{}, a.proposalReserveErr
	}
	return matchups.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: a.proposal,
		Reservation: managedExternalReservation(
			request,
			a.proposal.UserID,
			a.proposal.Role,
			a.proposal.EvidenceID,
			matchups.EnrollmentAuthorityTeamProposal,
			string(teamID),
		),
	}, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryAcceptance(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
	_ []string,
) (matchups.TeamEntryAcceptance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.acceptanceCalls++
	if a.acceptanceErr != nil {
		return matchups.TeamEntryAcceptance{}, a.acceptanceErr
	}
	return a.acceptance, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryAcceptance(
	_ context.Context,
	_ matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	_ []string,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEntryAcceptance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.acceptanceReserveCalls++
	if a.acceptanceErr != nil {
		return matchups.ReservedTeamEntryAcceptance{}, a.acceptanceErr
	}
	return matchups.ReservedTeamEntryAcceptance{
		TeamEntryAcceptance: a.acceptance,
		Reservation: managedExternalReservation(
			request,
			a.acceptance.UserID,
			a.acceptance.Role,
			a.acceptance.EvidenceID,
			matchups.EnrollmentAuthorityTeamAcceptance,
			string(teamID),
		),
	}, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryManager(
	_ context.Context,
	_ matchupscontract.CallerContext,
	_ matchups.SpaceID,
) (matchups.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.managerCalls++
	return a.manager, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryManager(
	_ context.Context,
	_ matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.managerReserveCalls++
	if a.managerReserveErr != nil {
		return matchups.ReservedTeamEnrollmentIdentity{},
			a.managerReserveErr
	}
	return matchups.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: a.manager,
		Reservation: managedExternalReservation(
			request,
			a.manager.UserID,
			a.manager.Role,
			a.manager.EvidenceID,
			matchups.EnrollmentAuthorityTeamManager,
			string(teamID),
		),
	}, nil
}

func (a *managedTeamAuthority) recordInsideMutation() {
	if a.inMutation != nil && a.inMutation() {
		a.insideCalls++
	}
}

func managedExternalReservation(
	request matchups.EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision matchups.EnrollmentAuthorityDecision,
	scopeID string,
) matchups.EnrollmentAuthorityReservation {
	reservedAt := time.Date(2026, 7, 30, 9, 0, 0, 0, time.UTC)
	return matchups.EnrollmentAuthorityReservation{
		ProviderID:    "external-test-authority",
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

type retryingUpdateRepository struct {
	*updateCountingRepository
	stateMu        sync.Mutex
	inside         bool
	callbackCalls  int
	beforeCallback func()
}

func (r *retryingUpdateRepository) Update(
	ctx context.Context,
	competitionID matchups.CompetitionID,
	update func(*matchups.Competition) error,
) (*matchups.Competition, error) {
	current, err := r.Get(ctx, competitionID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	var trial matchups.Competition
	if err := json.Unmarshal(raw, &trial); err != nil {
		return nil, err
	}
	r.stateMu.Lock()
	beforeCallback := r.beforeCallback
	r.beforeCallback = nil
	r.stateMu.Unlock()
	if beforeCallback != nil {
		beforeCallback()
	}
	if err := r.invoke(update, &trial); err != nil {
		return nil, err
	}
	return r.updateCountingRepository.Update(
		ctx,
		competitionID,
		func(competition *matchups.Competition) error {
			return r.invoke(update, competition)
		},
	)
}

func (r *retryingUpdateRepository) invoke(
	update func(*matchups.Competition) error,
	competition *matchups.Competition,
) error {
	r.stateMu.Lock()
	r.inside = true
	r.callbackCalls++
	r.stateMu.Unlock()
	defer func() {
		r.stateMu.Lock()
		r.inside = false
		r.stateMu.Unlock()
	}()
	return update(competition)
}

func (r *retryingUpdateRepository) inMutation() bool {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	return r.inside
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
	now := time.Date(2026, 7, 30, 9, 2, 0, 0, time.UTC)
	service, err := matchups.NewManagedEnrollmentApplicationService(
		repository,
		individual,
		organiser,
		team,
		func() time.Time {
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
				9,
				2,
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
	tracking := &retryingUpdateRepository{
		updateCountingRepository: &updateCountingRepository{
			Repository: repository,
		},
	}
	organiser.inMutation = tracking.inMutation
	team.inMutation = tracking.inMutation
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

	accept := matchupscontract.AcceptEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       requested.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "accept-team-entry",
				ExpectedAggregateVersion: requested.Entry.AggregateVersion,
			},
		},
	}
	accepted, err := service.AcceptEntry(ctx, accept)
	if err != nil ||
		accepted.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval ||
		len(accepted.Entry.AvailableActions) != 1 ||
		accepted.Entry.AvailableActions[0] != "withdraw-entry" {
		t.Fatalf("accepted Team entry = %#v, %v", accepted, err)
	}
	team.mu.Lock()
	team.acceptanceErr = errors.New("acceptance authority revoked")
	team.mu.Unlock()
	if _, err := service.AcceptEntry(
		ctx,
		accept,
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("accept replay after acceptance-authority loss = %v", err)
	}
	team.mu.Lock()
	team.acceptanceErr = nil
	team.mu.Unlock()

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
	if err != nil || approved.Entry.State != matchupscontract.EntryEnrolled ||
		approved.Entry.InvitationID != "" ||
		len(approved.Entry.History) != 0 {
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
	if err != nil {
		t.Fatal(err)
	}
	attempts := managedExternalAttempts(t, stored)
	if stored.Validate() != nil ||
		len(stored.Entries) != 1 ||
		len(stored.Entries[0].Roster) != 2 ||
		stored.Entries[0].Roster[0].UserID != "member-a" ||
		stored.Entries[0].Roster[1].UserID != "member-b" ||
		stored.Entries[0].Acceptance.EvidenceID != "team-evidence" ||
		len(attempts) != 1 ||
		attempts[0].History[2].AuthorityEvidenceID !=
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
	tracking.stateMu.Lock()
	callbackCalls := tracking.callbackCalls
	tracking.stateMu.Unlock()
	organiser.mu.Lock()
	organiserInsideCalls := organiser.insideCalls
	organiser.mu.Unlock()
	team.mu.Lock()
	teamInsideCalls := team.insideCalls
	team.mu.Unlock()
	if callbackCalls != 8 ||
		organiserInsideCalls != 0 ||
		teamInsideCalls != 0 {
		t.Fatalf(
			"retried callbacks/inside authority calls = %d/%d/%d, want 8/0/0",
			callbackCalls,
			organiserInsideCalls,
			teamInsideCalls,
		)
	}
}

func TestManagedEnrollmentReservesAuthorityBeforeRepositoryMutation(t *testing.T) {
	t.Run("Team proposal", func(t *testing.T) {
		repository, competition := newManagedCompetition(
			t,
			matchups.ParticipantKindTeam,
			matchups.VisibilityPublic,
			matchups.EnrollmentPolicyOpen,
		)
		individual, organiser, team := managedAuthorities()
		team.proposalReserveErr = errors.New("revoked")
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
		if getErr != nil {
			t.Fatal(getErr)
		}
		attempts := managedExternalAttempts(t, stored)
		if stored.Version != 1 || len(attempts) != 0 {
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
		organiser.reserveErr = errors.New("revoked")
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
		if getErr != nil {
			t.Fatal(getErr)
		}
		attempts := managedExternalAttempts(t, stored)
		if stored.Version != 1 || len(attempts) != 0 {
			t.Fatalf("revoked invitation mutated competition = %#v, %v", stored, getErr)
		}
	})
}

func TestManagedMutationsAuthorizeBeforeConflictOrExistenceDisclosure(
	t *testing.T,
) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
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
				EntryID:       "protected-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "invite-protected-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:              matchupscontract.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []matchupscontract.UserID{"member-a"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	initialOrganiserReserveCalls := organiser.reserveCalls
	organiser.reserveErr = errors.New("organiser authority revoked")
	for name, entryID := range map[string]matchupscontract.EntryID{
		"existing command conflict": "protected-entry",
		"missing entry":             "missing-entry",
	} {
		t.Run("organiser "+name, func(t *testing.T) {
			_, rejectErr := service.RejectEntry(
				ctx,
				matchupscontract.RejectEntryCommand{
					EntryCommandBase: matchupscontract.EntryCommandBase{
						Caller:        managedCaller("outsider"),
						CompetitionID: competitionID,
						EntryID:       entryID,
						Metadata: matchupscontract.CommandMetadata{
							CommandID: "invite-protected-entry",
							ExpectedAggregateVersion: invited.Entry.
								AggregateVersion,
						},
					},
				},
			)
			if !errors.Is(rejectErr, matchupscontract.ErrNotFound) {
				t.Fatalf(
					"unauthorised organiser result = %v, want not found",
					rejectErr,
				)
			}
		})
	}
	if organiser.reserveCalls != initialOrganiserReserveCalls+2 {
		t.Fatalf(
			"organiser reservation calls = %d, want %d",
			organiser.reserveCalls,
			initialOrganiserReserveCalls+2,
		)
	}

	team.acceptanceErr = errors.New("acceptance authority revoked")
	_, err = service.AcceptEntry(
		ctx,
		matchupscontract.AcceptEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("outsider"),
				CompetitionID: competitionID,
				EntryID:       "protected-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "invite-protected-entry",
					ExpectedAggregateVersion: invited.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if !errors.Is(err, matchupscontract.ErrNotFound) ||
		team.acceptanceReserveCalls != 1 {
		t.Fatalf(
			"unauthorised acceptance = %v, reservation calls %d",
			err,
			team.acceptanceReserveCalls,
		)
	}

	team.managerReserveErr = errors.New("manager authority revoked")
	_, err = service.WithdrawEntry(
		ctx,
		matchupscontract.WithdrawEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("outsider"),
				CompetitionID: competitionID,
				EntryID:       "protected-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "invite-protected-entry",
					ExpectedAggregateVersion: invited.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if !errors.Is(err, matchupscontract.ErrNotFound) ||
		team.managerReserveCalls != 1 {
		t.Fatalf(
			"unauthorised withdrawal = %v, reservation calls %d",
			err,
			team.managerReserveCalls,
		)
	}
}

func TestManagedRequestAuthorizesBeforeCompetitionFitDisclosure(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	request := func(commandID string) error {
		_, err := service.RequestEntry(
			context.Background(),
			matchupscontract.RequestEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller: managedCaller("outsider"),
					CompetitionID: matchupscontract.CompetitionID(
						competition.ID,
					),
					EntryID: "oversized-entry-" + matchupscontract.EntryID(commandID),
					Metadata: matchupscontract.CommandMetadata{
						CommandID:                matchupscontract.CommandID(commandID),
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: matchupscontract.ParticipantReference{
					Kind:        matchupscontract.ParticipantTeam,
					TeamSpaceID: "team-space",
					SelectedMemberIDs: []matchupscontract.UserID{
						"member-1",
						"member-2",
						"member-3",
						"member-4",
					},
				},
			},
		)
		return err
	}

	team.proposalReserveErr = errors.New("team proposal authority revoked")
	if err := request("unauthorised-oversized-request"); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("unauthorised oversized request = %v, want not found", err)
	}
	if team.proposalReserveCalls != 1 {
		t.Fatalf(
			"team proposal reservation calls = %d, want 1",
			team.proposalReserveCalls,
		)
	}

	team.proposalReserveErr = nil
	if err := request("authorised-oversized-request"); !errors.Is(err, matchupscontract.ErrInvalidTransition) {
		t.Fatalf(
			"authorised oversized request = %v, want invalid transition",
			err,
		)
	}
	if team.proposalReserveCalls != 2 {
		t.Fatalf(
			"team proposal reservation calls = %d, want 2",
			team.proposalReserveCalls,
		)
	}
}

func TestManagedInviteAuthorizesBeforeCompetitionFitDisclosure(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityUnlisted,
		matchups.EnrollmentPolicyInviteOnly,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	invite := func(
		commandID string,
		competitionID matchupscontract.CompetitionID,
		participant matchupscontract.ParticipantReference,
	) error {
		_, err := service.InviteEntry(
			ctx,
			matchupscontract.InviteEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("outsider"),
					CompetitionID: competitionID,
					EntryID: matchupscontract.EntryID(
						"entry-" + commandID,
					),
					Metadata: matchupscontract.CommandMetadata{
						CommandID: matchupscontract.CommandID(
							commandID,
						),
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: participant,
			},
		)
		return err
	}

	organiser.reserveErr = errors.New("organiser authority revoked")
	incompatible := []matchupscontract.ParticipantReference{
		{
			Kind:   matchupscontract.ParticipantIndividual,
			UserID: "individual-player",
		},
		{
			Kind:        matchupscontract.ParticipantTeam,
			TeamSpaceID: "oversized-team",
			SelectedMemberIDs: []matchupscontract.UserID{
				"member-1",
				"member-2",
				"member-3",
				"member-4",
			},
		},
	}
	for index, participant := range incompatible {
		err := invite(
			fmt.Sprintf("unauthorised-fit-%d", index),
			matchupscontract.CompetitionID(competition.ID),
			participant,
		)
		if !errors.Is(err, matchupscontract.ErrNotFound) {
			t.Fatalf(
				"unauthorised incompatible invite %d = %v, want not found",
				index,
				err,
			)
		}
	}
	if organiser.reserveCalls != len(incompatible) {
		t.Fatalf(
			"organiser reservation calls = %d, want %d",
			organiser.reserveCalls,
			len(incompatible),
		)
	}
	if err := invite(
		"missing-competition",
		"missing-competition",
		incompatible[0],
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("missing competition invite = %v, want not found", err)
	}
	if organiser.reserveCalls != len(incompatible) {
		t.Fatal("missing competition unexpectedly reached organiser authority")
	}

	organiser.reserveErr = nil
	if err := invite(
		"authorised-wrong-kind",
		matchupscontract.CompetitionID(competition.ID),
		incompatible[0],
	); !errors.Is(err, matchupscontract.ErrInvalidTransition) {
		t.Fatalf(
			"authorised incompatible invite = %v, want invalid transition",
			err,
		)
	}
}

func TestManagedAuthorityReservationBindsProviderRevisionAcrossTransactionRetry(
	t *testing.T,
) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	tracking := &retryingUpdateRepository{
		updateCountingRepository: &updateCountingRepository{
			Repository: repository,
		},
	}
	tracking.beforeCallback = func() {
		team.mu.Lock()
		defer team.mu.Unlock()
		team.proposal.Role = "former-delegate"
		team.proposal.EvidenceID = "revoked-after-reservation"
		team.proposalReserveErr = errors.New("revoked")
	}
	team.inMutation = tracking.inMutation
	service := newManagedApplication(
		t,
		tracking,
		individual,
		organiser,
		team,
	)
	outcome, err := service.RequestEntry(
		context.Background(),
		matchupscontract.RequestEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller: managedCaller("team-delegate"),
				CompetitionID: matchupscontract.CompetitionID(
					competition.ID,
				),
				EntryID: "team-entry",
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
	if err != nil ||
		outcome.Entry.State !=
			matchupscontract.EntryAwaitingTeamAcceptance {
		t.Fatalf("reserved proposal = %#v, %v", outcome, err)
	}
	stored, err := repository.Get(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempts := managedExternalAttempts(t, stored)
	if len(attempts) != 1 {
		t.Fatalf("stored reserved proposal = %#v, %v", stored, err)
	}
	transition := attempts[0].History[0]
	if transition.ActorRole != "delegate" ||
		transition.AuthorityEvidenceID != "proposal-evidence" ||
		transition.AuthorityReservation == nil ||
		transition.AuthorityReservation.Revision != "revision-1" ||
		transition.AuthorityReservation.EvidenceID !=
			"proposal-evidence" {
		t.Fatalf("persisted reservation = %#v", transition)
	}
	team.mu.Lock()
	reserveCalls := team.proposalReserveCalls
	insideCalls := team.insideCalls
	team.mu.Unlock()
	tracking.stateMu.Lock()
	callbackCalls := tracking.callbackCalls
	tracking.stateMu.Unlock()
	if reserveCalls != 1 || callbackCalls != 2 || insideCalls != 0 {
		t.Fatalf(
			"reservation/retry/inside calls = %d/%d/%d, want 1/2/0",
			reserveCalls,
			callbackCalls,
			insideCalls,
		)
	}
}

func TestManagedAuthorityReservationExpiryDuringTransactionRetryFailsClosed(
	t *testing.T,
) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	tracking := &retryingUpdateRepository{
		updateCountingRepository: &updateCountingRepository{
			Repository: repository,
		},
	}
	times := []time.Time{
		time.Date(2026, 7, 30, 9, 2, 0, 0, time.UTC),
		time.Date(2026, 7, 30, 9, 4, 0, 0, time.UTC),
		time.Date(2026, 7, 30, 9, 6, 0, 0, time.UTC),
	}
	clockIndex := 0
	service, err := matchups.NewManagedEnrollmentApplicationService(
		tracking,
		individual,
		organiser,
		team,
		func() time.Time {
			now := times[clockIndex]
			clockIndex++
			return now
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.RequestEntry(
		context.Background(),
		matchupscontract.RequestEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller: managedCaller("team-delegate"),
				CompetitionID: matchupscontract.CompetitionID(
					competition.ID,
				),
				EntryID: "team-entry",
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
	if !errors.Is(err, matchupscontract.ErrInvalidTransition) {
		t.Fatalf("expired retry error = %v, want invalid transition", err)
	}
	stored, getErr := repository.Get(
		context.Background(),
		competition.ID,
	)
	if getErr != nil {
		t.Fatal(getErr)
	}
	attempts := managedExternalAttempts(t, stored)
	if stored.Version != competition.Version ||
		len(attempts) != 0 {
		t.Fatalf("expired retry mutated competition = %#v, %v", stored, getErr)
	}
	tracking.stateMu.Lock()
	callbackCalls := tracking.callbackCalls
	tracking.stateMu.Unlock()
	if callbackCalls != 2 || clockIndex != len(times) {
		t.Fatalf(
			"expired callback/clock calls = %d/%d, want 2/%d",
			callbackCalls,
			clockIndex,
			len(times),
		)
	}
}

func TestManagedOrganiserRetryReportsStaleBeforeReservationExpiry(
	t *testing.T,
) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindIndividual,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	ctx := context.Background()
	competitionID := matchupscontract.CompetitionID(competition.ID)
	requestService := newManagedApplication(
		t,
		repository,
		individual,
		organiser,
		team,
	)
	requested, err := requestService.RequestEntry(
		ctx,
		matchupscontract.RequestEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       "individual-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "request-individual-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:   matchupscontract.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil ||
		requested.Entry.State !=
			matchupscontract.EntryAwaitingOrganiserApproval {
		t.Fatalf("approval request = %#v, %v", requested, err)
	}

	competingService := newManagedApplication(
		t,
		repository,
		individual,
		organiser,
		team,
	)
	tracking := &retryingUpdateRepository{
		updateCountingRepository: &updateCountingRepository{
			Repository: repository,
		},
	}
	var competingErr error
	tracking.beforeCallback = func() {
		_, competingErr = competingService.ApproveEntry(
			ctx,
			matchupscontract.ApproveEntryCommand{
				EntryCommandBase: matchupscontract.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: competitionID,
					EntryID:       requested.Entry.EntryID,
					Metadata: matchupscontract.CommandMetadata{
						CommandID: "approve-individual-entry",
						ExpectedAggregateVersion: requested.Entry.
							AggregateVersion,
					},
				},
			},
		)
	}
	times := []time.Time{
		time.Date(2026, 7, 30, 9, 2, 0, 0, time.UTC),
		time.Date(2026, 7, 30, 9, 4, 0, 0, time.UTC),
		time.Date(2026, 7, 30, 9, 6, 0, 0, time.UTC),
	}
	clockIndex := 0
	retryingService, err := matchups.NewManagedEnrollmentApplicationService(
		tracking,
		individual,
		organiser,
		team,
		func() time.Time {
			now := times[clockIndex]
			clockIndex++
			return now
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = retryingService.RejectEntry(
		ctx,
		matchupscontract.RejectEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       requested.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "reject-individual-entry",
					ExpectedAggregateVersion: requested.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if competingErr != nil {
		t.Fatalf("competing approval = %v", competingErr)
	}
	if !errors.Is(err, matchupscontract.ErrStaleVersion) {
		t.Fatalf("retried rejection = %v, want stale version", err)
	}
	stored, getErr := repository.Get(ctx, competition.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	attempts := managedExternalAttempts(t, stored)
	if len(attempts) != 1 ||
		attempts[0].State != matchups.ManagedEntryStateEnrolled {
		t.Fatalf("stored competing approval = %#v", stored)
	}
	tracking.stateMu.Lock()
	callbackCalls := tracking.callbackCalls
	tracking.stateMu.Unlock()
	if callbackCalls != 2 || clockIndex != 2 {
		t.Fatalf(
			"retry callback/clock calls = %d/%d, want 2/2",
			callbackCalls,
			clockIndex,
		)
	}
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
		invited.Entry.InvitationID != "" ||
		len(invited.Entry.History) != 0 {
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
			"revoke-invitation" ||
		organiserView.ApprovalQueue[0].InvitationID != "" ||
		len(organiserView.ApprovalQueue[0].History) != 0 {
		t.Fatalf("unlisted organiser queue = %#v, %v", organiserView, err)
	}
	if _, err := service.GetEntry(
		ctx,
		matchupscontract.GetEntryRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       invited.Entry.EntryID,
			Purpose:       matchupscontract.ProjectionPurposeOrganiser,
		},
	); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("M4b organiser entry detail = %v, want not found", err)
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

func TestOpenIndividualReapplicationStaysOnManagedHistory(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindIndividual,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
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
					CommandID:                "invite-open-individual",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:   matchupscontract.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.AcceptEntry(
		ctx,
		matchupscontract.AcceptEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       invited.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "accept-open-individual",
					ExpectedAggregateVersion: invited.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		matchupscontract.WithdrawEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       accepted.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "withdraw-open-individual",
					ExpectedAggregateVersion: accepted.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reapplied, err := service.RequestEntry(
		ctx,
		matchupscontract.RequestEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       withdrawn.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "reapply-open-individual",
					ExpectedAggregateVersion: withdrawn.Entry.
						AggregateVersion,
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:   matchupscontract.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil || reapplied.Entry.State != matchupscontract.EntryEnrolled ||
		len(reapplied.Entry.History) != 4 {
		t.Fatalf("managed open reapplication = %#v, %v", reapplied, err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Validate() != nil {
		t.Fatalf("stored managed open reapplication = %#v, %v", stored, err)
	}
}

func TestManagedDelayedAcceptanceReplayUsesHistoricalAttempt(t *testing.T) {
	repository, competition := newManagedCompetition(
		t,
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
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
				EntryID:       "team-entry",
				Metadata: matchupscontract.CommandMetadata{
					CommandID:                "invite-team-a",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:              matchupscontract.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []matchupscontract.UserID{"member-a"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	accept := matchupscontract.AcceptEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       invited.Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
				CommandID:                "accept-team-a",
				ExpectedAggregateVersion: invited.Entry.AggregateVersion,
			},
		},
	}
	accepted, err := service.AcceptEntry(ctx, accept)
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		matchupscontract.WithdrawEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("team-captain"),
				CompetitionID: competitionID,
				EntryID:       accepted.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "withdraw-team-a",
					ExpectedAggregateVersion: accepted.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	requested, err := service.RequestEntry(
		ctx,
		matchupscontract.RequestEntryCommand{
			EntryCommandBase: matchupscontract.EntryCommandBase{
				Caller:        managedCaller("team-delegate"),
				CompetitionID: competitionID,
				EntryID:       withdrawn.Entry.EntryID,
				Metadata: matchupscontract.CommandMetadata{
					CommandID: "request-team-b",
					ExpectedAggregateVersion: withdrawn.Entry.
						AggregateVersion,
				},
			},
			Participant: matchupscontract.ParticipantReference{
				Kind:              matchupscontract.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []matchupscontract.UserID{"member-b"},
			},
		},
	)
	if err != nil ||
		requested.Entry.State !=
			matchupscontract.EntryAwaitingTeamAcceptance {
		t.Fatalf("changed Team reapplication = %#v, %v", requested, err)
	}
	replayed, err := service.AcceptEntry(ctx, accept)
	if err != nil || !replayed.Replayed ||
		replayed.Entry.State != accepted.Entry.State ||
		replayed.Entry.AggregateVersion != accepted.Entry.AggregateVersion {
		t.Fatalf("delayed historical acceptance replay = %#v, %v", replayed, err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Validate() != nil || stored.Version != int64(5) {
		t.Fatalf("historical replay mutated current attempt = %#v, %v", stored, err)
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
	if err != nil || rejected.Entry.State != matchupscontract.EntryRejected ||
		rejected.Entry.InvitationID != "" ||
		len(rejected.Entry.History) != 0 {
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
	reappliedAfterWithdrawal, err := request(
		"reapply-after-withdrawal",
		withdrawn.Entry.AggregateVersion,
	)
	if err != nil ||
		reappliedAfterWithdrawal.Entry.State !=
			matchupscontract.EntryAwaitingOrganiserApproval ||
		len(reappliedAfterWithdrawal.Entry.History) != 5 {
		t.Fatalf(
			"reapplication after pending withdrawal = %#v, %v",
			reappliedAfterWithdrawal,
			err,
		)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempts := managedExternalAttempts(t, stored)
	if stored.Validate() != nil ||
		len(attempts) != 1 ||
		attempts[0].State !=
			matchups.ManagedEntryStateAwaitingOrganiserApproval {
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
	if err != nil || revoked.Entry.State != matchupscontract.EntryRejected ||
		revoked.Entry.InvitationID != "" ||
		len(revoked.Entry.History) != 0 {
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
		reissued.Entry.InvitationID != "" ||
		len(reissued.Entry.History) != 0 {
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

func managedExternalAttempts(
	t *testing.T,
	competition *matchups.Competition,
) []matchups.ManagedEntryAttempt {
	t.Helper()
	if competition == nil {
		t.Fatal("managed attempts: nil competition")
	}
	attempts, err := competition.ManagedEntryAttemptsSnapshot()
	if err != nil {
		t.Fatalf("managed attempts: %v", err)
	}
	return attempts
}
