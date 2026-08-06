package competios_test

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competioscontract"
	"github.com/sneat-co/competios/backend/competioscontracttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

func TestResultSinkAdapterConformance(t *testing.T) {
	result, factory := newResultSinkFixture(t)
	violations := competioscontracttest.CheckResultSinkWithResult(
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
	tied.Placements = append([]competioscontract.Placement(nil), result.Placements...)
	tied.Placements[1].Rank = tied.Placements[0].Rank
	ack, err := sink.SubmitResult(context.Background(), "deliver-tie", tied)
	if err != nil || ack.Status != competioscontract.ResultAcknowledgementAccepted {
		t.Fatalf("tied result acknowledgement = %+v, %v", ack, err)
	}
	resolved := result
	resolved.ID = "resolved-result"
	resolved.SupersedesResultID = tied.ID
	ack, err = sink.SubmitResult(context.Background(), "deliver-resolution", resolved)
	if err != nil || ack.Status != competioscontract.ResultAcknowledgementAccepted {
		t.Fatalf("superseding result acknowledgement = %+v, %v", ack, err)
	}
}

func newResultSinkFixture(
	t *testing.T,
) (competioscontract.OrderedResult, competioscontracttest.ResultSinkFactory) {
	t.Helper()
	result, _ := buildResultSink(t)
	return result, func() competioscontract.ResultSink {
		_, sink := buildResultSink(t)
		return sink
	}
}

func buildResultSink(
	t *testing.T,
) (competioscontract.OrderedResult, competioscontract.ResultSink) {
	return buildResultSinkWithRulesets(t, &fakeRulesets{})
}

func buildResultSinkWithRulesets(
	t *testing.T,
	rulesets *fakeRulesets,
) (competioscontract.OrderedResult, competioscontract.ResultSink) {
	t.Helper()
	ctx := context.Background()
	repository := memoryrepo.New()
	service, err := competios.NewService(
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
				ActorUserID: "w1",
				ActorRole:   "self",
				EvidenceID:  "accept-white",
				AcceptedAt:  serviceTestNow,
			},
		},
		{
			ID:            "black",
			ParticipantID: "b1",
			Kind:          competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{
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
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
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
		[]competios.LineupSnapshot{
			{EntryID: "white", Members: []competios.RosterMember{{UserID: "w1"}}},
			{EntryID: "black", Members: []competios.RosterMember{{UserID: "b1"}}},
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
		[]competios.SideAssignmentInput{
			{EntryID: "white", Side: "white"},
			{EntryID: "black", Side: "black"},
		},
		serviceTestNow,
	); err != nil {
		t.Fatal(err)
	}
	startSink := competios.ContestStartSinkAdapter{
		Service:    service,
		Authorizer: &fakeContestStartAuthorizer{},
	}
	if _, err = startSink.SubmitContestStart(ctx, "start", competioscontract.ContestStart{
		ID:             "start",
		CompetitionID:  competioscontract.CompetitionID(competition.ID),
		ContestID:      competioscontract.ContestID(contest.ID),
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		StartedAt:      startsAt,
	}); err != nil {
		t.Fatal(err)
	}
	result := competioscontract.OrderedResult{
		ID:             "result",
		CompetitionID:  competioscontract.CompetitionID(competition.ID),
		ContestID:      competioscontract.ContestID(contest.ID),
		RulesetVersion: "v1",
		GameAdapterID:  "chess-raiders",
		GameInstanceID: "game-1",
		Placements: []competioscontract.Placement{
			{
				EntryID: "white",
				Rank:    1,
				Status:  competioscontract.PlacementStatusFinished,
			},
			{
				EntryID: "black",
				Rank:    2,
				Status:  competioscontract.PlacementStatusFinished,
			},
		},
		CompletedAt: startsAt.Add(time.Hour),
	}
	return result, competios.ResultSinkAdapter{Service: service}
}
