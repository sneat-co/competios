package dal4competios

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestProductionOrganiserOperationsActionFamilyAndRecovery(t *testing.T) {
	t.Parallel()
	for _, adapter := range []struct {
		name    string
		handles func() api4competiosapp.OrganiserOperationHandleRepository
	}{
		{name: "memory-handles", handles: func() api4competiosapp.OrganiserOperationHandleRepository {
			return new(api4competiosapp.MemoryOrganiserOperationHandleRepository)
		}},
		{name: "dal-handles", handles: func() api4competiosapp.OrganiserOperationHandleRepository {
			return NewOrganiserOperationsRepository(sneatcoretesting.NewInMemoryTestDB())
		}},
	} {
		t.Run(adapter.name, func(t *testing.T) {
			runProductionOrganiserOperationsActionFamilyAndRecovery(t, adapter.handles())
		})
	}
}

func runProductionOrganiserOperationsActionFamilyAndRecovery(t *testing.T, handles api4competiosapp.OrganiserOperationHandleRepository) {
	t.Helper()
	fixture := newOrganiserActionFixture(t, handles)

	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-two")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "roster-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "roster-two")

	if _, err := fixture.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(fixture.operationContext.SeriesSpace), string(fixture.operationContext.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		candidate := plan.Qualifications[0]
		candidate.ChampionUserID = "champion-one-corrected"
		candidate.RelationID = "relation-one-corrected"
		candidate.Roster.ID = "roster-one-corrected"
		candidate.Evidence = competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "result-one-corrected", ManualReason: "verified correction", ConsentEvidenceID: "consent-one-corrected"}
		candidate.AuthorityEvidenceID = "authority-one-corrected"
		candidate.Correction = &competios.OrganiserRosterCorrectionPlan{SupersedesRelationID: "relation-one", SupersededRosterID: "roster-one", Reason: "verified correction"}
		plan.Qualifications[0] = candidate
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationCorrectQualifiedRoster, "correct-one")

	if _, err := fixture.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(fixture.operationContext.SeriesSpace), string(fixture.operationContext.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		plan.Seeding = &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-one", "entry-two"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockBracket, "lock-bracket")

	competition, err := fixture.competitions.GetCompetition(context.Background(), fixture.competitionID)
	if err != nil || len(competition.Stages) == 0 || len(competition.Stages[0].Contests) == 0 {
		t.Fatalf("locked competition = %+v, %v", competition, err)
	}
	contest := competition.Stages[0].Contests[0]
	windowStartsAt := fixture.now.Add(24 * time.Hour)
	windowEndsAt := fixture.now.Add(7 * 24 * time.Hour)
	deadlineAt := fixture.now.Add(3 * 24 * time.Hour)
	startsAt := fixture.now.Add(4 * 24 * time.Hour)
	if _, err := fixture.competitions.RequestScheduling(context.Background(), fixture.competitionID, "request-schedule", contest.ID, windowStartsAt, windowEndsAt, deadlineAt, fixture.now); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.competitions.ConfirmSchedule(context.Background(), fixture.competitionID, "confirm-schedule", contest.ID, startsAt, fixture.now); err != nil {
		t.Fatal(err)
	}
	competition, err = fixture.competitions.GetCompetition(context.Background(), fixture.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	contest = competition.Stages[0].Contests[0]
	lineups := make([]competios.LineupSnapshot, 0, len(contest.Slots))
	for _, slot := range contest.Slots {
		entry := organiserFixtureEntry(competition, slot.EntryID)
		if entry == nil {
			t.Fatalf("slot %s has no entry", slot.EntryID)
		}
		lineups = append(lineups, competios.LineupSnapshot{EntryID: entry.ID, Members: append([]competios.RosterMember(nil), entry.Roster...)})
	}
	if _, err := fixture.competitions.LockLineups(context.Background(), fixture.competitionID, "lock-lineups", contest.ID, lineups, fixture.now); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(fixture.operationContext.SeriesSpace), string(fixture.operationContext.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		plan.ContestLaunches = []competios.OrganiserContestLaunchPlan{{ContestID: contest.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fixture.ports.failNextLaunch = true
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLaunchContest, "launch-contest")

	competition, err = fixture.competitions.GetCompetition(context.Background(), fixture.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	contest = competition.Stages[0].Contests[0]
	if contest.ExecutionBinding == nil || contest.PendingExecution != nil || contest.ExecutionBinding.Request.CommandID == "" {
		t.Fatalf("terminal launch state = binding %+v, pending %+v", contest.ExecutionBinding, contest.PendingExecution)
	}
}

func TestProductionOrganiserOperationsReauthorizesAfterFreshDerivation(t *testing.T) {
	t.Parallel()
	fixture := newOrganiserActionFixture(t, new(api4competiosapp.MemoryOrganiserOperationHandleRepository))
	workspace, err := fixture.operations.ReadOrganiserOperations(context.Background(), fixture.operationContext)
	if err != nil {
		t.Fatal(err)
	}
	option := organiserOption(t, workspace, api4competios.OrganiserOperationQualifyChampion)
	// Read used call 1. Execute performs pre-admission (2), recovery (3), then
	// this final check after findCurrent (4). Revocation at that last boundary
	// must prevent the qualification write.
	fixture.ports.setOrganiserAuthorizeHook(func(call int) error {
		if call == 4 {
			return errors.New("organiser role revoked")
		}
		return nil
	})
	_, err = fixture.operations.ExecuteOrganiserOperation(context.Background(), fixture.operationContext, api4competios.OrganiserOperationCommand{
		Action: api4competios.OrganiserOperationQualifyChampion, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "revoked-after-find-current",
	})
	if !errors.Is(err, api4competios.ErrForbidden) {
		t.Fatalf("execute after late revoke = %v", err)
	}
	state, stateErr := fixture.qualificationState()
	if stateErr != nil || len(state.Relations) != 0 {
		t.Fatalf("late-revoked operation committed qualification: %+v, %v", state, stateErr)
	}
}

func TestProductionOrganiserOperationsFencesCompetitionVersionInsideMutation(t *testing.T) {
	t.Parallel()
	fixture := newOrganiserActionFixture(t, new(api4competiosapp.MemoryOrganiserOperationHandleRepository))
	workspace, err := fixture.operations.ReadOrganiserOperations(context.Background(), fixture.operationContext)
	if err != nil {
		t.Fatal(err)
	}
	option := organiserOption(t, workspace, api4competios.OrganiserOperationQualifyChampion)
	fixture.ports.setQualificationEvidenceHook(func() error {
		// Evidence verification runs after the organiser's final authorization
		// has returned and before the ledger mutation begins. Another worker
		// advances the aggregate in precisely that remaining TOCTOU window.
		// The qualification repository must reject inside its own transaction
		// rather than accepting a subsequently higher outcome.
		_, err := fixture.competitions.LockEnrollment(context.Background(), fixture.competitionID, "concurrent-version-bump", competios.SeedInput{Policy: competios.SeedPolicyRandom, RandomSeed: 1, ActorUserID: "other-organiser"}, fixture.now)
		return err
	})
	_, err = fixture.operations.ExecuteOrganiserOperation(context.Background(), fixture.operationContext, api4competios.OrganiserOperationCommand{
		Action: api4competios.OrganiserOperationQualifyChampion, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "stale-in-transaction",
	})
	if !errors.Is(err, api4competios.ErrStale) {
		t.Fatalf("transactionally stale qualification = %v", err)
	}
	state, stateErr := fixture.qualificationState()
	if stateErr != nil || len(state.Relations) != 0 {
		t.Fatalf("stale operation committed qualification: %+v, %v", state, stateErr)
	}
}

// The organiser's expected competition revision is fenced by the same
// transaction that appends the qualification outbox item. A failed external
// mirror therefore leaves a discoverable, correctly indexed repair item
// instead of either accepting a stale operation or losing the handoff.
func TestProductionOrganiserQualificationFencePersistsRepairableOutbox(t *testing.T) {
	t.Parallel()
	fixture := newOrganiserActionFixture(t, new(api4competiosapp.MemoryOrganiserOperationHandleRepository))
	workspace, err := fixture.operations.ReadOrganiserOperations(context.Background(), fixture.operationContext)
	if err != nil {
		t.Fatal(err)
	}
	option := organiserOption(t, workspace, api4competios.OrganiserOperationQualifyChampion)
	mirrorErr := errors.New("linkage mirror unavailable")
	fixture.ports.setQualificationMirrorError(mirrorErr)
	_, err = fixture.operations.ExecuteOrganiserOperation(context.Background(), fixture.operationContext, api4competios.OrganiserOperationCommand{
		Action: api4competios.OrganiserOperationQualifyChampion, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "repairable-fenced-outbox",
	})
	if !errors.Is(err, mirrorErr) {
		t.Fatalf("qualification with failed mirror = %v", err)
	}
	state, err := fixture.qualificationState()
	if err != nil || len(state.Relations) != 1 || len(state.Outbox) != 1 || !state.Outbox[0].DeliveredAt.IsZero() {
		t.Fatalf("fenced qualification state = %+v, %v", state, err)
	}
	pending, err := fixture.domainRepository.ListPendingQualificationOutboxTargets(context.Background(), 1)
	if err != nil || len(pending) != 1 || pending[0].CompetitionID != fixture.competitionID || pending[0].PendingCount != 1 {
		t.Fatalf("repairable fenced outbox = %+v, %v", pending, err)
	}
}

func organiserOption(t *testing.T, workspace api4competios.OrganiserOperationsWorkspaceDTO, action api4competios.OrganiserOperationAction) api4competios.OrganiserOperationOptionDTO {
	t.Helper()
	for _, option := range workspace.Options {
		if option.Action == string(action) {
			return option
		}
	}
	t.Fatalf("action %s absent from %+v", action, workspace.Options)
	return api4competios.OrganiserOperationOptionDTO{}
}

type organiserActionFixture struct {
	operations       api4competiosapp.OrganiserOperations
	competitions     *competios.Service
	plans            competios.OrganiserOperationPlanRepository
	ports            *organiserActionPorts
	operationContext api4competiosapp.OrganiserOperationContext
	competitionID    competios.CompetitionID
	domainRepository *Repository
	now              time.Time
}

func newOrganiserActionFixture(t *testing.T, handles api4competiosapp.OrganiserOperationHandleRepository) *organiserActionFixture {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	spaceID, editionID, competitionID := series.SpaceID("series-space"), series.EditionID("edition-one"), competios.CompetitionID("competition-one")
	ports := &organiserActionPorts{}
	domainRepository := New(sneatcoretesting.NewInMemoryTestDB())
	competitionService, err := competios.NewService(domainRepository, ports, ports, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	qualificationService, err := competios.NewQualificationService(domainRepository, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := competitionService.CreateCompetition(ctx, "create-competition", competios.NewCompetitionInput{
		ID: competitionID, Name: "Generic competition", OwnerSpaceID: competios.SpaceID(spaceID), GameID: ports.GameID(), RulesetVersion: "rules-v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2},
		ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:       now,
	}); err != nil {
		t.Fatal(err)
	}
	seriesRepository := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	applications := map[series.CreatorID]series.CreatorApplication{}
	for index, creatorID := range []series.CreatorID{"creator-one", "creator-two"} {
		applications[creatorID] = organiserConfirmedApplication(creatorID, editionID, now.Add(time.Duration(index)*time.Second))
	}
	if err := seriesRepository.Create(ctx, &series.Series{SpaceID: spaceID, Slug: "generic-series", Name: "Generic series", Visibility: series.VisibilityUnlisted, ConfirmedCapacity: 2, Version: 1, Applications: applications, Commands: map[series.CommandID]series.CommandReceipt{}}); err != nil {
		t.Fatal(err)
	}
	edition := organiserFixtureEdition(now, spaceID, editionID, competitionID)
	editions := organiserEditionRepository{edition: edition}
	plans := memoryrepo.NewOrganiserOperationPlanRepository()
	plan := &competios.OrganiserOperationPlan{SeriesSpaceID: competios.SpaceID(spaceID), EditionID: string(editionID), TargetCompetitionID: competitionID, Version: 1,
		Qualifications: []competios.OrganiserQualificationPlan{
			organiserQualificationPlan("one", "creator-one", "champion-one", now),
			organiserQualificationPlan("two", "creator-two", "champion-two", now.Add(time.Second)),
		}}
	if err := plans.CreateOrganiserOperationPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	loadedSeries, err := seriesRepository.Get(ctx, spaceID)
	if err != nil || series.ValidatePersistedSeries(loadedSeries) != nil {
		t.Fatalf("series fixture invalid: %v", err)
	}
	for _, creatorID := range []series.CreatorID{"creator-one", "creator-two"} {
		if bound, err := series.ValidateBoundCreatorApplication(loadedSeries, creatorID, editionID); err != nil || bound.Application.State != series.ApplicationApproved || bound.Commitment.State != series.CommitmentConfirmed {
			t.Fatalf("bound creator %s = %+v, %v", creatorID, bound, err)
		}
	}
	loadedCompetition, err := domainRepository.Get(ctx, competitionID)
	if err != nil || loadedCompetition.Validate() != nil {
		t.Fatalf("competition fixture invalid: %v", err)
	}
	qualificationState, err := domainRepository.GetQualificationState(ctx, competitionID)
	if err != nil || qualificationState.Validate() != nil {
		t.Fatalf("qualification fixture invalid: %v", err)
	}
	loadedPlan, err := plans.GetOrganiserOperationPlan(ctx, competios.SpaceID(spaceID), string(editionID))
	if err != nil || loadedPlan.Validate() != nil || series.ValidatePersistedEdition(edition) != nil {
		t.Fatalf("plan/edition fixture invalid: plan=%v edition=%v read=%v", loadedPlan.Validate(), series.ValidatePersistedEdition(edition), err)
	}
	failingHandles := &failFirstOrganiserCompletionRepository{OrganiserOperationHandleRepository: handles, failed: make(map[string]bool)}
	fixture := &organiserActionFixture{competitions: competitionService, plans: plans, ports: ports, domainRepository: domainRepository,
		operationContext: api4competiosapp.OrganiserOperationContext{ActorSubject: "organiser", SeriesSpace: spaceID, EditionID: editionID}, competitionID: competitionID, now: now}
	operations, err := api4competiosapp.NewProductionOrganiserOperations(api4competiosapp.ProductionOrganiserOperationsConfig{
		Authority: ports, Series: seriesRepository, Editions: editions,
		Plans: plans, Handles: failingHandles, Qualifications: qualificationService, Competitions: competitionService,
		IdentityKey: []byte("0123456789abcdef0123456789abcdef"), DeploymentScope: "organiser-action-conformance", Now: func() time.Time { return fixture.now }, Random: api4competiosapp.DefaultOrganiserRandom,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.operations = operations
	return fixture
}

func (f *organiserActionFixture) qualificationState() (*competios.QualificationState, error) {
	return f.domainRepository.GetQualificationState(context.Background(), f.competitionID)
}

func (f *organiserActionFixture) executeWithRecovery(t *testing.T, action api4competios.OrganiserOperationAction, idempotencyKey string) {
	t.Helper()
	ctx := context.Background()
	workspace, err := f.operations.ReadOrganiserOperations(ctx, f.operationContext)
	if err != nil {
		t.Fatalf("read %s: %v", action, err)
	}
	var option *api4competios.OrganiserOperationOptionDTO
	for index := range workspace.Options {
		if workspace.Options[index].Action == string(action) {
			copy := workspace.Options[index]
			option = &copy
			break
		}
	}
	if option == nil {
		t.Fatalf("action %s absent from %+v", action, workspace.Options)
	}
	command := api4competios.OrganiserOperationCommand{Action: action, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: idempotencyKey}
	if outcome, err := f.operations.ExecuteOrganiserOperation(ctx, f.operationContext, command); err == nil {
		t.Fatalf("first %s unexpectedly completed without injected crash: %+v", action, outcome)
	}
	f.now = f.now.Add(31 * time.Second)
	outcome, err := f.operations.ExecuteOrganiserOperation(ctx, f.operationContext, command)
	if err != nil {
		t.Fatalf("recover %s: %v", action, err)
	}
	if outcome.Action != string(action) || !outcome.Replayed || outcome.CompetitionVersion < workspace.CompetitionVersion {
		t.Fatalf("recovered %s outcome = %+v", action, outcome)
	}
	replay, err := f.operations.ExecuteOrganiserOperation(ctx, f.operationContext, command)
	if err != nil || !replay.Replayed || replay.Action != string(action) || replay.CompetitionVersion != outcome.CompetitionVersion {
		t.Fatalf("receipt replay %s = %+v, %v", action, replay, err)
	}
}

type failFirstOrganiserCompletionRepository struct {
	api4competiosapp.OrganiserOperationHandleRepository
	mu     sync.Mutex
	failed map[string]bool
}

func (r *failFirstOrganiserCompletionRepository) CompleteOrganiserOperation(ctx context.Context, hash, commandDigest string, generation int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	if outcome.Action != string(api4competios.OrganiserOperationLaunchContest) {
		r.mu.Lock()
		if !r.failed[hash] {
			r.failed[hash] = true
			r.mu.Unlock()
			return errors.New("injected crash after domain commit")
		}
		r.mu.Unlock()
	}
	return r.OrganiserOperationHandleRepository.CompleteOrganiserOperation(ctx, hash, commandDigest, generation, outcome, observed)
}

type organiserEditionRepository struct{ edition series.Edition }

func (r organiserEditionRepository) GetEdition(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (series.Edition, error) {
	if r.edition.SpaceID != spaceID || r.edition.ID != editionID {
		return series.Edition{}, series.ErrEditionNotFound
	}
	return r.edition, nil
}
func (r organiserEditionRepository) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	if r.edition.SpaceID != spaceID || r.edition.Slug != slug {
		return "", series.ErrEditionNotFound
	}
	return r.edition.ID, nil
}

type organiserActionPorts struct {
	mu             sync.Mutex
	failNextLaunch bool
	authorizeCalls int
	onAuthorize    func(int) error
	onVerify       func() error
	mirrorErr      error
}

func (p *organiserActionPorts) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error {
	p.mu.Lock()
	p.authorizeCalls++
	call, hook := p.authorizeCalls, p.onAuthorize
	p.mu.Unlock()
	if hook != nil {
		return hook(call)
	}
	return nil
}
func (p *organiserActionPorts) setOrganiserAuthorizeHook(hook func(int) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onAuthorize = hook
}
func (*organiserActionPorts) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}
func (*organiserActionPorts) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}
func (*organiserActionPorts) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}
func (*organiserActionPorts) AuthorizeResult(context.Context, competios.Competition, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*organiserActionPorts) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return nil
}
func (*organiserActionPorts) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (*organiserActionPorts) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (*organiserActionPorts) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*organiserActionPorts) CreateSchedulingRequest(context.Context, string, competios.CompetitionID, competios.Contest, time.Time, time.Time, time.Time) (string, error) {
	return "schedule-request", nil
}
func (*organiserActionPorts) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}
func (p *organiserActionPorts) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "organiser-token", Method: "POST", Resource: "/executions", ContentType: "application/json", RawBody: raw}, nil
}
func (p *organiserActionPorts) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failNextLaunch {
		p.failNextLaunch = false
		return contract4competios.ExecutionReceipt{}, errors.New("injected launcher interruption")
	}
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	return contract4competios.ExecutionReceipt{RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID, AdapterID: request.AdapterID, ProviderInstanceID: contract4competios.ProviderInstanceID("game-" + string(request.CommandID)), Status: contract4competios.ReceiptAccepted}, nil
}
func (*organiserActionPorts) ProviderID() contract4competios.ProviderID { return "generic-provider" }
func (*organiserActionPorts) AdapterID() contract4competios.AdapterID   { return "generic-adapter" }
func (*organiserActionPorts) GameID() string                            { return "generic-game" }
func (*organiserActionPorts) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
func (*organiserActionPorts) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	return competios.QualificationAuthorityReservation{ID: "grant-" + authorization.Command.CommandID, CommandID: authorization.Command.CommandID, TargetCompetitionID: authorization.Command.TargetCompetitionID, ActorUserID: authorization.Command.ActorUserID}, nil
}
func (p *organiserActionPorts) setQualificationEvidenceHook(hook func() error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onVerify = hook
}
func (p *organiserActionPorts) setQualificationMirrorError(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mirrorErr = err
}
func (p *organiserActionPorts) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	p.mu.Lock()
	hook := p.onVerify
	p.mu.Unlock()
	if hook != nil {
		return hook()
	}
	return nil
}
func (p *organiserActionPorts) MirrorQualification(context.Context, competios.QualificationRelation) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mirrorErr
}
func (*organiserActionPorts) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

func organiserConfirmedApplication(creatorID series.CreatorID, editionID series.EditionID, at time.Time) series.CreatorApplication {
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

func organiserQualificationPlan(id, creatorID, championID string, at time.Time) competios.OrganiserQualificationPlan {
	return competios.OrganiserQualificationPlan{
		ID: id, CreatorID: creatorID, ChampionUserID: championID, RelationID: competios.QualificationRelationID("relation-" + id),
		Evidence:    competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "result-" + id, ManualReason: "verified result", ConsentEvidenceID: "consent-" + id},
		RuleVersion: "qualification-v1", AuthorityEvidenceID: "authority-" + id,
		Roster: competios.OrganiserEventRosterPlan{ID: competios.EventRosterID("roster-" + id), ParticipantID: competios.ParticipantID("participant-" + id), SlotID: "slot-" + id, EntryID: competios.EntryID("entry-" + id),
			Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance-" + id, AcceptedAt: at}, LockedAt: at},
	}
}

func organiserFixtureEdition(now time.Time, spaceID series.SpaceID, editionID series.EditionID, competitionID competios.CompetitionID) series.Edition {
	created := organiserFixtureProvenance("edition-root", series.BootstrapStageEdition)
	target := organiserFixtureProvenance("competition-root", series.BootstrapStageCompetition)
	return series.Edition{SpaceID: spaceID, ID: editionID, Slug: "edition-one", Name: "Edition one",
		Created: series.EditionCreationAudit{Provenance: created, Authority: organiserFixtureAuthority(created, spaceID, now)},
		Target:  &series.EditionCompetitionBinding{CompetitionID: competitionID, Provenance: target, Authority: organiserFixtureAuthority(target, spaceID, now)}}
}

func organiserFixtureProvenance(root string, stage series.BootstrapStage) series.BootstrapProvenance {
	return series.BootstrapProvenance{RootCommandID: root, StageCommandID: series.BootstrapStageCommandID(root, stage), ActorID: "organiser", Stage: stage}
}

func organiserFixtureAuthority(provenance series.BootstrapProvenance, spaceID series.SpaceID, now time.Time) series.ReferenceBootstrapAuthorityReservation {
	return series.ReferenceBootstrapAuthorityReservation{ProviderID: "spaces", ReservationID: "reservation-" + provenance.StageCommandID, RootCommandID: provenance.RootCommandID,
		StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence",
		ReservedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute)}
}

func organiserFixtureEntry(competition *competios.Competition, entryID competios.EntryID) *competios.Entry {
	for index := range competition.Entries {
		if competition.Entries[index].ID == entryID {
			entry := competition.Entries[index]
			return &entry
		}
	}
	return nil
}
