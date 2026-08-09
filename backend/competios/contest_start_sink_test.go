package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
	"github.com/sneat-co/ext-competios/backend/contract4competiostest"
)

type fakeContestStartAuthorizer struct {
	err   error
	calls int
}

func (f *fakeContestStartAuthorizer) AuthorizeContestStart(
	context.Context,
	competios.Competition,
	competios.Contest,
	contract4competios.ContestStart,
) error {
	f.calls++
	return f.err
}

func TestContestStartSinkAdapterConformance(t *testing.T) {
	start, factory := newContestStartSinkFixture(t)
	violations := contract4competiostest.CheckContestStartSinkWithStart(
		factory,
		"deliver-start-1",
		start,
	)
	if len(violations) != 0 {
		t.Fatalf("ContestStartSinkAdapter conformance violations: %v", violations)
	}
}

func TestContestStartSinkAdapterFailsClosedAndReauthorizesReplay(t *testing.T) {
	ctx := context.Background()
	start, sink, authorizer, service := buildContestStartSink(t)
	denied := errors.New("game source is not trusted")
	authorizer.err = denied
	if _, err := sink.SubmitContestStart(ctx, "start-denied", start); !errors.Is(err, denied) {
		t.Fatalf("untrusted source error = %v, want denied", err)
	}
	competition, err := service.GetCompetition(ctx, competios.CompetitionID(start.CompetitionID))
	if err != nil {
		t.Fatal(err)
	}
	if competition.Stages[0].Contests[0].Status != competios.ContestStatusReady {
		t.Fatalf("untrusted start mutated contest = %+v", competition.Stages[0].Contests[0])
	}

	authorizer.err = nil
	wrongAdapter := start
	wrongAdapter.GameAdapterID = "forged-adapter"
	if _, err := sink.SubmitContestStart(ctx, "start-wrong-adapter", wrongAdapter); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("mismatched adapter error = %v, want ErrInvalidCommand", err)
	}
	wrongGame := start
	wrongGame.GameInstanceID = "forged-game"
	if _, err := sink.SubmitContestStart(ctx, "start-wrong-game", wrongGame); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("mismatched game error = %v, want ErrInvalidCommand", err)
	}
	unknown := start
	unknown.ContestID = "unknown-contest"
	if _, err := sink.SubmitContestStart(ctx, "start-unknown", unknown); !errors.Is(err, competios.ErrContestNotFound) {
		t.Fatalf("unknown contest error = %v, want ErrContestNotFound", err)
	}
	tooEarly := start
	tooEarly.StartedAt = start.StartedAt.Add(-time.Nanosecond)
	if _, err := sink.SubmitContestStart(ctx, "start-early", tooEarly); !errors.Is(err, competios.ErrInvalidSchedule) {
		t.Fatalf("pre-schedule start error = %v, want ErrInvalidSchedule", err)
	}

	ack, err := sink.SubmitContestStart(ctx, "start", start)
	if err != nil || ack.Status != contract4competios.ContestStartAcknowledgementAccepted {
		t.Fatalf("accepted start acknowledgement = %+v, %v", ack, err)
	}
	// Replays must be re-authorized rather than returning the durable command
	// receipt before checking the authenticated game source.
	authorizer.err = denied
	if _, err := sink.SubmitContestStart(ctx, "start", start); !errors.Is(err, denied) {
		t.Fatalf("untrusted replay error = %v, want denied", err)
	}
	authorizer.err = nil
	replay, err := sink.SubmitContestStart(ctx, "start", start)
	if err != nil || replay.Status != contract4competios.ContestStartAcknowledgementReplayed {
		t.Fatalf("replayed start acknowledgement = %+v, %v", replay, err)
	}
	conflict := start
	conflict.StartedAt = conflict.StartedAt.Add(time.Minute)
	if _, err := sink.SubmitContestStart(ctx, "start", conflict); !errors.Is(err, contract4competios.ErrCommandConflict) {
		t.Fatalf("conflicting start error = %v, want contract conflict", err)
	}
}

func newContestStartSinkFixture(
	t *testing.T,
) (contract4competios.ContestStart, contract4competiostest.ContestStartSinkFactory) {
	t.Helper()
	start, _, _, _ := buildContestStartSink(t)
	return start, func() contract4competios.ContestStartSink {
		_, sink, _, _ := buildContestStartSink(t)
		return sink
	}
}

func buildContestStartSink(
	t *testing.T,
) (
	contract4competios.ContestStart,
	contract4competios.ContestStartSink,
	*fakeContestStartAuthorizer,
	*competios.Service,
) {
	t.Helper()
	ctx := context.Background()
	repository := memoryrepo.New()
	authorizer := &fakeContestStartAuthorizer{}
	service, err := competios.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		nil,
		&fakeAdjudicationAuthorizer{},
		&fakeResultAuthorizer{},
		&fakeRulesets{},
		&fakeScheduling{},
		&fakeGameLauncher{},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-cup", competios.NewCompetitionInput{
		ID:               "cup",
		Name:             "Cup",
		OwnerSpaceID:     "owner",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindIndividual,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: serviceTestNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []competios.Entry{
		{
			ID:            "white",
			ParticipantID: "w1",
			Kind:          competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "w1", ActorRole: "self", EvidenceID: "accept-white", AcceptedAt: serviceTestNow,
			},
		},
		{
			ID:            "black",
			ParticipantID: "b1",
			Kind:          competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "b1", ActorRole: "self", EvidenceID: "accept-black", AcceptedAt: serviceTestNow,
			},
		},
	} {
		if _, err := service.Enroll(ctx, competition.ID, "enroll-"+string(entry.ID), entry, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy:      competios.SeedPolicyAdmin,
		AdminOrder:  []competios.EntryID{"white", "black"},
		ActorUserID: "organiser",
	}, serviceTestNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := competition.Stages[0].Contests[0]
	if _, err := service.RequestScheduling(
		ctx, competition.ID, "request-schedule", contest.ID,
		serviceTestNow, serviceTestNow.Add(2*time.Hour), serviceTestNow.Add(time.Hour), serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	startsAt := serviceTestNow.Add(30 * time.Minute)
	if _, err := service.ConfirmSchedule(ctx, competition.ID, "confirm-schedule", contest.ID, startsAt, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LockLineups(ctx, competition.ID, "lock-lineups", contest.ID, []competios.LineupSnapshot{
		{EntryID: "white", Members: []competios.RosterMember{{UserID: "w1"}}},
		{EntryID: "black", Members: []competios.RosterMember{{UserID: "b1"}}},
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LaunchContest(ctx, competition.ID, "launch", contest.ID, []competios.SideAssignmentInput{
		{EntryID: "white", Side: "white"},
		{EntryID: "black", Side: "black"},
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	start := contract4competios.ContestStart{
		ID:             "start-1",
		CompetitionID:  contract4competios.CompetitionID(competition.ID),
		ContestID:      contract4competios.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      startsAt,
	}
	return start, competios.ContestStartSinkAdapter{Service: service, Authorizer: authorizer}, authorizer, service
}
