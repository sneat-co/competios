package competios

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type providerExecutionFixture struct {
	competition   *Competition
	contest       *Contest
	request       contract4competios.ExecutionRequest
	configuration contract4competios.ProviderConfiguration
	artifacts     []contract4competios.ArtifactDigest
}

func newProviderExecutionFixture(t *testing.T) providerExecutionFixture {
	t.Helper()
	competition := newTestCompetitionWithPolicy(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}, defaultTestProviderExecutedPolicy())
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	artifacts := []contract4competios.ArtifactDigest{executionArtifactDigest("a"), executionArtifactDigest("b")}
	configuration := contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{"limit":"small"}`)}
	request, err := contract4competios.NewExecutionRequest(contract4competios.ExecutionRequestPayload{
		ID: "provider-request", ProviderID: "provider", AdapterID: "adapter", CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID), CommandID: "provider-launch", GameID: contract4competios.GameID(competition.GameID), RulesetVersion: contract4competios.RulesetVersion(competition.RulesetVersion), Callback: contract4competios.CallbackResource{Resource: "/callbacks/provider-request"},
		Profile: contract4competios.ExecutionProfile{
			Kind: contract4competios.ExecutionProfileProviderExecuted,
			ProviderExecuted: &contract4competios.ProviderExecutedProfile{
				Configuration: configuration, NotBefore: testNow, Deadline: testNow.Add(time.Hour),
				Slots: []contract4competios.ExecutionSlot{
					{Ordinal: 0, EntryID: contract4competios.EntryID(contest.Slots[0].EntryID), Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-one", ParticipantVersionID: "version-one", ArtifactDigest: artifacts[0]}},
					{Ordinal: 1, EntryID: contract4competios.EntryID(contest.Slots[1].EntryID), Participant: contract4competios.ParticipantVersionRef{ParticipantID: "bot-two", ParticipantVersionID: "version-two", ArtifactDigest: artifacts[1]}},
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
	if _, err := competition.bindExecution("provider-launch", request, ExecutionReceiptForTest(request, "provider-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	return providerExecutionFixture{competition: competition, contest: contest, request: request, configuration: configuration, artifacts: artifacts}
}

func executionArtifactDigest(char string) contract4competios.ArtifactDigest {
	return contract4competios.ArtifactDigest("sha256:" + strings.Repeat(char, 64))
}

func TestProviderExecutedRequestIsFrozenProfileTruthWithoutHumanLineups(t *testing.T) {
	t.Parallel()
	fixture := newProviderExecutionFixture(t)
	competition, contest := fixture.competition, fixture.contest
	if len(contest.Lineups) != 0 || contest.Scheduling.Status != SchedulingStatusNotRequested || contest.ExecutionBinding.Request.Profile.Kind != contract4competios.ExecutionProfileProviderExecuted {
		t.Fatalf("provider profile leaked human state: %+v", contest)
	}
	assertCompetitionValid(t, competition)
}

func TestProviderExecutedCompletionPreservesProfileEvidence(t *testing.T) {
	t.Parallel()
	fixture := newProviderExecutionFixture(t)
	competition, contest := fixture.competition, fixture.contest
	started := mustExecutionEvent(t, executionStartedPayload(competition, contest, "provider-started", testNow.Add(time.Minute)))
	if _, err := competition.acceptExecutionEvent("provider-started", started); err != nil {
		t.Fatal(err)
	}
	placements := make([]contract4competios.Placement, len(contest.Slots))
	for index, slot := range contest.Slots {
		placements[index] = contract4competios.Placement{SlotOrdinal: uint16(index), EntryID: contract4competios.EntryID(slot.EntryID), Rank: uint16(index + 1), Status: contract4competios.PlacementStatusFinished}
	}
	evidence := contract4competios.RecordedProvenance{
		ParticipantArtifactDigests:  append([]contract4competios.ArtifactDigest(nil), fixture.artifacts...),
		ProviderConfigurationDigest: contract4competios.DigestProviderConfiguration(fixture.configuration),
		RuntimeDigest:               executionArtifactDigest("c"),
		RulesDigest:                 executionArtifactDigest("d"),
		LimitProfileDigest:          executionArtifactDigest("e"),
		SeedDigest:                  executionArtifactDigest("f"),
		EventLogDigest:              executionArtifactDigest("1"),
		ExecutionPayloadDigest:      contract4competios.PayloadDigest(executionArtifactDigest("2")),
	}
	completed := mustExecutionEvent(t, contract4competios.ExecutionEventPayload{
		ID: "provider-completed", Kind: contract4competios.LifecycleEventCompleted,
		CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
		RequestID: fixture.request.ID, ProviderID: fixture.request.ProviderID, AdapterID: fixture.request.AdapterID,
		ProviderInstanceID: contest.ExecutionBinding.Receipt.ProviderInstanceID, CommandID: "provider-completed", OccurredAt: testNow.Add(2 * time.Minute),
		Result: &contract4competios.ExecutionResult{Placements: placements, Evidence: contract4competios.CompletionEvidence{
			ProfileKind:      contract4competios.ExecutionProfileProviderExecuted,
			Replay:           contract4competios.TerminalReplay{State: contract4competios.ReplayProcessing},
			ProviderExecuted: &evidence,
		}},
	})
	if _, err := competition.acceptExecutionEvent("provider-completed", completed); err != nil {
		t.Fatal(err)
	}
	completed.Result.Evidence.ProviderExecuted.ParticipantArtifactDigests[0] = executionArtifactDigest("9")
	stored := &contest.ExecutionEvents[len(contest.ExecutionEvents)-1].Event
	if competition.Status != CompetitionStatusCompleted || contest.Status != ContestStatusCompleted || stored.Result.Evidence.ProviderExecuted.ParticipantArtifactDigests[0] != fixture.artifacts[0] || contest.Results[0].Evidence.ProviderExecuted.ParticipantArtifactDigests[0] != fixture.artifacts[0] {
		t.Fatalf("provider completion was not terminal and immutable: competition=%s contest=%s event=%+v result=%+v", competition.Status, contest.Status, stored.Result, contest.Results[0])
	}
	assertCompetitionValid(t, competition)
}

func TestExecutionTerminalFailuresAndEventConflicts(t *testing.T) {
	t.Parallel()
	newScheduledBinding := func(t *testing.T) (*Competition, *Contest) {
		t.Helper()
		competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)
		contest := &competition.Stages[0].Contests[0]
		request := prepareContestForLaunch(t, competition, contest)
		if _, err := competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "terminal-instance"), testNow); err != nil {
			t.Fatal(err)
		}
		return competition, contest
	}

	t.Run("failure preserves evidence and replays", func(t *testing.T) {
		competition, contest := newScheduledBinding(t)
		replay := &contract4competios.TerminalReplay{State: contract4competios.ReplayAvailable, Reference: "replay:failure"}
		failure := mustExecutionEvent(t, contract4competios.ExecutionEventPayload{
			ID: "failed", Kind: contract4competios.LifecycleEventFailed,
			CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
			RequestID: contest.ExecutionBinding.Request.ID, ProviderID: contest.ExecutionBinding.Receipt.ProviderID, AdapterID: contest.ExecutionBinding.Receipt.AdapterID,
			ProviderInstanceID: contest.ExecutionBinding.Receipt.ProviderInstanceID, CommandID: "failed", OccurredAt: testNow.Add(time.Minute),
			Failure: &contract4competios.ExecutionFailure{Code: "provider-unavailable", AdjudicationCode: "retry-or-void", Evidence: &contract4competios.FailureEvidence{
				RuntimeDigest: executionArtifactDigest("3"), EventLogDigest: executionArtifactDigest("4"),
				ExecutionPayloadDigest: contract4competios.PayloadDigest(executionArtifactDigest("5")), Replay: replay,
			}},
		})
		if _, err := competition.acceptExecutionEvent("failed", failure); err != nil {
			t.Fatal(err)
		}
		failure.Failure.Evidence.Replay.Reference = "replay:mutated"
		stored := contest.ExecutionEvents[0].Event
		if contest.Status != ContestStatusAwaitingAdjudication || stored.Failure.Evidence.Replay.Reference != "replay:failure" {
			t.Fatalf("failed execution state/evidence = %s, %+v", contest.Status, stored.Failure)
		}
		outcome, err := competition.acceptExecutionEvent("failed", stored)
		if err != nil || !outcome.Replayed {
			t.Fatalf("failed replay = %+v, %v", outcome, err)
		}
		laterFailurePayload := failure.Payload()
		laterFailurePayload.ID, laterFailurePayload.CommandID, laterFailurePayload.OccurredAt = "later-failure", "later-failure", testNow.Add(2*time.Minute)
		if _, err = competition.acceptExecutionEvent("later-failure", mustExecutionEvent(t, laterFailurePayload)); !errors.Is(err, ErrContestNotReady) {
			t.Fatalf("post-terminal failure = %v", err)
		}
		assertCompetitionValid(t, competition)
	})

	t.Run("cancel after start", func(t *testing.T) {
		competition, contest := newScheduledBinding(t)
		started := mustExecutionEvent(t, executionStartedPayload(competition, contest, "started-before-cancel", testNow.Add(time.Minute)))
		if _, err := competition.acceptExecutionEvent("started-before-cancel", started); err != nil {
			t.Fatal(err)
		}
		cancelled := mustExecutionEvent(t, contract4competios.ExecutionEventPayload{
			ID: "cancelled", Kind: contract4competios.LifecycleEventCancelled,
			CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
			RequestID: contest.ExecutionBinding.Request.ID, ProviderID: contest.ExecutionBinding.Receipt.ProviderID, AdapterID: contest.ExecutionBinding.Receipt.AdapterID,
			ProviderInstanceID: contest.ExecutionBinding.Receipt.ProviderInstanceID, CommandID: "cancelled", OccurredAt: testNow.Add(2 * time.Minute),
			Failure: &contract4competios.ExecutionFailure{Code: "operator-cancelled"},
		})
		if _, err := competition.acceptExecutionEvent("cancelled", cancelled); err != nil || contest.Status != ContestStatusAwaitingAdjudication {
			t.Fatalf("cancelled execution = %s, %v", contest.Status, err)
		}
		assertCompetitionValid(t, competition)
	})

	t.Run("binding state and event identity fail closed", func(t *testing.T) {
		competition, contest := newScheduledBinding(t)
		completedBeforeStart := mustExecutionEvent(t, executionCompletedPayloadForTest(competition, contest, "completed-before-start", testNow.Add(time.Minute)))
		if _, err := competition.acceptExecutionEvent("completed-before-start", completedBeforeStart); !errors.Is(err, ErrContestNotStarted) {
			t.Fatalf("completed before start = %v", err)
		}
		missingPayload := executionStartedPayload(competition, contest, "missing-contest", testNow.Add(time.Minute))
		missingPayload.ContestID = "missing"
		if _, err := competition.acceptExecutionEvent("missing-contest", mustExecutionEvent(t, missingPayload)); !errors.Is(err, ErrContestNotFound) {
			t.Fatalf("missing contest = %v", err)
		}
		foreignPayload := executionStartedPayload(competition, contest, "foreign-provider", testNow.Add(time.Minute))
		foreignPayload.ProviderID = "foreign"
		if _, err := competition.acceptExecutionEvent("foreign-provider", mustExecutionEvent(t, foreignPayload)); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("foreign provider = %v", err)
		}
		started := mustExecutionEvent(t, executionStartedPayload(competition, contest, "unique-event", testNow.Add(time.Minute)))
		if _, err := competition.acceptExecutionEvent("unique-event", started); err != nil {
			t.Fatal(err)
		}
		conflictPayload := executionStartedPayload(competition, contest, "conflicting-command", testNow.Add(2*time.Minute))
		conflictPayload.ID = "unique-event"
		if _, err := competition.acceptExecutionEvent("conflicting-command", mustExecutionEvent(t, conflictPayload)); !errors.Is(err, ErrCommandConflict) {
			t.Fatalf("event ID conflict = %v", err)
		}
		secondStart := mustExecutionEvent(t, executionStartedPayload(competition, contest, "second-start", testNow.Add(2*time.Minute)))
		if _, err := competition.acceptExecutionEvent("second-start", secondStart); !errors.Is(err, ErrContestNotReady) {
			t.Fatalf("second start = %v", err)
		}
		assertCompetitionValid(t, competition)
	})
}

func TestExecutionReservationRetriesAndProfileValidationFailClosed(t *testing.T) {
	t.Parallel()
	t.Run("bound command replays at every reservation seam", func(t *testing.T) {
		fixture := newProviderExecutionFixture(t)
		reserved, completed, err := fixture.competition.reserveExecution("provider-launch", fixture.request, testNow.Add(time.Hour))
		if err != nil || !completed || !reserved.Replayed {
			t.Fatalf("reserve replay = %+v, completed=%t, err=%v", reserved, completed, err)
		}
		bound, err := fixture.competition.bindExecution("provider-launch", fixture.request, ExecutionReceiptForTest(fixture.request, "provider-instance"), testNow.Add(time.Hour))
		if err != nil || !bound.Replayed {
			t.Fatalf("bind replay = %+v, %v", bound, err)
		}
		versionBound, err := fixture.competition.bindExecutionAtVersion("provider-launch", fixture.request, 0, ExecutionReceiptForTest(fixture.request, "provider-instance"), testNow.Add(time.Hour))
		if err != nil || !versionBound.Replayed {
			t.Fatalf("version bind replay = %+v, %v", versionBound, err)
		}
	})

	t.Run("reservation rejects foreign identity and altered pending payload", func(t *testing.T) {
		fixture := newProviderExecutionFixture(t)
		payload := fixture.request.Payload()
		payload.ID, payload.CommandID, payload.Callback.Resource = "second-request", "second-command", "/callbacks/second-request"
		second := mustExecutionRequest(t, payload)
		if _, _, err := fixture.competition.reserveExecution("second-command", second, testNow); !errors.Is(err, ErrCommandConflict) {
			t.Fatalf("second execution on bound contest = %v", err)
		}
		payload = fixture.request.Payload()
		payload.ID, payload.CommandID, payload.ContestID, payload.Callback.Resource = "missing-request", "missing-command", "missing-contest", "/callbacks/missing-request"
		if _, _, err := fixture.competition.reserveExecution("missing-command", mustExecutionRequest(t, payload), testNow); !errors.Is(err, ErrContestNotFound) {
			t.Fatalf("missing contest reservation = %v", err)
		}
		payload = fixture.request.Payload()
		payload.ID, payload.CommandID, payload.GameID, payload.Callback.Resource = "foreign-game-request", "foreign-game-command", "foreign-game", "/callbacks/foreign-game-request"
		if _, _, err := fixture.competition.reserveExecution("foreign-game-command", mustExecutionRequest(t, payload), testNow); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("foreign game reservation = %v", err)
		}
	})

	t.Run("pending request rejects malformed receipt stale version and digest drift", func(t *testing.T) {
		competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)
		contest := &competition.Stages[0].Contests[0]
		request := prepareContestForLaunch(t, competition, contest)
		invalidReceipt := ExecutionReceiptForTest(request, "")
		if _, err := competition.bindExecution("launch-"+string(contest.ID), request, invalidReceipt, testNow); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("invalid receipt = %v", err)
		}
		if _, err := competition.bindExecutionAtVersion("launch-"+string(contest.ID), request, contest.PendingExecution.ReservedAggregateVersion, ExecutionReceiptForTest(request, "valid-instance"), testNow); !errors.Is(err, ErrCompetitionStaleVersion) {
			t.Fatalf("stale bind = %v", err)
		}
		changedPayload := request.Payload()
		changedPayload.ID, changedPayload.Callback.Resource = "changed-pending-request", "/callbacks/changed-pending-request"
		changed := mustExecutionRequest(t, changedPayload)
		if _, _, err := competition.reserveExecution("launch-"+string(contest.ID), changed, testNow); !errors.Is(err, ErrCommandConflict) {
			t.Fatalf("pending payload drift = %v", err)
		}
		if _, _, err := competition.reserveExecutionAtVersion("launch-"+string(contest.ID), changed, contest.PendingExecution.ReservedAggregateVersion-1, testNow); !errors.Is(err, ErrCommandConflict) {
			t.Fatalf("version pending payload drift = %v", err)
		}
		if _, err := competition.bindExecution("launch-"+string(contest.ID), changed, ExecutionReceiptForTest(changed, "valid-instance"), testNow); !errors.Is(err, ErrCommandConflict) {
			t.Fatalf("bind pending payload drift = %v", err)
		}
		if _, _, err := competition.reserveExecution("", request, testNow); err == nil {
			t.Fatal("empty reserve command accepted")
		}
		if _, _, err := competition.reserveExecutionAtVersion("", request, contest.PendingExecution.ReservedAggregateVersion-1, testNow); err == nil {
			t.Fatal("empty version reserve command accepted")
		}
		if _, err := competition.bindExecution("", request, ExecutionReceiptForTest(request, "valid-instance"), testNow); err == nil {
			t.Fatal("empty bind command accepted")
		}
		if _, err := competition.bindExecutionAtVersion("", request, contest.PendingExecution.ReservedAggregateVersion-1, ExecutionReceiptForTest(request, "valid-instance"), testNow); err == nil {
			t.Fatal("empty version bind command accepted")
		}
	})

	t.Run("aggregate state and profile mismatch reject before binding", func(t *testing.T) {
		competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)
		contest := &competition.Stages[0].Contests[0]
		request := prepareContestForLaunch(t, competition, contest)
		contest.Status = ContestStatusAwaitingAdjudication
		if _, err := competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "state-instance"), testNow); !errors.Is(err, ErrContestNotReady) {
			t.Fatalf("bind in invalid state = %v", err)
		}
		contest.Status = ContestStatusReady
		competition.GameID = "foreign-game"
		if _, err := competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "state-instance"), testNow); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("bind with mismatched game = %v", err)
		}

		providerFixture := newProviderExecutionFixture(t)
		providerFixture.contest.Status = ContestStatusAwaitingAdjudication
		payload := providerFixture.request.Payload()
		payload.ID, payload.CommandID, payload.Callback.Resource = "not-ready-request", "not-ready-command", "/callbacks/not-ready-request"
		if _, _, err := providerFixture.competition.reserveExecution("not-ready-command", mustExecutionRequest(t, payload), testNow); !errors.Is(err, ErrContestNotReady) {
			t.Fatalf("reserve in invalid state = %v", err)
		}
	})

	t.Run("ordered slots are exact immutable profile truth", func(t *testing.T) {
		competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
		enrollEntries(t, competition, 2)
		lockWithAdminOrder(t, competition)
		contest := &competition.Stages[0].Contests[0]
		request := prepareContestForLaunch(t, competition, contest)
		scheduled := append([]contract4competios.ParticipantScheduledSlot(nil), request.Profile.ParticipantScheduled.Slots...)
		if participantScheduledSlotsMatchContest(contest, scheduled[:1]) {
			t.Fatal("short scheduled slots accepted")
		}
		wrongEntry := append([]contract4competios.ParticipantScheduledSlot(nil), scheduled...)
		wrongEntry[0].EntryID = "unknown"
		if participantScheduledSlotsMatchContest(contest, wrongEntry) {
			t.Fatal("unknown scheduled entry accepted")
		}
		wrongParticipant := append([]contract4competios.ParticipantScheduledSlot(nil), scheduled...)
		wrongParticipant[0].Participants = append([]contract4competios.ParticipantID(nil), scheduled[0].Participants...)
		wrongParticipant[0].Participants[0] = "unknown"
		if participantScheduledSlotsMatchContest(contest, wrongParticipant) {
			t.Fatal("foreign scheduled participant accepted")
		}

		providerFixture := newProviderExecutionFixture(t)
		providerSlots := append([]contract4competios.ExecutionSlot(nil), providerFixture.request.Profile.ProviderExecuted.Slots...)
		if providerSlotsMatchContest(providerFixture.contest, providerSlots[:1]) {
			t.Fatal("short provider slots accepted")
		}
		providerSlots[0].Ordinal = 1
		if providerSlotsMatchContest(providerFixture.contest, providerSlots) {
			t.Fatal("misordered provider slots accepted")
		}
	})
}

func TestExecutionEventRejectsInvalidCommandAndMissingResult(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	if _, err := competition.acceptExecutionEvent("", contract4competios.ExecutionEvent{}); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("empty event command = %v", err)
	}
	if _, err := orderedResultFromExecutionEvent(competition, &Contest{}, contract4competios.ExecutionEvent{}); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("missing event result = %v", err)
	}
}

func mustExecutionRequest(t *testing.T, payload contract4competios.ExecutionRequestPayload) contract4competios.ExecutionRequest {
	t.Helper()
	request, err := contract4competios.NewExecutionRequest(payload)
	if err != nil {
		t.Fatalf("NewExecutionRequest() = %v", err)
	}
	return request
}
