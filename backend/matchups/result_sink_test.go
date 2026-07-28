package matchups_test

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/matchupscontracttest"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

func TestResultSinkAdapterConformance(t *testing.T) {
	result, factory := newResultSinkFixture(t)
	violations := matchupscontracttest.CheckResultSinkWithResult(
		factory,
		"deliver-result-1",
		result,
	)
	if len(violations) != 0 {
		t.Fatalf("ResultSinkAdapter conformance violations: %v", violations)
	}
}

func TestResultSinkAdapterMapsSupersedingTiebreakResult(t *testing.T) {
	result, sink := buildResultSinkWithRulesets(t, &fakeRulesets{allowTies: true})
	tied := result
	tied.ID = "tied-result"
	tied.Placements = append([]matchupscontract.Placement(nil), result.Placements...)
	tied.Placements[1].Rank = tied.Placements[0].Rank
	ack, err := sink.SubmitResult(context.Background(), "deliver-tie", tied)
	if err != nil || ack.Status != matchupscontract.ResultAcknowledgementAccepted {
		t.Fatalf("tied result acknowledgement = %+v, %v", ack, err)
	}
	resolved := result
	resolved.ID = "resolved-result"
	resolved.SupersedesResultID = tied.ID
	ack, err = sink.SubmitResult(context.Background(), "deliver-resolution", resolved)
	if err != nil || ack.Status != matchupscontract.ResultAcknowledgementAccepted {
		t.Fatalf("superseding result acknowledgement = %+v, %v", ack, err)
	}
}

func newResultSinkFixture(
	t *testing.T,
) (matchupscontract.OrderedResult, matchupscontracttest.ResultSinkFactory) {
	t.Helper()
	result, _ := buildResultSink(t)
	return result, func() matchupscontract.ResultSink {
		_, sink := buildResultSink(t)
		return sink
	}
}

func buildResultSink(
	t *testing.T,
) (matchupscontract.OrderedResult, matchupscontract.ResultSink) {
	return buildResultSinkWithRulesets(t, &fakeRulesets{})
}

func buildResultSinkWithRulesets(
	t *testing.T,
	rulesets *fakeRulesets,
) (matchupscontract.OrderedResult, matchupscontract.ResultSink) {
	t.Helper()
	ctx := context.Background()
	repository := memoryrepo.New()
	service, err := matchups.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		nil,
		&fakeAdjudicationAuthorizer{},
		&fakeResultAuthorizer{},
		rulesets,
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
				ActorUserID: "w1",
				ActorRole:   "self",
				EvidenceID:  "accept-white",
				AcceptedAt:  serviceTestNow,
			},
		},
		{
			ID:            "black",
			ParticipantID: "b1",
			Kind:          matchups.ParticipantKindIndividual,
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "b1",
				ActorRole:   "self",
				EvidenceID:  "accept-black",
				AcceptedAt:  serviceTestNow,
			},
		},
	} {
		if _, err = service.Enroll(
			ctx,
			competition.ID,
			"enroll-"+string(entry.ID),
			entry,
			serviceTestNow,
		); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", matchups.SeedInput{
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
	if _, err = service.RequestScheduling(
		ctx,
		competition.ID,
		"request-schedule",
		contest.ID,
		serviceTestNow,
		serviceTestNow.Add(2*time.Hour),
		serviceTestNow.Add(time.Hour),
		serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	startsAt := serviceTestNow.Add(30 * time.Minute)
	if _, err = service.ConfirmSchedule(
		ctx,
		competition.ID,
		"confirm-schedule",
		contest.ID,
		startsAt,
		serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LockLineups(
		ctx,
		competition.ID,
		"lock-lineups",
		contest.ID,
		[]matchups.LineupSnapshot{
			{EntryID: "white", Members: []matchups.RosterMember{{UserID: "w1"}}},
			{EntryID: "black", Members: []matchups.RosterMember{{UserID: "b1"}}},
		},
		serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LaunchContest(
		ctx,
		competition.ID,
		"launch",
		contest.ID,
		[]matchups.SideAssignmentInput{
			{EntryID: "white", Side: "white"},
			{EntryID: "black", Side: "black"},
		},
		serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	startSink := matchups.ContestStartSinkAdapter{
		Service:    service,
		Authorizer: &fakeContestStartAuthorizer{},
	}
	if _, err = startSink.SubmitContestStart(ctx, "start", matchupscontract.ContestStart{
		ID:             "start",
		CompetitionID:  matchupscontract.CompetitionID(competition.ID),
		ContestID:      matchupscontract.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      startsAt,
	}); err != nil {
		t.Fatal(err)
	}
	result := matchupscontract.OrderedResult{
		ID:             "result",
		CompetitionID:  matchupscontract.CompetitionID(competition.ID),
		ContestID:      matchupscontract.ContestID(contest.ID),
		RulesetVersion: "v1",
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		Placements: []matchupscontract.Placement{
			{
				EntryID: "white",
				Rank:    1,
				Status:  matchupscontract.PlacementStatusFinished,
			},
			{
				EntryID: "black",
				Rank:    2,
				Status:  matchupscontract.PlacementStatusFinished,
			},
		},
		CompletedAt: startsAt.Add(time.Hour),
	}
	return result, matchups.ResultSinkAdapter{Service: service}
}
