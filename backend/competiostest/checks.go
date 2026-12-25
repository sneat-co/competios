package competiostest

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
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
		switch fault := recover().(type) {
		case nil:
		case error:
			violations = append(violations, fmt.Errorf("conformance check stopped: %w", fault))
		default:
			violations = append(violations, fmt.Errorf("conformance check stopped: %v", fault))
		}
	}()
	return check(factory())
}

// named is a check that stops at its first violation.
func named[Subject any](name string, check func(Subject) error) func(Subject) []error {
	return func(subject Subject) []error {
		if err := check(subject); err != nil {
			return []error{fmt.Errorf("%s: %w", name, err)}
		}
		return nil
	}
}

// must unwraps a fixture value. The error can only come from a fixture that the
// domain refuses, or from a store that returned a record the domain refuses.
// It names the line that asked, because runChecks reports only the error.
func must[Value any](value Value, err error) Value {
	if err != nil {
		_, file, line, _ := runtime.Caller(1)
		panic(fmt.Errorf("fixture at %s:%d: %w", filepath.Base(file), line, err))
	}
	return value
}

// race runs every contender at once and returns what each reported. A contender
// that panics reports that: see runChecks.
func race(contenders int, run func(contender int) error) []error {
	errs := make([]error, contenders)
	var wait sync.WaitGroup
	for contender := range contenders {
		wait.Go(func() {
			defer func() {
				if fault := recover(); fault != nil {
					errs[contender] = fmt.Errorf("contender stopped: %v", fault)
				}
			}()
			errs[contender] = run(contender)
		})
	}
	wait.Wait()
	return errs
}

// checkRace requires that exactly winners contenders succeed and that the
// others are refused with want.
func checkRace(name string, winners int, want error, errs []error) (violations []error) {
	won := 0
	for contender, err := range errs {
		if err == nil {
			won++
		} else if !errors.Is(err, want) {
			violations = append(violations, fmt.Errorf("%s contender %d: %w", name, contender, err))
		}
	}
	if won != winners {
		violations = append(violations, fmt.Errorf("%s: %d of %d contenders succeeded, want %d", name, won, len(errs), winners))
	}
	return violations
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
