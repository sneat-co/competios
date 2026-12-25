package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type managedOrganiserAuthority struct {
	mu           sync.Mutex
	identity     competios.CompetitionOrganiserIdentity
	calls        int
	reserveCalls int
	reserveErr   error
	inMutation   func() bool
	insideCalls  int
}

func (a *managedOrganiserAuthority) ResolveCompetitionOrganiser(
	_ context.Context,
	_ contract4competios.CallerContext,
	_ competios.SpaceID,
) (competios.CompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.calls++
	return a.identity, nil
}

func (a *managedOrganiserAuthority) ReserveCompetitionOrganiser(
	_ context.Context,
	_ contract4competios.CallerContext,
	spaceID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.reserveCalls++
	if a.reserveErr != nil {
		return competios.ReservedCompetitionOrganiserIdentity{}, a.reserveErr
	}
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: a.identity,
		Reservation: managedExternalReservation(
			request,
			a.identity.UserID,
			a.identity.Role,
			a.identity.EvidenceID,
			competios.EnrollmentAuthorityOrganiser,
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
	proposal               competios.TeamEnrollmentIdentity
	acceptance             competios.TeamEntryAcceptance
	manager                competios.TeamEnrollmentIdentity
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
	_ contract4competios.CallerContext,
	_ competios.SpaceID,
) (competios.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.proposalCalls++
	return a.proposal, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryProposal(
	_ context.Context,
	_ contract4competios.CallerContext,
	teamID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.proposalReserveCalls++
	if a.proposalReserveErr != nil {
		return competios.ReservedTeamEnrollmentIdentity{}, a.proposalReserveErr
	}
	return competios.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: a.proposal,
		Reservation: managedExternalReservation(
			request,
			a.proposal.UserID,
			a.proposal.Role,
			a.proposal.EvidenceID,
			competios.EnrollmentAuthorityTeamProposal,
			string(teamID),
		),
	}, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryAcceptance(
	_ context.Context,
	_ contract4competios.CallerContext,
	_ competios.SpaceID,
	_ []string,
) (competios.TeamEntryAcceptance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.acceptanceCalls++
	if a.acceptanceErr != nil {
		return competios.TeamEntryAcceptance{}, a.acceptanceErr
	}
	return a.acceptance, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryAcceptance(
	_ context.Context,
	_ contract4competios.CallerContext,
	teamID competios.SpaceID,
	_ []string,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEntryAcceptance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.acceptanceReserveCalls++
	if a.acceptanceErr != nil {
		return competios.ReservedTeamEntryAcceptance{}, a.acceptanceErr
	}
	return competios.ReservedTeamEntryAcceptance{
		TeamEntryAcceptance: a.acceptance,
		Reservation: managedExternalReservation(
			request,
			a.acceptance.UserID,
			a.acceptance.Role,
			a.acceptance.EvidenceID,
			competios.EnrollmentAuthorityTeamAcceptance,
			string(teamID),
		),
	}, nil
}

func (a *managedTeamAuthority) ResolveTeamEntryManager(
	_ context.Context,
	_ contract4competios.CallerContext,
	_ competios.SpaceID,
) (competios.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.managerCalls++
	return a.manager, nil
}

func (a *managedTeamAuthority) ReserveTeamEntryManager(
	_ context.Context,
	_ contract4competios.CallerContext,
	teamID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordInsideMutation()
	a.managerReserveCalls++
	if a.managerReserveErr != nil {
		return competios.ReservedTeamEnrollmentIdentity{},
			a.managerReserveErr
	}
	return competios.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: a.manager,
		Reservation: managedExternalReservation(
			request,
			a.manager.UserID,
			a.manager.Role,
			a.manager.EvidenceID,
			competios.EnrollmentAuthorityTeamManager,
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
	request competios.EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision competios.EnrollmentAuthorityDecision,
	scopeID string,
) competios.EnrollmentAuthorityReservation {
	reservedAt := time.Date(2026, 7, 30, 9, 0, 0, 0, time.UTC)
	return competios.EnrollmentAuthorityReservation{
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
	competitionID competios.CompetitionID,
	update func(*competios.Competition) error,
) (*competios.Competition, error) {
	current, err := r.Get(ctx, competitionID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	var trial competios.Competition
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
		func(competition *competios.Competition) error {
			return r.invoke(update, competition)
		},
	)
}

func (r *retryingUpdateRepository) invoke(
	update func(*competios.Competition) error,
	competition *competios.Competition,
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
func managedCaller(actorID string) contract4competios.CallerContext {
	return contract4competios.CallerContext{
		Principal: contract4competios.NewAuthenticatedPrincipal(
			contract4competios.ActorID(actorID),
		),
	}
}

func newManagedCompetition(
	t *testing.T,
	kind competios.ParticipantKind,
	visibility competios.Visibility,
	policy competios.EnrollmentPolicy,
) (*memoryrepo.Repository, *competios.Competition) {
	t.Helper()
	competition, err := competios.NewCompetitionFromDraftSubmission(
		competios.NewCompetitionInput{
			ID:               "managed-application-cup",
			Name:             "Managed application cup",
			OwnerSpaceID:     "organiser-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  kind,
			Visibility:       visibility,
			EnrollmentPolicy: policy,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			RosterPolicy: competios.RosterPolicy{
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
	repository competios.Repository,
	individual *individualAuthority,
	organiser *managedOrganiserAuthority,
	team *managedTeamAuthority,
) *competios.ManagedEnrollmentApplicationService {
	t.Helper()
	now := time.Date(2026, 7, 30, 9, 2, 0, 0, time.UTC)
	service, err := competios.NewManagedEnrollmentApplicationService(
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
		identities: map[contract4competios.ActorID]competios.IndividualEnrollmentIdentity{
			"individual": {
				UserID:     "individual-user",
				EvidenceID: "individual-evidence",
			},
		},
	}
	organiser := &managedOrganiserAuthority{
		identity: competios.CompetitionOrganiserIdentity{
			UserID:     "organiser-user",
			SpaceID:    "organiser-space",
			Role:       "admin",
			EvidenceID: "organiser-evidence",
		},
	}
	teamIdentity := competios.TeamEnrollmentIdentity{
		UserID:      "captain-user",
		TeamSpaceID: "team-space",
		Role:        "captain",
		EvidenceID:  "team-evidence",
	}
	team := &managedTeamAuthority{
		proposal: competios.TeamEnrollmentIdentity{
			UserID:      "delegate-user",
			TeamSpaceID: "team-space",
			Role:        "delegate",
			EvidenceID:  "proposal-evidence",
		},
		acceptance: competios.TeamEntryAcceptance{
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
			Roster: []competios.RosterMember{
				{UserID: "member-b"},
				{UserID: "member-a"},
			},
		},
		manager: teamIdentity,
	}
	return individual, organiser, team
}

func TestManagedTeamEnrollmentSeparatesProposalAcceptanceAndApproval(t *testing.T) {
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyApprovalRequired,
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
	competitionID := contract4competios.CompetitionID(competition.ID)

	request := contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("team-delegate"),
			CompetitionID: competitionID,
			EntryID:       "team-entry",
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "request-team-entry",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:        contract4competios.ParticipantTeam,
			TeamSpaceID: "team-space",
			SelectedMemberIDs: []contract4competios.UserID{
				"member-b",
				"member-a",
			},
		},
	}
	requested, err := service.RequestEntry(ctx, request)
	if err != nil ||
		requested.Entry.State != contract4competios.EntryAwaitingTeamAcceptance ||
		len(requested.Entry.AvailableActions) != 0 {
		t.Fatalf("requested Team entry = %#v, %v", requested, err)
	}

	managerView, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        managedCaller("team-captain"),
		CompetitionID: competitionID,
		EntryID:       requested.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeTeamManager,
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
	if _, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        managedCaller("other-team-manager"),
		CompetitionID: competitionID,
		EntryID:       requested.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeTeamManager,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("other Team manager read = %v, want not found", err)
	}
	team.mu.Lock()
	team.manager = originalManager
	team.mu.Unlock()

	accept := contract4competios.AcceptEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       requested.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "accept-team-entry",
				ExpectedAggregateVersion: requested.Entry.AggregateVersion,
			},
		},
	}
	accepted, err := service.AcceptEntry(ctx, accept)
	if err != nil ||
		accepted.Entry.State != contract4competios.EntryAwaitingOrganiserApproval ||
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
	); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("accept replay after acceptance-authority loss = %v", err)
	}
	team.mu.Lock()
	team.acceptanceErr = nil
	team.mu.Unlock()

	public, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	})
	if err != nil || len(public.ApprovalQueue) != 0 ||
		len(public.Entries) != 0 || public.EnrolledCount != 0 {
		t.Fatalf("public projection = %#v, %v", public, err)
	}
	organiserView, err := service.GetCompetition(
		ctx,
		contract4competios.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			Purpose:       contract4competios.ProjectionPurposeOrganiser,
		},
	)
	if err != nil || len(organiserView.ApprovalQueue) != 1 ||
		len(organiserView.ApprovalQueue[0].AvailableActions) != 2 {
		t.Fatalf("organiser queue = %#v, %v", organiserView, err)
	}

	approve := contract4competios.ApproveEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       accepted.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "approve-team-entry",
				ExpectedAggregateVersion: accepted.Entry.AggregateVersion,
			},
		},
	}
	approved, err := service.ApproveEntry(ctx, approve)
	if err != nil || approved.Entry.State != contract4competios.EntryEnrolled ||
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

	withdraw := contract4competios.WithdrawEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       approved.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "withdraw-team-entry",
				ExpectedAggregateVersion: approved.Entry.AggregateVersion,
			},
		},
	}
	withdrawn, err := service.WithdrawEntry(ctx, withdraw)
	if err != nil || withdrawn.Entry.State != contract4competios.EntryWithdrawn {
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
	t.Parallel()
	t.Run("Team proposal", func(t *testing.T) {
		repository, competition := newManagedCompetition(
			t,
			competios.ParticipantKindTeam,
			competios.VisibilityPublic,
			competios.EnrollmentPolicyOpen,
		)
		individual, organiser, team := managedAuthorities()
		team.proposalReserveErr = errors.New("revoked")
		service := newManagedApplication(t, repository, individual, organiser, team)
		_, err := service.RequestEntry(
			context.Background(),
			contract4competios.RequestEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("team-delegate"),
					CompetitionID: contract4competios.CompetitionID(competition.ID),
					EntryID:       "team-entry",
					Metadata: contract4competios.CommandMetadata{
						CommandID:                "request-team-entry",
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: contract4competios.ParticipantReference{
					Kind:        contract4competios.ParticipantTeam,
					TeamSpaceID: "team-space",
				},
			},
		)
		if !errors.Is(err, contract4competios.ErrNotFound) {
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
			competios.ParticipantKindPerson,
			competios.VisibilityUnlisted,
			competios.EnrollmentPolicyInviteOnly,
		)
		individual, organiser, team := managedAuthorities()
		organiser.reserveErr = errors.New("revoked")
		service := newManagedApplication(t, repository, individual, organiser, team)
		_, err := service.InviteEntry(
			context.Background(),
			contract4competios.InviteEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: contract4competios.CompetitionID(competition.ID),
					EntryID:       "individual-entry",
					Metadata: contract4competios.CommandMetadata{
						CommandID:                "invite-individual",
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: contract4competios.ParticipantReference{
					Kind:   contract4competios.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
		if !errors.Is(err, contract4competios.ErrNotFound) {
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
		competios.ParticipantKindTeam,
		competios.VisibilityUnlisted,
		competios.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	invited, err := service.InviteEntry(
		ctx,
		contract4competios.InviteEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       "protected-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "invite-protected-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:              contract4competios.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []contract4competios.UserID{"member-a"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	initialOrganiserReserveCalls := organiser.reserveCalls
	organiser.reserveErr = errors.New("organiser authority revoked")
	for name, entryID := range map[string]contract4competios.EntryID{
		"existing command conflict": "protected-entry",
		"missing entry":             "missing-entry",
	} {
		t.Run("organiser "+name, func(t *testing.T) {
			_, rejectErr := service.RejectEntry(
				ctx,
				contract4competios.RejectEntryCommand{
					EntryCommandBase: contract4competios.EntryCommandBase{
						Caller:        managedCaller("outsider"),
						CompetitionID: competitionID,
						EntryID:       entryID,
						Metadata: contract4competios.CommandMetadata{
							CommandID: "invite-protected-entry",
							ExpectedAggregateVersion: invited.Entry.
								AggregateVersion,
						},
					},
				},
			)
			if !errors.Is(rejectErr, contract4competios.ErrNotFound) {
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
		contract4competios.AcceptEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("outsider"),
				CompetitionID: competitionID,
				EntryID:       "protected-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID: "invite-protected-entry",
					ExpectedAggregateVersion: invited.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if !errors.Is(err, contract4competios.ErrNotFound) ||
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
		contract4competios.WithdrawEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("outsider"),
				CompetitionID: competitionID,
				EntryID:       "protected-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID: "invite-protected-entry",
					ExpectedAggregateVersion: invited.Entry.
						AggregateVersion,
				},
			},
		},
	)
	if !errors.Is(err, contract4competios.ErrNotFound) ||
		team.managerReserveCalls != 1 {
		t.Fatalf(
			"unauthorised withdrawal = %v, reservation calls %d",
			err,
			team.managerReserveCalls,
		)
	}
}

func TestManagedRequestAuthorizesBeforeCompetitionFitDisclosure(t *testing.T) {
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	request := func(commandID string) error {
		_, err := service.RequestEntry(
			context.Background(),
			contract4competios.RequestEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller: managedCaller("outsider"),
					CompetitionID: contract4competios.CompetitionID(
						competition.ID,
					),
					EntryID: "oversized-entry-" + contract4competios.EntryID(commandID),
					Metadata: contract4competios.CommandMetadata{
						CommandID:                contract4competios.CommandID(commandID),
						ExpectedAggregateVersion: "v1",
					},
				},
				Participant: contract4competios.ParticipantReference{
					Kind:        contract4competios.ParticipantTeam,
					TeamSpaceID: "team-space",
					SelectedMemberIDs: []contract4competios.UserID{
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
	if err := request("unauthorised-oversized-request"); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unauthorised oversized request = %v, want not found", err)
	}
	if team.proposalReserveCalls != 1 {
		t.Fatalf(
			"team proposal reservation calls = %d, want 1",
			team.proposalReserveCalls,
		)
	}

	team.proposalReserveErr = nil
	if err := request("authorised-oversized-request"); !errors.Is(err, contract4competios.ErrInvalidTransition) {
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
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindTeam,
		competios.VisibilityUnlisted,
		competios.EnrollmentPolicyInviteOnly,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	invite := func(
		commandID string,
		competitionID contract4competios.CompetitionID,
		participant contract4competios.ParticipantReference,
	) error {
		_, err := service.InviteEntry(
			ctx,
			contract4competios.InviteEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("outsider"),
					CompetitionID: competitionID,
					EntryID: contract4competios.EntryID(
						"entry-" + commandID,
					),
					Metadata: contract4competios.CommandMetadata{
						CommandID: contract4competios.CommandID(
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
	incompatible := []contract4competios.ParticipantReference{
		{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: "individual-player",
		},
		{
			Kind:        contract4competios.ParticipantTeam,
			TeamSpaceID: "oversized-team",
			SelectedMemberIDs: []contract4competios.UserID{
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
			contract4competios.CompetitionID(competition.ID),
			participant,
		)
		if !errors.Is(err, contract4competios.ErrNotFound) {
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
	); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("missing competition invite = %v, want not found", err)
	}
	if organiser.reserveCalls != len(incompatible) {
		t.Fatal("missing competition unexpectedly reached organiser authority")
	}

	organiser.reserveErr = nil
	if err := invite(
		"authorised-wrong-kind",
		contract4competios.CompetitionID(competition.ID),
		incompatible[0],
	); !errors.Is(err, contract4competios.ErrInvalidTransition) {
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
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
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
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller: managedCaller("team-delegate"),
				CompetitionID: contract4competios.CompetitionID(
					competition.ID,
				),
				EntryID: "team-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "request-team-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:        contract4competios.ParticipantTeam,
				TeamSpaceID: "team-space",
			},
		},
	)
	if err != nil ||
		outcome.Entry.State !=
			contract4competios.EntryAwaitingTeamAcceptance {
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
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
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
	service, err := competios.NewManagedEnrollmentApplicationService(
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
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller: managedCaller("team-delegate"),
				CompetitionID: contract4competios.CompetitionID(
					competition.ID,
				),
				EntryID: "team-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "request-team-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:        contract4competios.ParticipantTeam,
				TeamSpaceID: "team-space",
			},
		},
	)
	if !errors.Is(err, contract4competios.ErrInvalidTransition) {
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
		competios.ParticipantKindPerson,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	requestService := newManagedApplication(
		t,
		repository,
		individual,
		organiser,
		team,
	)
	requested, err := requestService.RequestEntry(
		ctx,
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       "individual-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "request-individual-entry",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:   contract4competios.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil ||
		requested.Entry.State !=
			contract4competios.EntryAwaitingOrganiserApproval {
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
			contract4competios.ApproveEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: competitionID,
					EntryID:       requested.Entry.EntryID,
					Metadata: contract4competios.CommandMetadata{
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
	retryingService, err := competios.NewManagedEnrollmentApplicationService(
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
		contract4competios.RejectEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       requested.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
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
	if !errors.Is(err, contract4competios.ErrStaleVersion) {
		t.Fatalf("retried rejection = %v, want stale version", err)
	}
	stored, getErr := repository.Get(ctx, competition.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	attempts := managedExternalAttempts(t, stored)
	if len(attempts) != 1 ||
		attempts[0].State != competios.ManagedEntryStateEnrolled {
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
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindPerson,
		competios.VisibilityUnlisted,
		competios.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	invited, err := service.InviteEntry(
		ctx,
		contract4competios.InviteEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       "individual-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "invite-individual",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:   contract4competios.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil || invited.Entry.State != contract4competios.EntryInvited ||
		invited.Entry.InvitationID != "" ||
		len(invited.Entry.History) != 0 {
		t.Fatalf("individual invitation = %#v, %v", invited, err)
	}
	if _, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unlisted public read = %v, want not found", err)
	}
	organiserView, err := service.GetCompetition(
		ctx,
		contract4competios.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			Purpose:       contract4competios.ProjectionPurposeOrganiser,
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
		contract4competios.GetEntryRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       invited.Entry.EntryID,
			Purpose:       contract4competios.ProjectionPurposeOrganiser,
		},
	); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("M4b organiser entry detail = %v, want not found", err)
	}
	accepted, err := service.AcceptEntry(
		ctx,
		contract4competios.AcceptEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       invited.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "accept-individual",
					ExpectedAggregateVersion: invited.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil || accepted.Entry.State != contract4competios.EntryEnrolled ||
		len(accepted.Entry.History) != 2 {
		t.Fatalf("accepted invited individual = %#v, %v", accepted, err)
	}
}

func TestOpenIndividualReapplicationStaysOnManagedHistory(t *testing.T) {
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindPerson,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	invited, err := service.InviteEntry(
		ctx,
		contract4competios.InviteEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       "individual-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "invite-open-individual",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:   contract4competios.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.AcceptEntry(
		ctx,
		contract4competios.AcceptEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       invited.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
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
		contract4competios.WithdrawEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       accepted.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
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
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       withdrawn.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
					CommandID: "reapply-open-individual",
					ExpectedAggregateVersion: withdrawn.Entry.
						AggregateVersion,
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:   contract4competios.ParticipantIndividual,
				UserID: "individual-user",
			},
		},
	)
	if err != nil || reapplied.Entry.State != contract4competios.EntryEnrolled ||
		len(reapplied.Entry.History) != 4 {
		t.Fatalf("managed open reapplication = %#v, %v", reapplied, err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Validate() != nil {
		t.Fatalf("stored managed open reapplication = %#v, %v", stored, err)
	}
}

func TestManagedDelayedAcceptanceReplayUsesHistoricalAttempt(t *testing.T) {
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	invited, err := service.InviteEntry(
		ctx,
		contract4competios.InviteEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("organiser"),
				CompetitionID: competitionID,
				EntryID:       "team-entry",
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "invite-team-a",
					ExpectedAggregateVersion: "v1",
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:              contract4competios.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []contract4competios.UserID{"member-a"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	accept := contract4competios.AcceptEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("team-captain"),
			CompetitionID: competitionID,
			EntryID:       invited.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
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
		contract4competios.WithdrawEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("team-captain"),
				CompetitionID: competitionID,
				EntryID:       accepted.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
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
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("team-delegate"),
				CompetitionID: competitionID,
				EntryID:       withdrawn.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
					CommandID: "request-team-b",
					ExpectedAggregateVersion: withdrawn.Entry.
						AggregateVersion,
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:              contract4competios.ParticipantTeam,
				TeamSpaceID:       "team-space",
				SelectedMemberIDs: []contract4competios.UserID{"member-b"},
			},
		},
	)
	if err != nil ||
		requested.Entry.State !=
			contract4competios.EntryAwaitingTeamAcceptance {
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
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindPerson,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyApprovalRequired,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)

	request := func(
		commandID string,
		version contract4competios.AggregateVersion,
	) (contract4competios.EntryOutcome, error) {
		return service.RequestEntry(
			ctx,
			contract4competios.RequestEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("individual"),
					CompetitionID: competitionID,
					EntryID:       "individual-entry",
					Metadata: contract4competios.CommandMetadata{
						CommandID:                contract4competios.CommandID(commandID),
						ExpectedAggregateVersion: version,
					},
				},
				Participant: contract4competios.ParticipantReference{
					Kind:   contract4competios.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
	}
	first, err := request("request-individual", "v1")
	if err != nil ||
		first.Entry.State != contract4competios.EntryAwaitingOrganiserApproval {
		t.Fatalf("approval request = %#v, %v", first, err)
	}
	if _, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        managedCaller("individual"),
		CompetitionID: competitionID,
		EntryID:       first.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unsupported entry purpose = %v, want not found", err)
	}

	reject := contract4competios.RejectEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "reject-individual",
				ExpectedAggregateVersion: first.Entry.AggregateVersion,
			},
		},
	}
	rejected, err := service.RejectEntry(ctx, reject)
	if err != nil || rejected.Entry.State != contract4competios.EntryRejected ||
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
			contract4competios.EntryAwaitingOrganiserApproval ||
		len(reapplied.Entry.History) != 3 {
		t.Fatalf("reapplied request = %#v, %v", reapplied, err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		contract4competios.WithdrawEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       reapplied.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "withdraw-pending-individual",
					ExpectedAggregateVersion: reapplied.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil ||
		withdrawn.Entry.State != contract4competios.EntryWithdrawn ||
		len(withdrawn.Entry.AvailableActions) != 0 {
		t.Fatalf("withdrawn pending request = %#v, %v", withdrawn, err)
	}
	reappliedAfterWithdrawal, err := request(
		"reapply-after-withdrawal",
		withdrawn.Entry.AggregateVersion,
	)
	if err != nil ||
		reappliedAfterWithdrawal.Entry.State !=
			contract4competios.EntryAwaitingOrganiserApproval ||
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
			competios.ManagedEntryStateAwaitingOrganiserApproval {
		t.Fatalf("stored rejected/reapplied lifecycle = %#v, %v", stored, err)
	}
}

func TestManagedInvitationCanBeRevokedReissuedAndWithdrawn(t *testing.T) {
	t.Parallel()
	repository, competition := newManagedCompetition(
		t,
		competios.ParticipantKindPerson,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyInviteOnly,
	)
	individual, organiser, team := managedAuthorities()
	service := newManagedApplication(t, repository, individual, organiser, team)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	invite := func(
		commandID string,
		version contract4competios.AggregateVersion,
	) (contract4competios.EntryOutcome, error) {
		return service.InviteEntry(
			ctx,
			contract4competios.InviteEntryCommand{
				EntryCommandBase: contract4competios.EntryCommandBase{
					Caller:        managedCaller("organiser"),
					CompetitionID: competitionID,
					EntryID:       "individual-entry",
					Metadata: contract4competios.CommandMetadata{
						CommandID:                contract4competios.CommandID(commandID),
						ExpectedAggregateVersion: version,
					},
				},
				Participant: contract4competios.ParticipantReference{
					Kind:   contract4competios.ParticipantIndividual,
					UserID: "individual-user",
				},
			},
		)
	}
	first, err := invite("invite-individual", "v1")
	if err != nil {
		t.Fatal(err)
	}
	revoke := contract4competios.RevokeInvitationCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        managedCaller("organiser"),
			CompetitionID: competitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "revoke-individual",
				ExpectedAggregateVersion: first.Entry.AggregateVersion,
			},
		},
	}
	revoked, err := service.RevokeInvitation(ctx, revoke)
	if err != nil || revoked.Entry.State != contract4competios.EntryRejected ||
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
	if err != nil || reissued.Entry.State != contract4competios.EntryInvited ||
		reissued.Entry.InvitationID != "" ||
		len(reissued.Entry.History) != 0 {
		t.Fatalf("reissued invitation = %#v, %v", reissued, err)
	}
	withdrawn, err := service.WithdrawEntry(
		ctx,
		contract4competios.WithdrawEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        managedCaller("individual"),
				CompetitionID: competitionID,
				EntryID:       reissued.Entry.EntryID,
				Metadata: contract4competios.CommandMetadata{
					CommandID:                "withdraw-invitation",
					ExpectedAggregateVersion: reissued.Entry.AggregateVersion,
				},
			},
		},
	)
	if err != nil || withdrawn.Entry.State != contract4competios.EntryWithdrawn {
		t.Fatalf("withdrawn invitation = %#v, %v", withdrawn, err)
	}
}

func managedExternalAttempts(
	t *testing.T,
	competition *competios.Competition,
) []competios.ManagedEntryAttempt {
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
