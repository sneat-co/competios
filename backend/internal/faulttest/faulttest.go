// Package faulttest proves that code notices the failure of every port call it
// makes. A test runs one scenario over wrapped ports; EveryCall then repeats
// the scenario once per recorded call, with only that call faulted.
package faulttest

import (
	"errors"
	"slices"
	"sync"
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, operation)
	if len(s.calls) != s.at {
		return err
	}
	if s.mode == Invert && err != nil {
		return nil
	}
	return ErrInjected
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
	clean := &Script{}
	if err := scenario(clean); err != nil {
		t.Errorf("scenario failed without a fault: %v", err)
		return nil
	}
	for index, operation := range clean.calls {
		err := scenario(&Script{mode: mode, at: index + 1})
		if err == nil && !slices.Contains(tolerated, operation) {
			t.Errorf("fault in call %d (%s) went unnoticed", index+1, operation)
		}
	}
	return clean.calls
}
