package competios

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const testEventContentType = "application/json"

type ingressVerifier struct {
	grant     contract4competios.VerifiedOperationGrant
	err       error
	wantToken contract4competios.EncodedAccessToken
	calls     int
}

type ingressRepository struct {
	mu      sync.Mutex
	value   *Competition
	creates int
	gets    int
	updates int
}

func (r *ingressRepository) Create(_ context.Context, value *Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.creates++
	if r.value != nil {
		return ErrCompetitionAlreadyExists
	}
	clone, err := CloneCompetition(value)
	if err == nil {
		r.value = clone
	}
	return err
}

func (r *ingressRepository) Get(_ context.Context, id CompetitionID) (*Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gets++
	if r.value == nil || r.value.ID != id {
		return nil, ErrCompetitionNotFound
	}
	return CloneCompetition(r.value)
}

func (r *ingressRepository) Update(_ context.Context, id CompetitionID, update func(*Competition) error) (*Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates++
	if r.value == nil || r.value.ID != id {
		return nil, ErrCompetitionNotFound
	}
	candidate, err := CloneCompetition(r.value)
	if err != nil {
		return nil, err
	}
	if err = update(candidate); err != nil {
		return nil, err
	}
	if err = candidate.Validate(); err != nil {
		return nil, err
	}
	r.value = candidate
	return CloneCompetition(candidate)
}

func (v *ingressVerifier) VerifyOperationGrant(_ context.Context, token contract4competios.EncodedAccessToken) (contract4competios.VerifiedOperationGrant, error) {
	v.calls++
	if v.err != nil {
		return contract4competios.VerifiedOperationGrant{}, v.err
	}
	if v.wantToken != "" && token != v.wantToken {
		return contract4competios.VerifiedOperationGrant{}, contract4competios.ErrInvalidGrant
	}
	return v.grant, nil
}

func (r *ingressRepository) snapshot(t *testing.T) (*Competition, int, int, int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	value, err := CloneCompetition(r.value)
	if err != nil {
		t.Fatal(err)
	}
	return value, r.creates, r.gets, r.updates
}

type ingressEnrollment struct{}

func (ingressEnrollment) AuthorizeEnrollment(context.Context, Competition, Entry) error { return nil }

type ingressAdjudication struct{}

func (ingressAdjudication) AuthorizeAdjudication(context.Context, Competition, Contest, AdjudicationInput) error {
	return nil
}

type ingressRulesets struct{}

func (ingressRulesets) ValidateCompetition(context.Context, RulesetRef) error  { return nil }
func (ingressRulesets) ValidateEntry(context.Context, RulesetRef, Entry) error { return nil }
func (ingressRulesets) ValidateLineups(context.Context, RulesetRef, Contest, []LineupSnapshot) error {
	return nil
}
func (ingressRulesets) ValidateResult(context.Context, RulesetRef, Contest, OrderedResult) error {
	return nil
}

type ingressScheduling struct{}

func (ingressScheduling) CreateSchedulingRequest(context.Context, string, CompetitionID, Contest, time.Time, time.Time, time.Time) (string, error) {
	return "schedule", nil
}
func (ingressScheduling) AuthorizeScheduleConfirmation(context.Context, string, CompetitionID, Contest, time.Time) error {
	return nil
}

func TestExecutionEventIngressAuthenticatesRawTransportBeforeMutation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := &ingressRepository{}
	service, err := NewService(repo, ingressEnrollment{}, nil, ingressAdjudication{}, ingressRulesets{}, ingressScheduling{}, testExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	request := prepareContestForLaunch(t, competition, contest)
	if _, err = competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "ingress-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	if err = repo.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	event := mustExecutionEvent(t, executionStartedPayload(competition, contest, "started-ingress", testNow))
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	verifier := &ingressVerifier{grant: eventGrantForTest(event, body)}
	ingress, err := NewExecutionEventIngress(service, verifier, ExecutionEventRoutePolicy{Issuer: "game", Subject: "game-service", Audience: "competios", TokenType: contract4competios.GrantTokenTypeAccessJWT, ContentType: testEventContentType, Method: "POST", Resource: "/execution/events"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, invoke := range map[string]func() error{
		"opaque token rejected": func() error {
			verifier.err = errors.New("bad token")
			_, callErr := ingress.SubmitJSON(ctx, "forged", "POST", "/execution/events", testEventContentType, body)
			verifier.err = nil
			return callErr
		},
		"wrong route": func() error {
			_, callErr := ingress.SubmitJSON(ctx, "valid", "PUT", "/execution/events", testEventContentType, body)
			return callErr
		},
		"wrong raw body": func() error {
			_, callErr := ingress.SubmitJSON(ctx, "valid", "POST", "/execution/events", testEventContentType, append(body, ' '))
			return callErr
		},
		"self asserted event mismatch": func() error {
			forged := event
			forged.CommandID = "self-asserted"
			raw, _ := json.Marshal(forged)
			_, callErr := ingress.SubmitJSON(ctx, "valid", "POST", "/execution/events", testEventContentType, raw)
			return callErr
		},
	} {
		t.Run(name, func(t *testing.T) {
			if callErr := invoke(); !errors.Is(callErr, contract4competios.ErrInvalidGrant) {
				t.Fatalf("SubmitJSON() = %v, want invalid grant", callErr)
			}
			after, getErr := service.GetCompetition(ctx, competition.ID)
			if getErr != nil || after.Version != before.Version || after.Stages[0].Contests[0].Status != ContestStatusReady || len(after.Stages[0].Contests[0].ExecutionEvents) != 0 {
				t.Fatalf("rejected ingress mutated state: %+v, %v", after, getErr)
			}
		})
	}
	ack, err := ingress.SubmitJSON(ctx, "valid", "POST", "/execution/events", testEventContentType, body)
	if err != nil || ack.Status != contract4competios.EventAcknowledgementAccepted {
		t.Fatalf("accepted ingress = %+v, %v", ack, err)
	}
	after, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || after.Version != before.Version+1 || after.Stages[0].Contests[0].Status != ContestStatusStarted || len(after.Stages[0].Contests[0].ExecutionEvents) != 1 {
		t.Fatalf("accepted state = %+v, %v", after, err)
	}
	// Durable events are never a replay bypass: opaque authority is checked on
	// each redelivery before the stored command receipt can be returned.
	verifier.err = errors.New("replay authority revoked")
	if _, err = ingress.SubmitJSON(ctx, "revoked", "POST", "/execution/events", testEventContentType, body); !errors.Is(err, contract4competios.ErrInvalidGrant) {
		t.Fatalf("revoked replay authority = %v, want invalid grant", err)
	}
	verifier.err = nil
	afterRevoked, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || afterRevoked.Version != after.Version || len(afterRevoked.Stages[0].Contests[0].ExecutionEvents) != 1 {
		t.Fatalf("revoked replay mutated state = %+v, %v", afterRevoked, err)
	}
	ack, err = ingress.SubmitJSON(ctx, "valid", "POST", "/execution/events", testEventContentType, body)
	if err != nil || ack.Status != contract4competios.EventAcknowledgementReplayed {
		t.Fatalf("replay ingress = %+v, %v", ack, err)
	}
	conflictPayload := executionStartedPayload(competition, contest, "conflicting-command", testNow.Add(time.Second))
	conflictPayload.ID = event.ID
	conflict := mustExecutionEvent(t, conflictPayload)
	conflictBody, err := json.Marshal(conflict)
	if err != nil {
		t.Fatal(err)
	}
	verifier.grant = eventGrantForTest(conflict, conflictBody)
	if _, err = ingress.SubmitJSON(ctx, "valid-conflict", "POST", "/execution/events", testEventContentType, conflictBody); !errors.Is(err, contract4competios.ErrCommandConflict) {
		t.Fatalf("event identity conflict = %v", err)
	}
	secondStart := mustExecutionEvent(t, executionStartedPayload(competition, contest, "second-start", testNow.Add(time.Second)))
	secondStartBody, err := json.Marshal(secondStart)
	if err != nil {
		t.Fatal(err)
	}
	verifier.grant = eventGrantForTest(secondStart, secondStartBody)
	if _, err = ingress.SubmitJSON(ctx, "valid-second-start", "POST", "/execution/events", testEventContentType, secondStartBody); !errors.Is(err, ErrContestNotReady) {
		t.Fatalf("second started event = %v", err)
	}
	completed := mustExecutionEvent(t, executionCompletedPayloadForTest(competition, contest, "completed-ingress", testNow.Add(time.Minute)))
	completedBody, err := json.Marshal(completed)
	if err != nil {
		t.Fatal(err)
	}
	verifier.grant = eventGrantForTest(completed, completedBody)
	ack, err = ingress.SubmitJSON(ctx, "valid-completed", "POST", "/execution/events", testEventContentType, completedBody)
	if err != nil || ack.Status != contract4competios.EventAcknowledgementAccepted {
		t.Fatalf("completed ingress = %+v, %v", ack, err)
	}
	terminal, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || terminal.Status != CompetitionStatusCompleted || terminal.Stages[0].Contests[0].Status != ContestStatusCompleted {
		t.Fatalf("completed ingress terminal state = %+v, %v", terminal, err)
	}
	verifier.err = errors.New("completed replay authority revoked")
	if _, err = ingress.SubmitJSON(ctx, "revoked-completed", "POST", "/execution/events", testEventContentType, completedBody); !errors.Is(err, contract4competios.ErrInvalidGrant) {
		t.Fatalf("revoked completed replay = %v, want invalid grant", err)
	}
	verifier.err = nil
	ack, err = ingress.SubmitJSON(ctx, "valid-completed", "POST", "/execution/events", testEventContentType, completedBody)
	if err != nil || ack.Status != contract4competios.EventAcknowledgementReplayed {
		t.Fatalf("completed replay = %+v, %v", ack, err)
	}
}

func TestNewExecutionEventIngressRequiresCompleteTrustedConfiguration(t *testing.T) {
	t.Parallel()
	if ingress, err := NewExecutionEventIngress(nil, nil, ExecutionEventRoutePolicy{}); !errors.Is(err, ErrPortNotConfigured) || ingress != nil {
		t.Fatalf("unconfigured ingress = %+v, %v", ingress, err)
	}
}

func TestExecutionEventEnvelopeReceiverForwardsOnlyExactOpaqueTransport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := &ingressRepository{}
	service, err := NewService(repository, ingressEnrollment{}, nil, ingressAdjudication{}, ingressRulesets{}, ingressScheduling{}, testExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	request := prepareContestForLaunch(t, competition, contest)
	if _, err = competition.bindExecution("launch-"+string(contest.ID), request, ExecutionReceiptForTest(request, "envelope-instance"), testNow); err != nil {
		t.Fatal(err)
	}
	if err = repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	event := mustExecutionEvent(t, executionStartedPayload(competition, contest, "envelope-started", testNow))
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	verifier := &ingressVerifier{grant: eventGrantForTest(event, body), wantToken: "exact-token"}
	ingress, err := NewExecutionEventIngress(service, verifier, ExecutionEventRoutePolicy{
		Issuer: "game", Subject: "game-service", Audience: "competios", TokenType: contract4competios.GrantTokenTypeAccessJWT,
		ContentType: testEventContentType, Method: "POST", Resource: "/execution/events",
	})
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewExecutionEventEnvelopeReceiver(ingress)
	if err != nil {
		t.Fatal(err)
	}
	valid := contract4competios.ExecutionEventEnvelope{
		AccessToken: "exact-token", Method: "POST", Resource: "/execution/events",
		ContentType: testEventContentType, RawBody: append([]byte(nil), body...),
	}

	for name, candidate := range map[string]contract4competios.ExecutionEventEnvelope{
		"empty token":        {Method: valid.Method, Resource: valid.Resource, ContentType: valid.ContentType, RawBody: valid.RawBody},
		"invalid method":     {AccessToken: valid.AccessToken, Method: "POST\n", Resource: valid.Resource, ContentType: valid.ContentType, RawBody: valid.RawBody},
		"invalid resource":   {AccessToken: valid.AccessToken, Method: valid.Method, Resource: "/execution/events\nother", ContentType: valid.ContentType, RawBody: valid.RawBody},
		"invalid media type": {AccessToken: valid.AccessToken, Method: valid.Method, Resource: valid.Resource, ContentType: "application/json\r", RawBody: valid.RawBody},
		"empty body":         {AccessToken: valid.AccessToken, Method: valid.Method, Resource: valid.Resource, ContentType: valid.ContentType},
		"oversized body":     {AccessToken: valid.AccessToken, Method: valid.Method, Resource: valid.Resource, ContentType: valid.ContentType, RawBody: make([]byte, maxExecutionEventBodyBytes+1)},
	} {
		t.Run("shape "+name, func(t *testing.T) {
			before, creates, gets, updates := repository.snapshot(t)
			verifyCalls := verifier.calls
			if _, callErr := receiver.SubmitExecutionEventEnvelope(ctx, candidate); !errors.Is(callErr, contract4competios.ErrInvalidGrant) {
				t.Fatalf("invalid envelope = %v", callErr)
			}
			after, afterCreates, afterGets, afterUpdates := repository.snapshot(t)
			if verifier.calls != verifyCalls || afterCreates != creates || afterGets != gets || afterUpdates != updates || !reflect.DeepEqual(after, before) {
				t.Fatalf("shape rejection crossed auth/domain boundary: verifier=%d/%d repository=%d,%d,%d/%d,%d,%d", verifier.calls, verifyCalls, afterCreates, afterGets, afterUpdates, creates, gets, updates)
			}
		})
	}

	for name, mutate := range map[string]func(*contract4competios.ExecutionEventEnvelope){
		"token":        func(value *contract4competios.ExecutionEventEnvelope) { value.AccessToken += "-changed" },
		"method":       func(value *contract4competios.ExecutionEventEnvelope) { value.Method = "PUT" },
		"resource":     func(value *contract4competios.ExecutionEventEnvelope) { value.Resource += "/changed" },
		"content type": func(value *contract4competios.ExecutionEventEnvelope) { value.ContentType = "application/problem+json" },
		"raw body":     func(value *contract4competios.ExecutionEventEnvelope) { value.RawBody = append(value.RawBody, ' ') },
	} {
		t.Run("bound "+name, func(t *testing.T) {
			candidate := contract4competios.CloneExecutionEventEnvelope(valid)
			mutate(&candidate)
			before, creates, gets, updates := repository.snapshot(t)
			if _, callErr := receiver.SubmitExecutionEventEnvelope(ctx, candidate); !errors.Is(callErr, contract4competios.ErrInvalidGrant) {
				t.Fatalf("mutated envelope = %v", callErr)
			}
			after, afterCreates, afterGets, afterUpdates := repository.snapshot(t)
			if afterCreates != creates || afterGets != gets || afterUpdates != updates || !reflect.DeepEqual(after, before) {
				t.Fatalf("bound transport rejection mutated state: repository=%d,%d,%d/%d,%d,%d", afterCreates, afterGets, afterUpdates, creates, gets, updates)
			}
		})
	}

	before, _, _, beforeUpdates := repository.snapshot(t)
	acknowledgement, err := receiver.SubmitExecutionEventEnvelope(ctx, valid)
	if err != nil || acknowledgement.Status != contract4competios.EventAcknowledgementAccepted {
		t.Fatalf("accepted envelope = %+v, %v", acknowledgement, err)
	}
	valid.RawBody[0] = ' '
	after, _, _, afterUpdates := repository.snapshot(t)
	if afterUpdates != beforeUpdates+1 || after.Version != before.Version+1 || after.Stages[0].Contests[0].Status != ContestStatusStarted || len(after.Stages[0].Contests[0].ExecutionEvents) != 1 {
		t.Fatalf("accepted envelope state = %+v; updates=%d/%d", after, afterUpdates, beforeUpdates)
	}

	valid.RawBody = body
	acknowledgement, err = receiver.SubmitExecutionEventEnvelope(ctx, valid)
	if err != nil || acknowledgement.Status != contract4competios.EventAcknowledgementReplayed {
		t.Fatalf("replayed envelope = %+v, %v", acknowledgement, err)
	}
	replayed, _, _, _ := repository.snapshot(t)
	if replayed.Version != after.Version || len(replayed.Stages[0].Contests[0].ExecutionEvents) != 1 {
		t.Fatalf("replay changed durable state: %+v", replayed.Stages[0].Contests[0])
	}
}

func TestExecutionEventEnvelopeReceiverRequiresIngress(t *testing.T) {
	t.Parallel()
	if receiver, err := NewExecutionEventEnvelopeReceiver(nil); !errors.Is(err, ErrPortNotConfigured) || receiver != nil {
		t.Fatalf("nil ingress receiver = %+v, %v", receiver, err)
	}
	var receiver *ExecutionEventEnvelopeReceiver
	if _, err := receiver.SubmitExecutionEventEnvelope(context.Background(), contract4competios.ExecutionEventEnvelope{}); !errors.Is(err, contract4competios.ErrInvalidGrant) {
		t.Fatalf("nil receiver = %v", err)
	}
}

func executionCompletedPayloadForTest(competition *Competition, contest *Contest, commandID string, occurredAt time.Time) contract4competios.ExecutionEventPayload {
	binding := contest.ExecutionBinding
	placements := make([]contract4competios.Placement, len(contest.Slots))
	for index, slot := range contest.Slots {
		placements[index] = contract4competios.Placement{SlotOrdinal: uint16(index), EntryID: contract4competios.EntryID(slot.EntryID), Rank: uint16(index + 1), Status: contract4competios.PlacementStatusFinished}
	}
	return contract4competios.ExecutionEventPayload{ID: contract4competios.ExecutionEventID(commandID), Kind: contract4competios.LifecycleEventCompleted, CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID), RequestID: binding.Request.ID, ProviderID: binding.Receipt.ProviderID, AdapterID: binding.Receipt.AdapterID, ProviderInstanceID: binding.Receipt.ProviderInstanceID, CommandID: contract4competios.CommandID(commandID), OccurredAt: occurredAt, Result: &contract4competios.ExecutionResult{Placements: placements, Evidence: contract4competios.CompletionEvidence{ProfileKind: contract4competios.ExecutionProfileParticipantScheduled, ParticipantScheduled: &contract4competios.ParticipantScheduledCompletionEvidence{}, Replay: contract4competios.TerminalReplay{State: contract4competios.ReplayUnavailable}}}}
}

func eventGrantForTest(event contract4competios.ExecutionEvent, raw []byte) contract4competios.VerifiedOperationGrant {
	purpose, scope := contract4competios.GrantPurposeContestStarted, contract4competios.GrantScopeContestStarted
	if event.Kind != contract4competios.LifecycleEventStarted {
		purpose, scope = contract4competios.GrantPurposeContestResultSubmit, contract4competios.GrantScopeContestResultSubmit
	}
	return contract4competios.VerifiedOperationGrant{Claims: contract4competios.OperationGrant{
		Issuer: "game", Subject: "game-service", Audience: "competios", TokenType: contract4competios.GrantTokenTypeAccessJWT,
		Scope: scope, Purpose: purpose, KeyID: "key", TokenID: "token-" + string(event.CommandID),
		IssuedAt: testNow.Add(-time.Minute), NotBefore: testNow.Add(-time.Minute), ExpiresAt: testNow.Add(time.Hour),
		ProviderID: event.ProviderID, AdapterID: event.AdapterID, CompetitionID: event.CompetitionID, ContestID: event.ContestID,
		RequestID: event.RequestID, ProviderInstanceID: event.ProviderInstanceID, CommandID: event.CommandID, TypedPayloadDigest: event.TypedPayloadDigest,
		TransportContentType: testEventContentType, RawTransportDigest: contract4competios.DigestRawTransportBody(testEventContentType, raw), Method: "POST", Resource: "/execution/events",
	}}
}

func TestPersistedExecutionEventSequenceRejectsTampering(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	if _, err := submitCompletedExecutionEvent(t, competition, "completed-sequence", finishedResult("sequence", contest), testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	valid, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Competition){
		"duplicate start": func(value *Competition) {
			value.Stages[0].Contests[0].ExecutionEvents = append(value.Stages[0].Contests[0].ExecutionEvents, value.Stages[0].Contests[0].ExecutionEvents[0])
		},
		"completed before start": func(value *Competition) {
			events := value.Stages[0].Contests[0].ExecutionEvents
			events[0], events[1] = events[1], events[0]
			value.Stages[0].Contests[0].ExecutionEvents = events
		},
		"post terminal lifecycle event": func(value *Competition) {
			value.Stages[0].Contests[0].ExecutionEvents = append(value.Stages[0].Contests[0].ExecutionEvents, value.Stages[0].Contests[0].ExecutionEvents[1])
		},
		"start timestamp backwards": func(value *Competition) {
			value.Stages[0].Contests[0].ExecutionEvents[0].Event.OccurredAt = value.Stages[0].Contests[0].StartedAt.Add(-time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, cloneErr := CloneCompetition(valid)
			if cloneErr != nil {
				t.Fatal(cloneErr)
			}
			mutate(candidate)
			if candidate.Validate() == nil {
				t.Fatal("tampered event sequence accepted")
			}
		})
	}
}
