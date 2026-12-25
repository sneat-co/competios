package competiostest

// CheckExecutionPolicyIsolation proves the dual-profile execution-policy
// invariants against a real repository implementation.
//
// Vectors covered:
//   - Unconfirmed participant-scheduled contest is BLOCKED at LaunchContest
//   - Eligible provider-executed contest is QUEUED and bound (IsEligibleForOutbox)
//   - Duplicate automation tick (same commandID) is idempotent
//   - Policy-switch conflict: SetExecutionPolicy after lock → ErrExecutionPolicyImmutable
//   - Cancel/late-start: post-lock withdrawal → AwaitingAdjudication
//   - Deterministic round-trip: persist → read → ExecutionPolicy is unchanged
//
// The function wires a minimal but complete Service using lightweight stubs for
// every port except the repository, which comes from the provided factory. Every
// check gets its own repository.
// Both the memory (TestRepositoryConformance) and Firestore emulator tests call
// this function so the same vector is verified against both adapters.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// isolationNow is the reference clock for the isolation conformance tests.
// It is fixed so that the provider-executed run window can be asserted against it.
var isolationNow = time.Date(2026, 8, 13, 12, 0, 0, 0, time.UTC)

// isolationRunWindowStart is one hour before isolationNow so the run window is open.
var isolationRunWindowStart = isolationNow.Add(-time.Hour)

// isolationRunWindowEnd is one day after isolationNow so the run window is open.
var isolationRunWindowEnd = isolationNow.Add(24 * time.Hour)

// isolationPorts stubs every port of the Service but the repository. A method
// that no vector may reach belongs to an embedded nil interface and panics,
// which runChecks reports.
type (
	isolationEnrollmentAuthorizer   struct{}
	isolationAdjudicationAuthorizer struct {
		competios.AdjudicationAuthorizer
	}
	isolationRulesetValidator  struct{ competios.RulesetValidator }
	isolationSchedulingPort    struct{ competios.SchedulingPort }
	isolationExecutionProvider struct{}
)

func (isolationEnrollmentAuthorizer) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}

func (isolationRulesetValidator) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return nil
}
func (isolationRulesetValidator) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}

// isolationExecutionProvider signs the envelope as an opaque JSON blob so
// LaunchRawExecution can extract the request ID for binding.
func (isolationExecutionProvider) ProviderID() contract4competios.ProviderID {
	return "isolation-provider"
}
func (isolationExecutionProvider) AdapterID() contract4competios.AdapterID {
	return "isolation-adapter"
}
func (isolationExecutionProvider) GameID() string { return "chess-raiders" }
func (isolationExecutionProvider) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
func (isolationExecutionProvider) IssueExecutionLaunchEnvelope(
	_ context.Context,
	request contract4competios.ExecutionRequest,
) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	return contract4competios.ExecutionLaunchEnvelope{
		AccessToken: "isolation-token",
		Method:      "POST",
		Resource:    "/game/executions",
		ContentType: "application/json",
		RawBody:     raw,
	}, err
}
func (isolationExecutionProvider) LaunchRawExecution(
	_ context.Context,
	envelope contract4competios.ExecutionLaunchEnvelope,
) (contract4competios.ExecutionReceipt, error) {
	var request contract4competios.ExecutionRequest
	err := json.Unmarshal(envelope.RawBody, &request)
	return contract4competios.ExecutionReceipt{
		RequestID:          request.ID,
		CommandID:          request.CommandID,
		ProviderID:         request.ProviderID,
		AdapterID:          request.AdapterID,
		ProviderInstanceID: contract4competios.ProviderInstanceID("instance-" + string(request.ID)),
		Status:             contract4competios.ReceiptAccepted,
	}, err
}

func newIsolationService(repository competios.Repository) *competios.Service {
	return must(competios.NewService(
		repository,
		isolationEnrollmentAuthorizer{},
		nil,
		isolationAdjudicationAuthorizer{},
		isolationRulesetValidator{},
		isolationSchedulingPort{},
		isolationExecutionProvider{},
	))
}

var isolationScheduledPolicy = competios.ExecutionPolicy{
	Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
	ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
}

func isolationProviderPolicy(runWindowEnd time.Time) competios.ExecutionPolicy {
	return competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: isolationRunWindowStart,
			RunWindowEnd:   runWindowEnd,
		},
	}
}

// buildIsolationLockedCompetition creates, enrolls two participants, and locks a
// competition with the given execution policy. It returns the locked competition.
func buildIsolationLockedCompetition(
	ctx context.Context,
	service *competios.Service,
	id competios.CompetitionID,
	policy competios.ExecutionPolicy,
) (*competios.Competition, error) {
	_, competition, err := service.CreateCompetition(ctx, "create-"+string(id), competios.NewCompetitionInput{
		ID:               id,
		Name:             "Isolation Cup",
		OwnerSpaceID:     "space-isolation",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy:  policy,
		CreatedAt:        isolationNow,
	})
	if err != nil {
		return nil, fmt.Errorf("create competition %s: %w", id, err)
	}
	for _, e := range []struct{ id, participant string }{
		{"alpha", "user-alpha"},
		{"beta", "user-beta"},
	} {
		if _, err := service.Enroll(ctx, competition.ID, "enrol-"+e.id+"-"+string(id), competios.Entry{
			ID:            competios.EntryID(e.id),
			ParticipantID: competios.ParticipantID(e.participant),
			Kind:          competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: e.participant,
				ActorRole:   "self",
				EvidenceID:  e.id,
				AcceptedAt:  isolationNow,
			},
		}, isolationNow); err != nil {
			return nil, fmt.Errorf("enroll %s in %s: %w", e.id, id, err)
		}
	}
	if _, err := service.LockEnrollment(
		ctx,
		competition.ID,
		"lock-"+string(id),
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  []competios.EntryID{"alpha", "beta"},
			ActorUserID: "organiser",
		},
		isolationNow.Add(time.Minute),
	); err != nil {
		return nil, fmt.Errorf("lock %s: %w", id, err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		return nil, fmt.Errorf("get locked %s: %w", id, err)
	}
	return competition, nil
}

// isolationLaunchInput is a complete provider launch of contest.
func isolationLaunchInput(contest competios.Contest) competios.ProviderExecutedLaunchInput {
	input := competios.ProviderExecutedLaunchInput{
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		NotBefore:     isolationNow,
		Deadline:      isolationRunWindowEnd,
	}
	for ordinal, slot := range contest.Slots {
		name := string(slot.EntryID)
		input.Slots = append(input.Slots, contract4competios.ExecutionSlot{
			Ordinal: uint16(ordinal),
			EntryID: contract4competios.EntryID(slot.EntryID),
			Participant: contract4competios.ParticipantVersionRef{
				ParticipantID:        contract4competios.ParticipantID("bot-" + name),
				ParticipantVersionID: contract4competios.ParticipantVersionID("version-" + name),
				ArtifactDigest:       contract4competios.ArtifactDigest("sha256:" + strings.Repeat(name[:1], 64)),
			},
		})
	}
	return input
}

// CheckExecutionPolicyIsolation runs the full dual-profile isolation vector
// against the repository produced by factory. It returns one error per
// violated invariant so the caller can surface all failures in one pass.
func CheckExecutionPolicyIsolation(factory RepositoryFactory) []error {
	return runChecks(factory, executionPolicyIsolationChecks...)
}

var executionPolicyIsolationChecks = []func(competios.Repository) []error{
	checkScheduledIsolation,
	checkProviderExecutedIsolation,
	checkClosedWindowIsolation,
	checkProviderCancellation,
	checkPolicyRoundTrip,
}

// checkScheduledIsolation: an unconfirmed participant-scheduled contest cannot
// launch, by its own route or by the provider's, and can still be cancelled.
func checkScheduledIsolation(repository competios.Repository) []error {
	ctx := context.Background()
	service := newIsolationService(repository)
	competition, err := buildIsolationLockedCompetition(ctx, service, "isolation-ps", isolationScheduledPolicy)
	if err != nil {
		return []error{fmt.Errorf("build participant-scheduled competition: %w", err)}
	}
	contest := competition.Stages[0].Contests[0]
	return append(checkRefusals([]refusal{
		{"participant-scheduled launch without a confirmed schedule", competios.ErrInvalidCommand, func() error {
			_, err := service.LaunchContest(ctx, competition.ID, "ps-launch", contest.ID, isolationNow)
			return err
		}},
		{"LaunchProviderExecutedContest on participant-scheduled", competios.ErrExecutionPolicyMismatch, func() error {
			_, err := service.LaunchProviderExecutedContest(ctx, competition.ID, "cross-pe-launch", contest.ID, isolationLaunchInput(contest), isolationNow)
			return err
		}},
	}), checkIsolationCancel(service, competition.ID, "participant-scheduled cancel")...)
}

// checkProviderExecutedIsolation: a contest inside its run window launches
// exactly once, without scheduling or lineups, and none of the
// participant-scheduled commands apply to it.
func checkProviderExecutedIsolation(repository competios.Repository) (violations []error) {
	ctx := context.Background()
	service := newIsolationService(repository)
	competition, err := buildIsolationLockedCompetition(ctx, service, "isolation-pe", isolationProviderPolicy(isolationRunWindowEnd))
	if err != nil {
		return []error{fmt.Errorf("build provider-executed competition: %w", err)}
	}
	contest := competition.Stages[0].Contests[0]
	eligible := competition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(isolationNow)
	launch := func(at time.Time) (competios.LaunchContestOutcome, error) {
		return service.LaunchProviderExecutedContest(ctx, competition.ID, "pe-launch-first", contest.ID, isolationLaunchInput(contest), at)
	}
	first, err := launch(isolationNow)
	if err != nil || first.Replayed || !eligible {
		violations = append(violations, fmt.Errorf("provider-executed first launch = (%+v, %w), eligible %v", first, err, eligible))
	}
	second, err := launch(isolationNow.Add(time.Minute))
	if err != nil || !second.Replayed || first.ExecutionRequestID != second.ExecutionRequestID {
		violations = append(violations, fmt.Errorf("provider-executed replay = (%+v, %w), want a replay of %+v", second, err, first))
	}
	launched, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		return append(violations, fmt.Errorf("get provider-executed competition after launch: %w", err))
	}
	if stored := launched.Stages[0].Contests[0]; stored.Scheduling.Status != competios.SchedulingStatusNotRequested ||
		stored.Scheduling.RequestID != "" || len(stored.Lineups) != 0 || stored.ExecutionBinding == nil {
		violations = append(violations, fmt.Errorf("launched provider-executed contest = %+v, want an execution binding without scheduling or lineups", stored))
	}
	return append(violations, checkRefusals([]refusal{
		{"SetExecutionPolicy on locked competition", competios.ErrExecutionPolicyImmutable, func() error {
			return launched.SetExecutionPolicy(isolationScheduledPolicy)
		}},
		{"RequestScheduling on provider-executed", competios.ErrExecutionPolicyMismatch, func() error {
			_, err := service.RequestScheduling(ctx, competition.ID, "cross-sched", contest.ID,
				isolationNow, isolationNow.Add(time.Hour), isolationNow.Add(30*time.Minute), isolationNow)
			return err
		}},
		{"LaunchContest on provider-executed", competios.ErrExecutionPolicyMismatch, func() error {
			_, err := service.LaunchContest(ctx, competition.ID, "cross-launch", contest.ID, isolationNow)
			return err
		}},
	})...)
}

func checkClosedWindowIsolation(repository competios.Repository) []error {
	ctx := context.Background()
	service := newIsolationService(repository)
	competition, err := buildIsolationLockedCompetition(ctx, service, "isolation-pe-closed", isolationProviderPolicy(isolationNow.Add(-time.Minute)))
	if err != nil {
		return []error{fmt.Errorf("build closed-window competition: %w", err)}
	}
	contest := competition.Stages[0].Contests[0]
	eligible := competition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(isolationNow)
	if _, err := service.LaunchProviderExecutedContest(
		ctx, competition.ID, "pe-closed-launch", contest.ID, isolationLaunchInput(contest), isolationNow,
	); eligible || !errors.Is(err, competios.ErrExecutionPolicyMismatch) {
		return []error{fmt.Errorf("out-of-window provider launch = %v (eligible %v), want ErrExecutionPolicyMismatch", err, eligible)}
	}
	return nil
}

// checkProviderCancellation cancels a provider-executed competition that is
// locked but not launched. A bound contest without execution events cannot move
// to AwaitingAdjudication: every status but Ready then needs an event.
func checkProviderCancellation(repository competios.Repository) []error {
	service := newIsolationService(repository)
	competition, err := buildIsolationLockedCompetition(context.Background(), service, "isolation-pe-cancel", isolationProviderPolicy(isolationRunWindowEnd))
	if err != nil {
		return []error{fmt.Errorf("provider-executed cancel: setup error: %w", err)}
	}
	return checkIsolationCancel(service, competition.ID, "provider-executed cancel")
}

func checkIsolationCancel(service *competios.Service, id competios.CompetitionID, label string) []error {
	outcome, err := service.Withdraw(context.Background(), id, "cancel-alpha-"+label, "alpha", isolationNow.Add(2*time.Minute))
	if err != nil || !outcome.PostLock || len(outcome.AwaitingAdjudicationContestIDs) == 0 {
		return []error{fmt.Errorf("%s: Withdraw = (%+v, %w), want a post-lock withdrawal with a contest awaiting adjudication", label, outcome, err)}
	}
	return nil
}

func checkPolicyRoundTrip(repository competios.Repository) []error {
	ctx := context.Background()
	service := newIsolationService(repository)
	policy := isolationProviderPolicy(isolationRunWindowEnd)
	competition, err := buildIsolationLockedCompetition(ctx, service, "isolation-rt", policy)
	if err != nil {
		return []error{fmt.Errorf("build round-trip competition: %w", err)}
	}
	reread, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		return []error{fmt.Errorf("re-read competition for round-trip: %w", err)}
	}
	if got, want := must(json.Marshal(reread.ExecutionPolicy)), must(json.Marshal(policy)); !bytes.Equal(got, want) {
		return []error{fmt.Errorf("repository round-trip of the execution policy = %s, want %s", got, want)}
	}
	return nil
}
