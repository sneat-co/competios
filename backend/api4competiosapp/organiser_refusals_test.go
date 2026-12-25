package api4competiosapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
)

// bracketCommand reads the current choices and redeems the bracket one.
func bracketCommand(t *testing.T, fixture *coverageOrganiserFixture) api4competios.OrganiserOperationCommand {
	t.Helper()
	workspace, err := fixture.operations.ReadOrganiserOperations(t.Context(), fixture.context)
	if err != nil {
		t.Fatal(err)
	}
	option := coverageOrganiserOption(t, workspace, api4competios.OrganiserOperationLockBracket)
	return api4competios.OrganiserOperationCommand{Action: api4competios.OrganiserOperationLockBracket, SelectionHandle: option.SelectionHandle,
		ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "bracket"}
}

// racingHandles alters what a reservation answers, as another worker may.
type racingHandles struct {
	OrganiserOperationHandleRepository
	race func(*OrganiserOperationRecord)
}

func (r racingHandles) ReserveOrganiserOperation(ctx context.Context, hash, digest string, observed, lease time.Time) (OrganiserOperationRecord, bool, error) {
	value, execute, err := r.OrganiserOperationHandleRepository.ReserveOrganiserOperation(ctx, hash, digest, observed, lease)
	r.race(&value)
	return value, execute, err
}

func TestOrganiserHandleRedemption(t *testing.T) {
	t.Parallel()
	race := func(change func(*OrganiserOperationRecord)) func(*coverageOrganiserFixture, *productionOrganiserOperations, *api4competios.OrganiserOperationCommand) {
		return func(_ *coverageOrganiserFixture, p *productionOrganiserOperations, _ *api4competios.OrganiserOperationCommand) {
			p.handles = racingHandles{p.handles, change}
		}
	}
	attempt := func(f *coverageOrganiserFixture, command api4competios.OrganiserOperationCommand) {
		if _, err := f.operations.ExecuteOrganiserOperation(context.Background(), f.context, command); !errors.Is(err, errLostCompletion) {
			t.Errorf("first attempt = %v", err)
		}
	}
	type command = api4competios.OrganiserOperationCommand
	for name, test := range map[string]struct {
		prepare  func(*coverageOrganiserFixture, *productionOrganiserOperations, *command)
		want     error
		replayed bool
	}{
		"executed": {prepare: func(_ *coverageOrganiserFixture, p *productionOrganiserOperations, _ *command) {
			p.handles = p.handles.(*coverageFailFirstCompletionRepository).OrganiserOperationHandleRepository
		}},
		"no idempotency key": {prepare: func(_ *coverageOrganiserFixture, _ *productionOrganiserOperations, c *command) { c.IdempotencyKey = "" }, want: api4competios.ErrInvalid},
		"expired": {prepare: func(f *coverageOrganiserFixture, _ *productionOrganiserOperations, _ *command) {
			f.now = f.now.Add(organiserHandleLifetime)
		}, want: api4competios.ErrInvalid},
		"redeemed by another command": {prepare: func(f *coverageOrganiserFixture, _ *productionOrganiserOperations, c *command) {
			attempt(f, *c)
			c.IdempotencyKey = "another"
		}, want: api4competios.ErrConflict},
		"still leased": {prepare: func(f *coverageOrganiserFixture, _ *productionOrganiserOperations, c *command) { attempt(f, *c) }, want: api4competios.ErrConflict},
		"completed meanwhile": {prepare: race(func(v *OrganiserOperationRecord) {
			v.Outcome = &api4competios.OrganiserOperationDTO{CompetitionVersion: v.ExpectedVersion, Action: string(v.Action)}
		}), replayed: true},
		"reserved for another version": {prepare: race(func(v *OrganiserOperationRecord) { v.Selection.CompetitionVersion++ }), want: api4competios.ErrInvalid},
		"plan changed": {prepare: func(f *coverageOrganiserFixture, _ *productionOrganiserOperations, _ *command) {
			if _, err := f.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(f.context.SeriesSpace), string(f.context.EditionID), func(plan *competios.OrganiserOperationPlan) error {
				plan.Version++
				plan.Seeding.AdminOrder = []competios.EntryID{"entry-two", "entry-one"}
				return nil
			}); err != nil {
				t.Error(err)
			}
		}, want: api4competios.ErrStale},
	} {
		fixture := newCoverageOrganiserFixture(t)
		redeem := bracketCommand(t, fixture)
		test.prepare(fixture, fixture.operations.(*productionOrganiserOperations), &redeem)
		outcome, err := fixture.operations.ExecuteOrganiserOperation(t.Context(), fixture.context, redeem)
		if !errors.Is(err, test.want) || outcome.Replayed != test.replayed || err == nil && outcome.Action != "lock-bracket" {
			t.Errorf("%s = (%+v, %v), want %v", name, outcome, err, test.want)
		}
	}
}

func TestOrganiserChoicesNeedEntropyAndDistinctKeys(t *testing.T) {
	t.Parallel()
	fixture := newCoverageOrganiserFixture(t)
	exhausted := errors.New("no entropy")
	fixture.operations.(*productionOrganiserOperations).random = func([]byte) error { return exhausted }
	if _, err := fixture.operations.ReadOrganiserOperations(t.Context(), fixture.context); err != exhausted {
		t.Errorf("handle without entropy = %v", err)
	}
	// The roster step of plan "two" and the first step of plan "two-roster"
	// have one key.
	qualification := newCoverageQualificationActionFixture(t)
	if err := qualification.updatePlan(func(plan *competios.OrganiserOperationPlan) { plan.Qualifications[0].ID = "two-roster" }); err != nil {
		t.Fatal(err)
	}
	if err := qualification.interrupted(api4competios.OrganiserOperationQualifyChampion, "qualify"); err != nil {
		t.Fatal(err)
	}
	if qualified, err := qualification.qualifications.GetQualificationState(t.Context(), qualification.competitionID); err != nil || len(qualified.Relations) != 1 {
		t.Fatalf("relations = (%+v, %v)", qualified, err)
	}
	if _, err := qualification.operations.ReadOrganiserOperations(t.Context(), qualification.context); err != api4competios.ErrInvalid {
		t.Errorf("ambiguous choices = %v", err)
	}
}

// A receipt that only one of the ledger and the Competition holds means that
// they diverged. Recovery must not report either as the outcome.
func TestRecoveryRefusesDivergedReceipts(t *testing.T) {
	t.Parallel()
	for action, want := range map[api4competios.OrganiserOperationAction]error{
		api4competios.OrganiserOperationLockQualifiedRoster:    competios.ErrInvalidEventRoster,
		api4competios.OrganiserOperationCorrectQualifiedRoster: competios.ErrInvalidQualification,
	} {
		fixture := newCoverageQualificationActionFixture(t)
		steps := []api4competios.OrganiserOperationAction{api4competios.OrganiserOperationQualifyChampion, api4competios.OrganiserOperationQualifyChampion}
		if action == api4competios.OrganiserOperationCorrectQualifiedRoster {
			steps = append(steps, api4competios.OrganiserOperationLockQualifiedRoster, api4competios.OrganiserOperationLockQualifiedRoster)
		}
		for index, step := range steps {
			if err := fixture.interrupted(step, "prepare-"+string(rune('a'+index))); err != nil {
				t.Fatal(err)
			}
		}
		if action == api4competios.OrganiserOperationCorrectQualifiedRoster {
			if err := stageCoverageCorrection(fixture); err != nil {
				t.Fatal(err)
			}
		}
		before, err := fixture.competitions.GetCompetition(t.Context(), fixture.competitionID)
		if err != nil {
			t.Fatal(err)
		}
		workspace, err := fixture.operations.ReadOrganiserOperations(t.Context(), fixture.context)
		if err != nil {
			t.Fatal(err)
		}
		command := api4competios.OrganiserOperationCommand{Action: action, ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "diverge",
			SelectionHandle: coverageOrganiserOption(t, workspace, action).SelectionHandle}
		if _, err = fixture.operations.ExecuteOrganiserOperation(t.Context(), fixture.context, command); !errors.Is(err, errLostCompletion) {
			t.Fatal(err)
		}
		older := memoryrepo.New()
		if err = older.Create(t.Context(), before); err != nil {
			t.Fatal(err)
		}
		production := fixture.operations.(*productionOrganiserOperations)
		if production.compete, err = competios.NewService(older, fixture.ports, fixture.ports, fixture.ports, fixture.ports, fixture.ports, fixture.ports); err != nil {
			t.Fatal(err)
		}
		fixture.now = fixture.now.Add(organiserLease + time.Second)
		if _, err = fixture.operations.ExecuteOrganiserOperation(t.Context(), fixture.context, command); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", action, err, want)
		}
	}
}

func TestUnknownOrganiserActionsAreNeverRun(t *testing.T) {
	t.Parallel()
	production := newCoverageOrganiserFixture(t).operations.(*productionOrganiserOperations)
	choice := OrganiserOperationSelection{Action: "cancel"}
	if _, _, _, err := production.probe(t.Context(), OrganiserOperationContext{}, choice, "command"); err != errOrganiserOperation {
		t.Errorf("probe = %v", err)
	}
	if _, err := production.apply(t.Context(), OrganiserOperationContext{}, choice, "command"); err != errOrganiserOperation {
		t.Errorf("apply = %v", err)
	}
}

func TestPrivateSelectionRefusals(t *testing.T) {
	t.Parallel()
	for name, corrupt := range map[string]func(*OrganiserOperationSelection){
		"no key":               func(v *OrganiserOperationSelection) { v.Key = "" },
		"payload of two kinds": func(v *OrganiserOperationSelection) { v.ContestID = "contest" },
		"no payload":           func(v *OrganiserOperationSelection) { v.Seeding = nil },
		"unrecordable time": func(v *OrganiserOperationSelection) {
			v.RosterLock = &competios.EventRosterLockCommand{Entry: competios.Entry{Acceptance: competios.EntryAcceptance{AcceptedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}}}
		},
	} {
		selection := *validOrganiserRecord(eventApplicationNow).Selection
		corrupt(&selection)
		if validPrivateSelection(finaliseSelection(selection)) {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestMemoryHandlesExpireAndCompact(t *testing.T) {
	t.Parallel()
	ctx, now := t.Context(), eventApplicationNow
	repository, digest := new(MemoryOrganiserOperationHandleRepository), hashOrganiserHandle("command")
	record := func(name string) OrganiserOperationRecord {
		value := validOrganiserRecord(now)
		value.Hash = hashOrganiserHandle(name)
		if err := repository.CreateOrganiserOperation(ctx, value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	completed, unused := record("completed"), record("unused")
	if _, _, err := repository.ReserveOrganiserOperation(ctx, unused.Hash, digest, unused.ExpiresAt, unused.ExpiresAt.Add(organiserLease)); err != errOrganiserOperation {
		t.Errorf("expired handle was reserved: %v", err)
	}
	reserved, _, err := repository.ReserveOrganiserOperation(ctx, completed.Hash, digest, now, now.Add(organiserLease))
	if err != nil {
		t.Fatal(err)
	}
	outcome := api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: "lock-bracket"}
	complete := func() error {
		return repository.CompleteOrganiserOperation(ctx, completed.Hash, digest, reserved.RedemptionGeneration, outcome, now)
	}
	if err = complete(); err != nil {
		t.Fatal(err)
	}
	outcome.CompetitionVersion++
	if err = complete(); err != api4competios.ErrConflict {
		t.Errorf("another outcome = %v", err)
	}
	if _, err = repository.CompactOrganiserOperations(ctx, now, 0); err != errOrganiserOperation {
		t.Errorf("compaction without a limit = %v", err)
	}
	for _, step := range []struct {
		at   time.Time
		want int
		left int
	}{
		{now, 0, 2},
		{completed.PrivatePayloadExpiresAt, 2, 1}, // the unused one goes, the receipt stays
		{completed.PrivatePayloadExpiresAt, 0, 1},
		{completed.ReplayExpiresAt, 1, 0},
	} {
		result, err := repository.CompactOrganiserOperations(ctx, step.at, 10)
		if err != nil || result.Processed != step.want || result.More || len(repository.records) != step.left {
			t.Errorf("compaction at %v = (%+v, %v), %d left", step.at, result, err, len(repository.records))
		}
	}
}

// qualified is a Competition with one locked qualified roster, the ledger that
// says so, and the plan it came from.
func qualified(t *testing.T) (competios.OrganiserQualificationPlan, competios.CreatorProgrammeRecordID, *competios.QualificationState, *competios.Competition) {
	t.Helper()
	competition := &competios.Competition{ID: "competition-one", Version: 4, ParticipantKind: competios.ParticipantKindTeam}
	plan := coverageQualificationPlan("one", "creator-one", "champion-one", eventApplicationNow)
	recordID := competios.CreatorProgrammeRecordID("series-space:creator-one")
	state := &competios.QualificationState{TargetCompetitionID: competition.ID,
		Relations: []competios.QualificationRelation{coverageInitialRelation(plan, recordID, competition.ID, eventApplicationNow)}}
	lock, _, err := deriveQualificationSelection(plan, recordID, state, competition)
	if err != nil {
		t.Fatal(err)
	}
	competition.Entries = []competios.Entry{lock.RosterLock.Entry}
	state.EventRosters.Snapshots = []competios.EventRosterSnapshot{lock.RosterLock.Roster}
	return plan, recordID, state, competition
}

func TestStagedQualificationMustMatchTheLedger(t *testing.T) {
	t.Parallel()
	type (
		plan  = competios.OrganiserQualificationPlan
		state = competios.QualificationState
		cup   = competios.Competition
	)
	correct := func(v *plan) {
		v.RelationID, v.Roster.ID, v.ChampionUserID = "relation-two", "roster-two", "champion-two"
		v.Correction = &competios.OrganiserRosterCorrectionPlan{SupersedesRelationID: "relation-one", SupersededRosterID: "roster-one", Reason: "mistake"}
	}
	for name, corrupt := range map[string]func(*plan, *state, *cup){
		"another champion":        func(v *plan, _ *state, _ *cup) { v.ChampionUserID = "champion-two" },
		"roster without an entry": func(_ *plan, _ *state, v *cup) { v.Entries = nil },
		"roster under another ID": func(v *plan, _ *state, _ *cup) { v.Roster.ID = "roster-two" },
		"entry without a roster":  func(_ *plan, v *state, _ *cup) { v.EventRosters.Snapshots = nil },
		"unlockable roster": func(v *plan, s *state, c *cup) {
			s.EventRosters.Snapshots, c.Entries, v.Roster.SlotID = nil, nil, ""
		},
		"correction of nothing": func(v *plan, s *state, _ *cup) { correct(v); s.Relations = nil },
		"correction of another roster": func(v *plan, _ *state, _ *cup) {
			correct(v)
			v.Correction.SupersededRosterID = "roster-x"
		},
		"correction to nobody": func(v *plan, _ *state, _ *cup) { correct(v); v.ChampionUserID = "" },
	} {
		candidate, recordID, ledger, competition := qualified(t)
		if _, present, err := deriveQualificationSelection(candidate, recordID, ledger, competition); err != nil || present {
			t.Fatalf("intact ledger = (%t, %v)", present, err)
		}
		corrupt(&candidate, ledger, competition)
		if selection, present, err := deriveQualificationSelection(candidate, recordID, ledger, competition); err != errOrganiserOperation || present {
			t.Errorf("%s = (%+v, %v)", name, selection, err)
		}
	}
}

func TestStagedSeedingMustNameTheEntries(t *testing.T) {
	t.Parallel()
	entries := []competios.Entry{{ID: "a", SeedRank: 1}, {ID: "b"}}
	for name, test := range map[string]struct {
		input competios.SeedInput
		want  bool
	}{
		"random":                  {competios.SeedInput{Policy: competios.SeedPolicyRandom}, true},
		"random with an order":    {competios.SeedInput{Policy: competios.SeedPolicyRandom, AdminOrder: []competios.EntryID{"a", "b"}}, false},
		"ranked with no snapshot": {competios.SeedInput{Policy: competios.SeedPolicyRanked}, false},
		"ranked, one unranked":    {competios.SeedInput{Policy: competios.SeedPolicyRanked, RankingSnapshotID: "ranking"}, false},
		"incomplete order":        {competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"a"}}, false},
		"unknown policy":          {competios.SeedInput{Policy: "alphabetical"}, false},
	} {
		if got := stagedSeedingMatchesEntries(test.input, entries); got != test.want {
			t.Errorf("%s = %t", name, got)
		}
	}
}

func TestStagedLaunchNeedsAScheduledContest(t *testing.T) {
	t.Parallel()
	competition := &competios.Competition{ID: "cup", Version: 1}
	launch := competios.OrganiserContestLaunchPlan{ContestID: "contest"}
	if _, present, err := deriveLaunchSelection(launch, competition); err != nil || present {
		t.Errorf("before the bracket = (%t, %v)", present, err)
	}
	competition.Stages = []competios.Stage{{Contests: []competios.Contest{{ID: "contest", Status: competios.ContestStatusPending}}}}
	if _, present, err := deriveLaunchSelection(launch, competition); err != errOrganiserOperation || present {
		t.Errorf("unscheduled contest = (%t, %v)", present, err)
	}
}

// Every durable view that the choices are joined from must agree.
func TestOrganiserChoicesNeedAgreeingViews(t *testing.T) {
	t.Parallel()
	type command = api4competios.OrganiserOperationsWorkspaceDTO
	read := func(f *coverageQualificationActionFixture) (command, error) {
		return f.operations.ReadOrganiserOperations(context.Background(), f.context)
	}
	for name, corrupt := range map[string]func(*coverageQualificationActionFixture) error{
		"commitment is not confirmed": func(f *coverageQualificationActionFixture) error {
			facts := f.operations.(*productionOrganiserOperations).facts
			facts.series = rewrittenAggregate{facts.series, func(v *series.Series) {
				application := v.Applications["creator-one"]
				application.State = series.ApplicationDeclined
				v.Applications["creator-one"] = application
			}}
			return nil
		},
		"seeding names nobody": func(f *coverageQualificationActionFixture) error {
			for _, step := range []string{"a", "b"} {
				if err := f.interrupted(api4competios.OrganiserOperationQualifyChampion, step); err != nil {
					return err
				}
			}
			for _, step := range []string{"c", "d"} {
				if err := f.interrupted(api4competios.OrganiserOperationLockQualifiedRoster, step); err != nil {
					return err
				}
			}
			return f.updatePlan(func(plan *competios.OrganiserOperationPlan) {
				plan.Seeding = &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"x", "y"}}
			})
		},
	} {
		fixture := newCoverageQualificationActionFixture(t)
		if choices, err := read(fixture); err != nil || len(choices.Options) != 2 {
			t.Fatalf("intact views = (%+v, %v)", choices, err)
		}
		if err := corrupt(fixture); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := read(fixture); err != api4competios.ErrInvalid {
			t.Errorf("%s = %v", name, err)
		}
	}
	bracket := newCoverageOrganiserFixture(t)
	competition, err := bracket.competitions.GetCompetition(t.Context(), bracket.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bracket.operations.(*productionOrganiserOperations).facts.derive(t.Context(), "another-space", "edition-one", competition); err != errOrganiserOperation {
		t.Errorf("choices for another Space = %v", err)
	}
	bracketWithout := func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		plan.ContestLaunches = []competios.OrganiserContestLaunchPlan{{ContestID: "unknown"}}
		return nil
	}
	bracket.executeWithRecovery(t, api4competios.OrganiserOperationLockBracket, "bracket")
	if _, err := bracket.plans.UpdateOrganiserOperationPlan(t.Context(), competios.SpaceID(bracket.context.SeriesSpace), string(bracket.context.EditionID), bracketWithout); err != nil {
		t.Fatal(err)
	}
	if _, err := bracket.operations.ReadOrganiserOperations(t.Context(), bracket.context); err != api4competios.ErrInvalid {
		t.Errorf("launch of an unknown contest = %v", err)
	}
}

type rewrittenAggregate struct {
	series.Repository
	rewrite func(*series.Series)
}

func (r rewrittenAggregate) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	value, err := r.Repository.Get(ctx, id)
	if err == nil {
		r.rewrite(value)
	}
	return value, err
}

type failingMirror struct{ err error }

func (m *failingMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	return m.err
}

type outboxAuthority struct{}

func (outboxAuthority) ReserveQualificationOutboxRepair(_ context.Context, job competios.QualificationOutboxJob) (competios.QualificationOutboxAuthorityReservation, error) {
	return competios.QualificationOutboxAuthorityReservation{ID: "grant", DeploymentID: job.DeploymentID, JobID: job.JobID, Purpose: job.Purpose}, nil
}

func TestOutboxCronDeliversWhatTheMirrorMissed(t *testing.T) {
	t.Parallel()
	fixture, mirror := newCoverageQualificationActionFixture(t), &failingMirror{errors.New("mirror is down")}
	repository, ports := fixture.qualifications, fixture.ports
	qualify, err := competios.NewQualificationService(repository, ports, ports, mirror, repository)
	if err != nil {
		t.Fatal(err)
	}
	fixture.operations.(*productionOrganiserOperations).qualify = qualify
	workspace, err := fixture.operations.ReadOrganiserOperations(t.Context(), fixture.context)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.operations.ExecuteOrganiserOperation(t.Context(), fixture.context, api4competios.OrganiserOperationCommand{
		Action: api4competios.OrganiserOperationQualifyChampion, SelectionHandle: workspace.Options[0].SelectionHandle,
		ExpectedVersion: workspace.CompetitionVersion, IdempotencyKey: "qualify"}); !errors.Is(err, mirror.err) {
		t.Fatalf("qualification = %v", err)
	}
	service, err := competios.NewQualificationOutboxRepairService(repository, outboxAuthority{}, mirror, func() time.Time { return fixture.now })
	if err != nil {
		t.Fatal(err)
	}
	config := QualificationOutboxCronConfig{Service: service, Limits: competios.DefaultQualificationOutboxRepairLimits(),
		Job: competios.QualificationOutboxJob{DeploymentID: "test", JobID: "outbox", Purpose: competios.QualificationOutboxRepairPurpose}}
	cron, err := NewQualificationOutboxCron(config)
	if err != nil {
		t.Fatal(err)
	}
	mirror.err = nil
	if stats, err := cron.Run(t.Context()); err != nil || stats.Delivered != 1 || stats.Pending != 1 {
		t.Errorf("first run = (%+v, %v)", stats, err)
	}
	if stats, err := cron.Run(t.Context()); err != nil || stats.ScannedTargets != 0 {
		t.Errorf("second run = (%+v, %v)", stats, err)
	}
	config.Job.Purpose = "anything"
	if cron, err := NewQualificationOutboxCron(config); err == nil || cron != nil {
		t.Error("a cron with another purpose was built")
	}
	if _, err := (*QualificationOutboxCron)(nil).Run(t.Context()); err == nil {
		t.Error("an unconfigured cron ran")
	}
}
