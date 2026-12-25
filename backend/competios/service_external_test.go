package competios_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var serviceTestNow = time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)

// serviceTestParticipantScheduledPolicy is the execution policy used by service
// tests that exercise the human-scheduling path (scheduling port, lineups,
// confirmed start time). It must be set on a competition before LockEnrollment.
var serviceTestParticipantScheduledPolicy = competios.ExecutionPolicy{
	Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
	ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
}

// serviceTestProviderExecutedPolicy is the execution policy used by service
// tests that exercise the automated provider-executed path. The run window is
// wide enough to cover all serviceTestNow-relative times in the tests.
var serviceTestProviderExecutedPolicy = competios.ExecutionPolicy{
	Kind: competios.ExecutionPolicyKindProviderExecuted,
	ProviderExecuted: &competios.ProviderExecutedPolicy{
		RunWindowStart: serviceTestNow.Add(-time.Hour),
		RunWindowEnd:   serviceTestNow.Add(48 * time.Hour),
	},
}

type serviceEnrollment struct{}

func (serviceEnrollment) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}

type serviceAdjudication struct{}

func (serviceAdjudication) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}

type serviceRulesets struct{}

func (serviceRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error { return nil }
func (serviceRulesets) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (serviceRulesets) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (serviceRulesets) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}

type serviceScheduling struct{}

func (serviceScheduling) CreateSchedulingRequest(_ context.Context, commandID string, _ competios.CompetitionID, _ competios.Contest, _ time.Time, _ time.Time, _ time.Time) (string, error) {
	return "schedule-" + commandID, nil
}
func (serviceScheduling) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}

// Shared fixtures retained for unrelated service tests. Their types implement
// the generic current ports; no legacy result/source authorization remains.
type fakeEnrollmentAuthorizer = serviceEnrollment
type fakeAdjudicationAuthorizer = serviceAdjudication
type fakeRulesets = serviceRulesets
type fakeScheduling = serviceScheduling

type fakeTeamAuthority struct{}

func (fakeTeamAuthority) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}

type rejectingEnrollment struct{ err error }

func (a rejectingEnrollment) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return a.err
}

type switchableEnrollment struct{ err error }

func (a *switchableEnrollment) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return a.err
}

type rejectingTeamAuthority struct{ err error }

func (a rejectingTeamAuthority) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return a.err
}

type rejectingRulesets struct{ entryErr error }

func (r rejectingRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return nil
}
func (r rejectingRulesets) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return r.entryErr
}
func (rejectingRulesets) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (rejectingRulesets) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}

type serviceProvider struct {
	issued   []contract4competios.ExecutionRequest
	launched []contract4competios.ExecutionLaunchEnvelope
	err      error
	gameID   string
}

type fakeExecutionProvider = serviceProvider

func (p *serviceProvider) ProviderID() contract4competios.ProviderID { return "test-provider" }
func (p *serviceProvider) AdapterID() contract4competios.AdapterID   { return "test-adapter" }
func (p *serviceProvider) GameID() string {
	if p.gameID != "" {
		return p.gameID
	}
	return "chess-raiders"
}
func (p *serviceProvider) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
func (p *serviceProvider) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	p.issued = append(p.issued, request)
	raw, err := json.Marshal(request)
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "opaque-game-token", Method: "POST", Resource: "/game/executions", ContentType: "application/json", RawBody: raw}, nil
}
func (p *serviceProvider) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	p.launched = append(p.launched, contract4competios.CloneExecutionLaunchEnvelope(envelope))
	if p.err != nil {
		return contract4competios.ExecutionReceipt{}, p.err
	}
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	return contract4competios.ExecutionReceipt{RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID, AdapterID: request.AdapterID, ProviderInstanceID: contract4competios.ProviderInstanceID("instance-" + string(request.ID)), Status: contract4competios.ReceiptAccepted}, nil
}

func newService(t *testing.T, provider *serviceProvider) *competios.Service {
	t.Helper()
	service, err := competios.NewService(memoryrepo.New(), serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, provider)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestCreatorsScheduledContestLaunchUsesOpaqueGameIssuedTransport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{}
	service := newService(t, provider)
	_, competition, err := service.CreateCompetition(ctx, "create", competios.NewCompetitionInput{ID: "cup", Name: "Creators Cup", OwnerSpaceID: "space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []competios.Entry{{ID: "one", ParticipantID: "user-one", Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: "user-one", ActorRole: "self", EvidenceID: "one", AcceptedAt: serviceTestNow}}, {ID: "two", ParticipantID: "user-two", Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: "user-two", ActorRole: "self", EvidenceID: "two", AcceptedAt: serviceTestNow}}} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-"+string(entry.ID), entry, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, serviceTestNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := competition.Stages[0].Contests[0]
	startsAt := serviceTestNow.Add(2 * time.Hour)
	if _, err = service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, serviceTestNow.Add(time.Hour), serviceTestNow.Add(3*time.Hour), serviceTestNow.Add(90*time.Minute), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmSchedule(ctx, competition.ID, "confirm", contest.ID, startsAt, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LockLineups(ctx, competition.ID, "lineups", contest.ID, []competios.LineupSnapshot{{EntryID: "one", Members: []competios.RosterMember{{UserID: "user-one"}}}, {EntryID: "two", Members: []competios.RosterMember{{UserID: "user-two"}}}}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	launch, err := service.LaunchContest(ctx, competition.ID, "launch", contest.ID, serviceTestNow)
	if err != nil || launch.ExecutionRequestID == "" || len(provider.issued) != 1 || len(provider.launched) != 1 {
		t.Fatalf("launch = %+v, %v; issued=%d launched=%d", launch, err, len(provider.issued), len(provider.launched))
	}
	envelope := provider.launched[0]
	if envelope.AccessToken != "opaque-game-token" || envelope.Method != "POST" || envelope.Resource != "/game/executions" || envelope.ContentType != "application/json" {
		t.Fatalf("envelope = %+v", envelope)
	}
	var transported contract4competios.ExecutionRequest
	if err = json.Unmarshal(envelope.RawBody, &transported); err != nil || transported.TypedPayloadDigest != provider.issued[0].TypedPayloadDigest || transported.Profile.Kind != contract4competios.ExecutionProfileParticipantScheduled {
		t.Fatalf("exact transport = %+v, %v", transported, err)
	}
	persisted, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || persisted.Stages[0].Contests[0].ExecutionBinding == nil {
		t.Fatalf("persisted binding = %+v, %v", persisted, err)
	}
	replay, err := service.LaunchContest(ctx, competition.ID, "launch", contest.ID, serviceTestNow.Add(time.Minute))
	if err != nil || !replay.Replayed || len(provider.issued) != 1 || len(provider.launched) != 1 {
		t.Fatalf("replay = %+v, %v, calls=%d/%d", replay, err, len(provider.issued), len(provider.launched))
	}
}

func TestLaunchEnvelopeFailureLeavesRecoverableReservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{err: contract4competios.ErrCommandConflict}
	service := newService(t, provider)
	_, competition, err := service.CreateCompetition(ctx, "create-recoverable", competios.NewCompetitionInput{ID: "recoverable", Name: "Recoverable", OwnerSpaceID: "space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow}}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	competition, _ = service.GetCompetition(ctx, competition.ID)
	contest := competition.Stages[0].Contests[0]
	if _, err = service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, serviceTestNow, serviceTestNow.Add(time.Hour), serviceTestNow.Add(30*time.Minute), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmSchedule(ctx, competition.ID, "confirm", contest.ID, serviceTestNow.Add(15*time.Minute), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LockLineups(ctx, competition.ID, "lineups", contest.ID, []competios.LineupSnapshot{{EntryID: "one", Members: []competios.RosterMember{{UserID: "one"}}}, {EntryID: "two", Members: []competios.RosterMember{{UserID: "two"}}}}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LaunchContest(ctx, competition.ID, "launch", contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("provider command-conflict launch = %v", err)
	}
	pending, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || pending.Stages[0].Contests[0].PendingExecution == nil || pending.Stages[0].Contests[0].ExecutionBinding != nil {
		t.Fatalf("failed launch did not retain exact reservation: %+v, %v", pending, err)
	}
	tamperedHash, cloneErr := competios.CloneCompetition(pending)
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	tamperedHash.Stages[0].Contests[0].PendingExecution.PayloadHash = "forged-payload-hash"
	if err := tamperedHash.Validate(); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("tampered pending execution hash = %v, want invalid competition", err)
	}
	tamperedRequest, cloneErr := competios.CloneCompetition(pending)
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	tamperedRequest.Stages[0].Contests[0].PendingExecution.Request.CommandID = "forged-command"
	if err := tamperedRequest.Validate(); !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Fatalf("tampered pending execution request = %v, want invalid competition", err)
	}
	if _, err = service.Withdraw(ctx, competition.ID, "withdraw-during-execution-reservation", "one", serviceTestNow); !errors.Is(err, competios.ErrExternalOperationPending) {
		t.Fatalf("withdraw during execution reservation = %v, want pending", err)
	}
	if _, err = service.LaunchContest(ctx, competition.ID, "conflicting-launch", contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("conflicting reserved launch = %v, want conflict", err)
	}
	provider.err = nil
	outcome, err := service.LaunchContest(ctx, competition.ID, "launch", contest.ID, serviceTestNow.Add(time.Minute))
	if err != nil || outcome.Replayed || len(provider.issued) != 2 || len(provider.launched) != 2 {
		t.Fatalf("recovered launch = %+v, %v, calls=%d/%d", outcome, err, len(provider.issued), len(provider.launched))
	}
}

func TestProviderExecutedContestLaunchFreezesTwoArtifactFacts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{}
	service := newService(t, provider)
	_, competition, err := service.CreateCompetition(ctx, "create-bots", competios.NewCompetitionInput{ID: "bots", Name: "Bots Cup", OwnerSpaceID: "space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestProviderExecutedPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-bot-"+string(id), competios.Entry{ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow}}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock-bots", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	digest := contract4competios.ArtifactDigest("sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	input := competios.ProviderExecutedLaunchInput{Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{"limits":"test"}`)}, NotBefore: serviceTestNow, Deadline: serviceTestNow.Add(time.Hour), Slots: []contract4competios.ExecutionSlot{{Ordinal: 0, EntryID: "one", Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-one", ParticipantVersionID: "version-one", ArtifactDigest: digest}}, {Ordinal: 1, EntryID: "two", Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-two", ParticipantVersionID: "version-two", ArtifactDigest: digest}}}}
	if _, err = service.LaunchProviderExecutedContest(ctx, competition.ID, "launch-bots", competition.Stages[0].Contests[0].ID, input, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if len(provider.issued) != 1 || len(provider.launched) != 1 {
		t.Fatalf("provider calls issued=%d launched=%d", len(provider.issued), len(provider.launched))
	}
	issued := provider.issued[0]
	var launched contract4competios.ExecutionRequest
	if err = json.Unmarshal(provider.launched[0].RawBody, &launched); err != nil {
		t.Fatal(err)
	}
	if issued.Profile.Kind != contract4competios.ExecutionProfileProviderExecuted ||
		launched.TypedPayloadDigest != issued.TypedPayloadDigest ||
		launched.Profile.ProviderExecuted.Configuration.Version != input.Configuration.Version ||
		!bytes.Equal(launched.Profile.ProviderExecuted.Configuration.Data, input.Configuration.Data) ||
		len(launched.Profile.ProviderExecuted.Slots) != 2 ||
		launched.Profile.ProviderExecuted.Slots[0].Participant.ArtifactDigest != digest ||
		launched.Profile.ProviderExecuted.Slots[1].Participant.ArtifactDigest != digest {
		t.Fatalf("issued/launched frozen profile mismatch: issued=%+v launched=%+v", issued.Profile, launched.Profile)
	}
	persisted, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	binding := persisted.Stages[0].Contests[0].ExecutionBinding
	if binding == nil || binding.Request.Profile.Kind != contract4competios.ExecutionProfileProviderExecuted || len(persisted.Stages[0].Contests[0].Lineups) != 0 || binding.Request.Profile.ProviderExecuted.Slots[0].Participant.ArtifactDigest != digest {
		t.Fatalf("frozen provider execution = %+v", persisted.Stages[0].Contests[0])
	}
}

func TestNewServiceRequiresSecurityRulesetSchedulingAndExecutionPorts(t *testing.T) {
	t.Parallel()
	provider := &serviceProvider{}
	for name, construct := range map[string]func() (*competios.Service, error){
		"repository": func() (*competios.Service, error) {
			return competios.NewService(nil, serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, provider)
		},
		"enrollment": func() (*competios.Service, error) {
			return competios.NewService(memoryrepo.New(), nil, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, provider)
		},
		"adjudication": func() (*competios.Service, error) {
			return competios.NewService(memoryrepo.New(), serviceEnrollment{}, nil, nil, serviceRulesets{}, serviceScheduling{}, provider)
		},
		"rulesets": func() (*competios.Service, error) {
			return competios.NewService(memoryrepo.New(), serviceEnrollment{}, nil, serviceAdjudication{}, nil, serviceScheduling{}, provider)
		},
		"scheduling": func() (*competios.Service, error) {
			return competios.NewService(memoryrepo.New(), serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, nil, provider)
		},
		"execution provider": func() (*competios.Service, error) {
			return competios.NewService(memoryrepo.New(), serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := construct(); !errors.Is(err, competios.ErrPortNotConfigured) {
				t.Fatalf("NewService missing %s = %v", name, err)
			}
		})
	}
}

func TestTeamEnrollmentRequiresAuthorizerAuthorityAndRulesetValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	denied := errors.New("denied")
	entry := competios.Entry{ID: "team", ParticipantID: "team-space", Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "captain"}}, Acceptance: competios.EntryAcceptance{ActorUserID: "captain", ActorRole: "captain", EvidenceID: "evidence", AcceptedAt: serviceTestNow}}
	for name, service := range map[string]*competios.Service{
		"enrollment":     mustService(t, rejectingEnrollment{err: denied}, rejectingTeamAuthority{}, rejectingRulesets{}, &serviceProvider{}),
		"team-authority": mustService(t, serviceEnrollment{}, rejectingTeamAuthority{err: denied}, rejectingRulesets{}, &serviceProvider{}),
		"ruleset":        mustService(t, serviceEnrollment{}, rejectingTeamAuthority{}, rejectingRulesets{entryErr: denied}, &serviceProvider{}),
	} {
		t.Run(name, func(t *testing.T) {
			_, competition, err := service.CreateCompetition(ctx, "create-"+name, competios.NewCompetitionInput{ID: competios.CompetitionID("team-" + name), Name: "Team Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}, CreatedAt: serviceTestNow})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = service.Enroll(ctx, competition.ID, "enroll", entry, serviceTestNow); !errors.Is(err, denied) {
				t.Fatalf("%s rejection = %v", name, err)
			}
			stored, getErr := service.GetCompetition(ctx, competition.ID)
			if getErr != nil || len(stored.Entries) != 0 {
				t.Fatalf("%s rejection mutated entries: %+v, %v", name, stored.Entries, getErr)
			}
		})
	}
	acceptedEnrollment := &switchableEnrollment{}
	acceptedService := mustService(t, acceptedEnrollment, fakeTeamAuthority{}, serviceRulesets{}, &serviceProvider{})
	_, acceptedCompetition, err := acceptedService.CreateCompetition(ctx, "create-accepted-team", competios.NewCompetitionInput{ID: "accepted-team", Name: "Accepted Team Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = acceptedService.Enroll(ctx, acceptedCompetition.ID, "enroll-accepted", entry, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	acceptedEnrollment.err = denied
	replay, err := acceptedService.Enroll(ctx, acceptedCompetition.ID, "enroll-accepted", entry, serviceTestNow.Add(time.Hour))
	if err != nil || !replay.Replayed {
		t.Fatalf("accepted team enrollment replay before revalidation = %+v, %v", replay, err)
	}
}

func mustService(t *testing.T, enrollment competios.EnrollmentAuthorizer, team competios.TeamAuthority, rulesets competios.RulesetValidator, provider competios.ExecutionProvider) *competios.Service {
	t.Helper()
	service, err := competios.NewService(memoryrepo.New(), enrollment, team, serviceAdjudication{}, rulesets, serviceScheduling{}, provider)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestServiceWithdrawAndSchedulingDeadline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{}
	service := newService(t, provider)
	_, competition, err := service.CreateCompetition(ctx, "create-deadline", competios.NewCompetitionInput{ID: "deadline", Name: "Deadline", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow}}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	competition, _ = service.GetCompetition(ctx, competition.ID)
	contest := competition.Stages[0].Contests[0]
	deadline := serviceTestNow.Add(time.Hour)
	if _, err = service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, serviceTestNow, deadline.Add(time.Hour), deadline, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.MarkSchedulingDeadlineMissed(ctx, competition.ID, "deadline", contest.ID, deadline); err != nil {
		t.Fatal(err)
	}
	stored, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || stored.Stages[0].Contests[0].Status != competios.ContestStatusAwaitingAdjudication {
		t.Fatalf("deadline did not fail closed: %+v, %v", stored, err)
	}
	input := competios.AdjudicationInput{ID: "deadline-forfeit", ContestID: contest.ID, Action: competios.AdjudicationActionForfeit, ActorUserID: "organiser", Reason: "scheduling deadline expired", ExpectedRevision: stored.Stages[0].Contests[0].Revision, ForfeitedEntryID: "one"}
	outcome, err := service.AdjudicateContest(ctx, competition.ID, "deadline-forfeit", input, deadline.Add(time.Minute))
	if err != nil || !outcome.CompetitionEnded || len(outcome.AdvancedEntryIDs) != 1 || outcome.AdvancedEntryIDs[0] != "two" {
		t.Fatalf("deadline forfeit = %+v, %v", outcome, err)
	}
	replay, err := service.AdjudicateContest(ctx, competition.ID, "deadline-forfeit", input, deadline.Add(2*time.Minute))
	if err != nil || !replay.Replayed || !replay.CompetitionEnded {
		t.Fatalf("deadline forfeit replay = %+v, %v", replay, err)
	}
}
