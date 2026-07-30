package matchupstest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
)

// managedEnrollmentAuthorities is deliberately stateful: every mutation
// reserves authority afresh before a persisted command receipt is replayed,
// while protected reads resolve current authority.
type managedEnrollmentAuthorities struct {
	mu         sync.Mutex
	denied     map[matchupscontract.ActorID]bool
	teams      map[matchupscontract.ActorID]matchups.SpaceID
	rosters    map[matchups.SpaceID][]matchups.RosterMember
	organiser  matchupscontract.ActorID
	acceptedAt func() time.Time
	reservedAt func() time.Time
}

func newManagedEnrollmentAuthorities() *managedEnrollmentAuthorities {
	return &managedEnrollmentAuthorities{
		denied:    make(map[matchupscontract.ActorID]bool),
		teams:     make(map[matchupscontract.ActorID]matchups.SpaceID),
		rosters:   make(map[matchups.SpaceID][]matchups.RosterMember),
		organiser: "organiser",
	}
}

func (a *managedEnrollmentAuthorities) ResolveIndividualEnrollmentIdentity(_ context.Context, caller matchupscontract.CallerContext) (matchups.IndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.allowed(caller.Principal.ActorID) {
		return matchups.IndividualEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return matchups.IndividualEnrollmentIdentity{UserID: "user-" + string(caller.Principal.ActorID), EvidenceID: "individual-" + string(caller.Principal.ActorID)}, nil
}

func (a *managedEnrollmentAuthorities) ReserveIndividualEnrollmentIdentity(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedIndividualEnrollmentIdentity, error) {
	identity, err := a.ResolveIndividualEnrollmentIdentity(ctx, caller)
	if err != nil {
		return matchups.ReservedIndividualEnrollmentIdentity{}, err
	}
	reservation, err := a.reservation(
		request,
		identity.UserID,
		"self",
		identity.EvidenceID,
		matchups.EnrollmentAuthorityIndividualSelf,
		identity.UserID,
	)
	return matchups.ReservedIndividualEnrollmentIdentity{
		IndividualEnrollmentIdentity: identity,
		Reservation:                  reservation,
	}, err
}

func (a *managedEnrollmentAuthorities) ResolveCompetitionOrganiser(_ context.Context, caller matchupscontract.CallerContext, spaceID matchups.SpaceID) (matchups.CompetitionOrganiserIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if caller.Principal.ActorID != a.organiser || !a.allowed(caller.Principal.ActorID) {
		return matchups.CompetitionOrganiserIdentity{}, errors.New("unauthorised")
	}
	return matchups.CompetitionOrganiserIdentity{UserID: "organiser-user", SpaceID: spaceID, Role: "organiser", EvidenceID: "organiser-evidence"}, nil
}

func (a *managedEnrollmentAuthorities) ReserveCompetitionOrganiser(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	spaceID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedCompetitionOrganiserIdentity, error) {
	identity, err := a.ResolveCompetitionOrganiser(ctx, caller, spaceID)
	if err != nil {
		return matchups.ReservedCompetitionOrganiserIdentity{}, err
	}
	reservation, err := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		matchups.EnrollmentAuthorityOrganiser,
		string(spaceID),
	)
	return matchups.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: identity,
		Reservation:                  reservation,
	}, err
}

func (a *managedEnrollmentAuthorities) ResolveTeamEntryProposal(_ context.Context, caller matchupscontract.CallerContext, teamID matchups.SpaceID) (matchups.TeamEnrollmentIdentity, error) {
	return a.teamIdentity(caller, teamID)
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryProposal(
	_ context.Context,
	caller matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEnrollmentIdentity, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return matchups.ReservedTeamEnrollmentIdentity{}, err
	}
	reservation, err := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		matchups.EnrollmentAuthorityTeamProposal,
		string(teamID),
	)
	return matchups.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: identity,
		Reservation:            reservation,
	}, err
}

func (a *managedEnrollmentAuthorities) ResolveTeamEntryManager(_ context.Context, caller matchupscontract.CallerContext, teamID matchups.SpaceID) (matchups.TeamEnrollmentIdentity, error) {
	return a.teamIdentity(caller, teamID)
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryManager(
	_ context.Context,
	caller matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEnrollmentIdentity, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return matchups.ReservedTeamEnrollmentIdentity{}, err
	}
	reservation, err := a.reservation(
		request,
		identity.UserID,
		identity.Role,
		identity.EvidenceID,
		matchups.EnrollmentAuthorityTeamManager,
		string(teamID),
	)
	return matchups.ReservedTeamEnrollmentIdentity{
		TeamEnrollmentIdentity: identity,
		Reservation:            reservation,
	}, err
}

func (a *managedEnrollmentAuthorities) ResolveTeamEntryAcceptance(_ context.Context, caller matchupscontract.CallerContext, teamID matchups.SpaceID, _ []string) (matchups.TeamEntryAcceptance, error) {
	identity, err := a.teamIdentity(caller, teamID)
	if err != nil {
		return matchups.TeamEntryAcceptance{}, err
	}
	a.mu.Lock()
	roster := append([]matchups.RosterMember(nil), a.rosters[teamID]...)
	acceptedAt := a.acceptedAt
	a.mu.Unlock()
	if acceptedAt == nil {
		return matchups.TeamEntryAcceptance{}, errors.New("acceptance clock unavailable")
	}
	return matchups.TeamEntryAcceptance{
		TeamEnrollmentIdentity: identity,
		AcceptedAt:             acceptedAt(),
		Roster:                 roster,
	}, nil
}

func (a *managedEnrollmentAuthorities) ReserveTeamEntryAcceptance(
	ctx context.Context,
	caller matchupscontract.CallerContext,
	teamID matchups.SpaceID,
	selected []string,
	request matchups.EnrollmentAuthorityReservationRequest,
) (matchups.ReservedTeamEntryAcceptance, error) {
	acceptance, err := a.ResolveTeamEntryAcceptance(
		ctx,
		caller,
		teamID,
		selected,
	)
	if err != nil {
		return matchups.ReservedTeamEntryAcceptance{}, err
	}
	reservation, err := a.reservation(
		request,
		acceptance.UserID,
		acceptance.Role,
		acceptance.EvidenceID,
		matchups.EnrollmentAuthorityTeamAcceptance,
		string(teamID),
	)
	return matchups.ReservedTeamEntryAcceptance{
		TeamEntryAcceptance: acceptance,
		Reservation:         reservation,
	}, err
}

func (a *managedEnrollmentAuthorities) reservation(
	request matchups.EnrollmentAuthorityReservationRequest,
	userID, role, evidenceID string,
	decision matchups.EnrollmentAuthorityDecision,
	scopeID string,
) (matchups.EnrollmentAuthorityReservation, error) {
	a.mu.Lock()
	reservedAt := a.reservedAt
	a.mu.Unlock()
	if reservedAt == nil {
		return matchups.EnrollmentAuthorityReservation{},
			errors.New("reservation clock unavailable")
	}
	now := reservedAt()
	return matchups.EnrollmentAuthorityReservation{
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
	}, nil
}

func (a *managedEnrollmentAuthorities) teamIdentity(caller matchupscontract.CallerContext, teamID matchups.SpaceID) (matchups.TeamEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.allowed(caller.Principal.ActorID) || a.teams[caller.Principal.ActorID] != teamID {
		return matchups.TeamEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return matchups.TeamEnrollmentIdentity{UserID: "manager-" + string(caller.Principal.ActorID), TeamSpaceID: teamID, Role: "captain", EvidenceID: "team-" + string(caller.Principal.ActorID)}, nil
}

func (a *managedEnrollmentAuthorities) allowed(actorID matchupscontract.ActorID) bool {
	return actorID != "" && !a.denied[actorID]
}

func (a *managedEnrollmentAuthorities) allowTeam(actorID, teamID string, roster ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.teams[matchupscontract.ActorID(actorID)] = matchups.SpaceID(teamID)
	members := make([]matchups.RosterMember, len(roster))
	for i, member := range roster {
		members[i] = matchups.RosterMember{UserID: member}
	}
	a.rosters[matchups.SpaceID(teamID)] = members
}

func (a *managedEnrollmentAuthorities) deny(actorID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denied[matchupscontract.ActorID(actorID)] = true
}

type managedEnrollmentHarness struct {
	ctx        context.Context
	repository matchups.Repository
	service    *matchups.ManagedEnrollmentApplicationService
	authority  *managedEnrollmentAuthorities
	mu         sync.Mutex
	now        time.Time
	violations []error
}

// CheckManagedEnrollmentApplication proves the M4b application contract
// against persisted repositories. It complements, rather than repeats, M4a's
// open-individual lifecycle coverage.
func CheckManagedEnrollmentApplication(factory RepositoryFactory) []error {
	h := &managedEnrollmentHarness{ctx: context.Background(), repository: factory(), authority: newManagedEnrollmentAuthorities(), now: testTime}
	h.authority.acceptedAt = h.currentTime
	h.authority.reservedAt = h.currentTime
	service, err := matchups.NewManagedEnrollmentApplicationService(h.repository, h.authority, h.authority, h.authority, func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.now = h.now.Add(time.Minute)
		return h.now
	})
	if err != nil {
		return []error{fmt.Errorf("construct managed application: %w", err)}
	}
	h.service = service
	h.individualApprovalAndInvitation()
	h.teamFlowsAndOwnership()
	h.waitlistAndImmutableRoster()
	h.organiserContention()
	return h.violations
}

func (h *managedEnrollmentHarness) currentTime() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *managedEnrollmentHarness) add(format string, args ...any) {
	h.violations = append(h.violations, fmt.Errorf(format, args...))
}

func (h *managedEnrollmentHarness) competition(id string, kind matchups.ParticipantKind, policy matchups.EnrollmentPolicy) *matchups.Competition {
	rosterPolicy := matchups.RosterPolicy{}
	if kind == matchups.ParticipantKindTeam {
		rosterPolicy = matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}
	}
	competition, err := matchups.NewCompetitionFromDraftSubmission(matchups.NewCompetitionInput{
		ID: matchups.CompetitionID(id), Name: "Managed enrolment " + id, OwnerSpaceID: "organiser-space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: kind, Visibility: matchups.VisibilityPublic, EnrollmentPolicy: policy,
		Format: matchups.Format{Kind: matchups.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: rosterPolicy, CreatedAt: testTime,
	}, "submit-"+id)
	if err != nil {
		h.add("construct %s: %v", id, err)
		return nil
	}
	if err := h.repository.Create(h.ctx, competition); err != nil {
		h.add("create %s: %v", id, err)
		return nil
	}
	return competition
}

func managedCaller(actor string) matchupscontract.CallerContext {
	return matchupscontract.CallerContext{Principal: matchupscontract.NewAuthenticatedPrincipal(matchupscontract.ActorID(actor))}
}

func managedBase(actor string, competition *matchups.Competition, entryID, commandID string, version matchupscontract.AggregateVersion) matchupscontract.EntryCommandBase {
	return matchupscontract.EntryCommandBase{Caller: managedCaller(actor), CompetitionID: matchupscontract.CompetitionID(competition.ID), EntryID: matchupscontract.EntryID(entryID), Metadata: matchupscontract.CommandMetadata{CommandID: matchupscontract.CommandID(commandID), ExpectedAggregateVersion: version}}
}

func managedIndividual(actor string) matchupscontract.ParticipantReference {
	return matchupscontract.ParticipantReference{Kind: matchupscontract.ParticipantIndividual, UserID: matchupscontract.UserID("user-" + actor)}
}

func managedTeam(team string, selected ...string) matchupscontract.ParticipantReference {
	members := make([]matchupscontract.UserID, len(selected))
	for i, member := range selected {
		members[i] = matchupscontract.UserID(member)
	}
	return matchupscontract.ParticipantReference{Kind: matchupscontract.ParticipantTeam, TeamSpaceID: matchupscontract.SpaceID(team), SelectedMemberIDs: members}
}

func (h *managedEnrollmentHarness) individualApprovalAndInvitation() {
	approval := h.competition("managed-individual-approval", matchups.ParticipantKindIndividual, matchups.EnrollmentPolicyApprovalRequired)
	if approval == nil {
		return
	}
	requested, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("individual-a", approval, "individual-a", "request-individual-a", "v1"), Participant: managedIndividual("individual-a")})
	if err != nil || requested.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval {
		h.add("individual approval request = %+v, %v", requested, err)
		return
	}
	approvedCommand := matchupscontract.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", approval, "individual-a", "approve-individual-a", requested.Entry.AggregateVersion)}
	approved, err := h.service.ApproveEntry(h.ctx, approvedCommand)
	if err != nil || approved.Entry.State != matchupscontract.EntryEnrolled {
		h.add("individual approval = %+v, %v", approved, err)
		return
	}
	second, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("individual-b", approval, "individual-b", "request-individual-b", approved.Entry.AggregateVersion), Participant: managedIndividual("individual-b")})
	if err != nil {
		h.add("second individual request: %v", err)
		return
	}
	rejected, err := h.service.RejectEntry(h.ctx, matchupscontract.RejectEntryCommand{EntryCommandBase: managedBase("organiser", approval, "individual-b", "reject-individual-b", second.Entry.AggregateVersion)})
	if err != nil || rejected.Entry.State != matchupscontract.EntryRejected {
		h.add("individual rejection = %+v, %v", rejected, err)
		return
	}
	reapplied, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("individual-b", approval, "individual-b", "reapply-individual-b", rejected.Entry.AggregateVersion), Participant: managedIndividual("individual-b")})
	if err != nil || reapplied.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval || len(reapplied.Entry.History) != 3 {
		h.add("individual reapplication = %+v, %v", reapplied, err)
	}
	if self, getErr := h.service.GetEntry(h.ctx, matchupscontract.GetEntryRequest{Caller: managedCaller("individual-a"), CompetitionID: matchupscontract.CompetitionID(approval.ID), EntryID: "individual-a", Purpose: matchupscontract.ProjectionPurposeParticipant}); getErr != nil || self.EntryID != "individual-a" {
		h.add("individual owner projection = %+v, %v", self, getErr)
	}
	if _, getErr := h.service.GetEntry(h.ctx, matchupscontract.GetEntryRequest{Caller: managedCaller("individual-b"), CompetitionID: matchupscontract.CompetitionID(approval.ID), EntryID: "individual-a", Purpose: matchupscontract.ProjectionPurposeParticipant}); !errors.Is(getErr, matchupscontract.ErrNotFound) {
		h.add("other individual projection = %v, want not found", getErr)
	}
	h.authority.deny("organiser")
	if _, replayErr := h.service.ApproveEntry(h.ctx, approvedCommand); !errors.Is(replayErr, matchupscontract.ErrNotFound) {
		h.add("organiser replay after authority loss = %v, want not found", replayErr)
	}
	h.authority.mu.Lock()
	delete(h.authority.denied, "organiser")
	h.authority.mu.Unlock()
	h.validateStored(approval.ID)

	invites := h.competition("managed-individual-invites", matchups.ParticipantKindIndividual, matchups.EnrollmentPolicyApprovalRequired)
	if invites == nil {
		return
	}
	invited, err := h.service.InviteEntry(h.ctx, matchupscontract.InviteEntryCommand{EntryCommandBase: managedBase("organiser", invites, "invite-a", "invite-a", "v1"), Participant: managedIndividual("invitee")})
	if err != nil || invited.Entry.State != matchupscontract.EntryInvited {
		h.add("individual invitation = %+v, %v", invited, err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase("invitee", invites, "invite-a", "accept-invite-a", invited.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != matchupscontract.EntryEnrolled {
		h.add("individual invitation acceptance = %+v, %v", accepted, err)
	}
	otherInvite, err := h.service.InviteEntry(h.ctx, matchupscontract.InviteEntryCommand{EntryCommandBase: managedBase("organiser", invites, "invite-b", "invite-b", accepted.Entry.AggregateVersion), Participant: managedIndividual("invitee-b")})
	if err != nil {
		h.add("second invitation: %v", err)
		return
	}
	revoked, err := h.service.RevokeInvitation(h.ctx, matchupscontract.RevokeInvitationCommand{EntryCommandBase: managedBase("organiser", invites, "invite-b", "revoke-invite-b", otherInvite.Entry.AggregateVersion)})
	if err != nil || revoked.Entry.State != matchupscontract.EntryRejected {
		h.add("invitation revocation = %+v, %v", revoked, err)
	}
	h.validateStored(invites.ID)
}

func (h *managedEnrollmentHarness) teamFlowsAndOwnership() {
	open := h.competition("managed-team-open", matchups.ParticipantKindTeam, matchups.EnrollmentPolicyOpen)
	if open == nil {
		return
	}
	h.authority.allowTeam("open-manager", "open-team", "captain")
	request, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("open-manager", open, "open-entry", "open-request", "v1"), Participant: managedTeam("open-team", "captain")})
	if err != nil || request.Entry.State != matchupscontract.EntryAwaitingTeamAcceptance {
		h.add("open team request = %+v, %v", request, err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase("open-manager", open, "open-entry", "open-accept", request.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != matchupscontract.EntryEnrolled {
		h.add("team of one acceptance = %+v, %v", accepted, err)
	}
	h.validateStored(open.ID)

	approval := h.competition("managed-team-approval", matchups.ParticipantKindTeam, matchups.EnrollmentPolicyApprovalRequired)
	if approval == nil {
		return
	}
	h.authority.allowTeam("team-a-manager", "team-a", "a")
	h.authority.allowTeam("team-b-manager", "team-b", "b")
	a := h.requestAndAcceptTeam(approval, "team-a-manager", "team-a", "team-a-entry", "a", "team-a")
	if a.EntryID == "" {
		return
	}
	queue, queueErr := h.service.GetCompetition(h.ctx, matchupscontract.GetCompetitionRequest{Caller: managedCaller("organiser"), CompetitionID: matchupscontract.CompetitionID(approval.ID), Purpose: matchupscontract.ProjectionPurposeOrganiser})
	if queueErr != nil || len(queue.ApprovalQueue) != 1 ||
		queue.ApprovalQueue[0].EntryID != a.EntryID ||
		len(queue.ApprovalQueue[0].History) != 0 ||
		queue.ApprovalQueue[0].InvitationID != "" ||
		len(queue.Entries) != 0 {
		h.add("minimal organiser queue = %+v, %v", queue, queueErr)
	}
	if _, getErr := h.service.GetEntry(h.ctx, matchupscontract.GetEntryRequest{Caller: managedCaller("team-b-manager"), CompetitionID: matchupscontract.CompetitionID(approval.ID), EntryID: a.EntryID, Purpose: matchupscontract.ProjectionPurposeTeamManager}); !errors.Is(getErr, matchupscontract.ErrNotFound) {
		h.add("unrelated team projection = %v, want not found", getErr)
	}
	if managed, getErr := h.service.GetEntry(h.ctx, matchupscontract.GetEntryRequest{Caller: managedCaller("team-a-manager"), CompetitionID: matchupscontract.CompetitionID(approval.ID), EntryID: a.EntryID, Purpose: matchupscontract.ProjectionPurposeTeamManager}); getErr != nil || managed.EntryID != a.EntryID {
		h.add("team manager projection = %+v, %v", managed, getErr)
	}
	approved, err := h.service.ApproveEntry(h.ctx, matchupscontract.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", approval, string(a.EntryID), "approve-team-a", a.AggregateVersion)})
	if err != nil || approved.Entry.State != matchupscontract.EntryEnrolled {
		h.add("team approval = %+v, %v", approved, err)
		return
	}
	b := h.requestAndAcceptTeam(approval, "team-b-manager", "team-b", "team-b-entry", "b", "team-b")
	if b.EntryID == "" {
		return
	}
	rejected, err := h.service.RejectEntry(h.ctx, matchupscontract.RejectEntryCommand{EntryCommandBase: managedBase("organiser", approval, string(b.EntryID), "reject-team-b", b.AggregateVersion)})
	if err != nil || rejected.Entry.State != matchupscontract.EntryRejected {
		h.add("team rejection = %+v, %v", rejected, err)
	}
	h.authority.allowTeam("team-c-manager", "team-c", "c")
	invitedTeam, err := h.service.InviteEntry(
		h.ctx,
		matchupscontract.InviteEntryCommand{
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
		matchupscontract.AcceptEntryCommand{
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
			matchupscontract.EntryAwaitingOrganiserApproval {
		h.add("accepted Team invitation = %+v, %v", acceptedTeam, err)
		return
	}
	invitationQueue, queueErr := h.service.GetCompetition(
		h.ctx,
		matchupscontract.GetCompetitionRequest{
			Caller:        managedCaller("organiser"),
			CompetitionID: matchupscontract.CompetitionID(approval.ID),
			Purpose:       matchupscontract.ProjectionPurposeOrganiser,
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
		matchupscontract.ApproveEntryCommand{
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
		approvedInvitation.Entry.State != matchupscontract.EntryEnrolled {
		h.add("approved Team invitation = %+v, %v", approvedInvitation, err)
	}
	public, publicErr := h.service.GetCompetition(h.ctx, matchupscontract.GetCompetitionRequest{Caller: matchupscontract.CallerContext{Principal: matchupscontract.NewAnonymousPrincipal()}, CompetitionID: matchupscontract.CompetitionID(approval.ID), Purpose: matchupscontract.ProjectionPurposePublic})
	if publicErr != nil || public.EnrolledCount != 2 || len(public.Entries) != 0 || len(public.ApprovalQueue) != 0 || public.Waitlist != nil {
		h.add("redacted managed public projection = %+v, %v", public, publicErr)
	}
	h.validateStored(approval.ID)

	inviteOnly := h.competition("managed-team-invite-only", matchups.ParticipantKindTeam, matchups.EnrollmentPolicyInviteOnly)
	if inviteOnly == nil {
		return
	}
	h.authority.allowTeam("invite-manager", "invite-team", "captain")
	if _, requestErr := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("invite-manager", inviteOnly, "direct-entry", "direct-request", "v1"), Participant: managedTeam("invite-team", "captain")}); !errors.Is(requestErr, matchupscontract.ErrInvalidTransition) {
		h.add("invite-only direct team request = %v, want invalid transition", requestErr)
	}
	invited, err := h.service.InviteEntry(h.ctx, matchupscontract.InviteEntryCommand{EntryCommandBase: managedBase("organiser", inviteOnly, "invite-team-entry", "invite-team", "v1"), Participant: managedTeam("invite-team", "captain")})
	if err != nil || invited.Entry.State != matchupscontract.EntryAwaitingTeamAcceptance {
		h.add("invite-only team invitation = %+v, %v", invited, err)
		return
	}
	acceptedInvite, err := h.service.AcceptEntry(h.ctx, matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase("invite-manager", inviteOnly, "invite-team-entry", "accept-invite-team", invited.Entry.AggregateVersion)})
	if err != nil || acceptedInvite.Entry.State != matchupscontract.EntryEnrolled {
		h.add("invite-only team acceptance = %+v, %v", acceptedInvite, err)
	}
	h.validateStored(inviteOnly.ID)
}

func (h *managedEnrollmentHarness) requestAndAcceptTeam(competition *matchups.Competition, actor, team, entry string, selected string, prefix string) matchupscontract.EntryProjection {
	requested, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase(actor, competition, entry, prefix+"-request", h.version(competition.ID)), Participant: managedTeam(team, selected)})
	if err != nil {
		h.add("%s request: %v", prefix, err)
		return matchupscontract.EntryProjection{}
	}
	accepted, err := h.service.AcceptEntry(h.ctx, matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase(actor, competition, entry, prefix+"-accept", requested.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != matchupscontract.EntryAwaitingOrganiserApproval {
		h.add("%s acceptance = %+v, %v", prefix, accepted, err)
		return matchupscontract.EntryProjection{}
	}
	return accepted.Entry
}

func (h *managedEnrollmentHarness) version(id matchups.CompetitionID) matchupscontract.AggregateVersion {
	competition, err := h.repository.Get(h.ctx, id)
	if err != nil {
		h.add("get %s version: %v", id, err)
		return ""
	}
	return matchupscontract.AggregateVersion(fmt.Sprintf("v%d", competition.Version))
}

func (h *managedEnrollmentHarness) waitlistAndImmutableRoster() {
	canonical := h.competition("managed-canonical-roster", matchups.ParticipantKindTeam, matchups.EnrollmentPolicyOpen)
	if canonical == nil {
		return
	}
	h.authority.allowTeam("canonical-manager", "canonical-team", "member-b", "member-a")
	requested, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("canonical-manager", canonical, "canonical-entry", "canonical-request", "v1"), Participant: managedTeam("canonical-team", "member-b", "member-a")})
	if err != nil {
		h.add("canonical team request: %v", err)
		return
	}
	accepted, err := h.service.AcceptEntry(h.ctx, matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase("canonical-manager", canonical, "canonical-entry", "canonical-accept", requested.Entry.AggregateVersion)})
	if err != nil || accepted.Entry.State != matchupscontract.EntryEnrolled {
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

	waitlist := h.competition("managed-team-waitlist", matchups.ParticipantKindTeam, matchups.EnrollmentPolicyOpen)
	if waitlist == nil {
		return
	}
	acceptedEntries := make([]matchupscontract.EntryProjection, 4)
	acceptCommands := make([]matchupscontract.AcceptEntryCommand, 4)
	version := matchupscontract.AggregateVersion("v1")
	for i := 0; i < 4; i++ {
		actor, team, entry := fmt.Sprintf("wait-manager-%d", i+1), fmt.Sprintf("wait-team-%d", i+1), fmt.Sprintf("wait-entry-%d", i+1)
		h.authority.allowTeam(actor, team, fmt.Sprintf("member-%d", i+1))
		requested, requestErr := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase(actor, waitlist, entry, "wait-request-"+fmt.Sprint(i+1), version), Participant: managedTeam(team, fmt.Sprintf("member-%d", i+1))})
		if requestErr != nil {
			h.add("waitlist request %d: %v", i+1, requestErr)
			return
		}
		acceptCommands[i] = matchupscontract.AcceptEntryCommand{EntryCommandBase: managedBase(actor, waitlist, entry, "wait-accept-"+fmt.Sprint(i+1), requested.Entry.AggregateVersion)}
		outcome, acceptErr := h.service.AcceptEntry(h.ctx, acceptCommands[i])
		if acceptErr != nil {
			h.add("waitlist accept %d: %v", i+1, acceptErr)
			return
		}
		acceptedEntries[i], version = outcome.Entry, outcome.Entry.AggregateVersion
	}
	if acceptedEntries[2].State != matchupscontract.EntryWaitlisted || acceptedEntries[2].WaitlistPosition != 1 || acceptedEntries[3].State != matchupscontract.EntryWaitlisted || acceptedEntries[3].WaitlistPosition != 2 {
		h.add("initial managed waitlist = %+v", acceptedEntries)
	}
	withdrawThird, err := h.service.WithdrawEntry(h.ctx, matchupscontract.WithdrawEntryCommand{EntryCommandBase: managedBase("wait-manager-3", waitlist, "wait-entry-3", "withdraw-wait-3", version)})
	if err != nil {
		h.add("withdraw first waitlisted team: %v", err)
		return
	}
	replayed, err := h.service.AcceptEntry(h.ctx, acceptCommands[3])
	if err != nil || !replayed.Replayed || replayed.Entry.WaitlistPosition != 2 {
		h.add("waitlist replay preserves receipt position = %+v, %v", replayed, err)
	}
	withdrawFirst, err := h.service.WithdrawEntry(h.ctx, matchupscontract.WithdrawEntryCommand{EntryCommandBase: managedBase("wait-manager-1", waitlist, "wait-entry-1", "withdraw-wait-1", withdrawThird.Entry.AggregateVersion)})
	if err != nil || withdrawFirst.Entry.State != matchupscontract.EntryWithdrawn {
		h.add("waitlist promotion withdrawal = %+v, %v", withdrawFirst, err)
		return
	}
	promoted, getErr := h.service.GetEntry(h.ctx, matchupscontract.GetEntryRequest{Caller: managedCaller("wait-manager-4"), CompetitionID: matchupscontract.CompetitionID(waitlist.ID), EntryID: "wait-entry-4", Purpose: matchupscontract.ProjectionPurposeTeamManager})
	if getErr != nil || promoted.State != matchupscontract.EntryEnrolled {
		h.add("promoted team = %+v, %v", promoted, getErr)
	}
	h.validateStored(waitlist.ID)
}

func (h *managedEnrollmentHarness) organiserContention() {
	competition := h.competition("managed-organiser-contention", matchups.ParticipantKindIndividual, matchups.EnrollmentPolicyApprovalRequired)
	if competition == nil {
		return
	}
	requested, err := h.service.RequestEntry(h.ctx, matchupscontract.RequestEntryCommand{EntryCommandBase: managedBase("racer", competition, "racer-entry", "racer-request", "v1"), Participant: managedIndividual("racer")})
	if err != nil {
		h.add("contention request: %v", err)
		return
	}
	commands := []func() error{
		func() error {
			_, err := h.service.ApproveEntry(h.ctx, matchupscontract.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", "race-approve", requested.Entry.AggregateVersion)})
			return err
		},
		func() error {
			_, err := h.service.RejectEntry(h.ctx, matchupscontract.RejectEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", "race-reject", requested.Entry.AggregateVersion)})
			return err
		},
	}
	errs := make(chan error, len(commands))
	var wait sync.WaitGroup
	for _, command := range commands {
		wait.Add(1)
		go func(run func() error) { defer wait.Done(); errs <- run() }(command)
	}
	wait.Wait()
	close(errs)
	successes, stale := 0, 0
	for err := range errs {
		if err == nil {
			successes++
		} else if errors.Is(err, matchupscontract.ErrStaleVersion) {
			stale++
		} else {
			h.add("concurrent organiser decision: %v", err)
		}
	}
	if successes != 1 || stale != 1 {
		h.add("concurrent organiser decisions = %d success, %d stale; want 1/1", successes, stale)
	}
	stored, getErr := h.repository.Get(h.ctx, competition.ID)
	if getErr != nil {
		h.add("read organiser contention receipt: %v", getErr)
		return
	}
	conflictID := "race-approve"
	conflict := func() error {
		_, err := h.service.RejectEntry(h.ctx, matchupscontract.RejectEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", conflictID, requested.Entry.AggregateVersion)})
		return err
	}
	if _, approved := stored.ProcessedCommands["race-approve"]; !approved {
		conflictID = "race-reject"
		conflict = func() error {
			_, err := h.service.ApproveEntry(h.ctx, matchupscontract.ApproveEntryCommand{EntryCommandBase: managedBase("organiser", competition, "racer-entry", conflictID, requested.Entry.AggregateVersion)})
			return err
		}
	}
	if conflictErr := conflict(); !errors.Is(conflictErr, matchupscontract.ErrCommandConflict) {
		h.add("organiser command action conflict = %v, want conflict", conflictErr)
	}
	h.validateStored(competition.ID)
}

func (h *managedEnrollmentHarness) validateStored(id matchups.CompetitionID) {
	competition, err := h.repository.Get(h.ctx, id)
	if err != nil || competition == nil {
		h.add("stored %s validation = %+v, %v", id, competition, err)
		return
	}
	if validationErr := competition.Validate(); validationErr != nil {
		h.add("stored %s validation = %v", id, validationErr)
	}
}
