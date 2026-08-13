package competiostest

// Negative/failure-path tests for CheckExecutionPolicyIsolation.
//
// Each test passes a deliberately-broken repository factory and asserts that
// CheckExecutionPolicyIsolation detects the expected violation(s). This
// exercises the violation-recording branches inside the checker itself (the
// `add(...)` calls that are only reached when an invariant fails), which are
// otherwise dead in the all-green happy-path conformance test.

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// TestCheckExecutionPolicyIsolationAcceptsMemoryRepository verifies that the
// conformance checker reports zero violations against the correct memory
// implementation. This is the positive/happy-path gate.
func TestCheckExecutionPolicyIsolationAcceptsMemoryRepository(t *testing.T) {
	violations := CheckExecutionPolicyIsolation(func() competios.Repository {
		return memoryrepo.New()
	})
	if len(violations) != 0 {
		t.Fatalf("memory repository isolation violations = %v", violations)
	}
}

// TestCheckExecutionPolicyIsolationDetectsRoundTripGetFailure verifies that
// the checker records a violation when Get fails for the round-trip
// competition ("isolation-rt"). This exercises the Vector 7 branch:
//
//	add("re-read competition for round-trip: %v", rereadErr)
func TestCheckExecutionPolicyIsolationDetectsRoundTripGetFailure(t *testing.T) {
	factory := func() competios.Repository {
		return &targetedGetFailingRepository{
			inner:     memoryrepo.New(),
			targetIDs: map[competios.CompetitionID]bool{"isolation-rt": true},
		}
	}
	violations := CheckExecutionPolicyIsolation(factory)
	if len(violations) == 0 {
		t.Fatal("targeted-get-failing repository produced 0 violations, want at least 1")
	}
	found := false
	for _, v := range violations {
		if strings.Contains(v.Error(), "round-trip") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected a round-trip violation, got: %v", violations)
	}
}

// TestCheckExecutionPolicyIsolationDetectsRoundTripKindMismatch verifies that
// the checker records a violation when the stored competition has a different
// ExecutionPolicy.Kind from what was written. This exercises the Vector 7
// round-trip Kind mismatch branch:
//
//	add("repository round-trip Kind: got %q, want %q", ...)
func TestCheckExecutionPolicyIsolationDetectsRoundTripKindMismatch(t *testing.T) {
	factory := func() competios.Repository {
		return &kindMutatingRepository{
			inner:     memoryrepo.New(),
			targetIDs: map[competios.CompetitionID]bool{"isolation-rt": true},
		}
	}
	violations := CheckExecutionPolicyIsolation(factory)
	if len(violations) == 0 {
		t.Fatal("kind-mutating repository produced 0 violations, want at least 1")
	}
	found := false
	for _, v := range violations {
		msg := v.Error()
		if strings.Contains(msg, "round-trip") || strings.Contains(msg, "kind") || strings.Contains(msg, "Kind") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected a round-trip Kind violation, got: %v", violations)
	}
}

// TestCheckExecutionPolicyIsolationDetectsUpdateFailure verifies that the
// checker records violations when Update fails after the competition setup is
// complete. This exercises the Vector 2a first-launch failure branch:
//
//	add("provider-executed first launch: %v", firstErr)
//
// and also Vector 6 cancel failure:
//
//	add("%s: Withdraw = %v", label, cancelErr)
func TestCheckExecutionPolicyIsolationDetectsUpdateFailure(t *testing.T) {
	factory := func() competios.Repository {
		// The factory is called once per vector by CheckExecutionPolicyIsolation.
		// Each fresh repo handles exactly one vector's lifetime.
		// buildIsolationLockedCompetition calls Update ~3 times (2 enrolls + 1 lock).
		// LaunchProviderExecutedContest then calls Update once more.
		// By allowing 3 updates we let setup succeed and block the launch.
		return newCountingUpdateFailRepository(memoryrepo.New(), 3)
	}
	violations := CheckExecutionPolicyIsolation(factory)
	if len(violations) == 0 {
		t.Fatal("update-failing repository produced 0 violations, want at least 1")
	}
}

// TestCheckExecutionPolicyIsolationDetectsGetFailureAfterLaunch verifies that
// the checker records a violation when Get fails after the provider-executed
// launch. This exercises Vector 2c:
//
//	add("get provider-executed competition after launch: %v", afterLaunchErr)
func TestCheckExecutionPolicyIsolationDetectsGetFailureAfterLaunch(t *testing.T) {
	factory := func() competios.Repository {
		return &getFailingAfterNRepository{
			inner:     memoryrepo.New(),
			allowGets: 3, // allow gets during setup but fail get after launch
		}
	}
	violations := CheckExecutionPolicyIsolation(factory)
	if len(violations) == 0 {
		t.Fatal("get-failing-after-launch repository produced 0 violations, want at least 1")
	}
}

// --- broken repository implementations ---

// targetedGetFailingRepository wraps a real repository but returns an error
// from Get when the requested competition ID is in the target set. All other
// operations delegate to the inner repository unchanged. This allows the
// competition setup to succeed while causing specific Get calls to fail.
type targetedGetFailingRepository struct {
	inner     competios.Repository
	targetIDs map[competios.CompetitionID]bool
}

var errTargetedGetFailure = errors.New("simulated targeted Get failure")

func (r *targetedGetFailingRepository) Create(ctx context.Context, c *competios.Competition) error {
	return r.inner.Create(ctx, c)
}

func (r *targetedGetFailingRepository) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	if r.targetIDs[id] {
		return nil, errTargetedGetFailure
	}
	return r.inner.Get(ctx, id)
}

func (r *targetedGetFailingRepository) Update(ctx context.Context, id competios.CompetitionID, fn func(*competios.Competition) error) (*competios.Competition, error) {
	return r.inner.Update(ctx, id, fn)
}

// kindMutatingRepository wraps a real repository but changes the ExecutionPolicy.Kind
// of targeted competitions to "participant-scheduled" on Get, while keeping
// the ProviderExecuted payload populated. The Kind mismatch (with
// ParticipantScheduled == nil) is what the round-trip check detects.
type kindMutatingRepository struct {
	inner     competios.Repository
	targetIDs map[competios.CompetitionID]bool
	// skipFirst allows the first Get (during buildIsolationLockedCompetition)
	// to succeed and only mutate on the re-read.
	getCounts map[competios.CompetitionID]int
}

func (r *kindMutatingRepository) Create(ctx context.Context, c *competios.Competition) error {
	return r.inner.Create(ctx, c)
}

func (r *kindMutatingRepository) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	c, err := r.inner.Get(ctx, id)
	if err != nil || c == nil {
		return c, err
	}
	if !r.targetIDs[id] {
		return c, nil
	}
	if r.getCounts == nil {
		r.getCounts = make(map[competios.CompetitionID]int)
	}
	r.getCounts[id]++
	// Only mutate on the second and later Gets (re-read after setup).
	if r.getCounts[id] <= 1 {
		return c, nil
	}
	clone := *c
	// Swap Kind to participant-scheduled while leaving ProviderExecuted
	// non-nil; this creates a Kind mismatch the checker should detect.
	clone.ExecutionPolicy.Kind = competios.ExecutionPolicyKindParticipantScheduled
	return &clone, nil
}

func (r *kindMutatingRepository) Update(ctx context.Context, id competios.CompetitionID, fn func(*competios.Competition) error) (*competios.Competition, error) {
	return r.inner.Update(ctx, id, fn)
}

// countingUpdateFailRepository wraps a real repository but returns an error
// from Update after allowedUpdates successful calls. This simulates a storage
// failure that occurs after the competition setup is complete.
type countingUpdateFailRepository struct {
	inner          competios.Repository
	allowedUpdates int64
	updateCount    atomic.Int64
}

func newCountingUpdateFailRepository(inner competios.Repository, allowedUpdates int64) *countingUpdateFailRepository {
	return &countingUpdateFailRepository{inner: inner, allowedUpdates: allowedUpdates}
}

var errCountingUpdateFailure = errors.New("simulated Update failure after limit")

func (r *countingUpdateFailRepository) Create(ctx context.Context, c *competios.Competition) error {
	return r.inner.Create(ctx, c)
}

func (r *countingUpdateFailRepository) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	return r.inner.Get(ctx, id)
}

func (r *countingUpdateFailRepository) Update(ctx context.Context, id competios.CompetitionID, fn func(*competios.Competition) error) (*competios.Competition, error) {
	n := r.updateCount.Add(1)
	if n > r.allowedUpdates {
		return nil, errCountingUpdateFailure
	}
	return r.inner.Update(ctx, id, fn)
}

// getFailingAfterNRepository wraps a real repository but returns an error from
// Get after allowGets successful Get calls. This simulates a storage error
// that kicks in after the competition setup reads have completed.
type getFailingAfterNRepository struct {
	inner     competios.Repository
	allowGets int
	getCount  atomic.Int64
}

var errGetFailureAfterN = errors.New("simulated Get failure after N calls")

func (r *getFailingAfterNRepository) Create(ctx context.Context, c *competios.Competition) error {
	return r.inner.Create(ctx, c)
}

func (r *getFailingAfterNRepository) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	n := r.getCount.Add(1)
	if int(n) > r.allowGets {
		return nil, errGetFailureAfterN
	}
	return r.inner.Get(ctx, id)
}

func (r *getFailingAfterNRepository) Update(ctx context.Context, id competios.CompetitionID, fn func(*competios.Competition) error) (*competios.Competition, error) {
	return r.inner.Update(ctx, id, fn)
}
