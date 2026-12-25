package competiostest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// managedEnrollmentAuthorities is deliberately stateful: every mutation
// reserves authority afresh before a persisted command receipt is replayed,
// while protected reads resolve current authority.
type managedEnrollmentAuthorities struct {
	mu        sync.Mutex
	denied    map[contract4competios.ActorID]bool
	teams     map[contract4competios.ActorID]competios.SpaceID
	rosters   map[competios.SpaceID][]competios.RosterMember
	organiser contract4competios.ActorID
	now       func() time.Time
}

func newManagedEnrollmentAuthorities(now func() time.Time) *managedEnrollmentAuthorities {
	return &managedEnrollmentAuthorities{
		denied:    make(map[contract4competios.ActorID]bool),
		teams:     make(map[contract4competios.ActorID]competios.SpaceID),
		rosters:   make(map[competios.SpaceID][]competios.RosterMember),
		organiser: "organiser",
		now:       now,
	}
}

func (a *managedEnrollmentAuthorities) ResolveIndividualEnrollmentIdentity(_ context.Context, caller contract4competios.CallerContext) (competios.IndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.allowed(caller.Principal.ActorID) {
		return competios.IndividualEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return competios.IndividualEnrollmentIdentity{UserID: "user-" + string(caller.Principal.ActorID), EvidenceID: "individual-" + string(caller.Principal.ActorID)}, nil
}

func (a *managedEnrollmentAuthorities) ReserveIndividualEnrollmentIdentity(
	ctx context.Context,
	caller contract4competios.CallerContext,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedIndividualEnrollmentIdentity, error) {
	identity, err := a.ResolveIndividualEnrollmentIdentity(ctx, caller)
	if err != nil {
		return competios.ReservedIndividualEnrollmentIdentity{}, err
	}
	reservation := a.reservation(
		request,
		identity.UserID,
		"self",
		identity.EvidenceID,
		competios.EnrollmentAuthorityIndividualSelf,
		identity.UserID,
	)
	return competios.ReservedIndividualEnrollmentIdentity{
		IndividualEnrollmentIdentity: identity,
		Reservation:                  reservation,
	}, nil
}

func (a *managedEnrollmentAuthorities) ResolveCompetitionOrganiser(_ context.Context, caller contract4competios.CallerContext, spaceID competios.SpaceID) (competios.CompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if caller.Principal.ActorID != a.organiser || !a.allowed(caller.Principal.ActorID) {
		return competios.CompetitionOrganiserIdentity{}, errors.New("unauthorised")
	}
	return competios.CompetitionOrganiserIdentity{UserID: "organiser-user", SpaceID: spaceID, Role: "organiser", EvidenceID: "organiser-evidence"}, nil
}

func (a *managedEnrollmentAuthorities) ReserveCompetitionOrganiser(
	ctx context.Context,
	caller contract4competios.CallerContext,
	spaceID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	identity, err := a.ResolveCompetitionOrganiser(ctx, caller, spaceID)
	if err != nil {
		return competios.ReservedCompetitionOrganiserIdentity{}, err
	}
	reservation := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		competios.EnrollmentAuthorityOrganiser,
		string(spaceID),
	)
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: identity,
		Reservation:                  reservation,
	}, nil
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryProposal(
	_ context.Context,
	caller contract4competios.CallerContext,
	teamID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEnrollmentIdentity, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return competios.ReservedTeamEnrollmentIdentity{}, err
	}
	reservation := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		competios.EnrollmentAuthorityTeamProposal,
		string(teamID),
	)
	return competios.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: identity,
		Reservation:            reservation,
	}, nil
}

func (a *managedEnrollmentAuthorities) ResolveTeamEntryManager(_ context.Context, caller contract4competios.CallerContext, teamID competios.SpaceID) (competios.TeamEnrollmentIdentity, error) {
	return a.teamIdentity(caller, teamID)
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryManager(
	_ context.Context,
	caller contract4competios.CallerContext,
	teamID competios.SpaceID,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEnrollmentIdentity, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return competios.ReservedTeamEnrollmentIdentity{}, err
	}
	reservation := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		competios.EnrollmentAuthorityTeamManager,
		string(teamID),
	)
	return competios.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: identity,
		Reservation:            reservation,
	}, nil
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryAcceptance(
	_ context.Context,
	caller contract4competios.CallerContext,
	teamID competios.SpaceID,
	_ []string,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedTeamEntryAcceptance, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return competios.ReservedTeamEntryAcceptance{}, err
	}
	a.mu.Lock()
	roster := append([]competios.RosterMember(nil), a.rosters[teamID]...)
	a.mu.Unlock()
	return competios.ReservedTeamEntryAcceptance{
		TeamEntryAcceptance: competios.TeamEntryAcceptance{TeamEnrollmentIdentity: identity, AcceptedAt: a.now(), Roster: roster},
		Reservation: a.reservation(
			request,
			identity.UserID,
			identity.Role,
			identity.EvidenceID,
			competios.EnrollmentAuthorityTeamAcceptance,
			string(teamID),
		),
	}, nil
}

func (a *managedEnrollmentAuthorities) reservation(
	request competios.EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision competios.EnrollmentAuthorityDecision,
	scopeID string,
) competios.EnrollmentAuthorityReservation {
	now := a.now()
	return competios.EnrollmentAuthorityReservation{
		ProviderID:    "conformance-authority",
		ReservationID: "reservation-" + request.CommandID,
		CommandID:     request.CommandID,
		SubjectUserID: userID,
		ActorRole:     role,
		ScopeID:       scopeID,
		Decision:      decision,
		Revision:      "revision-1",
		EvidenceID:    evidenceID,
		ReservedAt:    now,
		ExpiresAt:     now.Add(5 * time.Minute),
	}
}

func (a *managedEnrollmentAuthorities) teamIdentity(caller contract4competios.CallerContext, teamID competios.SpaceID) (competios.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.allowed(caller.Principal.ActorID) || a.teams[caller.Principal.ActorID] != teamID {
		return competios.TeamEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return competios.TeamEnrollmentIdentity{UserID: "manager-" + string(caller.Principal.ActorID), TeamSpaceID: teamID, Role: "captain", EvidenceID: "team-" + string(caller.Principal.ActorID)}, nil
}

func (a *managedEnrollmentAuthorities) allowed(actorID contract4competios.ActorID) bool {
	return actorID != "" && !a.denied[actorID]
}

func (a *managedEnrollmentAuthorities) allowTeam(actorID, teamID string, roster ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.teams[contract4competios.ActorID(actorID)] = competios.SpaceID(teamID)
	members := make([]competios.RosterMember, len(roster))
	for i, member := range roster {
		members[i] = competios.RosterMember{UserID: member}
	}
	a.rosters[competios.SpaceID(teamID)] = members
}

func (a *managedEnrollmentAuthorities) deny(actorID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denied[contract4competios.ActorID(actorID)] = true
}

type managedEnrollmentHarness struct {
	ctx        context.Context
	repository competios.Repository
	service    *competios.ManagedEnrollmentApplicationService
	authority  *managedEnrollmentAuthorities
	mu         sync.Mutex
	now        time.Time
	violations []error
}

// CheckManagedEnrollmentApplication proves the M4b application contract
// against persisted repositories. It complements, rather than repeats, M4a's
// open-individual lifecycle coverage.
func CheckManagedEnrollmentApplication(factory RepositoryFactory) []error {
	return runChecks(factory, managedEnrollmentChecks...)
}

var managedEnrollmentChecks = []func(competios.Repository) []error{
	managedEnrollmentCheck((*managedEnrollmentHarness).individualApproval),
	managedEnrollmentCheck((*managedEnrollmentHarness).individualInvitation),
	managedEnrollmentCheck((*managedEnrollmentHarness).openTeam),
	managedEnrollmentCheck((*managedEnrollmentHarness).approvedTeams),
	managedEnrollmentCheck((*managedEnrollmentHarness).invitedTeam),
	managedEnrollmentCheck((*managedEnrollmentHarness).immutableRoster),
	managedEnrollmentCheck((*managedEnrollmentHarness).waitlist),
	managedEnrollmentCheck((*managedEnrollmentHarness).organiserContention),
	managedEnrollmentCheck((*managedEnrollmentHarness).commandsWithoutAuthority),
}

func managedEnrollmentCheck(run func(*managedEnrollmentHarness)) func(competios.Repository) []error {
	return func(repository competios.Repository) []error {
		h := newManagedEnrollmentHarness(repository)
		run(h)
		return h.violations
	}
}

func newManagedEnrollmentHarness(repository competios.Repository) *managedEnrollmentHarness {
	h := &managedEnrollmentHarness{ctx: context.Background(), repository: repository, now: testTime}
	h.authority = newManagedEnrollmentAuthorities(h.currentTime)
	h.service = must(competios.NewManagedEnrollmentApplicationService(h.repository, h.authority, h.authority, h.authority, func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.now = h.now.Add(time.Minute)
		return h.now
	}))
	return h
}

func (h *managedEnrollmentHarness) currentTime() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *managedEnrollmentHarness) add(format string, args ...any) {
	h.violations = append(h.violations, fmt.Errorf(format, args...))
}

func (h *managedEnrollmentHarness) competition(id string, kind competios.ParticipantKind, policy competios.EnrollmentPolicy) *competios.Competition {
	rosterPolicy := competios.RosterPolicy{}
	if kind == competios.ParticipantKindTeam {
		rosterPolicy = competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}
	}
	competition := must(competios.NewCompetitionFromDraftSubmission(competios.NewCompetitionInput{
		ID: competios.CompetitionID(id), Name: "Managed enrolment " + id, OwnerSpaceID: "organiser-space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: kind, Visibility: competios.VisibilityPublic, EnrollmentPolicy: policy,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: rosterPolicy,
		ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:       testTime,
	}, "submit-"+id))
	if err := h.repository.Create(h.ctx, competition); err != nil {
		h.add("create %s: %v", id, err)
		return nil
	}
	return competition
}

func managedCaller(actor string) contract4competios.CallerContext {
	return contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal(contract4competios.ActorID(actor))}
}

func managedBase(actor string, competition *competios.Competition, entryID, commandID string, version contract4competios.AggregateVersion) contract4competios.EntryCommandBase {
	return contract4competios.EntryCommandBase{Caller: managedCaller(actor), CompetitionID: contract4competios.CompetitionID(competition.ID), EntryID: contract4competios.EntryID(entryID), Metadata: contract4competios.CommandMetadata{CommandID: contract4competios.CommandID(commandID), ExpectedAggregateVersion: version}}
}

func managedIndividual(actor string) contract4competios.ParticipantReference {
	return contract4competios.ParticipantReference{Kind: contract4competios.ParticipantIndividual, UserID: contract4competios.UserID("user-" + actor)}
}

func managedTeam(team string, selected ...string) contract4competios.ParticipantReference {
	members := make([]contract4competios.UserID, len(selected))
	for i, member := range selected {
		members[i] = contract4competios.UserID(member)
	}
	return contract4competios.ParticipantReference{Kind: contract4competios.ParticipantTeam, TeamSpaceID: contract4competios.SpaceID(team), SelectedMemberIDs: members}
}

func (h *managedEnrollmentHarness) individualApproval() {
	approval := h.competition("managed-individual-approval", competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	if approval == nil {
		return
	}
	requested, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("individual-a", approval, "individual-a", "request-individual-a", "v1"), Participant: managedIndividual("individual-a")})
	if err != nil || requested.Entry.State != contract4competios.EntryAwaitingOrganiserApproval {
		h.add("individual approval request = %+v, %v", requested, err)
		return
	}
	approvedCommand := contract4competios.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", approval, "individual-a", "approve-individual-a", requested.Entry.AggregateVersion)}
	approved, err := h.service.ApproveEntry(h.ctx, approvedCommand)
	if err != nil || approved.Entry.State != contract4competios.EntryEnrolled {
		h.add("individual approval = %+v, %v", approved, err)
		return
	}
	second, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("individual-b", approval, "individual-b", "request-individual-b", approved.Entry.AggregateVersion), Participant: managedIndividual("individual-b")})
	if err != nil {
		h.add("second individual request: %v", err)
		return
	}
	rejected, err := h.service.RejectEntry(h.ctx, contract4competios.RejectEntryCommand{EntryCommandBase: managedBase("organiser", approval, "individual-b", "reject-individual-b", second.Entry.AggregateVersion)})
	if err != nil || rejected.Entry.State != contract4competios.EntryRejected {
		h.add("individual rejection = %+v, %v", rejected, err)
		return
	}
	reapplied, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("individual-b", approval, "individual-b", "reapply-individual-b", rejected.Entry.AggregateVersion), Participant: managedIndividual("individual-b")})
	if err != nil || reapplied.Entry.State != contract4competios.EntryAwaitingOrganiserApproval || len(reapplied.Entry.History) != 3 {
		h.add("individual reapplication = %+v, %v", reapplied, err)
	}
	if self, getErr := h.service.GetEntry(h.ctx, contract4competios.GetEntryRequest{Caller: managedCaller("individual-a"), CompetitionID: contract4competios.CompetitionID(approval.ID), EntryID: "individual-a", Purpose: contract4competios.ProjectionPurposeParticipant}); getErr != nil || self.EntryID != "individual-a" {
		h.add("individual owner projection = %+v, %v", self, getErr)
	}
	if _, getErr := h.service.GetEntry(h.ctx, contract4competios.GetEntryRequest{Caller: managedCaller("individual-b"), CompetitionID: contract4competios.CompetitionID(approval.ID), EntryID: "individual-a", Purpose: contract4competios.ProjectionPurposeParticipant}); !errors.Is(getErr, contract4competios.ErrNotFound) {
		h.add("other individual projection = %v, want not found", getErr)
	}
	h.authority.deny("organiser")
	if _, replayErr := h.service.ApproveEntry(h.ctx, approvedCommand); !errors.Is(replayErr, contract4competios.ErrNotFound) {
		h.add("organiser replay after authority loss = %v, want not found", replayErr)
	}
	h.authority.mu.Lock()
	delete(h.authority.denied, "organiser")
	h.authority.mu.Unlock()
	h.validateStored(approval.ID)
}

func (h *managedEnrollmentHarness) individualInvitation() {
	invites := h.competition("managed-individual-invites", competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	if invites == nil {
		return
	}
	invited, err := h.service.InviteEntry(h.ctx, contract4competios.InviteEntryCommand{EntryCommandBase: managedBase("organiser", invites, "invite-a", "invite-a", "v1"), Participant: managedIndividual("invitee")})
	if err != nil || invited.Entry.State != contract4competios.EntryInvited {
		h.add("individual invitation = %+v, %v", invited, err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase("invitee", invites, "invite-a", "accept-invite-a", invited.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != contract4competios.EntryEnrolled {
		h.add("individual invitation acceptance = %+v, %v", accepted, err)
	}
	otherInvite, err := h.service.InviteEntry(h.ctx, contract4competios.InviteEntryCommand{EntryCommandBase: managedBase("organiser", invites, "invite-b", "invite-b", accepted.Entry.AggregateVersion), Participant: managedIndividual("invitee-b")})
	if err != nil {
		h.add("second invitation: %v", err)
		return
	}
	revoked, err := h.service.RevokeInvitation(h.ctx, contract4competios.RevokeInvitationCommand{EntryCommandBase: managedBase("organiser", invites, "invite-b", "revoke-invite-b", otherInvite.Entry.AggregateVersion)})
	if err != nil || revoked.Entry.State != contract4competios.EntryRejected {
		h.add("invitation revocation = %+v, %v", revoked, err)
	}
	h.validateStored(invites.ID)
}

func (h *managedEnrollmentHarness) openTeam() {
	open := h.competition("managed-team-open", competios.ParticipantKindTeam, competios.EnrollmentPolicyOpen)
	if open == nil {
		return
	}
	h.authority.allowTeam("open-manager", "open-team", "captain")
	request, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("open-manager", open, "open-entry", "open-request", "v1"), Participant: managedTeam("open-team", "captain")})
	if err != nil || request.Entry.State != contract4competios.EntryAwaitingTeamAcceptance {
		h.add("open team request = %+v, %v", request, err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase("open-manager", open, "open-entry", "open-accept", request.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != contract4competios.EntryEnrolled {
		h.add("team of one acceptance = %+v, %v", accepted, err)
	}
	h.validateStored(open.ID)
}

func (h *managedEnrollmentHarness) approvedTeams() {
	approval := h.competition("managed-team-approval", competios.ParticipantKindTeam, competios.EnrollmentPolicyApprovalRequired)
	if approval == nil {
		return
	}
	h.authority.allowTeam("team-a-manager", "team-a", "a")
	h.authority.allowTeam("team-b-manager", "team-b", "b")
	a := h.requestAndAcceptTeam(approval, "team-a-manager", "team-a", "team-a-entry", "a", "team-a")
	if a.EntryID == "" {
		return
	}
	queue, queueErr := h.service.GetCompetition(h.ctx, contract4competios.GetCompetitionRequest{Caller: managedCaller("organiser"), CompetitionID: contract4competios.CompetitionID(approval.ID), Purpose: contract4competios.ProjectionPurposeOrganiser})
	if queueErr != nil || len(queue.ApprovalQueue) != 1 ||
		queue.ApprovalQueue[0].EntryID != a.EntryID ||
		len(queue.ApprovalQueue[0].History) != 0 ||
		queue.ApprovalQueue[0].InvitationID != "" ||
		len(queue.Entries) != 0 {
		h.add("minimal organiser queue = %+v, %v", queue, queueErr)
	}
	if _, getErr := h.service.GetEntry(h.ctx, contract4competios.GetEntryRequest{Caller: managedCaller("team-b-manager"), CompetitionID: contract4competios.CompetitionID(approval.ID), EntryID: a.EntryID, Purpose: contract4competios.ProjectionPurposeTeamManager}); !errors.Is(getErr, contract4competios.ErrNotFound) {
		h.add("unrelated team projection = %v, want not found", getErr)
	}
	if managed, getErr := h.service.GetEntry(h.ctx, contract4competios.GetEntryRequest{Caller: managedCaller("team-a-manager"), CompetitionID: contract4competios.CompetitionID(approval.ID), EntryID: a.EntryID, Purpose: contract4competios.ProjectionPurposeTeamManager}); getErr != nil || managed.EntryID != a.EntryID {
		h.add("team manager projection = %+v, %v", managed, getErr)
	}
	approved, err := h.service.ApproveEntry(h.ctx, contract4competios.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", approval, string(a.EntryID), "approve-team-a", a.AggregateVersion)})
	if err != nil || approved.Entry.State != contract4competios.EntryEnrolled {
		h.add("team approval = %+v, %v", approved, err)
		return
	}
	b := h.requestAndAcceptTeam(approval, "team-b-manager", "team-b", "team-b-entry", "b", "team-b")
	if b.EntryID == "" {
		return
	}
	rejected, err := h.service.RejectEntry(h.ctx, contract4competios.RejectEntryCommand{EntryCommandBase: managedBase("organiser", approval, string(b.EntryID), "reject-team-b", b.AggregateVersion)})
	if err != nil || rejected.Entry.State != contract4competios.EntryRejected {
		h.add("team rejection = %+v, %v", rejected, err)
	}
	h.authority.allowTeam("team-c-manager", "team-c", "c")
	invitedTeam, err := h.service.InviteEntry(
		h.ctx,
		contract4competios.InviteEntryCommand{
			EntryCommandBase: managedBase(
				"organiser",
				approval,
				"team-c-entry",
				"invite-team-c",
				h.version(approval.ID),
			),
			Participant: managedTeam("team-c", "c"),
		},
	)
	if err != nil {
		h.add("approval-required Team invitation: %v", err)
		return
	}
	acceptedTeam, err := h.service.AcceptEntry(
		h.ctx,
		contract4competios.AcceptEntryCommand{
			EntryCommandBase: managedBase(
				"team-c-manager",
				approval,
				"team-c-entry",
				"accept-team-c",
				invitedTeam.Entry.AggregateVersion,
			),
		},
	)
	if err != nil ||
		acceptedTeam.Entry.State !=
			contract4competios.EntryAwaitingOrganiserApproval {
		h.add("accepted Team invitation = %+v, %v", acceptedTeam, err)
		return
	}
	invitationQueue, queueErr := h.service.GetCompetition(
		h.ctx,
		contract4competios.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: contract4competios.CompetitionID(approval.ID),
			Purpose:       contract4competios.ProjectionPurposeOrganiser,
		},
	)
	if queueErr != nil || len(invitationQueue.ApprovalQueue) != 1 ||
		len(invitationQueue.ApprovalQueue[0].AvailableActions) != 1 ||
		invitationQueue.ApprovalQueue[0].AvailableActions[0] != "approve-entry" {
		h.add("accepted Team invitation queue = %+v, %v", invitationQueue, queueErr)
		return
	}
	approvedInvitation, err := h.service.ApproveEntry(
		h.ctx,
		contract4competios.ApproveEntryCommand{
			EntryCommandBase: managedBase(
				"organiser",
				approval,
				"team-c-entry",
				"approve-team-c",
				acceptedTeam.Entry.AggregateVersion,
			),
		},
	)
	if err != nil ||
		approvedInvitation.Entry.State != contract4competios.EntryEnrolled {
		h.add("approved Team invitation = %+v, %v", approvedInvitation, err)
	}
	public, publicErr := h.service.GetCompetition(h.ctx, contract4competios.GetCompetitionRequest{Caller: contract4competios.CallerContext{Principal: contract4competios.NewAnonymousPrincipal()}, CompetitionID: contract4competios.CompetitionID(approval.ID), Purpose: contract4competios.ProjectionPurposePublic})
	if publicErr != nil || public.EnrolledCount != 2 || len(public.Entries) != 0 || len(public.ApprovalQueue) != 0 || public.Waitlist != nil {
		h.add("redacted managed public projection = %+v, %v", public, publicErr)
	}
	h.validateStored(approval.ID)
}

func (h *managedEnrollmentHarness) invitedTeam() {
	inviteOnly := h.competition("managed-team-invite-only", competios.ParticipantKindTeam, competios.EnrollmentPolicyInviteOnly)
	if inviteOnly == nil {
		return
	}
	h.authority.allowTeam("invite-manager", "invite-team", "captain")
	if _, requestErr := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("invite-manager", inviteOnly, "direct-entry", "direct-request", "v1"), Participant: managedTeam("invite-team", "captain")}); !errors.Is(requestErr, contract4competios.ErrInvalidTransition) {
		h.add("invite-only direct team request = %v, want invalid transition", requestErr)
	}
	invited, err := h.service.InviteEntry(h.ctx, contract4competios.InviteEntryCommand{EntryCommandBase: managedBase("organiser", inviteOnly, "invite-team-entry", "invite-team", "v1"), Participant: managedTeam("invite-team", "captain")})
	if err != nil || invited.Entry.State != contract4competios.EntryAwaitingTeamAcceptance {
		h.add("invite-only team invitation = %+v, %v", invited, err)
		return
	}
	acceptedInvite, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase("invite-manager", inviteOnly, "invite-team-entry", "accept-invite-team", invited.Entry.AggregateVersion)})
	if err != nil || acceptedInvite.Entry.State != contract4competios.EntryEnrolled {
		h.add("invite-only team acceptance = %+v, %v", acceptedInvite, err)
	}
	h.validateStored(inviteOnly.ID)
}

func (h *managedEnrollmentHarness) requestAndAcceptTeam(competition *competios.Competition, actor, team, entry string, selected string, prefix string) contract4competios.EntryProjection {
	requested, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase(actor, competition, entry, prefix+"-request", h.version(competition.ID)), Participant: managedTeam(team, selected)})
	if err != nil {
		h.add("%s request: %v", prefix, err)
		return contract4competios.EntryProjection{}
	}
	accepted, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase(actor, competition, entry, prefix+"-accept", requested.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != contract4competios.EntryAwaitingOrganiserApproval {
		h.add("%s acceptance = %+v, %v", prefix, accepted, err)
		return contract4competios.EntryProjection{}
	}
	return accepted.Entry
}

func (h *managedEnrollmentHarness) version(id competios.CompetitionID) contract4competios.AggregateVersion {
	competition, err := h.repository.Get(h.ctx, id)
	if err != nil {
		h.add("get %s version: %v", id, err)
		return ""
	}
	return contract4competios.AggregateVersion(fmt.Sprintf("v%d", competition.Version))
}

func (h *managedEnrollmentHarness) immutableRoster() {
	canonical := h.competition("managed-canonical-roster", competios.ParticipantKindTeam, competios.EnrollmentPolicyOpen)
	if canonical == nil {
		return
	}
	h.authority.allowTeam("canonical-manager", "canonical-team", "member-b", "member-a")
	requested, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("canonical-manager", canonical, "canonical-entry", "canonical-request", "v1"), Participant: managedTeam("canonical-team", "member-b", "member-a")})
	if err != nil {
		h.add("canonical team request: %v", err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase("canonical-manager", canonical, "canonical-entry", "canonical-accept", requested.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != contract4competios.EntryEnrolled {
		h.add("canonical team acceptance = %+v, %v", accepted, err)
		return
	}
	h.authority.allowTeam("canonical-manager", "canonical-team", "changed-member")
	stored, getErr := h.repository.Get(h.ctx, canonical.ID)
	if getErr != nil {
		h.add("get canonical immutable roster: %v", getErr)
		return
	}
	attempts, attemptsErr := stored.ManagedEntryAttemptsSnapshot()
	if attemptsErr != nil || len(attempts) != 1 ||
		len(attempts[0].SelectedMembers) != 2 ||
		attempts[0].SelectedMembers[0].UserID != "member-a" ||
		attempts[0].SelectedMembers[1].UserID != "member-b" ||
		attempts[0].AcceptedEntry == nil ||
		len(attempts[0].AcceptedEntry.Roster) != 2 ||
		attempts[0].AcceptedEntry.Roster[0].UserID != "member-a" {
		h.add("canonical immutable roster = %+v, %v", stored, getErr)
	}
	h.validateStored(canonical.ID)
}

func (h *managedEnrollmentHarness) waitlist() {
	waitlist := h.competition("managed-team-waitlist", competios.ParticipantKindTeam, competios.EnrollmentPolicyOpen)
	if waitlist == nil {
		return
	}
	acceptCommands := make([]contract4competios.AcceptEntryCommand, 4)
	version := contract4competios.AggregateVersion("v1")
	for i, placement := range []struct {
		state    contract4competios.EntryState
		position uint16
	}{
		{contract4competios.EntryEnrolled, 0}, {contract4competios.EntryEnrolled, 0},
		{contract4competios.EntryWaitlisted, 1}, {contract4competios.EntryWaitlisted, 2},
	} {
		actor, team, entry := fmt.Sprintf("wait-manager-%d", i+1), fmt.Sprintf("wait-team-%d", i+1), fmt.Sprintf("wait-entry-%d", i+1)
		h.authority.allowTeam(actor, team, fmt.Sprintf("member-%d", i+1))
		requested, requestErr := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase(actor, waitlist, entry, "wait-request-"+fmt.Sprint(i+1), version), Participant: managedTeam(team, fmt.Sprintf("member-%d", i+1))})
		if requestErr != nil {
			h.add("waitlist request %d: %v", i+1, requestErr)
			return
		}
		acceptCommands[i] = contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase(actor, waitlist, entry, "wait-accept-"+fmt.Sprint(i+1), requested.Entry.AggregateVersion)}
		outcome, acceptErr := h.service.AcceptEntry(h.ctx, acceptCommands[i])
		if acceptErr != nil || outcome.Entry.State != placement.state || outcome.Entry.WaitlistPosition != placement.position {
			h.add("waitlist accept %d = %+v, %v, want %+v", i+1, outcome, acceptErr, placement)
			return
		}
		version = outcome.Entry.AggregateVersion
	}
	withdrawThird, err := h.service.WithdrawEntry(h.ctx, contract4competios.WithdrawEntryCommand{EntryCommandBase: managedBase("wait-manager-3", waitlist, "wait-entry-3", "withdraw-wait-3", version)})
	if err != nil {
		h.add("withdraw first waitlisted team: %v", err)
		return
	}
	replayed, err := h.service.AcceptEntry(h.ctx, acceptCommands[3])
	if err != nil || !replayed.Replayed || replayed.Entry.WaitlistPosition != 2 {
		h.add("waitlist replay preserves receipt position = %+v, %v", replayed, err)
	}
	withdrawFirst, err := h.service.WithdrawEntry(h.ctx, contract4competios.WithdrawEntryCommand{EntryCommandBase: managedBase("wait-manager-1", waitlist, "wait-entry-1", "withdraw-wait-1", withdrawThird.Entry.AggregateVersion)})
	if err != nil || withdrawFirst.Entry.State != contract4competios.EntryWithdrawn {
		h.add("waitlist promotion withdrawal = %+v, %v", withdrawFirst, err)
		return
	}
	promoted, getErr := h.service.GetEntry(h.ctx, contract4competios.GetEntryRequest{Caller: managedCaller("wait-manager-4"), CompetitionID: contract4competios.CompetitionID(waitlist.ID), EntryID: "wait-entry-4", Purpose: contract4competios.ProjectionPurposeTeamManager})
	if getErr != nil || promoted.State != contract4competios.EntryEnrolled {
		h.add("promoted team = %+v, %v", promoted, getErr)
	}
	h.validateStored(waitlist.ID)
}

func (h *managedEnrollmentHarness) organiserContention() {
	competition := h.competition("managed-organiser-contention", competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	if competition == nil {
		return
	}
	requested, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("racer", competition, "racer-entry", "racer-request", "v1"), Participant: managedIndividual("racer")})
	if err != nil {
		h.add("contention request: %v", err)
		return
	}
	commands := []func() error{
		func() error {
			_, err := h.service.ApproveEntry(h.ctx, contract4competios.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", "race-approve", requested.Entry.AggregateVersion)})
			return err
		},
		func() error {
			_, err := h.service.RejectEntry(h.ctx, contract4competios.RejectEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", "race-reject", requested.Entry.AggregateVersion)})
			return err
		},
	}
	h.violations = append(h.violations, checkRace("concurrent organiser decisions", 1, contract4competios.ErrStaleVersion,
		race(len(commands), func(contender int) error { return commands[contender]() }))...)
	stored, getErr := h.repository.Get(h.ctx, competition.ID)
	if getErr != nil {
		h.add("read organiser contention receipt: %v", getErr)
		return
	}
	conflictID := "race-approve"
	conflict := func() error {
		_, err := h.service.RejectEntry(h.ctx, contract4competios.RejectEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", conflictID, requested.Entry.AggregateVersion)})
		return err
	}
	if _, approved := stored.ProcessedCommands["race-approve"]; !approved {
		conflictID = "race-reject"
		conflict = func() error {
			_, err := h.service.ApproveEntry(h.ctx, contract4competios.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", conflictID, requested.Entry.AggregateVersion)})
			return err
		}
	}
	if conflictErr := conflict(); !errors.Is(conflictErr, contract4competios.ErrCommandConflict) {
		h.add("organiser command action conflict = %v, want conflict", conflictErr)
	}
	h.validateStored(competition.ID)
}

// commandsWithoutAuthority: nobody may act for a person or a Team without that
// host's current authority, and a refusal changes nothing.
func (h *managedEnrollmentHarness) commandsWithoutAuthority() {
	people := h.competition("managed-authority-people", competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	teams := h.competition("managed-authority-teams", competios.ParticipantKindTeam, competios.EnrollmentPolicyOpen)
	if people == nil || teams == nil {
		return
	}
	h.authority.deny("banned")
	h.authority.allowTeam("manager", "team", "captain")
	h.authority.allowTeam("rival", "rival-team", "rival-captain")
	requested, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("manager", teams, "team-entry", "team-request", "v1"), Participant: managedTeam("team", "captain")})
	if err != nil {
		h.add("authority fixture request: %v", err)
		return
	}
	version := requested.Entry.AggregateVersion
	h.violations = append(h.violations, checkRefusals([]refusal{
		{"request by a banned person", contract4competios.ErrNotFound, func() error {
			_, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("banned", people, "banned-entry", "banned-request", "v1"), Participant: managedIndividual("banned")})
			return err
		}},
		{"request for another Team", contract4competios.ErrNotFound, func() error {
			_, err := h.service.RequestEntry(h.ctx, contract4competios.RequestEntryCommand{EntryCommandBase: managedBase("rival", teams, "rival-entry", "rival-request", version), Participant: managedTeam("team", "captain")})
			return err
		}},
		{"acceptance for another Team", contract4competios.ErrNotFound, func() error {
			_, err := h.service.AcceptEntry(h.ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: managedBase("rival", teams, "team-entry", "rival-accept", version)})
			return err
		}},
		{"withdrawal of another Team", contract4competios.ErrNotFound, func() error {
			_, err := h.service.WithdrawEntry(h.ctx, contract4competios.WithdrawEntryCommand{EntryCommandBase: managedBase("rival", teams, "team-entry", "rival-withdraw", version)})
			return err
		}},
	})...)
	if unchanged := h.version(teams.ID); unchanged != version {
		h.add("refused commands moved the Team competition from %s to %s", version, unchanged)
	}
	h.validateStored(people.ID)
}

func (h *managedEnrollmentHarness) validateStored(id competios.CompetitionID) {
	competition, err := h.repository.Get(h.ctx, id)
	if err != nil || competition == nil {
		h.add("stored %s validation = %+v, %v", id, competition, err)
		return
	}
	if validationErr := competition.Validate(); validationErr != nil {
		h.add("stored %s validation = %w", id, validationErr)
	}
}
