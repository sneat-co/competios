package competiostest

import (
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// Every check of the event suites must notice a store in which any single call
// fails, accepts what it must refuse, answers with nothing, or confuses a
// replay with a first commit.
func TestEventConformanceNoticesEveryStoreDefect(t *testing.T) {
	t.Parallel()
	sweepChecks(t, eventRepositoryChecks, func(script *faulttest.Script) EventRepositoryHarness {
		return faultports.Events{EventStore: memoryrepo.New(), Script: script}
	})
	sweepChecks(t, eventRegistrationRepositoryChecks, func(script *faulttest.Script) competios.EventRegistrationRepository {
		return faultports.Registrations{EventRegistrationRepository: memoryrepo.New(), Script: script}
	})
	sweepChecks(t, eventSeriesRepositoryChecks, func(script *faulttest.Script) EventSeriesRepositoryHarness {
		store := memoryrepo.New()
		return faultports.EventSeries{Events: faultports.Events{EventStore: store, Script: script}, EventSeriesRepository: store, Script: script}
	}, "CreateEvent", "AddTournament") // their results are the event suite's concern
}

// sweepChecks proves that every check notices the failure and the undue
// acceptance of every call it makes, and that some check notices the loss of
// the values and the flags of each operation that does more than seed data.
func sweepChecks[Subject any](t *testing.T, checks []func(Subject) []error, subject func(*faulttest.Script) Subject, seeding ...string) {
	t.Helper()
	sweepLenientChecks(t, checks, subject, seeding...)
	for _, check := range checks {
		faulttest.EveryCall(t, faulttest.Fail, sweepOf(check, subject))
	}
}

// sweepLenientChecks is sweepChecks for a port that may refuse with any error.
func sweepLenientChecks[Subject any](t *testing.T, checks []func(Subject) []error, subject func(*faulttest.Script) Subject, seeding ...string) {
	t.Helper()
	for _, mode := range []faulttest.Mode{faulttest.Empty, faulttest.Flip} {
		sweeps := make([]func(*faulttest.Script) error, 0, len(checks))
		for _, check := range checks {
			sweeps = append(sweeps, sweepOf(check, subject))
		}
		faulttest.EveryOperation(t, mode, sweeps, seeding...)
	}
	for _, check := range checks {
		faulttest.EveryCall(t, faulttest.Invert, sweepOf(check, subject))
	}
}

func sweepOf[Subject any](check func(Subject) []error, subject func(*faulttest.Script) Subject) func(*faulttest.Script) error {
	return func(script *faulttest.Script) error {
		return errors.Join(runCheck(func() Subject { return subject(script) }, check)...)
	}
}
