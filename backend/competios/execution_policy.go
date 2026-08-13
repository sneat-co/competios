package competios

import (
	"time"
)

// ExecutionPolicyKind is the closed discriminator for the two mutually-exclusive
// execution modes. The value is frozen when terms freeze (enrolment lock) and
// can never change afterwards.
type ExecutionPolicyKind string

const (
	// ExecutionPolicyKindParticipantScheduled selects the human-negotiated
	// scheduling path. Contests receive a scheduling window, a ToGethered
	// request, a confirmed start time, and an immutable lineup snapshot.
	ExecutionPolicyKindParticipantScheduled ExecutionPolicyKind = "participant-scheduled"

	// ExecutionPolicyKindProviderExecuted selects the unattended provider
	// lifecycle. Contests receive a frozen run window and provider
	// configuration; a ToGethered record is never created and no confirmed
	// human time is stored.
	ExecutionPolicyKindProviderExecuted ExecutionPolicyKind = "provider-executed"
)

// ParticipantScheduledPolicy carries the scheduling evidence required for the
// human-negotiated execution path. It retains confirmed-time and readiness
// gates; a contest may not be launched until participants have agreed on a time
// through the ToGethered scheduling port.
//
// No run-window fields are present: human scheduling is governed by
// per-contest SchedulingDetails, not a competition-wide window.
type ParticipantScheduledPolicy struct{}

// ProviderExecutedPolicy carries the frozen run-window and provider
// configuration evidence for the unattended automation path. Both RunWindowStart
// and RunWindowEnd must be set and form a valid forward-ordered interval.
//
// The policy is source of truth for outbox eligibility: a contest may enter
// the provider outbox any time its run window is open. It never carries a
// ToGethered request identifier, a human confirmed-start, or lineup facts;
// those fields would be contradictory with unattended execution.
type ProviderExecutedPolicy struct {
	// RunWindowStart is the earliest instant a contest may be dispatched to
	// the provider outbox. Must be strictly before RunWindowEnd.
	RunWindowStart time.Time `json:"runWindowStart"`
	// RunWindowEnd is the deadline after which no new provider execution may
	// be started. Must be strictly after RunWindowStart.
	RunWindowEnd time.Time `json:"runWindowEnd"`
}

// ValidateRunWindow returns ErrInvalidExecutionPolicy when the run window
// fields are absent or incorrectly ordered.
func (p ProviderExecutedPolicy) ValidateRunWindow() error {
	if p.RunWindowStart.IsZero() || p.RunWindowEnd.IsZero() || !p.RunWindowEnd.After(p.RunWindowStart) {
		return ErrInvalidExecutionPolicy
	}
	return nil
}

// IsEligibleForOutbox reports whether the competition's run window is open at
// the given instant. It returns false for a zero or invalid run window.
func (p ProviderExecutedPolicy) IsEligibleForOutbox(now time.Time) bool {
	if p.RunWindowStart.IsZero() || p.RunWindowEnd.IsZero() {
		return false
	}
	return !now.Before(p.RunWindowStart) && now.Before(p.RunWindowEnd)
}

// ExecutionPolicy is the closed discriminated union that every competition
// must select before its terms freeze. Exactly one of ParticipantScheduled
// or ProviderExecuted is non-nil, matching Kind.
//
// Invariants (enforced by ValidateExecutionPolicy):
//   - Kind must be one of the two recognised values.
//   - Exactly the matching payload pointer is non-nil.
//   - ProviderExecuted.RunWindowStart < RunWindowEnd.
//
// Post-freeze immutability is enforced by Competition.Validate: the stored
// Kind and payload must equal the value recorded at lock time. No in-aggregate
// mutation may change them after the competition reaches CompetitionStatusLocked.
type ExecutionPolicy struct {
	Kind                 ExecutionPolicyKind         `json:"kind"`
	ParticipantScheduled *ParticipantScheduledPolicy `json:"participantScheduled,omitempty"`
	ProviderExecuted     *ProviderExecutedPolicy     `json:"providerExecuted,omitempty"`
}

// requireParticipantScheduled returns ErrExecutionPolicyMismatch when the
// frozen policy is not participant-scheduled. Lifecycle operations that belong
// exclusively to the human-negotiated path (scheduling, lineup lock, etc.) call
// this at the top of the service method so cross-profile state is impossible
// to produce rather than merely rejected during aggregate validation.
func requireParticipantScheduled(policy ExecutionPolicy) error {
	if policy.Kind != ExecutionPolicyKindParticipantScheduled {
		return ErrExecutionPolicyMismatch
	}
	return nil
}

// requireProviderExecuted returns ErrExecutionPolicyMismatch when the frozen
// policy is not provider-executed. The unattended launch path calls this so a
// participant-scheduled competition can never reach provider-executed launch
// logic and vice versa.
func requireProviderExecuted(policy ExecutionPolicy) error {
	if policy.Kind != ExecutionPolicyKindProviderExecuted {
		return ErrExecutionPolicyMismatch
	}
	return nil
}

// ValidateExecutionPolicy returns ErrInvalidExecutionPolicy when the policy
// is malformed. Callers use this before accepting an ExecutionPolicy at
// creation time and before freeze.
func ValidateExecutionPolicy(p ExecutionPolicy) error {
	switch p.Kind {
	case ExecutionPolicyKindParticipantScheduled:
		if p.ParticipantScheduled == nil || p.ProviderExecuted != nil {
			return ErrInvalidExecutionPolicy
		}
		return nil
	case ExecutionPolicyKindProviderExecuted:
		if p.ProviderExecuted == nil || p.ParticipantScheduled != nil {
			return ErrInvalidExecutionPolicy
		}
		return p.ProviderExecuted.ValidateRunWindow()
	default:
		return ErrInvalidExecutionPolicy
	}
}
