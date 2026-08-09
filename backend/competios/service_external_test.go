package competios_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
	"github.com/sneat-co/ext-competios/backend/contract4competiostest"
)

var serviceTestNow = time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)

type fakeEnrollmentAuthorizer struct {
	err error
}

func (f *fakeEnrollmentAuthorizer) AuthorizeEnrollment(
	context.Context,
	competios.Competition,
	competios.Entry,
) error {
	return f.err
}

type fakeTeamAuthority struct {
	err error
}

func (f *fakeTeamAuthority) ValidateTeamAcceptance(
	context.Context,
	competios.SpaceID,
	competios.EntryAcceptance,
	[]competios.RosterMember,
) error {
	return f.err
}

type fakeAdjudicationAuthorizer struct {
	err error
}

func (f *fakeAdjudicationAuthorizer) AuthorizeAdjudication(
	context.Context,
	competios.Competition,
	competios.Contest,
	competios.AdjudicationInput,
) error {
	return f.err
}

type fakeResultAuthorizer struct {
	err error
}

func (f *fakeResultAuthorizer) AuthorizeResult(
	context.Context,
	competios.Competition,
	competios.Contest,
	competios.OrderedResult,
) error {
	return f.err
}

type fakeRulesets struct {
	competitionErr error
	entryErr       error
	lineupsErr     error
	resultErr      error
	allowTies      bool
}

type fakeGameLauncher struct {
	err      error
	calls    int
	requests []contract4competios.LaunchRequest
	commands map[string][32]byte
	games    map[string]string
}

func (*fakeGameLauncher) AdapterID() string { return "chess-raiders" }
func (*fakeGameLauncher) GameID() string    { return "chess-raiders" }

type fakeScheduling struct {
	err             error
	confirmationErr error
	calls           int
	commands        map[string][32]byte
	requestID       map[string]string
}

func (f *fakeScheduling) AuthorizeScheduleConfirmation(
	_ context.Context,
	_ string,
	_ competios.CompetitionID,
	contest competios.Contest,
	startsAt time.Time,
) error {
	if f.confirmationErr != nil {
		return f.confirmationErr
	}
	if contest.Scheduling.RequestID == "" ||
		startsAt.Before(contest.Scheduling.WindowStartsAt) ||
		startsAt.After(contest.Scheduling.WindowEndsAt) {
		return errors.New("untrusted schedule confirmation")
	}
	return nil
}

func (f *fakeScheduling) CreateSchedulingRequest(
	_ context.Context,
	commandID string,
	competitionID competios.CompetitionID,
	contest competios.Contest,
	windowStartsAt time.Time,
	windowEndsAt time.Time,
	deadlineAt time.Time,
) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	payload, err := json.Marshal(struct {
		CompetitionID competios.CompetitionID
		ContestID     competios.ContestID
		WindowStart   time.Time
		WindowEnd     time.Time
		Deadline      time.Time
	}{
		CompetitionID: competitionID,
		ContestID:     contest.ID,
		WindowStart:   windowStartsAt,
		WindowEnd:     windowEndsAt,
		Deadline:      deadlineAt,
	})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	if previous, ok := f.commands[commandID]; ok {
		if previous != hash {
			return "", competios.ErrCommandConflict
		}
		return f.requestID[commandID], nil
	}
	if f.commands == nil {
		f.commands = make(map[string][32]byte)
		f.requestID = make(map[string]string)
	}
	requestID := fmt.Sprintf("schedule-%d", len(f.commands)+1)
	f.commands[commandID] = hash
	f.requestID[commandID] = requestID
	return requestID, nil
}

func TestFakeSchedulingPortConformance(t *testing.T) {
	violations := competiostest.CheckSchedulingPort(func() competios.SchedulingPort {
		return &fakeScheduling{}
	})
	if len(violations) != 0 {
		t.Fatalf("fake scheduling port violations: %v", violations)
	}
}

func (f *fakeGameLauncher) LaunchContest(
	_ context.Context,
	request contract4competios.LaunchRequest,
) (contract4competios.LaunchOutcome, error) {
	f.calls++
	if f.err != nil {
		return contract4competios.LaunchOutcome{}, f.err
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return contract4competios.LaunchOutcome{}, err
	}
	hash := sha256.Sum256(payload)
	if previous, ok := f.commands[request.CommandID]; ok {
		if previous != hash {
			return contract4competios.LaunchOutcome{}, contract4competios.ErrCommandConflict
		}
		return contract4competios.LaunchOutcome{
			GameInstanceID: f.games[request.CommandID],
			Replayed:       true,
		}, nil
	}
	if f.commands == nil {
		f.commands = make(map[string][32]byte)
		f.games = make(map[string]string)
	}
	gameID := fmt.Sprintf("game-%d", len(f.commands)+1)
	f.commands[request.CommandID] = hash
	f.games[request.CommandID] = gameID
	f.requests = append(f.requests, request)
	return contract4competios.LaunchOutcome{GameInstanceID: gameID}, nil
}

func (f *fakeRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return f.competitionErr
}

func (f *fakeRulesets) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return f.entryErr
}

func (f *fakeRulesets) ValidateLineups(
	_ context.Context,
	_ competios.RulesetRef,
	contest competios.Contest,
	lineups []competios.LineupSnapshot,
) error {
	if f.lineupsErr != nil {
		return f.lineupsErr
	}
	if len(lineups) != len(contest.Slots) {
		return errors.New("lineups do not match contest slots")
	}
	for i, lineup := range lineups {
		if lineup.EntryID != contest.Slots[i].EntryID || len(lineup.Members) == 0 {
			return errors.New("invalid lineup")
		}
		for _, member := range lineup.Members {
			if member.UserID == "" {
				return errors.New("invalid lineup member")
			}
		}
	}
	return nil
}

func (f *fakeRulesets) ValidateResult(
	_ context.Context,
	_ competios.RulesetRef,
	contest competios.Contest,
	result competios.OrderedResult,
) error {
	if f.resultErr != nil {
		return f.resultErr
	}
	if len(result.Placements) != len(contest.Slots) {
		return errors.New("placements do not match contest slots")
	}
	expected := make(map[competios.EntryID]struct{}, len(contest.Slots))
	for _, slot := range contest.Slots {
		expected[slot.EntryID] = struct{}{}
	}
	previousRank := 0
	seenRanks := make(map[int]struct{}, len(result.Placements))
	for _, placement := range result.Placements {
		if placement.Rank < previousRank ||
			(!f.allowTies && placement.Rank == previousRank) {
			return errors.New("placements are not strictly ordered")
		}
		previousRank = placement.Rank
		if _, duplicate := seenRanks[placement.Rank]; duplicate && !f.allowTies {
			return errors.New("duplicate rank")
		}
		seenRanks[placement.Rank] = struct{}{}
		if _, ok := expected[placement.EntryID]; !ok {
			return errors.New("unknown participant")
		}
		delete(expected, placement.EntryID)
	}
	if len(expected) != 0 {
		return errors.New("missing participant")
	}
	return nil
}

func TestFakeGameLauncherConformance(t *testing.T) {
	violations := contract4competiostest.CheckGameLauncher(func() contract4competios.GameLauncher {
		return &fakeGameLauncher{}
	})
	if len(violations) != 0 {
		t.Fatalf("fake game launcher violations: %v", violations)
	}
}

func TestFakeRulesetValidatorConformance(t *testing.T) {
	violations := competiostest.CheckRulesetValidator(func() competios.RulesetValidator {
		return &fakeRulesets{}
	})
	if len(violations) != 0 {
		t.Fatalf("fake ruleset validator violations: %v", violations)
	}
}

func TestNewServiceRequiresSecurityAndRulesetPorts(t *testing.T) {
	repository := memoryrepo.New()
	authorizer := &fakeEnrollmentAuthorizer{}
	rulesets := &fakeRulesets{}
	adjudicator := &fakeAdjudicationAuthorizer{}
	resultAuthorizer := &fakeResultAuthorizer{}
	scheduling := &fakeScheduling{}
	launcher := &fakeGameLauncher{}
	for name, create := range map[string]func() (*competios.Service, error){
		"repository": func() (*competios.Service, error) {
			return competios.NewService(nil, authorizer, nil, adjudicator, resultAuthorizer, rulesets, scheduling, launcher)
		},
		"authorizer": func() (*competios.Service, error) {
			return competios.NewService(repository, nil, nil, adjudicator, resultAuthorizer, rulesets, scheduling, launcher)
		},
		"adjudicator": func() (*competios.Service, error) {
			return competios.NewService(repository, authorizer, nil, nil, resultAuthorizer, rulesets, scheduling, launcher)
		},
		"result-authorizer": func() (*competios.Service, error) {
			return competios.NewService(repository, authorizer, nil, adjudicator, nil, rulesets, scheduling, launcher)
		},
		"rulesets": func() (*competios.Service, error) {
			return competios.NewService(repository, authorizer, nil, adjudicator, resultAuthorizer, nil, scheduling, launcher)
		},
		"scheduling": func() (*competios.Service, error) {
			return competios.NewService(repository, authorizer, nil, adjudicator, resultAuthorizer, rulesets, nil, launcher)
		},
		"launcher": func() (*competios.Service, error) {
			return competios.NewService(repository, authorizer, nil, adjudicator, resultAuthorizer, rulesets, scheduling, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := create(); !errors.Is(err, competios.ErrPortNotConfigured) {
				t.Fatalf("NewService() error = %v, want ErrPortNotConfigured", err)
			}
		})
	}
}

func TestTeamEnrollmentRequiresAuthorizerAuthorityAndRulesetValidation(t *testing.T) {
	ctx := context.Background()
	repository := memoryrepo.New()
	authorizer := &fakeEnrollmentAuthorizer{}
	teamAuthority := &fakeTeamAuthority{}
	rulesets := &fakeRulesets{}
	service, err := competios.NewService(
		repository,
		authorizer,
		teamAuthority,
		&fakeAdjudicationAuthorizer{},
		&fakeResultAuthorizer{},
		rulesets,
		&fakeScheduling{},
		&fakeGameLauncher{},
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	createOutcome, competition, err := service.CreateCompetition(ctx, "create-team-cup", competios.NewCompetitionInput{
		ID:               "cup",
		Name:             "Cup",
		OwnerSpaceID:     "owner",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindTeam,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyApprovalRequired,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    serviceTestNow,
	})
	if err != nil {
		t.Fatalf("CreateCompetition() error = %v", err)
	}
	if createOutcome.Replayed || createOutcome.CompetitionID != competition.ID {
		t.Fatalf("CreateCompetition() outcome = %+v", createOutcome)
	}
	rulesets.competitionErr = errors.New("temporarily unavailable")
	replayOutcome, replayedCompetition, err := service.CreateCompetition(
		ctx,
		"create-team-cup",
		competios.NewCompetitionInput{
			ID:               "cup",
			Name:             "Cup",
			OwnerSpaceID:     "owner",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  competios.ParticipantKindTeam,
			Visibility:       competios.VisibilityPublic,
			EnrollmentPolicy: competios.EnrollmentPolicyApprovalRequired,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
			CreatedAt:    serviceTestNow,
		},
	)
	if err != nil || !replayOutcome.Replayed || replayedCompetition.ID != competition.ID {
		t.Fatalf("CreateCompetition() replay = %+v, %+v, %v", replayOutcome, replayedCompetition, err)
	}
	rulesets.competitionErr = nil
	entry := competios.Entry{
		ID:            "entry-1",
		ParticipantID: "team-space-1",
		Kind:          competios.ParticipantKindTeam,
		Roster:        []competios.RosterMember{{UserID: "captain-1"}},
		Acceptance: competios.EntryAcceptance{
			ActorUserID: "captain-1",
			ActorRole:   "captain",
			EvidenceID:  "authority-revision-1",
			AcceptedAt:  serviceTestNow,
		},
	}
	denied := errors.New("denied")
	authorizer.err = denied
	if _, err := service.Enroll(ctx, competition.ID, "enroll-denied", entry, serviceTestNow); !errors.Is(err, denied) {
		t.Fatalf("Enroll() authorizer error = %v, want denied", err)
	}
	authorizer.err = nil
	teamAuthority.err = denied
	if _, err := service.Enroll(ctx, competition.ID, "enroll-no-authority", entry, serviceTestNow); !errors.Is(err, denied) {
		t.Fatalf("Enroll() team authority error = %v, want denied", err)
	}
	teamAuthority.err = nil
	rulesets.entryErr = denied
	if _, err := service.Enroll(ctx, competition.ID, "enroll-invalid-ruleset", entry, serviceTestNow); !errors.Is(err, denied) {
		t.Fatalf("Enroll() ruleset error = %v, want denied", err)
	}
	rulesets.entryErr = nil
	if _, err := service.Enroll(ctx, competition.ID, "enroll", entry, serviceTestNow); err != nil {
		t.Fatalf("Enroll() error = %v", err)
	}
	authorizer.err = denied
	teamAuthority.err = denied
	rulesets.entryErr = denied
	replay, err := service.Enroll(ctx, competition.ID, "enroll", entry, serviceTestNow.Add(time.Hour))
	if err != nil || !replay.Replayed {
		t.Fatalf("Enroll() replay before external validation = %+v, %v", replay, err)
	}
	stored, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatalf("GetCompetition() error = %v", err)
	}
	if len(stored.Entries) != 1 || stored.Entries[0].ParticipantID != entry.ParticipantID {
		t.Fatalf("stored entries = %+v", stored.Entries)
	}
}

func TestServiceDrivesCompleteIndividualContestLifecycle(t *testing.T) {
	ctx := context.Background()
	repository := memoryrepo.New()
	rulesets := &fakeRulesets{}
	scheduling := &fakeScheduling{}
	launcher := &fakeGameLauncher{}
	resultAuthorizer := &fakeResultAuthorizer{}
	startAuthorizer := &fakeContestStartAuthorizer{}
	service, err := competios.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		nil,
		&fakeAdjudicationAuthorizer{},
		resultAuthorizer,
		rulesets,
		scheduling,
		launcher,
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-individual-cup", competios.NewCompetitionInput{
		ID:               "individual-cup",
		Name:             "Individual Cup",
		OwnerSpaceID:     "owner",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindIndividual,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: serviceTestNow,
	})
	if err != nil {
		t.Fatalf("CreateCompetition() error = %v", err)
	}
	for i, userID := range []string{"user-1", "user-2"} {
		entry := competios.Entry{
			ID:            competios.EntryID("entry-" + userID),
			ParticipantID: competios.ParticipantID(userID),
			Kind:          competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: userID,
				ActorRole:   "self",
				EvidenceID:  "authenticated-" + userID,
				AcceptedAt:  serviceTestNow,
			},
		}
		if _, err := service.Enroll(
			ctx,
			competition.ID,
			"enroll-"+userID,
			entry,
			serviceTestNow.Add(time.Duration(i)*time.Minute),
		); err != nil {
			t.Fatalf("Enroll(%s) error = %v", userID, err)
		}
	}
	if _, err := service.LockEnrollment(
		ctx,
		competition.ID,
		"lock",
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  []competios.EntryID{"entry-user-1", "entry-user-2"},
			ActorUserID: "organiser",
		},
		serviceTestNow,
	); err != nil {
		t.Fatalf("LockEnrollment() error = %v", err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatalf("GetCompetition() error = %v", err)
	}
	contest := competition.Stages[0].Contests[0]
	temporarySchedulingFailure := errors.New("temporary scheduling service failure")
	scheduling.err = temporarySchedulingFailure
	if _, err := service.RequestScheduling(
		ctx,
		competition.ID,
		"schedule",
		contest.ID,
		serviceTestNow.Add(-time.Hour),
		serviceTestNow.Add(time.Hour),
		serviceTestNow.Add(30*time.Minute),
		serviceTestNow.Add(-2*time.Hour),
	); !errors.Is(err, temporarySchedulingFailure) {
		t.Fatalf("RequestScheduling() temporary error = %v", err)
	}
	storedAfterSchedulingFailure, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	pendingSchedulingContest := storedAfterSchedulingFailure.Stages[0].Contests[0]
	if pendingSchedulingContest.PendingScheduling == nil ||
		pendingSchedulingContest.Scheduling.Status != competios.SchedulingStatusNotRequested {
		t.Fatalf("failed scheduling reservation = %+v", pendingSchedulingContest)
	}
	if _, err = service.Withdraw(
		ctx,
		competition.ID,
		"withdraw-during-scheduling",
		"entry-user-1",
		serviceTestNow,
	); !errors.Is(err, competios.ErrExternalOperationPending) {
		t.Fatalf(
			"Withdraw() during scheduling reservation error = %v, want ErrExternalOperationPending",
			err,
		)
	}
	if _, err = service.RequestScheduling(
		ctx,
		competition.ID,
		"conflicting-schedule",
		contest.ID,
		serviceTestNow.Add(-time.Hour),
		serviceTestNow.Add(time.Hour),
		serviceTestNow.Add(30*time.Minute),
		serviceTestNow,
	); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("conflicting pending RequestScheduling() error = %v, want ErrCommandConflict", err)
	}
	scheduling.err = nil
	if _, err := service.RequestScheduling(
		ctx,
		competition.ID,
		"schedule",
		contest.ID,
		serviceTestNow.Add(-time.Hour),
		serviceTestNow.Add(time.Hour),
		serviceTestNow.Add(30*time.Minute),
		serviceTestNow.Add(-2*time.Hour),
	); err != nil {
		t.Fatalf("RequestScheduling() error = %v", err)
	}
	if scheduling.calls != 2 {
		t.Fatalf("scheduling calls = %d, want temporary failure + retry", scheduling.calls)
	}
	untrustedConfirmation := errors.New("schedule confirmation is not from ToGethered")
	scheduling.confirmationErr = untrustedConfirmation
	if _, err := service.ConfirmSchedule(
		ctx,
		competition.ID,
		"untrusted-confirm",
		contest.ID,
		serviceTestNow,
		serviceTestNow.Add(-time.Minute),
	); !errors.Is(err, untrustedConfirmation) {
		t.Fatalf("ConfirmSchedule() untrusted source error = %v", err)
	}
	scheduling.confirmationErr = nil
	if _, err := service.ConfirmSchedule(
		ctx,
		competition.ID,
		"confirm",
		contest.ID,
		serviceTestNow,
		serviceTestNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("ConfirmSchedule() error = %v", err)
	}
	lineups := []competios.LineupSnapshot{
		{EntryID: "entry-user-1", Members: []competios.RosterMember{{UserID: "user-1"}}},
		{EntryID: "entry-user-2", Members: []competios.RosterMember{{UserID: "user-2"}}},
	}
	if _, err := service.LockLineups(
		ctx,
		competition.ID,
		"lineups",
		contest.ID,
		lineups,
		serviceTestNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("LockLineups() error = %v", err)
	}
	rulesets.lineupsErr = errors.New("temporarily unavailable")
	lineupReplay, err := service.LockLineups(
		ctx,
		competition.ID,
		"lineups",
		contest.ID,
		lineups,
		serviceTestNow,
	)
	if err != nil || !lineupReplay.Replayed {
		t.Fatalf("LockLineups() replay before ruleset validation = %+v, %v", lineupReplay, err)
	}
	rulesets.lineupsErr = nil
	temporaryLaunchFailure := errors.New("temporary game service failure")
	launcher.err = temporaryLaunchFailure
	if _, err := service.LaunchContest(
		ctx,
		competition.ID,
		"launch",
		contest.ID,
		[]competios.SideAssignmentInput{
			{EntryID: "entry-user-1", Side: "white"},
			{EntryID: "entry-user-2", Side: "black"},
		},
		serviceTestNow.Add(-time.Minute),
	); !errors.Is(err, temporaryLaunchFailure) {
		t.Fatalf("LaunchContest() temporary error = %v", err)
	}
	storedAfterFailure, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	pendingContest := storedAfterFailure.Stages[0].Contests[0]
	if pendingContest.PendingGameLaunch == nil || pendingContest.GameBinding != nil {
		t.Fatalf("failed launch reservation = %+v", pendingContest)
	}
	if _, err = service.AdjudicateContest(
		ctx,
		competition.ID,
		"void-during-launch",
		competios.AdjudicationInput{
			ID:               "void-during-launch",
			ContestID:        contest.ID,
			Action:           competios.AdjudicationActionVoid,
			ActorUserID:      "organiser",
			Reason:           "concurrent administrative cancellation",
			ExpectedRevision: pendingContest.Revision,
		},
		serviceTestNow,
	); !errors.Is(err, competios.ErrExternalOperationPending) {
		t.Fatalf(
			"AdjudicateContest() during launch reservation error = %v, want ErrExternalOperationPending",
			err,
		)
	}
	if _, err := service.LaunchContest(
		ctx,
		competition.ID,
		"conflicting-launch",
		contest.ID,
		[]competios.SideAssignmentInput{
			{EntryID: "entry-user-1", Side: "white"},
			{EntryID: "entry-user-2", Side: "black"},
		},
		serviceTestNow,
	); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("conflicting pending LaunchContest() error = %v, want ErrCommandConflict", err)
	}
	launcher.err = nil
	launch, err := service.LaunchContest(
		ctx,
		competition.ID,
		"launch",
		contest.ID,
		[]competios.SideAssignmentInput{
			{EntryID: "entry-user-1", Side: "white"},
			{EntryID: "entry-user-2", Side: "black"},
		},
		serviceTestNow.Add(-time.Minute),
	)
	if err != nil || launch.GameInstanceID != "game-1" ||
		launcher.calls != 2 || len(launcher.requests) != 1 {
		t.Fatalf(
			"LaunchContest() = %+v, calls=%d requests=%d, %v",
			launch,
			launcher.calls,
			len(launcher.requests),
			err,
		)
	}
	launchReplay, err := service.LaunchContest(
		ctx,
		competition.ID,
		"launch",
		contest.ID,
		[]competios.SideAssignmentInput{
			{EntryID: "entry-user-1", Side: "white"},
			{EntryID: "entry-user-2", Side: "black"},
		},
		serviceTestNow,
	)
	if err != nil || !launchReplay.Replayed ||
		launcher.calls != 2 || len(launcher.requests) != 1 {
		t.Fatalf(
			"LaunchContest() replay = %+v, calls=%d requests=%d, %v",
			launchReplay,
			launcher.calls,
			len(launcher.requests),
			err,
		)
	}
	startSink := competios.ContestStartSinkAdapter{
		Service:    service,
		Authorizer: startAuthorizer,
	}
	if _, err := startSink.SubmitContestStart(ctx, "start", contract4competios.ContestStart{
		ID:             "start-1",
		CompetitionID:  contract4competios.CompetitionID(competition.ID),
		ContestID:      contract4competios.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      serviceTestNow,
	}); err != nil {
		t.Fatalf("SubmitContestStart() error = %v", err)
	}
	result := competios.OrderedResult{
		ID:             "result-1",
		ContestID:      contest.ID,
		RulesetVersion: "v1",
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		Placements: []competios.Placement{
			{EntryID: "entry-user-1", Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: "entry-user-2", Rank: 2, Status: competios.PlacementStatusFinished},
		},
	}
	unauthorizedResult := errors.New("result source is not the bound game adapter")
	resultAuthorizer.err = unauthorizedResult
	if _, err := service.SubmitResult(
		ctx,
		competition.ID,
		"unauthorized-result",
		result,
		serviceTestNow,
	); !errors.Is(err, unauthorizedResult) {
		t.Fatalf("SubmitResult() unauthorized source error = %v", err)
	}
	resultAuthorizer.err = nil
	outcome, err := service.SubmitResult(
		ctx,
		competition.ID,
		"result",
		result,
		serviceTestNow,
	)
	if err != nil {
		t.Fatalf("SubmitResult() error = %v", err)
	}
	if !outcome.CompetitionEnded {
		t.Fatalf("SubmitResult() outcome = %+v, want ended", outcome)
	}
	rulesets.resultErr = errors.New("temporarily unavailable")
	resultAuthorizer.err = errors.New("temporarily unauthorized")
	resultReplay, err := service.SubmitResult(
		ctx,
		competition.ID,
		"result",
		result,
		serviceTestNow.Add(time.Hour),
	)
	if err != nil || !resultReplay.Replayed || !resultReplay.CompetitionEnded {
		t.Fatalf("SubmitResult() replay before ruleset validation = %+v, %v", resultReplay, err)
	}
	stored, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatalf("GetCompetition() error = %v", err)
	}
	if stored.Status != competios.CompetitionStatusCompleted {
		t.Fatalf("competition status = %q, want completed", stored.Status)
	}
}

func TestServiceWithdrawAndSchedulingDeadline(t *testing.T) {
	ctx := context.Background()
	repository := memoryrepo.New()
	adjudicator := &fakeAdjudicationAuthorizer{}
	service, err := competios.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		nil,
		adjudicator,
		&fakeResultAuthorizer{},
		&fakeRulesets{},
		&fakeScheduling{},
		&fakeGameLauncher{},
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-deadline-cup", competios.NewCompetitionInput{
		ID:               "deadline-cup",
		Name:             "Deadline Cup",
		OwnerSpaceID:     "owner",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindIndividual,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: serviceTestNow,
	})
	if err != nil {
		t.Fatalf("CreateCompetition() error = %v", err)
	}
	for _, userID := range []string{"one", "two", "waitlisted"} {
		if _, err := service.Enroll(ctx, competition.ID, "enroll-"+userID, competios.Entry{
			ID:            competios.EntryID(userID),
			ParticipantID: competios.ParticipantID(userID),
			Kind:          competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: userID,
				ActorRole:   "self",
				EvidenceID:  "auth-" + userID,
				AcceptedAt:  serviceTestNow,
			},
		}, serviceTestNow); err != nil {
			t.Fatalf("Enroll(%s) error = %v", userID, err)
		}
	}
	withdrawal, err := service.Withdraw(ctx, competition.ID, "withdraw", "one", serviceTestNow)
	if err != nil || withdrawal.PromotedEntryID != "waitlisted" {
		t.Fatalf("Withdraw() = %+v, %v", withdrawal, err)
	}
	if _, err := service.LockEnrollment(
		ctx,
		competition.ID,
		"lock",
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  []competios.EntryID{"two", "waitlisted"},
			ActorUserID: "organiser",
		},
		serviceTestNow,
	); err != nil {
		t.Fatalf("LockEnrollment() error = %v", err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatalf("GetCompetition() error = %v", err)
	}
	contest := competition.Stages[0].Contests[0]
	deadline := serviceTestNow.Add(time.Hour)
	if _, err := service.RequestScheduling(
		ctx,
		competition.ID,
		"schedule",
		contest.ID,
		serviceTestNow,
		serviceTestNow.Add(24*time.Hour),
		deadline,
		serviceTestNow,
	); err != nil {
		t.Fatalf("RequestScheduling() error = %v", err)
	}
	outcome, err := service.MarkSchedulingDeadlineMissed(
		ctx,
		competition.ID,
		"deadline",
		contest.ID,
		deadline,
	)
	if err != nil || outcome.Status != competios.SchedulingStatusAwaitingAdjudication {
		t.Fatalf("MarkSchedulingDeadlineMissed() = %+v, %v", outcome, err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest = competition.Stages[0].Contests[0]
	input := competios.AdjudicationInput{
		ID:               "deadline-forfeit",
		ContestID:        contest.ID,
		Action:           competios.AdjudicationActionForfeit,
		ActorUserID:      "organiser",
		Reason:           "no schedule was agreed before the deadline",
		ExpectedRevision: contest.Revision,
		ForfeitedEntryID: "two",
	}
	denied := errors.New("not a competition administrator")
	adjudicator.err = denied
	if _, err = service.AdjudicateContest(
		ctx,
		competition.ID,
		"deadline-adjudication",
		input,
		deadline,
	); !errors.Is(err, denied) {
		t.Fatalf("AdjudicateContest() authorization error = %v", err)
	}
	adjudicator.err = nil
	adjudication, err := service.AdjudicateContest(
		ctx,
		competition.ID,
		"deadline-adjudication",
		input,
		deadline,
	)
	if err != nil ||
		!adjudication.CompetitionEnded ||
		len(adjudication.AdvancedEntryIDs) != 1 ||
		adjudication.AdvancedEntryIDs[0] != "waitlisted" {
		t.Fatalf("AdjudicateContest() = %+v, %v", adjudication, err)
	}
	adjudicator.err = denied
	replay, err := service.AdjudicateContest(
		ctx,
		competition.ID,
		"deadline-adjudication",
		input,
		deadline.Add(time.Hour),
	)
	if err != nil || !replay.Replayed || !replay.CompetitionEnded {
		t.Fatalf("AdjudicateContest() replay before authorization = %+v, %v", replay, err)
	}
}
