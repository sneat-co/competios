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
// every port except the repository, which comes from the provided factory.
// Both the memory (TestRepositoryConformance) and Firestore emulator tests call
// this function so the same vector is verified against both adapters.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// isolationEnrollmentAuthorizer is a no-op stub for the EnrollmentAuthorizer port.
type isolationEnrollmentAuthorizer struct{}

func (isolationEnrollmentAuthorizer) AuthorizeEnrollment(
	_ context.Context,
	_ competios.Competition,
	_ competios.Entry,
) error {
	return nil
}

// isolationAdjudicationAuthorizer is a no-op stub for the AdjudicationAuthorizer port.
type isolationAdjudicationAuthorizer struct{}

func (isolationAdjudicationAuthorizer) AuthorizeAdjudication(
	_ context.Context,
	_ competios.Competition,
	_ competios.Contest,
	_ competios.AdjudicationInput,
) error {
	return nil
}

// isolationRulesetValidator is a no-op stub for the RulesetValidator port.
type isolationRulesetValidator struct{}

func (isolationRulesetValidator) ValidateCompetition(_ context.Context, _ competios.RulesetRef) error {
	return nil
}
func (isolationRulesetValidator) ValidateEntry(_ context.Context, _ competios.RulesetRef, _ competios.Entry) error {
	return nil
}
func (isolationRulesetValidator) ValidateLineups(_ context.Context, _ competios.RulesetRef, _ competios.Contest, _ []competios.LineupSnapshot) error {
	return nil
}
func (isolationRulesetValidator) ValidateResult(_ context.Context, _ competios.RulesetRef, _ competios.Contest, _ competios.OrderedResult) error {
	return nil
}

// isolationSchedulingPort is a minimal stub for the SchedulingPort. It generates
// a deterministic requestID from commandID so replays return the same ID.
type isolationSchedulingPort struct{}

func (isolationSchedulingPort) CreateSchedulingRequest(
	_ context.Context,
	commandID string,
	_ competios.CompetitionID,
	_ competios.Contest,
	_ time.Time,
	_ time.Time,
	_ time.Time,
) (string, error) {
	return "sched-" + commandID, nil
}

func (isolationSchedulingPort) AuthorizeScheduleConfirmation(
	_ context.Context,
	_ string,
	_ competios.CompetitionID,
	_ competios.Contest,
	_ time.Time,
) error {
	return nil
}

// isolationExecutionProvider is a minimal stub for the ExecutionProvider port.
// It signs the envelope as an opaque JSON blob so LaunchRawExecution can extract
// the request ID for binding.
type isolationExecutionProvider struct{}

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
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{
		AccessToken: "isolation-token",
		Method:      "POST",
		Resource:    "/game/executions",
		ContentType: "application/json",
		RawBody:     raw,
	}, nil
}
func (isolationExecutionProvider) LaunchRawExecution(
	_ context.Context,
	envelope contract4competios.ExecutionLaunchEnvelope,
) (contract4competios.ExecutionReceipt, error) {
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	return contract4competios.ExecutionReceipt{
		RequestID:          request.ID,
		CommandID:          request.CommandID,
		ProviderID:         request.ProviderID,
		AdapterID:          request.AdapterID,
		ProviderInstanceID: contract4competios.ProviderInstanceID("instance-" + string(request.ID)),
		Status:             contract4competios.ReceiptAccepted,
	}, nil
}

// newIsolationService builds a Service backed by a repository from the factory
// and lightweight stubs for every other port.
func newIsolationService(factory RepositoryFactory) (*competios.Service, error) {
	return competios.NewService(
		factory(),
		isolationEnrollmentAuthorizer{},
		nil,
		isolationAdjudicationAuthorizer{},
		isolationRulesetValidator{},
		isolationSchedulingPort{},
		isolationExecutionProvider{},
	)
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

// CheckExecutionPolicyIsolation runs the full dual-profile isolation vector
// against the repository produced by factory. It returns one error per
// violated invariant so the caller can surface all failures in one pass.
func CheckExecutionPolicyIsolation(factory RepositoryFactory) []error {
	ctx := context.Background()
	var violations []error
	add := func(format string, args ...any) {
		violations = append(violations, fmt.Errorf(format, args...))
	}

	// Each vector sub-case uses its own service+repository pair so tests are
	// independent. The factory creates a fresh repository per call, matching
	// how CheckRepository works.

	// --- Vector 1: participant-scheduled contest blocked without confirmed schedule ---
	psService, psErr := newIsolationService(factory)
	if psErr != nil {
		return []error{fmt.Errorf("construct participant-scheduled service: %w", psErr)}
	}
	psPolicy := competios.ExecutionPolicy{
		Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
	}
	psCompetition, psLockErr := buildIsolationLockedCompetition(ctx, psService, "isolation-ps", psPolicy)
	if psLockErr != nil {
		return []error{fmt.Errorf("build participant-scheduled competition: %w", psLockErr)}
	}
	psContest := psCompetition.Stages[0].Contests[0]

	_, psLaunchErr := psService.LaunchContest(ctx, psCompetition.ID, "ps-launch", psContest.ID, isolationNow)
	if psLaunchErr == nil {
		add("participant-scheduled contest without confirmed schedule: expected error, got nil")
	} else if errors.Is(psLaunchErr, competios.ErrExecutionPolicyMismatch) {
		add("participant-scheduled contest blocked: got ErrExecutionPolicyMismatch, want a readiness error (not a mismatch)")
	}

	// --- Vector 2: provider-executed contest inside window is eligible and launches ---
	peService, peErr := newIsolationService(factory)
	if peErr != nil {
		return []error{fmt.Errorf("construct provider-executed service: %w", peErr)}
	}
	pePolicy := competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: isolationRunWindowStart,
			RunWindowEnd:   isolationRunWindowEnd,
		},
	}
	peCompetition, peLockErr := buildIsolationLockedCompetition(ctx, peService, "isolation-pe", pePolicy)
	if peLockErr != nil {
		return []error{fmt.Errorf("build provider-executed competition: %w", peLockErr)}
	}
	peContest := peCompetition.Stages[0].Contests[0]

	// IsEligibleForOutbox must return true while inside the run window.
	if !peCompetition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(isolationNow) {
		add("provider-executed competition: IsEligibleForOutbox = false at isolationNow, want true")
	}

	peInput := competios.ProviderExecutedLaunchInput{
		Slots: []contract4competios.ExecutionSlot{
			{
				Ordinal: 0,
				EntryID: contract4competios.EntryID(peContest.Slots[0].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-alpha",
					ParticipantVersionID: "version-alpha",
					ArtifactDigest:       contract4competios.ArtifactDigest("sha256:" + repeatStr("a", 64)),
				},
			},
			{
				Ordinal: 1,
				EntryID: contract4competios.EntryID(peContest.Slots[1].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-beta",
					ParticipantVersionID: "version-beta",
					ArtifactDigest:       contract4competios.ArtifactDigest("sha256:" + repeatStr("b", 64)),
				},
			},
		},
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		NotBefore:     isolationNow,
		Deadline:      isolationRunWindowEnd,
	}

	// --- Vector 2a: first launch succeeds ---
	first, firstErr := peService.LaunchProviderExecutedContest(
		ctx, peCompetition.ID, "pe-launch-first", peContest.ID, peInput, isolationNow,
	)
	if firstErr != nil {
		add("provider-executed first launch: %v", firstErr)
	}

	// --- Vector 2b: duplicate tick (same commandID) is idempotent ---
	second, secondErr := peService.LaunchProviderExecutedContest(
		ctx, peCompetition.ID, "pe-launch-first", peContest.ID, peInput, isolationNow.Add(time.Minute),
	)
	if secondErr != nil {
		add("provider-executed replay (same commandID): %v", secondErr)
	} else if !second.Replayed {
		add("provider-executed replay: Replayed = false, want true")
	} else if firstErr == nil && first.ExecutionRequestID != second.ExecutionRequestID {
		add("provider-executed replay: request ID mismatch: first=%s second=%s",
			first.ExecutionRequestID, second.ExecutionRequestID)
	}

	// --- Vector 2c: provider-executed contest must not carry a ToGethered scheduling request ---
	afterLaunch, afterLaunchErr := peService.GetCompetition(ctx, peCompetition.ID)
	if afterLaunchErr != nil {
		add("get provider-executed competition after launch: %v", afterLaunchErr)
	} else {
		persistedContest := afterLaunch.Stages[0].Contests[0]
		if persistedContest.Scheduling.Status != competios.SchedulingStatusNotRequested ||
			persistedContest.Scheduling.RequestID != "" {
			add("provider-executed contest must not carry a scheduling request: status=%s requestID=%q",
				persistedContest.Scheduling.Status, persistedContest.Scheduling.RequestID)
		}
		if len(persistedContest.Lineups) != 0 {
			add("provider-executed contest must not carry lineups, got %d", len(persistedContest.Lineups))
		}
		if persistedContest.ExecutionBinding == nil {
			add("provider-executed contest must have an ExecutionBinding after launch")
		}
	}

	// --- Vector 3: policy-switch conflict — SetExecutionPolicy after lock is immutable ---
	// Use the already-locked peCompetition aggregate to verify the guard.
	altPolicy := competios.ExecutionPolicy{
		Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
		ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
	}
	// Fetch the locked competition from the repository and mutate in-memory to prove
	// the aggregate rejects a policy change post-freeze.
	lockedForMutation, getForMutationErr := peService.GetCompetition(ctx, peCompetition.ID)
	if getForMutationErr != nil {
		add("get competition for policy-mutation check: %v", getForMutationErr)
	} else {
		if setErr := lockedForMutation.SetExecutionPolicy(altPolicy); !errors.Is(setErr, competios.ErrExecutionPolicyImmutable) {
			add("SetExecutionPolicy on locked competition: %v, want ErrExecutionPolicyImmutable", setErr)
		}
	}

	// --- Vector 4: out-of-window provider-executed contest is rejected ---
	closedService, closedErr := newIsolationService(factory)
	if closedErr != nil {
		return []error{fmt.Errorf("construct closed-window service: %w", closedErr)}
	}
	closedPolicy := competios.ExecutionPolicy{
		Kind: competios.ExecutionPolicyKindProviderExecuted,
		ProviderExecuted: &competios.ProviderExecutedPolicy{
			RunWindowStart: isolationRunWindowStart,
			RunWindowEnd:   isolationNow.Add(-time.Minute), // already closed
		},
	}
	closedCompetition, closedLockErr := buildIsolationLockedCompetition(ctx, closedService, "isolation-pe-closed", closedPolicy)
	if closedLockErr != nil {
		add("build closed-window competition: %v", closedLockErr)
	} else {
		closedContest := closedCompetition.Stages[0].Contests[0]
		closedInput := competios.ProviderExecutedLaunchInput{
			Slots: []contract4competios.ExecutionSlot{
				{Ordinal: 0, EntryID: contract4competios.EntryID(closedContest.Slots[0].EntryID)},
				{Ordinal: 1, EntryID: contract4competios.EntryID(closedContest.Slots[1].EntryID)},
			},
			Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		}
		if !closedCompetition.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(isolationNow) {
			// good — correctly ineligible
		} else {
			add("closed-window competition: IsEligibleForOutbox = true at isolationNow, want false")
		}
		_, closedLaunchErr := closedService.LaunchProviderExecutedContest(
			ctx, closedCompetition.ID, "pe-closed-launch", closedContest.ID, closedInput, isolationNow,
		)
		if !errors.Is(closedLaunchErr, competios.ErrExecutionPolicyMismatch) {
			add("out-of-window provider launch: %v, want ErrExecutionPolicyMismatch", closedLaunchErr)
		}
	}

	// --- Vector 5: cross-profile methods fail-closed ---
	// RequestScheduling on provider-executed competition.
	if _, xErr := peService.RequestScheduling(
		ctx, peCompetition.ID, "cross-sched", peContest.ID,
		isolationNow, isolationNow.Add(time.Hour),
		isolationNow.Add(30*time.Minute), isolationNow,
	); !errors.Is(xErr, competios.ErrExecutionPolicyMismatch) {
		add("RequestScheduling on provider-executed: %v, want ErrExecutionPolicyMismatch", xErr)
	}
	// LaunchContest (participant-scheduled path) on provider-executed competition.
	if _, xErr := peService.LaunchContest(
		ctx, peCompetition.ID, "cross-launch", peContest.ID, isolationNow,
	); !errors.Is(xErr, competios.ErrExecutionPolicyMismatch) {
		add("LaunchContest on provider-executed: %v, want ErrExecutionPolicyMismatch", xErr)
	}
	// LaunchProviderExecutedContest on participant-scheduled competition.
	psInput := competios.ProviderExecutedLaunchInput{
		Slots: []contract4competios.ExecutionSlot{
			{
				Ordinal: 0,
				EntryID: contract4competios.EntryID(psContest.Slots[0].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-alpha",
					ParticipantVersionID: "version-alpha",
					ArtifactDigest:       contract4competios.ArtifactDigest("sha256:" + repeatStr("a", 64)),
				},
			},
			{
				Ordinal: 1,
				EntryID: contract4competios.EntryID(psContest.Slots[1].EntryID),
				Participant: contract4competios.ParticipantVersionRef{
					ParticipantID:        "bot-beta",
					ParticipantVersionID: "version-beta",
					ArtifactDigest:       contract4competios.ArtifactDigest("sha256:" + repeatStr("b", 64)),
				},
			},
		},
		Configuration: contract4competios.ProviderConfiguration{Version: "runner-v1", Data: []byte(`{}`)},
		NotBefore:     isolationNow,
		Deadline:      isolationRunWindowEnd,
	}
	if _, xErr := psService.LaunchProviderExecutedContest(
		ctx, psCompetition.ID, "cross-pe-launch", psContest.ID, psInput, isolationNow,
	); !errors.Is(xErr, competios.ErrExecutionPolicyMismatch) {
		add("LaunchProviderExecutedContest on participant-scheduled: %v, want ErrExecutionPolicyMismatch", xErr)
	}

	// --- Vector 6: cancel/late-start — post-lock withdrawal → awaiting adjudication ---
	//
	// The participant-scheduled cancel uses psService/psCompetition (locked, not launched).
	//
	// The provider-executed cancel uses a SEPARATE competition that is locked but
	// not yet launched (ExecutionBinding == nil). A provider-executed contest that
	// has already been bound (ExecutionBinding != nil) and has received no execution
	// events cannot validly transition to AwaitingAdjudication — validation requires
	// that a bound contest in any status other than Ready must have at least one
	// execution event. The cancel semantic is therefore tested on a locked-but-
	// not-yet-launched competition, which is the correct pre-launch cancellation path.
	peCancelService, peCancelErr := newIsolationService(factory)
	var peCancelCompetition *competios.Competition
	if peCancelErr == nil {
		peCancelPolicy := competios.ExecutionPolicy{
			Kind: competios.ExecutionPolicyKindProviderExecuted,
			ProviderExecuted: &competios.ProviderExecutedPolicy{
				RunWindowStart: isolationRunWindowStart,
				RunWindowEnd:   isolationRunWindowEnd,
			},
		}
		peCancelCompetition, peCancelErr = buildIsolationLockedCompetition(
			ctx, peCancelService, "isolation-pe-cancel", peCancelPolicy,
		)
	}
	for _, tc := range []struct {
		label    string
		service  *competios.Service
		comp     *competios.Competition
		setupErr error
	}{
		{"participant-scheduled cancel", psService, psCompetition, nil},
		{"provider-executed cancel", peCancelService, peCancelCompetition, peCancelErr},
	} {
		if tc.setupErr != nil {
			add("%s: setup error: %v", tc.label, tc.setupErr)
			continue
		}
		cancelOutcome, cancelErr := tc.service.Withdraw(
			ctx,
			tc.comp.ID,
			"cancel-alpha-"+tc.label,
			"alpha",
			isolationNow.Add(2*time.Minute),
		)
		if cancelErr != nil {
			add("%s: Withdraw = %v", tc.label, cancelErr)
		} else if !cancelOutcome.PostLock || len(cancelOutcome.AwaitingAdjudicationContestIDs) == 0 {
			add("%s: Withdraw PostLock=%v awaiting=%v, want PostLock=true + at least one awaiting contest",
				tc.label, cancelOutcome.PostLock, cancelOutcome.AwaitingAdjudicationContestIDs)
		}
	}

	// --- Vector 7: deterministic round-trip — persist → read → ExecutionPolicy unchanged ---
	rtService, rtErr := newIsolationService(factory)
	if rtErr != nil {
		add("construct round-trip service: %v", rtErr)
	} else {
		rtPolicy := competios.ExecutionPolicy{
			Kind: competios.ExecutionPolicyKindProviderExecuted,
			ProviderExecuted: &competios.ProviderExecutedPolicy{
				RunWindowStart: isolationRunWindowStart,
				RunWindowEnd:   isolationRunWindowEnd,
			},
		}
		rtCompetition, rtLockErr := buildIsolationLockedCompetition(ctx, rtService, "isolation-rt", rtPolicy)
		if rtLockErr != nil {
			add("build round-trip competition: %v", rtLockErr)
		} else {
			// Encode then verify the policy round-trips identically through JSON.
			encoded, encErr := json.Marshal(rtCompetition.ExecutionPolicy)
			if encErr != nil {
				add("marshal ExecutionPolicy: %v", encErr)
			} else {
				var decoded competios.ExecutionPolicy
				if decErr := json.Unmarshal(encoded, &decoded); decErr != nil {
					add("unmarshal ExecutionPolicy: %v", decErr)
				} else {
					if decoded.Kind != rtPolicy.Kind {
						add("round-trip Kind: got %q, want %q", decoded.Kind, rtPolicy.Kind)
					}
					if decoded.ProviderExecuted == nil {
						add("round-trip ProviderExecuted: got nil, want non-nil")
					} else {
						if !decoded.ProviderExecuted.RunWindowStart.Equal(rtPolicy.ProviderExecuted.RunWindowStart) {
							add("round-trip RunWindowStart: got %v, want %v",
								decoded.ProviderExecuted.RunWindowStart, rtPolicy.ProviderExecuted.RunWindowStart)
						}
						if !decoded.ProviderExecuted.RunWindowEnd.Equal(rtPolicy.ProviderExecuted.RunWindowEnd) {
							add("round-trip RunWindowEnd: got %v, want %v",
								decoded.ProviderExecuted.RunWindowEnd, rtPolicy.ProviderExecuted.RunWindowEnd)
						}
					}
					if decoded.ParticipantScheduled != nil {
						add("round-trip ParticipantScheduled: got non-nil, want nil")
					}
				}
			}
			// Also verify the repository round-trip: read back from the store and check.
			reread, rereadErr := rtService.GetCompetition(ctx, rtCompetition.ID)
			if rereadErr != nil {
				add("re-read competition for round-trip: %v", rereadErr)
			} else if reread.ExecutionPolicy.Kind != rtPolicy.Kind {
				add("repository round-trip Kind: got %q, want %q",
					reread.ExecutionPolicy.Kind, rtPolicy.Kind)
			} else if reread.ExecutionPolicy.ProviderExecuted == nil {
				add("repository round-trip ProviderExecuted: got nil, want non-nil")
			} else if !reread.ExecutionPolicy.ProviderExecuted.RunWindowStart.Equal(rtPolicy.ProviderExecuted.RunWindowStart) {
				add("repository round-trip RunWindowStart: got %v, want %v",
					reread.ExecutionPolicy.ProviderExecuted.RunWindowStart, rtPolicy.ProviderExecuted.RunWindowStart)
			} else if !reread.ExecutionPolicy.ProviderExecuted.RunWindowEnd.Equal(rtPolicy.ProviderExecuted.RunWindowEnd) {
				add("repository round-trip RunWindowEnd: got %v, want %v",
					reread.ExecutionPolicy.ProviderExecuted.RunWindowEnd, rtPolicy.ProviderExecuted.RunWindowEnd)
			}
		}
	}

	return violations
}

// repeatStr returns s repeated n times.
func repeatStr(s string, n int) string {
	result := make([]byte, n*len(s))
	for i := range result {
		result[i] = s[i%len(s)]
	}
	return string(result)
}
