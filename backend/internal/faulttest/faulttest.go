// Package faulttest proves that code notices the failure of every port call it
// makes. A test runs one scenario over wrapped ports; EveryCall then repeats
// the scenario once per recorded call, with only that call faulted. The
// repetitions run concurrently, so a scenario must build its own state.
package faulttest

import (
	"errors"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// ErrInjected is the failure returned in place of a faulted call's result.
var ErrInjected = errors.New("injected port fault")

// Mode selects what happens to a faulted call.
type Mode int

const (
	// Fail makes the call report ErrInjected after it has taken effect, as a
	// lost response does.
	Fail Mode = iota
	// Invert also makes a call that should have been refused report success. It
	// checks that a conformance suite has a reason for each call it makes.
	Invert
	// Empty makes the call report success with zero values. It keeps the flags
	// of the result, which Flip covers.
	Empty
	// Flip negates the flags of the call's result, such as created or replayed.
	// Refused calls and calls without a flag are not faulted.
	Flip
)

// Script records the port calls of one scenario run and faults at most one.
type Script struct {
	mode  Mode
	at    int
	mu    sync.Mutex
	calls []string
}

// Result must be called by a wrapped port with the outcome of each call; the
// wrapper returns the error Result returns.
func (s *Script) Result(operation string, err error) error {
	err, _ = s.record(operation, err)
	return err
}

// record notes the call and reports whether it is the one to fault.
func (s *Script) record(operation string, err error) (error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, operation)
	if len(s.calls) != s.at {
		return err, false
	}
	if s.mode == Empty || s.mode == Invert && err != nil {
		return nil, true
	}
	return ErrInjected, true
}

// Results is Result for calls that also return values. It changes the named
// results of the wrapper in place.
func (s *Script) Results(operation string, err *error, values ...any) {
	if s.mode == Flip {
		values = slices.DeleteFunc(values, func(value any) bool { _, flag := value.(*bool); return !flag })
		if len(values) == 0 || *err != nil {
			return
		}
	}
	faultedErr, faulted := s.record(operation, *err)
	if s.mode != Flip {
		*err = faultedErr
	}
	if !faulted {
		return
	}
	for _, value := range values {
		if flag, isFlag := value.(*bool); !isFlag && s.mode == Empty {
			reflect.ValueOf(value).Elem().SetZero()
		} else if isFlag && s.mode == Flip {
			*flag = !*flag
		}
	}
}

// Reporter is the part of testing.TB that EveryCall needs.
type Reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// EveryCall runs scenario without a fault, which must succeed, and then once
// for each port call it made, which must fail unless the faulted operation is
// listed as tolerated. It returns the operations of the unfaulted run.
func EveryCall(t Reporter, mode Mode, scenario func(*Script) error, tolerated ...string) []string {
	t.Helper()
	calls, unnoticed := sweep(t, mode, scenario)
	for _, index := range unnoticed {
		if !slices.Contains(tolerated, calls[index]) {
			t.Errorf("fault in call %d (%s) went unnoticed", index+1, calls[index])
		}
	}
	return calls
}

// EveryOperation is EveryCall for scenarios that may ignore the result of some
// calls: at least one call of each operation must be noticed when it is faulted.
func EveryOperation(t Reporter, mode Mode, scenarios []func(*Script) error, tolerated ...string) {
	t.Helper()
	noticed := make(map[string]bool)
	for _, scenario := range scenarios {
		calls, unnoticed := sweep(t, mode, scenario)
		for index, operation := range calls {
			noticed[operation] = noticed[operation] || !slices.Contains(unnoticed, index)
		}
	}
	for _, operation := range slices.Sorted(maps.Keys(noticed)) {
		if !noticed[operation] && !slices.Contains(tolerated, operation) {
			t.Errorf("no fault of %s was noticed", operation)
		}
	}
}

// sweep returns the calls of the unfaulted run and the indexes of those whose
// fault did not fail the scenario.
func sweep(t Reporter, mode Mode, scenario func(*Script) error) (calls []string, unnoticed []int) {
	t.Helper()
	clean := &Script{mode: mode}
	if err := scenario(clean); err != nil {
		t.Errorf("scenario failed without a fault: %v", err)
		return nil, nil
	}
	noticed := make([]bool, len(clean.calls))
	var workers sync.WaitGroup
	next := atomic.Int64{}
	for range runtime.GOMAXPROCS(0) {
		workers.Go(func() {
			for index := next.Add(1) - 1; index < int64(len(noticed)); index = next.Add(1) - 1 {
				noticed[index] = scenario(&Script{mode: mode, at: int(index) + 1}) != nil
			}
		})
	}
	workers.Wait()
	for index := range noticed {
		if !noticed[index] {
			unnoticed = append(unnoticed, index)
		}
	}
	return clean.calls, unnoticed
}
