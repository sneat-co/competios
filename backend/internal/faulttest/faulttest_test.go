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

func TestEveryCallFaultsTheValuesOfACall(t *testing.T) {
	t.Parallel()
	ensure := func(script *Script) (name string, created bool, err error) {
		name, created = "event", true
		script.Results("ensure", &err, &name, &created)
		return
	}
	get := func(script *Script) (name string, err error) {
		name = "event"
		script.Results("get", &err, &name)
		return
	}
	checksName := func(script *Script) error {
		name, _, err := ensure(script)
		if got, getErr := get(script); err == nil && getErr == nil && name+got != "eventevent" {
			err = fmt.Errorf("names %q and %q", name, got)
		} else if getErr != nil {
			err = getErr
		}
		return err
	}
	for _, test := range []struct {
		name  string
		mode  Mode
		calls []string
		want  []string
	}{
		{"fail", Fail, []string{"ensure", "get"}, nil},
		{"empty", Empty, []string{"ensure", "get"}, nil},
		{"flip only calls with a flag", Flip, []string{"ensure"}, []string{"fault in call 1 (ensure) went unnoticed"}},
	} {
		reporter := &recorder{}
		calls := EveryCall(reporter, test.mode, checksName)
		if !slices.Equal(reporter.reports, test.want) || !slices.Equal(calls, test.calls) {
			t.Errorf("%s: reports=%q calls=%q", test.name, reporter.reports, calls)
		}
	}
	if reporter := (&recorder{}); len(EveryCall(reporter, Flip, func(script *Script) error {
		if _, created, _ := ensure(script); !created {
			return errors.New("replayed")
		}
		return nil
	})) != 1 || len(reporter.reports) != 0 {
		t.Errorf("a noticed flip was reported: %q", reporter.reports)
	}
}

func TestEveryOperationNeedsOneNoticedCallEach(t *testing.T) {
	t.Parallel()
	scenario := func(script *Script) error {
		_ = script.Result("seed", nil)
		_ = script.Result("read", nil)
		_ = script.Result("log", nil)
		return script.Result("read", nil)
	}
	reporter := &recorder{}
	EveryOperation(reporter, Fail, []func(*Script) error{scenario}, "log")
	if want := []string{"no fault of seed was noticed"}; !slices.Equal(reporter.reports, want) {
		t.Errorf("reports=%q, want %q", reporter.reports, want)
	}
}
