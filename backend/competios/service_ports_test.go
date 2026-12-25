package competios

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// scriptedPorts implements every port of Service. The script can fail each of
// their calls; envelope and launchErr replace the answers of the provider.
type scriptedPorts struct {
	testExecutionProvider
	*faulttest.Script
	store     *ingressRepository
	envelope  contract4competios.ExecutionLaunchEnvelope
	launchErr error
}

func (p *scriptedPorts) Create(ctx context.Context, competition *Competition) error {
	return p.Result("Create", p.store.Create(ctx, competition))
}

func (p *scriptedPorts) Get(ctx context.Context, id CompetitionID) (*Competition, error) {
	competition, err := p.store.Get(ctx, id)
	return competition, p.Result("Get", err)
}

func (p *scriptedPorts) Update(ctx context.Context, id CompetitionID, update func(*Competition) error) (*Competition, error) {
	competition, err := p.store.Update(ctx, id, update)
	return competition, p.Result("Update", err)
}

func (p *scriptedPorts) AuthorizeEnrollment(context.Context, Competition, Entry) error {
	return p.Result("AuthorizeEnrollment", nil)
}

func (p *scriptedPorts) ValidateTeamAcceptance(context.Context, SpaceID, EntryAcceptance, []RosterMember) error {
	return p.Result("ValidateTeamAcceptance", nil)
}

func (p *scriptedPorts) AuthorizeAdjudication(context.Context, Competition, Contest, AdjudicationInput) error {
	return p.Result("AuthorizeAdjudication", nil)
}

func (p *scriptedPorts) ValidateCompetition(context.Context, RulesetRef) error {
	return p.Result("ValidateCompetition", nil)
}

func (p *scriptedPorts) ValidateEntry(context.Context, RulesetRef, Entry) error {
	return p.Result("ValidateEntry", nil)
}

func (p *scriptedPorts) ValidateLineups(context.Context, RulesetRef, Contest, []LineupSnapshot) error {
	return p.Result("ValidateLineups", nil)
}

func (p *scriptedPorts) ValidateResult(context.Context, RulesetRef, Contest, OrderedResult) error {
	return p.Result("ValidateResult", nil)
}

func (p *scriptedPorts) CreateSchedulingRequest(_ context.Context, commandID string, _ CompetitionID, _ Contest, _, _, _ time.Time) (string, error) {
	return "request-" + commandID, p.Result("CreateSchedulingRequest", nil)
}

func (p *scriptedPorts) AuthorizeScheduleConfirmation(context.Context, string, CompetitionID, Contest, time.Time) error {
	return p.Result("AuthorizeScheduleConfirmation", nil)
}

func (p *scriptedPorts) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	envelope := p.envelope
	raw, err := json.Marshal(request)
	if envelope.RawBody == nil {
		envelope.RawBody = raw
	}
	return envelope, p.Result("IssueExecutionLaunchEnvelope", err)
}

func (p *scriptedPorts) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	var request contract4competios.ExecutionRequest
	err := errors.Join(p.launchErr, json.Unmarshal(envelope.RawBody, &request))
	return ExecutionReceiptForTest(request, "instance-"+string(request.ID)), p.Result("LaunchRawExecution", err)
}

func newScriptedService(script *faulttest.Script, stored *Competition) (*Service, *scriptedPorts, error) {
	ports := &scriptedPorts{
		Script: script, store: &ingressRepository{value: stored},
		envelope: contract4competios.ExecutionLaunchEnvelope{AccessToken: "opaque", Method: "POST", Resource: "/executions", ContentType: testEventContentType},
	}
	service, err := NewService(ports, ports, ports, ports, ports, ports, ports)
	return service, ports, err
}

// playOneContest takes a Competition of two teams from its creation to the
// decision of its only contest.
func playOneContest(script *faulttest.Script) error {
	ctx := context.Background()
	service, ports, err := newScriptedService(script, nil)
	if err != nil {
		return err
	}
	input := NewCompetitionInput{
		ID: "cup-1", Name: "Cup", OwnerSpaceID: "space-1", GameID: "chess-raiders", RulesetVersion: "standard-v1",
		ParticipantKind: ParticipantKindTeam, Visibility: VisibilityPublic, EnrollmentPolicy: EnrollmentPolicyOpen,
		Format: knockout, RosterPolicy: RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2},
		ExecutionPolicy: defaultTestParticipantScheduledPolicy(), CreatedAt: testNow,
	}
	step := func(err error) {
		if err == nil {
			return
		}
		panic(err)
	}
	return recoverError(func() {
		_, _, err := service.CreateCompetition(ctx, "create", input)
		step(err)
		var entries []EntryID
		for _, id := range []string{"a", "b"} {
			entry := Entry{
				ID: EntryID(id), ParticipantID: ParticipantID("team-" + id), Kind: ParticipantKindTeam,
				Roster:     []RosterMember{{UserID: "member-" + id}},
				Acceptance: EntryAcceptance{ActorUserID: "member-" + id, ActorRole: "captain", EvidenceID: "evidence-" + id, AcceptedAt: testNow},
			}
			_, err = service.Enroll(ctx, input.ID, "enroll-"+id, entry, testNow)
			step(err)
			entries = append(entries, entry.ID)
		}
		_, err = service.LockEnrollment(ctx, input.ID, "lock", SeedInput{Policy: SeedPolicyAdmin, AdminOrder: entries, ActorUserID: "organiser"}, testNow)
		step(err)
		contest := contestAt(ports.store.value, 0, 0)
		_, err = service.RequestScheduling(ctx, input.ID, "schedule", contest.ID, testNow, testNow.Add(time.Hour), testNow.Add(time.Hour), testNow)
		step(err)
		_, err = service.ConfirmSchedule(ctx, input.ID, "confirm", contest.ID, testNow.Add(time.Minute), testNow)
		step(err)
		_, err = service.LockLineups(ctx, input.ID, "lineups", contest.ID, []LineupSnapshot{
			{EntryID: "a", Members: []RosterMember{{UserID: "member-a"}}}, {EntryID: "b", Members: []RosterMember{{UserID: "member-b"}}},
		}, testNow)
		step(err)
		_, err = service.LaunchContest(ctx, input.ID, "launch", contest.ID, testNow)
		step(err)
		for _, kind := range []contract4competios.LifecycleEventKind{contract4competios.LifecycleEventStarted, contract4competios.LifecycleEventCompleted} {
			competition := ports.store.value
			payload := executionStartedPayload(competition, contestAt(competition, 0, 0), "started", testNow.Add(2*time.Minute))
			if kind == contract4competios.LifecycleEventCompleted {
				payload = executionCompletedPayloadForTest(competition, contestAt(competition, 0, 0), "completed", testNow.Add(3*time.Minute))
				payload.Result.Placements[1].Rank = 1 // a tie leaves the contest to the organiser
			}
			event, err := contract4competios.NewExecutionEvent(payload)
			step(err)
			_, err = service.acceptExecutionEvent(ctx, string(event.CommandID), event)
			step(err)
		}
		tied := contestAt(ports.store.value, 0, 0)
		outcome, err := service.AdjudicateContest(ctx, input.ID, "forfeit", AdjudicationInput{
			ID: "forfeit", ContestID: tied.ID, Action: AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "left",
			ExpectedRevision: tied.Revision, ForfeitedEntryID: "a",
		}, testNow.Add(4*time.Minute))
		step(err)
		if !outcome.CompetitionEnded || !reflect.DeepEqual(outcome.AdvancedEntryIDs, []EntryID{"b"}) {
			step(errors.New("the forfeit did not end the Competition"))
		}
	})
}

func recoverError(run func()) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			err = failure.(error)
		}
	}()
	run()
	return nil
}

func TestServiceNoticesEveryPortFailure(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, playOneContest)
}

func TestCreateCompetitionConverges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, ports, err := newScriptedService(&faulttest.Script{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	input := newTestCompetition(t, ParticipantKindPerson, knockout).creationInput()
	if outcome, created, err := service.CreateCompetition(ctx, "", input); outcome != (CreateCompetitionOutcome{}) || created != nil || !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("without a command = %+v, %v, %v", outcome, created, err)
	}
	if outcome, _, err := service.CreateCompetition(ctx, "create", input); err != nil || outcome != (CreateCompetitionOutcome{CompetitionID: input.ID}) {
		t.Fatalf("first request = %+v, %v", outcome, err)
	}
	replay := CreateCompetitionOutcome{CompetitionID: input.ID, Replayed: true}
	if outcome, existing, err := service.CreateCompetition(ctx, "create", input); err != nil || outcome != replay || existing.ID != input.ID {
		t.Errorf("retry = %+v, %v, %v", outcome, existing, err)
	}
	if _, _, err := service.CreateCompetition(ctx, "other", input); !errors.Is(err, ErrCompetitionAlreadyExists) {
		t.Errorf("another command = %v, want ErrCompetitionAlreadyExists", err)
	}
	input.Name = "Another cup"
	if _, _, err := service.CreateCompetition(ctx, "create", input); !errors.Is(err, ErrCommandConflict) {
		t.Errorf("another payload = %v, want ErrCommandConflict", err)
	}

	// Two requests that both see no Competition: the second one finds the first.
	input.Name = ports.store.value.Name
	racing := racingRepository{ingressRepository: ports.store}
	service.repository = &racing
	if outcome, existing, err := service.CreateCompetition(ctx, "create", input); err != nil || outcome != replay || existing.ID != input.ID {
		t.Errorf("lost race = %+v, %v, %v", outcome, existing, err)
	}
}

// racingRepository misses the Competition the first time it is asked.
type racingRepository struct {
	*ingressRepository
	asked bool
}

func (r *racingRepository) Get(ctx context.Context, id CompetitionID) (*Competition, error) {
	if !r.asked {
		r.asked = true
		return nil, ErrCompetitionNotFound
	}
	return r.ingressRepository.Get(ctx, id)
}

func TestServiceRefusals(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	providerInput := func(c *Competition) ProviderExecutedLaunchInput {
		profile := contestAt(c, 0, 0).ExecutionBinding.Request.Profile.ProviderExecuted
		return ProviderExecutedLaunchInput{Slots: profile.Slots, Configuration: profile.Configuration, NotBefore: profile.NotBefore, Deadline: profile.Deadline}
	}
	launchProvider := func(contestID ContestID, change func(*ProviderExecutedLaunchInput)) func(*Service, *scriptedPorts) error {
		return func(s *Service, ports *scriptedPorts) error {
			input := providerInput(ports.store.value)
			input.Slots = append([]contract4competios.ExecutionSlot(nil), input.Slots...)
			if change != nil {
				change(&input)
			}
			if contestID == "" {
				contestID = contestAt(ports.store.value, 0, 0).ID
			}
			contestAt(ports.store.value, 0, 0).ExecutionBinding = nil
			_, err := s.LaunchProviderExecutedContest(context.Background(), "cup-1", "next", contestID, input, testNow)
			return err
		}
	}
	const second = 1
	launch := func(change func(*scriptedPorts)) func(*Service, *scriptedPorts) error {
		return func(s *Service, ports *scriptedPorts) error {
			change(ports)
			contest := contestAt(ports.store.value, 0, second)
			_, err := s.LaunchContest(context.Background(), "cup-1", contest.PendingExecution.CommandID, contest.ID, testNow)
			return err
		}
	}
	lineups := func(commandID string, contestID ContestID) func(*Service, *scriptedPorts) error {
		return func(s *Service, _ *scriptedPorts) error {
			_, err := s.LockLineups(context.Background(), "cup-1", commandID, contestID, nil, testNow)
			return err
		}
	}
	unknownContest := func(event contract4competios.LifecycleEventKind, contestID contract4competios.ContestID) func(*Service, *scriptedPorts) error {
		return func(s *Service, ports *scriptedPorts) error {
			if contestID == "" {
				contestID = contract4competios.ContestID(contestAt(ports.store.value, 0, 0).ID)
			}
			_, err := s.acceptExecutionEvent(context.Background(), "next", contract4competios.ExecutionEvent{CompetitionID: "cup-1", ContestID: contestID, Kind: event})
			return err
		}
	}
	for _, test := range []struct {
		name, fixture string
		call          func(*Service, *scriptedPorts) error
		want          error
	}{
		{"enrolment without a version", "individual entries", func(s *Service, _ *scriptedPorts) error {
			_, err := s.EnrollAtVersion(context.Background(), "cup-1", "next", 0, Entry{}, testNow)
			return err
		}, ErrCompetitionStaleVersion},
		{"team without a team authority", "managed teams", func(s *Service, _ *scriptedPorts) error {
			s.teamAuthority = nil
			_, err := s.Enroll(context.Background(), "cup-1", "next", testEntry(9, ParticipantKindTeam), testNow)
			return err
		}, ErrPortNotConfigured},
		{"adjudication of an unknown contest", "byes", func(s *Service, _ *scriptedPorts) error {
			_, err := s.AdjudicateContest(context.Background(), "cup-1", "next", AdjudicationInput{ContestID: "other"}, testNow)
			return err
		}, ErrContestNotFound},
		{"confirmation of an unknown contest", "byes", func(s *Service, _ *scriptedPorts) error {
			_, err := s.ConfirmSchedule(context.Background(), "cup-1", "next", "other", testNow, testNow)
			return err
		}, ErrContestNotFound},
		{"lineups without a command", "byes", lineups("", "other"), ErrInvalidCommand},
		{"lineups of an unknown contest", "byes", lineups("next", "other"), ErrContestNotFound},
		{"result of an unknown contest", "byes", unknownContest(contract4competios.LifecycleEventCompleted, "other"), ErrContestNotFound},
		{"completion without a result", "byes", unknownContest(contract4competios.LifecycleEventCompleted, ""), ErrInvalidResult},
		{"provider launch in an unknown Competition", "provider execution", func(s *Service, _ *scriptedPorts) error {
			_, err := s.LaunchProviderExecutedContest(context.Background(), "other", "next", "contest", ProviderExecutedLaunchInput{}, testNow)
			return err
		}, ErrCompetitionNotFound},
		{"provider launch of an unknown contest", "provider execution", launchProvider("other", nil), ErrContestNotFound},
		{"provider launch with one slot", "provider execution", launchProvider("", func(input *ProviderExecutedLaunchInput) { input.Slots = input.Slots[:1] }), ErrInvalidCommand},
		{"provider launch of another entry", "provider execution", launchProvider("", func(input *ProviderExecutedLaunchInput) { input.Slots[1].EntryID = "other" }), ErrInvalidCommand},
		{"launch with an invalid envelope", "play", launch(func(ports *scriptedPorts) { ports.envelope.AccessToken = "" }), ErrInvalidCommand},
		{"launch that the provider knows differently", "play", launch(func(ports *scriptedPorts) { ports.launchErr = contract4competios.ErrCommandConflict }), ErrCommandConflict},
		{"launch with a lineup of another entry", "play", func(s *Service, ports *scriptedPorts) error {
			contestAt(ports.store.value, 0, second).Lineups[0].EntryID = "other"
			return launch(func(*scriptedPorts) {})(s, ports)
		}, ErrInvalidCommand},
		{"organiser result of a decided contest", "round robin", func(s *Service, ports *scriptedPorts) error {
			_, err := s.RecordOrganiserResult(context.Background(), "cup-1", "next", organiserResult(contestAt(ports.store.value, 0, 0)), testNow)
			return err
		}, ErrResultAlreadyFinal},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, ports, err := newScriptedService(&faulttest.Script{}, cloneFixture(t, fixtures, test.fixture))
			if err != nil {
				t.Fatal(err)
			}
			if err := test.call(service, ports); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}
