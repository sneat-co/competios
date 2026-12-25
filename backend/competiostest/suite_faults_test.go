package competiostest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// Every check of the store and port suites must notice an adapter in which any
// single call fails, accepts what it must refuse, or answers with nothing.
func TestConformanceNoticesEveryAdapterDefect(t *testing.T) {
	t.Parallel()
	sweepChecks(t, []func(competios.Repository) []error{checkRepositoryCommands}, func(script *faulttest.Script) competios.Repository {
		return faultyRepository{memoryrepo.New(), script}
	})
	sweepChecks(t, slices.Concat(managedEnrollmentChecks, executionPolicyIsolationChecks, []func(competios.Repository) []error{checkIndividualEnrollmentApplication}), func(script *faulttest.Script) competios.Repository {
		return faultyRepository{memoryrepo.New(), script}
	}, "Create")
	sweepLenientChecks(t, []func(competios.RulesetValidator) []error{checkRulesetValidator}, func(script *faulttest.Script) competios.RulesetValidator {
		return faultyRuleset{strictRulesetValidator{}, script}
	}, "ValidateCompetition", "ValidateEntry") // the suite only knows valid ones
	sweepLenientChecks(t, []func(competios.SchedulingPort) []error{checkSchedulingPort}, func(script *faulttest.Script) competios.SchedulingPort {
		return faultyScheduling{&conformingSchedulingPort{}, script}
	})
	sweepChecks(t, []func(QualificationLedger) []error{checkQualificationLedger}, func(script *faulttest.Script) QualificationLedger {
		return faultyLedger{&conformingQualificationLedger{}, script}
	})
	sweepLenientChecks(t, []func(competios.OrganiserOperationPlanRepository) []error{checkOrganiserOperationPlanRepository}, func(script *faulttest.Script) competios.OrganiserOperationPlanRepository {
		return faultyPlans{memoryrepo.NewOrganiserOperationPlanRepository(), script}
	})
	sweepLenientChecks(t, organiserOperationHandleChecks, func(script *faulttest.Script) OrganiserOperationHandleRepositoryFactory {
		return func() api4competiosapp.OrganiserOperationHandleRepository {
			return faultyHandles{new(api4competiosapp.MemoryOrganiserOperationHandleRepository), script}
		}
	})
}

// corruptedReads returns every stored Competition without its name.
type corruptedReads struct{ competios.Repository }

func (r corruptedReads) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	value, err := r.Repository.Get(ctx, id)
	if err == nil {
		value.Name = ""
	}
	return value, err
}

func TestManagedEnrollmentConformanceNoticesInvalidStoredCompetition(t *testing.T) {
	t.Parallel()
	violations := managedEnrollmentCheck((*managedEnrollmentHarness).openTeam)(corruptedReads{memoryrepo.New()})
	if len(violations) != 1 || !errors.Is(violations[0], competios.ErrInvalidCompetition) {
		t.Fatalf("violations = %v", violations)
	}
}

// racingRepository breaks one rule that only concurrent commands can reveal.
type racingRepository struct {
	competios.Repository
	create func(error) error
	update func(error) error
}

func (r racingRepository) Create(ctx context.Context, value *competios.Competition) error {
	return r.create(r.Repository.Create(ctx, value))
}
func (r racingRepository) Update(ctx context.Context, id competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	value, err := r.Repository.Update(ctx, id, update)
	return value, r.update(err)
}

func TestRepositoryConformanceNoticesLostRaces(t *testing.T) {
	t.Parallel()
	honest := func(err error) error { return err }
	for name, test := range map[string]struct {
		check          func(competios.Repository) []error
		create, update func(error) error
	}{
		"every create succeeds": {checkRepositoryCreateRace, func(error) error { return nil }, honest},
		"no update succeeds":    {checkRepositoryUpdateRace, honest, func(error) error { return faulttest.ErrInjected }},
		"nothing is created":    {checkRepositoryUpdateRace, func(error) error { return faulttest.ErrInjected }, honest},
	} {
		if violations := test.check(racingRepository{memoryrepo.New(), test.create, test.update}); len(violations) != 1 {
			t.Errorf("%s: violations = %v", name, violations)
		}
	}
}

type faultyRepository struct {
	competios.Repository
	script *faulttest.Script
}

func (f faultyRepository) Create(a0 context.Context, a1 *competios.Competition) (err error) {
	err = f.Repository.Create(a0, a1)
	f.script.Results("Create", &err)
	return
}

func (f faultyRepository) Get(a0 context.Context, a1 competios.CompetitionID) (r0 *competios.Competition, err error) {
	r0, err = f.Repository.Get(a0, a1)
	f.script.Results("Get", &err, &r0)
	return
}

func (f faultyRepository) Update(a0 context.Context, a1 competios.CompetitionID, a2 func(competition *competios.Competition) error) (r0 *competios.Competition, err error) {
	r0, err = f.Repository.Update(a0, a1, a2)
	f.script.Results("Update", &err, &r0)
	return
}

type faultyRuleset struct {
	competios.RulesetValidator
	script *faulttest.Script
}

func (f faultyRuleset) ValidateCompetition(a0 context.Context, a1 competios.RulesetRef) (err error) {
	err = f.RulesetValidator.ValidateCompetition(a0, a1)
	f.script.Results("ValidateCompetition", &err)
	return
}

func (f faultyRuleset) ValidateEntry(a0 context.Context, a1 competios.RulesetRef, a2 competios.Entry) (err error) {
	err = f.RulesetValidator.ValidateEntry(a0, a1, a2)
	f.script.Results("ValidateEntry", &err)
	return
}

func (f faultyRuleset) ValidateLineups(a0 context.Context, a1 competios.RulesetRef, a2 competios.Contest, a3 []competios.LineupSnapshot) (err error) {
	err = f.RulesetValidator.ValidateLineups(a0, a1, a2, a3)
	f.script.Results("ValidateLineups", &err)
	return
}

func (f faultyRuleset) ValidateResult(a0 context.Context, a1 competios.RulesetRef, a2 competios.Contest, a3 competios.OrderedResult) (err error) {
	err = f.RulesetValidator.ValidateResult(a0, a1, a2, a3)
	f.script.Results("ValidateResult", &err)
	return
}

type faultyScheduling struct {
	competios.SchedulingPort
	script *faulttest.Script
}

func (f faultyScheduling) CreateSchedulingRequest(a0 context.Context, a1 string, a2 competios.CompetitionID, a3 competios.Contest, a4 time.Time, a5 time.Time, a6 time.Time) (r0 string, err error) {
	r0, err = f.SchedulingPort.CreateSchedulingRequest(a0, a1, a2, a3, a4, a5, a6)
	f.script.Results("CreateSchedulingRequest", &err, &r0)
	return
}

func (f faultyScheduling) AuthorizeScheduleConfirmation(a0 context.Context, a1 string, a2 competios.CompetitionID, a3 competios.Contest, a4 time.Time) (err error) {
	err = f.SchedulingPort.AuthorizeScheduleConfirmation(a0, a1, a2, a3, a4)
	f.script.Results("AuthorizeScheduleConfirmation", &err)
	return
}

type faultyLedger struct {
	QualificationLedger
	script *faulttest.Script
}

func (f faultyLedger) AssignQualifiedChampion(a0 context.Context, a1 competios.QualificationCommand, a2 time.Time) (r0 competios.QualificationOutcome, err error) {
	r0, err = f.QualificationLedger.AssignQualifiedChampion(a0, a1, a2)
	f.script.Results("AssignQualifiedChampion", &err, &r0)
	return
}

type faultyPlans struct {
	competios.OrganiserOperationPlanRepository
	script *faulttest.Script
}

func (f faultyPlans) CreateOrganiserOperationPlan(a0 context.Context, a1 *competios.OrganiserOperationPlan) (err error) {
	err = f.OrganiserOperationPlanRepository.CreateOrganiserOperationPlan(a0, a1)
	f.script.Results("CreateOrganiserOperationPlan", &err)
	return
}

func (f faultyPlans) GetOrganiserOperationPlan(a0 context.Context, a1 competios.SpaceID, a2 string) (r0 *competios.OrganiserOperationPlan, err error) {
	r0, err = f.OrganiserOperationPlanRepository.GetOrganiserOperationPlan(a0, a1, a2)
	f.script.Results("GetOrganiserOperationPlan", &err, &r0)
	return
}

func (f faultyPlans) UpdateOrganiserOperationPlan(a0 context.Context, a1 competios.SpaceID, a2 string, a3 func(*competios.OrganiserOperationPlan) error) (r0 *competios.OrganiserOperationPlan, err error) {
	r0, err = f.OrganiserOperationPlanRepository.UpdateOrganiserOperationPlan(a0, a1, a2, a3)
	f.script.Results("UpdateOrganiserOperationPlan", &err, &r0)
	return
}

type faultyHandles struct {
	api4competiosapp.OrganiserOperationHandleRepository
	script *faulttest.Script
}

func (f faultyHandles) CreateOrganiserOperation(a0 context.Context, a1 api4competiosapp.OrganiserOperationRecord) (err error) {
	err = f.OrganiserOperationHandleRepository.CreateOrganiserOperation(a0, a1)
	f.script.Results("CreateOrganiserOperation", &err)
	return
}

func (f faultyHandles) GetOrganiserOperation(a0 context.Context, a1 string) (r0 api4competiosapp.OrganiserOperationRecord, err error) {
	r0, err = f.OrganiserOperationHandleRepository.GetOrganiserOperation(a0, a1)
	f.script.Results("GetOrganiserOperation", &err, &r0)
	return
}

func (f faultyHandles) ReserveOrganiserOperation(a0 context.Context, a1 string, a2 string, a3 time.Time, a4 time.Time) (r0 api4competiosapp.OrganiserOperationRecord, r1 bool, err error) {
	r0, r1, err = f.OrganiserOperationHandleRepository.ReserveOrganiserOperation(a0, a1, a2, a3, a4)
	f.script.Results("ReserveOrganiserOperation", &err, &r0, &r1)
	return
}

func (f faultyHandles) CompleteOrganiserOperation(a0 context.Context, a1 string, a2 string, a3 int64, a4 api4competios.OrganiserOperationDTO, a5 time.Time) (err error) {
	err = f.OrganiserOperationHandleRepository.CompleteOrganiserOperation(a0, a1, a2, a3, a4, a5)
	f.script.Results("CompleteOrganiserOperation", &err)
	return
}

func (f faultyHandles) CompactOrganiserOperations(a0 context.Context, a1 time.Time, a2 int) (r0 api4competiosapp.OrganiserOperationCompactionOutcome, err error) {
	r0, err = f.OrganiserOperationHandleRepository.CompactOrganiserOperations(a0, a1, a2)
	f.script.Results("CompactOrganiserOperations", &err, &r0)
	return
}
