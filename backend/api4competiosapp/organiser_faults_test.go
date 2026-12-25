package api4competiosapp

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type scriptedPorts struct {
	*coverageOrganiserPorts
	script *faulttest.Script
}

func (p scriptedPorts) AuthorizeOrganiserOperation(ctx context.Context, id series.SpaceID, actor string) error {
	return p.script.Result("AuthorizeOrganiserOperation", p.coverageOrganiserPorts.AuthorizeOrganiserOperation(ctx, id, actor))
}
func (p scriptedPorts) LaunchRawExecution(ctx context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	receipt, err := p.coverageOrganiserPorts.LaunchRawExecution(ctx, envelope)
	return receipt, p.script.Result("LaunchRawExecution", err)
}

type faultyPlans struct {
	competios.OrganiserOperationPlanRepository
	script *faulttest.Script
}

func (r faultyPlans) GetOrganiserOperationPlan(ctx context.Context, id competios.SpaceID, edition string) (*competios.OrganiserOperationPlan, error) {
	value, err := r.OrganiserOperationPlanRepository.GetOrganiserOperationPlan(ctx, id, edition)
	return value, r.script.Result("GetOrganiserOperationPlan", err)
}

type faultyQualifications struct {
	*memoryrepo.AtomicQualificationRepository
	script *faulttest.Script
}

func (r faultyQualifications) GetQualificationState(ctx context.Context, id competios.CompetitionID) (*competios.QualificationState, error) {
	value, err := r.AtomicQualificationRepository.GetQualificationState(ctx, id)
	return value, r.script.Result("GetQualificationState", err)
}
func (r faultyQualifications) UpdateQualificationStateWithCompetitionVersionFence(ctx context.Context, id competios.CompetitionID, expected int64, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	value, err := r.AtomicQualificationRepository.UpdateQualificationStateWithCompetitionVersionFence(ctx, id, expected, update)
	return value, r.script.Result("UpdateQualificationStateWithCompetitionVersionFence", err)
}
func (r faultyQualifications) LockQualifiedEventRoster(ctx context.Context, command competios.EventRosterLockCommand, update func(*competios.QualificationState) error) (competios.EnrollOutcome, error) {
	value, err := r.AtomicQualificationRepository.LockQualifiedEventRoster(ctx, command, update)
	return value, r.script.Result("LockQualifiedEventRoster", err)
}
func (r faultyQualifications) CorrectQualifiedEventRoster(ctx context.Context, command competios.QualifiedEventRosterCorrectionCommand, now time.Time) (competios.QualifiedEventRosterCorrectionOutcome, error) {
	value, err := r.AtomicQualificationRepository.CorrectQualifiedEventRoster(ctx, command, now)
	return value, r.script.Result("CorrectQualifiedEventRoster", err)
}

type faultyHandles struct {
	OrganiserOperationHandleRepository
	script *faulttest.Script
}

func (r faultyHandles) CreateOrganiserOperation(ctx context.Context, value OrganiserOperationRecord) error {
	return r.script.Result("CreateOrganiserOperation", r.OrganiserOperationHandleRepository.CreateOrganiserOperation(ctx, value))
}
func (r faultyHandles) GetOrganiserOperation(ctx context.Context, hash string) (OrganiserOperationRecord, error) {
	value, err := r.OrganiserOperationHandleRepository.GetOrganiserOperation(ctx, hash)
	return value, r.script.Result("GetOrganiserOperation", err)
}
func (r faultyHandles) ReserveOrganiserOperation(ctx context.Context, hash, digest string, observed, lease time.Time) (OrganiserOperationRecord, bool, error) {
	value, execute, err := r.OrganiserOperationHandleRepository.ReserveOrganiserOperation(ctx, hash, digest, observed, lease)
	return value, execute, r.script.Result("ReserveOrganiserOperation", err)
}
func (r faultyHandles) CompleteOrganiserOperation(ctx context.Context, hash, digest string, generation int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	return r.script.Result("CompleteOrganiserOperation", r.OrganiserOperationHandleRepository.CompleteOrganiserOperation(ctx, hash, digest, generation, outcome, observed))
}

// interrupted executes an action whose first attempt is lost after it was
// committed, and recovers it after the lease.
func (f *coverageQualificationActionFixture) interrupted(action api4competios.OrganiserOperationAction, key string) error {
	ctx := context.Background()
	workspace, err := f.operations.ReadOrganiserOperations(ctx, f.context)
	if err != nil {
		return err
	}
	command := api4competios.OrganiserOperationCommand{Action: action, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: key}
	for _, option := range workspace.Options {
		if option.Action == string(action) {
			command.SelectionHandle = option.SelectionHandle
		}
	}
	if _, err = f.operations.ExecuteOrganiserOperation(ctx, f.context, command); !errors.Is(err, errLostCompletion) && !errors.Is(err, errLauncherInterrupted) {
		return fmt.Errorf("first attempt: %w", err)
	}
	f.now = f.now.Add(organiserLease + time.Second)
	outcome, err := f.operations.ExecuteOrganiserOperation(ctx, f.context, command)
	if err == nil && !outcome.Replayed {
		err = errors.New("recovery executed the action again")
	}
	return err
}

func (f *coverageQualificationActionFixture) updatePlan(update func(*competios.OrganiserOperationPlan)) error {
	_, err := f.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(f.context.SeriesSpace), string(f.context.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		update(plan)
		return nil
	})
	return err
}

// readyContest schedules the first contest and locks its lineups.
func (f *coverageQualificationActionFixture) readyContest(ctx context.Context) (competios.ContestID, error) {
	competition, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil {
		return "", err
	}
	contest := competition.Stages[0].Contests[0]
	const day = 24 * time.Hour
	if _, err = f.competitions.RequestScheduling(ctx, f.competitionID, "request", contest.ID, f.now.Add(day), f.now.Add(7*day), f.now.Add(3*day), f.now); err != nil {
		return "", err
	}
	if _, err = f.competitions.ConfirmSchedule(ctx, f.competitionID, "confirm", contest.ID, f.now.Add(4*day), f.now); err != nil {
		return "", err
	}
	lineups := make([]competios.LineupSnapshot, 0, len(contest.Slots))
	for _, slot := range contest.Slots {
		lineups = append(lineups, competios.LineupSnapshot{EntryID: slot.EntryID, Members: competitionEntry(competition, slot.EntryID).Roster})
	}
	_, err = f.competitions.LockLineups(ctx, f.competitionID, "lineups", contest.ID, lineups, f.now)
	return contest.ID, err
}

// organiserCampaign takes a qualification Competition from its first champion
// to a launched contest, and loses the first answer of every operation.
func organiserCampaign(script *faulttest.Script) error {
	f, err := newScriptedQualificationActionFixture(script)
	if err != nil {
		return err
	}
	perform := func(action api4competios.OrganiserOperationAction, key string) func() error {
		return func() error { return f.interrupted(action, key) }
	}
	for index, step := range []func() error{
		perform(api4competios.OrganiserOperationQualifyChampion, "qualify-one"),
		perform(api4competios.OrganiserOperationQualifyChampion, "qualify-two"),
		perform(api4competios.OrganiserOperationLockQualifiedRoster, "roster-one"),
		perform(api4competios.OrganiserOperationLockQualifiedRoster, "roster-two"),
		func() error { return stageCoverageCorrection(f) },
		perform(api4competios.OrganiserOperationCorrectQualifiedRoster, "correct-one"),
		func() error {
			return f.updatePlan(func(plan *competios.OrganiserOperationPlan) {
				plan.Seeding = &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-one", "entry-two"}}
			})
		},
		perform(api4competios.OrganiserOperationLockBracket, "bracket"),
		func() error {
			id, err := f.readyContest(context.Background())
			if err != nil {
				return err
			}
			f.ports.failNextLaunch = true
			return f.updatePlan(func(plan *competios.OrganiserOperationPlan) {
				plan.ContestLaunches = []competios.OrganiserContestLaunchPlan{{ContestID: id}}
			})
		},
		perform(api4competios.OrganiserOperationLaunchContest, "launch"),
	} {
		if err := step(); err != nil {
			return fmt.Errorf("step %d: %w", index+1, err)
		}
	}
	return nil
}

func TestEveryOrganiserStoreFailureReachesTheCaller(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, organiserCampaign)
}
