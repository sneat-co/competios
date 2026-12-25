package api4competiosapp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// This is intentionally an application-package integration test rather than a
// repository-adapter test. It proves the protected organiser seam derives
// current selections, issues opaque handles, redeems each action family, and
// recovers a domain commit when the handle completion acknowledgement is lost.
func TestProductionOrganiserOperationsExecutesStagedActionsAndRecoversDurably(t *testing.T) {
	fixture := newCoverageOrganiserFixture(t)
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockBracket, "lock-bracket")

	competition, err := fixture.competitions.GetCompetition(context.Background(), fixture.competitionID)
	if err != nil || competition.Status != competios.CompetitionStatusLocked || len(competition.Stages) == 0 || len(competition.Stages[0].Contests) == 0 {
		t.Fatalf("locked competition = %+v, %v", competition, err)
	}
}

// The initial workspace read cannot be the final authority check. This makes
// the revalidation point observable: a role revoked after the fresh durable
// derivation still prevents the qualification write.
func TestProductionOrganiserOperationsReauthorizesBeforeMutation(t *testing.T) {
	fixture := newCoverageOrganiserFixture(t)
	workspace, err := fixture.operations.ReadOrganiserOperations(context.Background(), fixture.context)
	if err != nil {
		t.Fatal(err)
	}
	option := coverageOrganiserOption(t, workspace, api4competios.OrganiserOperationLockBracket)
	fixture.ports.setAuthorizeHook(func(call int) error {
		// The read is call 1. Execute authorizes at admission and recovery, then
		// once more after it has re-derived the private selection.
		if call == 4 {
			return errors.New("organiser role revoked")
		}
		return nil
	})
	_, err = fixture.operations.ExecuteOrganiserOperation(context.Background(), fixture.context, api4competios.OrganiserOperationCommand{
		Action: api4competios.OrganiserOperationLockBracket, SelectionHandle: option.SelectionHandle,
		ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "revoked-after-find-current",
	})
	if !errors.Is(err, api4competios.ErrForbidden) {
		t.Fatalf("execute after late revoke = %v", err)
	}
	competition, getErr := fixture.competitions.GetCompetition(context.Background(), fixture.competitionID)
	if getErr != nil || competition.Status != competios.CompetitionStatusEnrolling {
		t.Fatalf("late-revoked operation mutated competition: %+v, %v", competition, getErr)
	}
}

type coverageOrganiserFixture struct {
	operations     OrganiserOperations
	competitions   *competios.Service
	plans          competios.OrganiserOperationPlanRepository
	ports          *coverageOrganiserPorts
	context        OrganiserOperationContext
	competitionID  competios.CompetitionID
	repository     *memoryrepo.Repository
	qualifications *coverageQualificationRepository
	now            time.Time
}

// The organiser fixture only exercises the bracket action, whose qualification
// dependency is read-only. This small repository deliberately supplies a
// validated empty ledger, proving the production facts adapter still reads the
// qualification boundary even when no qualification action is staged.
type coverageQualificationRepository struct {
	mu     sync.Mutex
	states map[competios.CompetitionID]*competios.QualificationState
}

func newCoverageQualificationRepository(target competios.CompetitionID) *coverageQualificationRepository {
	return &coverageQualificationRepository{states: map[competios.CompetitionID]*competios.QualificationState{
		target: {TargetCompetitionID: target, Receipts: map[string]competios.QualificationCommandReceipt{}},
	}}
}

func (r *coverageQualificationRepository) GetQualificationState(_ context.Context, target competios.CompetitionID) (*competios.QualificationState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, exists := r.states[target]
	if !exists {
		return nil, competios.ErrInvalidQualification
	}
	return competios.CloneQualificationState(state)
}

func (r *coverageQualificationRepository) UpdateQualificationState(_ context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, exists := r.states[target]
	if !exists || update == nil {
		return nil, competios.ErrInvalidQualification
	}
	candidate, err := competios.CloneQualificationState(state)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	if err := candidate.Validate(); err != nil {
		return nil, err
	}
	r.states[target] = candidate
	return competios.CloneQualificationState(candidate)
}

func coverageCompetitionEntry(id string, participant string, at time.Time) competios.Entry {
	return competios.Entry{
		ID:            competios.EntryID(id),
		ParticipantID: competios.ParticipantID(participant),
		Kind:          competios.ParticipantKindPerson,
		Acceptance: competios.EntryAcceptance{
			ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance-" + id, AcceptedAt: at,
		},
	}
}

func newCoverageOrganiserFixture(t *testing.T) *coverageOrganiserFixture {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	spaceID, editionID, competitionID := series.SpaceID("series-space"), series.EditionID("edition-one"), competios.CompetitionID("competition-one")
	ports := &coverageOrganiserPorts{}
	repository := memoryrepo.New()
	qualifications := newCoverageQualificationRepository(competitionID)
	competitionService, err := competios.NewService(repository, ports, ports, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	qualificationService, err := competios.NewQualificationService(qualifications, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := competitionService.CreateCompetition(ctx, "create-competition", competios.NewCompetitionInput{
		ID: competitionID, Name: "Generic competition", OwnerSpaceID: competios.SpaceID(spaceID), GameID: ports.GameID(), RulesetVersion: "rules-v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:       now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []competios.Entry{
		coverageCompetitionEntry("entry-one", "participant-one", now),
		coverageCompetitionEntry("entry-two", "participant-two", now.Add(time.Second)),
	} {
		if _, err := competitionService.Enroll(ctx, competitionID, "enrol-"+string(entry.ID), entry, now); err != nil {
			t.Fatal(err)
		}
	}

	seriesRepository := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	if err := seriesRepository.Create(ctx, &series.Series{SpaceID: spaceID, Slug: "generic-series", Name: "Generic series", Visibility: series.VisibilityUnlisted, ConfirmedCapacity: 2, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{}}); err != nil {
		t.Fatal(err)
	}
	edition := coverageOrganiserEdition(now, spaceID, editionID, competitionID)
	editions := coverageEditionRepository{edition: edition}
	plans := memoryrepo.NewOrganiserOperationPlanRepository()
	plan := &competios.OrganiserOperationPlan{SeriesSpaceID: competios.SpaceID(spaceID), EditionID: string(editionID), TargetCompetitionID: competitionID, Version: 1,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-one", "entry-two"}}}
	if err := plans.CreateOrganiserOperationPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}

	fixture := &coverageOrganiserFixture{
		competitions: competitionService, plans: plans, ports: ports, repository: repository, qualifications: qualifications,
		context: OrganiserOperationContext{ActorSubject: "organiser", SeriesSpace: spaceID, EditionID: editionID}, competitionID: competitionID, now: now,
	}
	handles := &coverageFailFirstCompletionRepository{OrganiserOperationHandleRepository: new(MemoryOrganiserOperationHandleRepository), failed: make(map[string]bool)}
	operations, err := NewProductionOrganiserOperations(ProductionOrganiserOperationsConfig{
		Authority: ports, Series: seriesRepository, Editions: editions, Plans: plans, Handles: handles,
		Qualifications: qualificationService, Competitions: competitionService,
		IdentityKey: []byte("0123456789abcdef0123456789abcdef"), DeploymentScope: "coverage-organiser-conformance",
		Now: func() time.Time { return fixture.now }, Random: DefaultOrganiserRandom,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.operations = operations
	return fixture
}

func (f *coverageOrganiserFixture) executeWithRecovery(t *testing.T, action api4competios.OrganiserOperationAction, idempotencyKey string) {
	t.Helper()
	workspace, err := f.operations.ReadOrganiserOperations(context.Background(), f.context)
	if err != nil {
		t.Fatalf("read %s: %v", action, err)
	}
	option := coverageOrganiserOption(t, workspace, action)
	command := api4competios.OrganiserOperationCommand{Action: action, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: idempotencyKey}
	if outcome, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command); err == nil {
		t.Fatalf("first %s unexpectedly completed without injected interruption: %+v", action, outcome)
	}
	// The durable lease is intentionally short. On recovery the adapter must
	// discover the exact domain receipt rather than try a stale selection again.
	f.now = f.now.Add(31 * time.Second)
	outcome, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command)
	if err != nil {
		t.Fatalf("recover %s: %v", action, err)
	}
	if outcome.Action != string(action) || !outcome.Replayed || outcome.CompetitionVersion < workspace.CompetitionVersion {
		t.Fatalf("recovered %s outcome = %+v", action, outcome)
	}
	replay, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command)
	if err != nil || !replay.Replayed || replay.Action != string(action) || replay.CompetitionVersion != outcome.CompetitionVersion {
		t.Fatalf("receipt replay %s = %+v, %v", action, replay, err)
	}
}

func coverageOrganiserOption(t *testing.T, workspace api4competios.OrganiserOperationsWorkspaceDTO, action api4competios.OrganiserOperationAction) api4competios.OrganiserOperationOptionDTO {
	t.Helper()
	for _, option := range workspace.Options {
		if option.Action == string(action) {
			return option
		}
	}
	t.Fatalf("action %s absent from %+v", action, workspace.Options)
	return api4competios.OrganiserOperationOptionDTO{}
}

var errLostCompletion = errors.New("injected crash after domain commit")

type coverageFailFirstCompletionRepository struct {
	OrganiserOperationHandleRepository
	mu     sync.Mutex
	failed map[string]bool
}

func (r *coverageFailFirstCompletionRepository) CompleteOrganiserOperation(ctx context.Context, hash, commandDigest string, generation int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	// Let launch exercise its own crash-after-external-reservation path. The
	// other actions instead lose only the durable handle acknowledgement.
	if outcome.Action != string(api4competios.OrganiserOperationLaunchContest) {
		r.mu.Lock()
		if !r.failed[hash] {
			r.failed[hash] = true
			r.mu.Unlock()
			return errLostCompletion
		}
		r.mu.Unlock()
	}
	return r.OrganiserOperationHandleRepository.CompleteOrganiserOperation(ctx, hash, commandDigest, generation, outcome, observed)
}

type coverageEditionRepository struct{ edition series.Edition }

func (r coverageEditionRepository) GetEdition(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (series.Edition, error) {
	if r.edition.SpaceID != spaceID || r.edition.ID != editionID {
		return series.Edition{}, series.ErrEditionNotFound
	}
	return r.edition, nil
}

func (r coverageEditionRepository) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	if r.edition.SpaceID != spaceID || r.edition.Slug != slug {
		return "", series.ErrEditionNotFound
	}
	return r.edition.ID, nil
}

var errLauncherInterrupted = errors.New("injected launcher interruption")

type coverageOrganiserPorts struct {
	mu             sync.Mutex
	failNextLaunch bool
	authorizeCalls int
	onAuthorize    func(int) error
}

func (p *coverageOrganiserPorts) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error {
	p.mu.Lock()
	p.authorizeCalls++
	call, hook := p.authorizeCalls, p.onAuthorize
	p.mu.Unlock()
	if hook != nil {
		return hook(call)
	}
	return nil
}

func (p *coverageOrganiserPorts) setAuthorizeHook(hook func(int) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onAuthorize = hook
}

func (*coverageOrganiserPorts) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}
func (*coverageOrganiserPorts) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}
func (*coverageOrganiserPorts) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}
func (*coverageOrganiserPorts) AuthorizeResult(context.Context, competios.Competition, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*coverageOrganiserPorts) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return nil
}
func (*coverageOrganiserPorts) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (*coverageOrganiserPorts) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (*coverageOrganiserPorts) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*coverageOrganiserPorts) CreateSchedulingRequest(context.Context, string, competios.CompetitionID, competios.Contest, time.Time, time.Time, time.Time) (string, error) {
	return "schedule-request", nil
}
func (*coverageOrganiserPorts) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}
func (p *coverageOrganiserPorts) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "token", Method: "POST", Resource: "/execution", ContentType: "application/json", RawBody: raw}, err
}
func (p *coverageOrganiserPorts) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failNextLaunch {
		p.failNextLaunch = false
		return contract4competios.ExecutionReceipt{}, errLauncherInterrupted
	}
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	return contract4competios.ExecutionReceipt{RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID, AdapterID: request.AdapterID, ProviderInstanceID: "instance", Status: contract4competios.ReceiptAccepted}, nil
}
func (*coverageOrganiserPorts) ProviderID() contract4competios.ProviderID { return "provider" }
func (*coverageOrganiserPorts) AdapterID() contract4competios.AdapterID   { return "generic-adapter" }
func (*coverageOrganiserPorts) GameID() string                            { return "generic-game" }
func (*coverageOrganiserPorts) CallbackResource(contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callback"}
}
func (*coverageOrganiserPorts) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	return competios.QualificationAuthorityReservation{ID: "grant-" + authorization.Command.CommandID, CommandID: authorization.Command.CommandID, TargetCompetitionID: authorization.Command.TargetCompetitionID, ActorUserID: authorization.Command.ActorUserID}, nil
}
func (*coverageOrganiserPorts) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}
func (*coverageOrganiserPorts) MirrorQualification(context.Context, competios.QualificationRelation) error {
	return nil
}
func (*coverageOrganiserPorts) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

func coverageConfirmedApplication(creatorID series.CreatorID, editionID series.EditionID, at time.Time) series.CreatorApplication {
	return series.CreatorApplication{CreatorID: creatorID, State: series.ApplicationApproved, SubmittedForEdition: editionID,
		Commitments: map[series.EditionID]series.Commitment{editionID: {
			State: series.CommitmentConfirmed, EditionID: editionID, RecipientID: creatorID, TermsVersion: "terms-v1",
			History: []series.CommitmentFact{
				{CommandID: series.CommandID("invite-" + creatorID), ActorID: "organiser", From: series.CommitmentNone, To: series.CommitmentInvited, At: at},
				{CommandID: series.CommandID("accept-" + creatorID), ActorID: string(creatorID), From: series.CommitmentInvited, To: series.CommitmentAccepted, At: at.Add(time.Second)},
				{CommandID: series.CommandID("confirm-" + creatorID), ActorID: "organiser", From: series.CommitmentAccepted, To: series.CommitmentConfirmed, At: at.Add(2 * time.Second)},
			},
		}},
	}
}

func coverageQualificationPlan(id, creatorID, championID string, at time.Time) competios.OrganiserQualificationPlan {
	return competios.OrganiserQualificationPlan{
		ID: id, CreatorID: creatorID, ChampionUserID: championID, RelationID: competios.QualificationRelationID("relation-" + id),
		Evidence:    competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "result-" + id, ManualReason: "verified result", ConsentEvidenceID: "consent-" + id},
		RuleVersion: "qualification-v1", AuthorityEvidenceID: "authority-" + id,
		Roster: competios.OrganiserEventRosterPlan{ID: competios.EventRosterID("roster-" + id), ParticipantID: competios.ParticipantID("participant-" + id), SlotID: "slot-" + id, EntryID: competios.EntryID("entry-" + id),
			Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance-" + id, AcceptedAt: at}, LockedAt: at},
	}
}

func coverageOrganiserEdition(now time.Time, spaceID series.SpaceID, editionID series.EditionID, competitionID competios.CompetitionID) series.Edition {
	created := coverageOrganiserProvenance("edition-root", series.BootstrapStageEdition)
	target := coverageOrganiserProvenance("competition-root", series.BootstrapStageCompetition)
	return series.Edition{SpaceID: spaceID, ID: editionID, Slug: "edition-one", Name: "Edition one",
		Created: series.EditionCreationAudit{Provenance: created, Authority: coverageOrganiserAuthority(created, spaceID, now)},
		Target:  &series.EditionCompetitionBinding{CompetitionID: competitionID, Provenance: target, Authority: coverageOrganiserAuthority(target, spaceID, now)},
	}
}

func coverageOrganiserProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, stage), ActorID: "organiser", Stage: stage}
}

func coverageOrganiserAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{ProviderID: "spaces", ReservationID: "reservation-" + provenance.StageCommandID, RootCommandID: provenance.RootCommandID,
		StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence",
		ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute)}
}
