package competiostest

import (
	"errors"
	"fmt"
)

// runChecks runs every check against its own fresh subject and collects what
// they report. A check that panics is itself a violation: a defective store can
// answer with a record that no fixture can be built from, and a suite may be
// given no store at all.
func runChecks[Subject any](factory func() Subject, checks ...func(Subject) []error) (violations []error) {
	for _, check := range checks {
		violations = append(violations, runCheck(factory, check)...)
	}
	return violations
}

func runCheck[Subject any](factory func() Subject, check func(Subject) []error) (violations []error) {
	defer func() {
		if fault := recover(); fault != nil {
			violations = append(violations, fmt.Errorf("conformance check stopped: %v", fault))
		}
	}()
	return check(factory())
}

// must unwraps a fixture value. The error can only come from a fixture that the
// domain refuses, or from a store that returned a record the domain refuses.
func must[Value any](value Value, err error) Value {
	if err != nil {
		panic(fmt.Errorf("fixture: %w", err))
	}
	return value
}

// refusal is one call that a correct subject answers with a particular error.
type refusal struct {
	name string
	want error
	call func() error
}

func checkRefusals(refusals []refusal) (violations []error) {
	for _, refused := range refusals {
		if err := refused.call(); !errors.Is(err, refused.want) {
			violations = append(violations, fmt.Errorf("%s = %v, want %v", refused.name, err, refused.want))
		}
	}
	return violations
}
