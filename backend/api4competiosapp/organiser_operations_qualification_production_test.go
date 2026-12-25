package api4competiosapp

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
)

// This executes the qualification family through the same production adapter
// that serves the organiser console. Each retry starts after the handle
// acknowledgement was lost, so recovery must prove the matching domain
// receipt rather than attempt a stale relation, roster, or correction again.
func TestProductionOrganiserOperationsRecoverQualificationRosterAndCorrection(t *testing.T) {
	fixture := newCoverageQualificationActionFixture(t)
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-two")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-two")

	if _, err := fixture.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(fixture.context.SeriesSpace), string(fixture.context.EditionID), func(plan *competios.OrganiserOperationPlan) error {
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
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationCorrectQualifiedRoster, "correct-roster-one")

	state, err := fixture.qualifications.GetQualificationState(context.Background(), fixture.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	if relation := state.EffectiveRelationForCreator(competios.CreatorProgrammeRecordID(series.CreatorProgrammeRecordID(fixture.context.SeriesSpace, "creator-one"))); relation == nil || relation.ID != "relation-one-corrected" || relation.ChampionUserID != "champion-one-corrected" {
		t.Fatalf("corrected effective relation = %+v", relation)
	}
	if roster := state.EventRosters.EffectiveSnapshot("roster-one-corrected"); roster == nil || roster.SupersedesID != "roster-one" {
		t.Fatalf("corrected effective roster = %+v", roster)
	}
}

type coverageQualificationActionFixture struct {
	operations     OrganiserOperations
	competitions   *competios.Service
	plans          competios.OrganiserOperationPlanRepository
	ports          *coverageOrganiserPorts
	context        OrganiserOperationContext
	competitionID  competios.CompetitionID
	qualifications *memoryrepo.AtomicQualificationRepository
	now            time.Time
}

func newCoverageQualificationActionFixture(t *testing.T) *coverageQualificationActionFixture {
	t.Helper()
	fixture, err := newScriptedQualificationActionFixture(&faulttest.Script{})
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

// newScriptedQualificationActionFixture puts every store and port that an
// organiser operation uses behind the script.
func newScriptedQualificationActionFixture(script *faulttest.Script) (*coverageQualificationActionFixture, error) {
	ctx := context.Background()
	now := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	spaceID, editionID, competitionID := series.SpaceID("series-space"), series.EditionID("edition-one"), competios.CompetitionID("qualification-competition")
	ports := &coverageOrganiserPorts{}
	competitionsRepository := memoryrepo.New()
	qualifications := memoryrepo.NewAtomicQualificationRepository(competitionsRepository)
	competitionService, err := competios.NewService(faultyCompetitions{competitionsRepository, script}, ports, ports, ports, ports, ports, scriptedPorts{ports, script})
	if err != nil {
		return nil, err
	}
	qualificationService, err := competios.NewQualificationService(faultyQualifications{qualifications, script}, ports, ports, ports, qualifications)
	if err != nil {
		return nil, err
	}
	if _, _, err := competitionService.CreateCompetition(ctx, "create-qualification-competition", competios.NewCompetitionInput{
		ID: competitionID, Name: "Qualification competition", OwnerSpaceID: competios.SpaceID(spaceID), GameID: ports.GameID(), RulesetVersion: "rules-v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}, CreatedAt: now,
		ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
	}); err != nil {
		return nil, err
	}

	seriesRepository := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	applications := map[series.CreatorID]series.CreatorApplication{
		"creator-one": coverageConfirmedApplication("creator-one", editionID, now),
		"creator-two": coverageConfirmedApplication("creator-two", editionID, now.Add(time.Second)),
	}
	if err := seriesRepository.Create(ctx, &series.Series{SpaceID: spaceID, Slug: "qualification-series", Name: "Qualification series", Visibility: series.VisibilityUnlisted, ConfirmedCapacity: 2, Version: 1, Applications: applications, Commands: map[series.CommandID]series.CommandReceipt{}}); err != nil {
		return nil, err
	}
	edition := coverageOrganiserEdition(now, spaceID, editionID, competitionID)
	plans := memoryrepo.NewOrganiserOperationPlanRepository()
	if err := plans.CreateOrganiserOperationPlan(ctx, &competios.OrganiserOperationPlan{
		SeriesSpaceID: competios.SpaceID(spaceID), EditionID: string(editionID), TargetCompetitionID: competitionID, Version: 1,
		Qualifications: []competios.OrganiserQualificationPlan{
			coverageQualificationPlan("one", "creator-one", "champion-one", now),
			coverageQualificationPlan("two", "creator-two", "champion-two", now.Add(time.Second)),
		},
	}); err != nil {
		return nil, err
	}

	fixture := &coverageQualificationActionFixture{
		competitions: competitionService, plans: plans, ports: ports,
		context: OrganiserOperationContext{ActorSubject: "organiser", SeriesSpace: spaceID, EditionID: editionID}, competitionID: competitionID,
		qualifications: qualifications, now: now,
	}
	handles := &coverageFailFirstCompletionRepository{OrganiserOperationHandleRepository: faultyHandles{new(MemoryOrganiserOperationHandleRepository), script}, failed: make(map[string]bool)}
	operations, err := NewProductionOrganiserOperations(ProductionOrganiserOperationsConfig{
		Authority: scriptedPorts{ports, script}, Series: faultySeries{seriesRepository, script}, Editions: faultyEditions{coverageEditionRepository{edition: edition}, script}, Plans: faultyPlans{plans, script}, Handles: handles,
		Qualifications: qualificationService, Competitions: competitionService,
		IdentityKey: []byte("0123456789abcdef0123456789abcdef"), DeploymentScope: "coverage-qualification-conformance",
		Now: func() time.Time { return fixture.now }, Random: DefaultOrganiserRandom,
	})
	if err != nil {
		return nil, err
	}
	fixture.operations = operations
	return fixture, nil
}

func (f *coverageQualificationActionFixture) executeWithRecovery(t *testing.T, action api4competios.OrganiserOperationAction, idempotencyKey string) {
	t.Helper()
	workspace, err := f.operations.ReadOrganiserOperations(context.Background(), f.context)
	if err != nil {
		t.Fatalf("read %s: %v", action, err)
	}
	option := coverageOrganiserOption(t, workspace, action)
	command := api4competios.OrganiserOperationCommand{Action: action, SelectionHandle: option.SelectionHandle, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: idempotencyKey}
	if outcome, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command); err == nil {
		t.Fatalf("first %s unexpectedly completed despite lost acknowledgement: %+v", action, outcome)
	}
	f.now = f.now.Add(31 * time.Second)
	outcome, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command)
	if err != nil || !outcome.Replayed || outcome.Action != string(action) || outcome.CompetitionVersion < workspace.CompetitionVersion {
		t.Fatalf("recovered %s outcome = %+v, %v", action, outcome, err)
	}
	replay, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command)
	if err != nil || !replay.Replayed || replay.Action != string(action) || replay.CompetitionVersion != outcome.CompetitionVersion {
		t.Fatalf("replayed %s outcome = %+v, %v", action, replay, err)
	}
}
