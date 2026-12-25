package faulttest

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

type recorder struct{ reports []string }

func (*recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.reports = append(r.reports, fmt.Sprintf(format, args...))
}

var errRefused = errors.New("refused")

func TestEveryCallReportsExactlyTheUnnoticedFaults(t *testing.T) {
	t.Parallel()
	careless := func(script *Script) error {
		_ = script.Result("ignored", nil)
		if err := script.Result("checked", nil); err != nil {
			return err
		}
		if err := script.Result("refused", errRefused); err == nil {
			return errors.New("accepted what must be refused")
		}
		return nil
	}
	for _, test := range []struct {
		name      string
		mode      Mode
		tolerated []string
		want      []string
	}{
		{"fail", Fail, nil, []string{"fault in call 1 (ignored) went unnoticed", "fault in call 3 (refused) went unnoticed"}},
		{"invert", Invert, nil, []string{"fault in call 1 (ignored) went unnoticed"}},
		{"tolerated", Invert, []string{"ignored"}, nil},
	} {
		reporter := &recorder{}
		calls := EveryCall(reporter, test.mode, careless, test.tolerated...)
		if !slices.Equal(reporter.reports, test.want) || !slices.Equal(calls, []string{"ignored", "checked", "refused"}) {
			t.Errorf("%s: reports=%q calls=%q", test.name, reporter.reports, calls)
		}
	}
}

func TestEveryCallRequiresAWorkingScenario(t *testing.T) {
	t.Parallel()
	reporter := &recorder{}
	calls := EveryCall(reporter, Fail, func(script *Script) error { return script.Result("broken", errRefused) })
	if calls != nil || !slices.Equal(reporter.reports, []string{"scenario failed without a fault: refused"}) {
		t.Fatalf("reports=%q calls=%q", reporter.reports, calls)
	}
}

func TestFaultReplacesTheResultWithTheInjectedError(t *testing.T) {
	t.Parallel()
	script := &Script{at: 2}
	if err := script.Result("first", errRefused); !errors.Is(err, errRefused) {
		t.Fatalf("unfaulted call err=%v", err)
	}
	if err := script.Result("second", errRefused); !errors.Is(err, ErrInjected) {
		t.Fatalf("faulted call err=%v", err)
	}
}
