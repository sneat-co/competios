package competios

import (
	"testing"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

func TestProviderExecutedRequestIsFrozenProfileTruthWithoutHumanLineups(t *testing.T) {
	competition := newTestCompetition(t, ParticipantKindIndividual, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	digest := contract4competios.ArtifactDigest("sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	configuration := contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{"limit":"small"}`)}
	request, err := contract4competios.NewExecutionRequest(contract4competios.ExecutionRequestPayload{
		ID: "provider-request", ProviderID: "provider", AdapterID: "adapter", CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID), CommandID: "provider-launch", GameID: contract4competios.GameID(competition.GameID), RulesetVersion: contract4competios.RulesetVersion(competition.RulesetVersion), Callback: contract4competios.CallbackResource{Resource: "/callbacks/provider-request"},
		Profile: contract4competios.ExecutionProfile{
			Kind: contract4competios.ExecutionProfileProviderExecuted,
			ProviderExecuted: &contract4competios.ProviderExecutedProfile{
				Configuration: configuration, NotBefore: testNow, Deadline: testNow.Add(time.Hour),
				Slots: []contract4competios.ExecutionSlot{
					{Ordinal: 0, EntryID: contract4competios.EntryID(contest.Slots[0].EntryID), Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-one", ParticipantVersionID: "version-one", ArtifactDigest: digest}},
					{Ordinal: 1, EntryID: contract4competios.EntryID(contest.Slots[1].EntryID), Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-two", ParticipantVersionID: "version-two", ArtifactDigest: digest}},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, completed, err := competition.reserveExecution("provider-launch", request, testNow); err != nil || completed {
		t.Fatalf("reserve = %t, %v", completed, err)
	}
	receipt := ExecutionReceiptForTest(request, "provider-instance")
	if _, err := competition.bindExecution("provider-launch", request, receipt, testNow); err != nil {
		t.Fatal(err)
	}
	if len(contest.Lineups) != 0 || contest.Scheduling.Status != SchedulingStatusNotRequested || contest.ExecutionBinding.Request.Profile.Kind != contract4competios.ExecutionProfileProviderExecuted {
		t.Fatalf("provider profile leaked human state: %+v", contest)
	}
	assertCompetitionValid(t, competition)
}
