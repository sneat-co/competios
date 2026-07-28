package matchups_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/matchupscontracttest"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

type fakeContestStartAuthorizer struct {
	err   error
	calls int
}

func (f *fakeContestStartAuthorizer) AuthorizeContestStart(
	context.Context,
	matchups.Competition,
	matchups.Contest,
	matchupscontract.ContestStart,
) error {
	f.calls++
	return f.err
}

func TestContestStartSinkAdapterConformance(t *testing.T) {
	start, factory := newContestStartSinkFixture(t)
	violations := matchupscontracttest.CheckContestStartSinkWithStart(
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
	competition, err := service.GetCompetition(ctx, matchups.CompetitionID(start.CompetitionID))
	if err != nil {
		t.Fatal(err)
	}
	if competition.Stages[0].Contests[0].Status != matchups.ContestStatusReady {
		t.Fatalf("untrusted start mutated contest = %+v", competition.Stages[0].Contests[0])
	}

	authorizer.err = nil
	wrongAdapter := start
	wrongAdapter.GameAdapterID = "forged-adapter"
	if _, err := sink.SubmitContestStart(ctx, "start-wrong-adapter", wrongAdapter); !errors.Is(err, matchups.ErrInvalidCommand) {
		t.Fatalf("mismatched adapter error = %v, want ErrInvalidCommand", err)
	}
	wrongGame := start
	wrongGame.GameInstanceID = "forged-game"
	if _, err := sink.SubmitContestStart(ctx, "start-wrong-game", wrongGame); !errors.Is(err, matchups.ErrInvalidCommand) {
		t.Fatalf("mismatched game error = %v, want ErrInvalidCommand", err)
	}
	unknown := start
	unknown.ContestID = "unknown-contest"
	if _, err := sink.SubmitContestStart(ctx, "start-unknown", unknown); !errors.Is(err, matchups.ErrContestNotFound) {
		t.Fatalf("unknown contest error = %v, want ErrContestNotFound", err)
	}
	tooEarly := start
	tooEarly.StartedAt = start.StartedAt.Add(-time.Nanosecond)
	if _, err := sink.SubmitContestStart(ctx, "start-early", tooEarly); !errors.Is(err, matchups.ErrInvalidSchedule) {
		t.Fatalf("pre-schedule start error = %v, want ErrInvalidSchedule", err)
	}

	ack, err := sink.SubmitContestStart(ctx, "start", start)
	if err != nil || ack.Status != matchupscontract.ContestStartAcknowledgementAccepted {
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
	if err != nil || replay.Status != matchupscontract.ContestStartAcknowledgementReplayed {
		t.Fatalf("replayed start acknowledgement = %+v, %v", replay, err)
	}
	conflict := start
	conflict.StartedAt = conflict.StartedAt.Add(time.Minute)
	if _, err := sink.SubmitContestStart(ctx, "start", conflict); !errors.Is(err, matchupscontract.ErrCommandConflict) {
		t.Fatalf("conflicting start error = %v, want contract conflict", err)
	}
}

func newContestStartSinkFixture(
	t *testing.T,
) (matchupscontract.ContestStart, matchupscontracttest.ContestStartSinkFactory) {
	t.Helper()
	start, _, _, _ := buildContestStartSink(t)
	return start, func() matchupscontract.ContestStartSink {
		_, sink, _, _ := buildContestStartSink(t)
		return sink
	}
}

func buildContestStartSink(
	t *testing.T,
) (
	matchupscontract.ContestStart,
	matchupscontract.ContestStartSink,
	*fakeContestStartAuthorizer,
	*matchups.Service,
) {
	t.Helper()
	ctx := context.Background()
	repository := memoryrepo.New()
	authorizer := &fakeContestStartAuthorizer{}
	service, err := matchups.NewService(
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
	_, competition, err := service.CreateCompetition(ctx, "create-cup", matchups.NewCompetitionInput{
		ID:               "cup",
		Name:             "Cup",
		OwnerSpaceID:     "owner",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindIndividual,
		Visibility:       matchups.VisibilityPublic,
		EnrollmentPolicy: matchups.EnrollmentPolicyOpen,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: serviceTestNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []matchups.Entry{
		{
			ID:            "white",
			ParticipantID: "w1",
			Kind:          matchups.ParticipantKindIndividual,
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "w1", ActorRole: "self", EvidenceID: "accept-white", AcceptedAt: serviceTestNow,
			},
		},
		{
			ID:            "black",
			ParticipantID: "b1",
			Kind:          matchups.ParticipantKindIndividual,
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "b1", ActorRole: "self", EvidenceID: "accept-black", AcceptedAt: serviceTestNow,
			},
		},
	} {
		if _, err := service.Enroll(ctx, competition.ID, "enroll-"+string(entry.ID), entry, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", matchups.SeedInput{
		Policy:      matchups.SeedPolicyAdmin,
		AdminOrder:  []matchups.EntryID{"white", "black"},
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
	if _, err := service.LockLineups(ctx, competition.ID, "lock-lineups", contest.ID, []matchups.LineupSnapshot{
		{EntryID: "white", Members: []matchups.RosterMember{{UserID: "w1"}}},
		{EntryID: "black", Members: []matchups.RosterMember{{UserID: "b1"}}},
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LaunchContest(ctx, competition.ID, "launch", contest.ID, []matchups.SideAssignmentInput{
		{EntryID: "white", Side: "white"},
		{EntryID: "black", Side: "black"},
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	start := matchupscontract.ContestStart{
		ID:             "start-1",
		CompetitionID:  matchupscontract.CompetitionID(competition.ID),
		ContestID:      matchupscontract.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      startsAt,
	}
	return start, matchups.ContestStartSinkAdapter{Service: service, Authorizer: authorizer}, authorizer, service
}
