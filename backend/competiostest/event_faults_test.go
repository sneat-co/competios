package competiostest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// Every check of the event suites must notice a store in which any single call
// fails, accepts what it must refuse, answers with nothing, or confuses a
// replay with a first commit.
func TestEventConformanceNoticesEveryStoreDefect(t *testing.T) {
	t.Parallel()
	sweepChecks(t, eventRepositoryChecks, func(script *faulttest.Script) EventRepositoryHarness {
		return faultyEvents{memoryrepo.New(), script}
	})
	sweepChecks(t, eventRegistrationRepositoryChecks, func(script *faulttest.Script) competios.EventRegistrationRepository {
		return faultyRegistrations{memoryrepo.New(), script}
	})
	sweepChecks(t, eventSeriesRepositoryChecks, func(script *faulttest.Script) EventSeriesRepositoryHarness {
		store := memoryrepo.New()
		return faultyEventSeries{faultyEvents{store, script}, store, script}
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

type faultyEvents struct {
	EventRepositoryHarness
	script *faulttest.Script
}

func (f faultyEvents) CreateEvent(a0 context.Context, a1 competios.EventCreation, a2 *competios.Competition, a3 competios.CompetitionCreationReceipt) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventRepositoryHarness.CreateEvent(a0, a1, a2, a3)
	f.script.Results("CreateEvent", &err, &r0, &r1, &r2, &r3)
	return
}

func (f faultyEvents) AddTournament(a0 context.Context, a1 competios.TournamentAddition, a2 *competios.Competition, a3 competios.CompetitionCreationReceipt) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventRepositoryHarness.AddTournament(a0, a1, a2, a3)
	f.script.Results("AddTournament", &err, &r0, &r1, &r2, &r3)
	return
}

func (f faultyEvents) PublishEvent(a0 context.Context, a1 competios.EventPublication) (r0 competios.EventRecord, r1 []competios.TournamentRecord, r2 bool, err error) {
	r0, r1, r2, err = f.EventRepositoryHarness.PublishEvent(a0, a1)
	f.script.Results("PublishEvent", &err, &r0, &r1, &r2)
	return
}

func (f faultyEvents) EnsureLegacyCompetitionWrapper(a0 context.Context, a1 competios.LegacyCompetitionWrapper) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 competios.LegacyCompetitionWrapperReceipt, r4 bool, err error) {
	r0, r1, r2, r3, r4, err = f.EventRepositoryHarness.EnsureLegacyCompetitionWrapper(a0, a1)
	f.script.Results("EnsureLegacyCompetitionWrapper", &err, &r0, &r1, &r2, &r3, &r4)
	return
}

func (f faultyEvents) GetLegacyCompetitionWrapper(a0 context.Context, a1 competios.CompetitionID) (r0 competios.LegacyCompetitionWrapperReceipt, err error) {
	r0, err = f.EventRepositoryHarness.GetLegacyCompetitionWrapper(a0, a1)
	f.script.Results("GetLegacyCompetitionWrapper", &err, &r0)
	return
}

func (f faultyEvents) GetEvent(a0 context.Context, a1 competios.EventID) (r0 competios.EventRecord, err error) {
	r0, err = f.EventRepositoryHarness.GetEvent(a0, a1)
	f.script.Results("GetEvent", &err, &r0)
	return
}

func (f faultyEvents) GetEventBySlug(a0 context.Context, a1 string) (r0 competios.EventRecord, err error) {
	r0, err = f.EventRepositoryHarness.GetEventBySlug(a0, a1)
	f.script.Results("GetEventBySlug", &err, &r0)
	return
}

func (f faultyEvents) GetTournament(a0 context.Context, a1 competios.TournamentID) (r0 competios.TournamentRecord, err error) {
	r0, err = f.EventRepositoryHarness.GetTournament(a0, a1)
	f.script.Results("GetTournament", &err, &r0)
	return
}

func (f faultyEvents) GetTournamentByCompetition(a0 context.Context, a1 competios.CompetitionID) (r0 competios.TournamentRecord, err error) {
	r0, err = f.EventRepositoryHarness.GetTournamentByCompetition(a0, a1)
	f.script.Results("GetTournamentByCompetition", &err, &r0)
	return
}

func (f faultyEvents) ListEventTournaments(a0 context.Context, a1 competios.EventID) (r0 []competios.TournamentRecord, err error) {
	r0, err = f.EventRepositoryHarness.ListEventTournaments(a0, a1)
	f.script.Results("ListEventTournaments", &err, &r0)
	return
}

func (f faultyEvents) ListEventsByOwner(a0 context.Context, a1 competios.SpaceID) (r0 []competios.EventRecord, err error) {
	r0, err = f.EventRepositoryHarness.ListEventsByOwner(a0, a1)
	f.script.Results("ListEventsByOwner", &err, &r0)
	return
}

func (f faultyEvents) ListPublishedEvents(a0 context.Context) (r0 []competios.EventRecord, err error) {
	r0, err = f.EventRepositoryHarness.ListPublishedEvents(a0)
	f.script.Results("ListPublishedEvents", &err, &r0)
	return
}

func (f faultyEvents) EnsureCompetitionCreation(a0 context.Context, a1 *competios.Competition, a2 competios.CompetitionCreationReceipt) (r0 *competios.Competition, r1 bool, err error) {
	r0, r1, err = f.EventRepositoryHarness.EnsureCompetitionCreation(a0, a1, a2)
	f.script.Results("EnsureCompetitionCreation", &err, &r0, &r1)
	return
}

type faultyRegistrations struct {
	competios.EventRegistrationRepository
	script *faulttest.Script
}

func (f faultyRegistrations) EnsureEventRegistrationReceipt(a0 context.Context, a1 competios.EventRegistrationReceipt) (r0 competios.EventRegistrationReceipt, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.EnsureEventRegistrationReceipt(a0, a1)
	f.script.Results("EnsureEventRegistrationReceipt", &err, &r0, &r1)
	return
}

func (f faultyRegistrations) GetEventRegistrationReceipt(a0 context.Context, a1 string) (r0 competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.GetEventRegistrationReceipt(a0, a1)
	f.script.Results("GetEventRegistrationReceipt", &err, &r0)
	return
}

func (f faultyRegistrations) ListEventRegistrationReceipts(a0 context.Context, a1 competios.EventID, a2 competios.AccountID) (r0 []competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.ListEventRegistrationReceipts(a0, a1, a2)
	f.script.Results("ListEventRegistrationReceipts", &err, &r0)
	return
}

func (f faultyRegistrations) RecordRegistrationChildOutcome(a0 context.Context, a1 string, a2 competios.TournamentID, a3 competios.RegistrationChildOutcome) (r0 competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.RecordRegistrationChildOutcome(a0, a1, a2, a3)
	f.script.Results("RecordRegistrationChildOutcome", &err, &r0)
	return
}

func (f faultyRegistrations) PutPaidParticipationAttempt(a0 context.Context, a1 competios.PaidParticipationAttempt) (r0 competios.PaidParticipationAttempt, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.PutPaidParticipationAttempt(a0, a1)
	f.script.Results("PutPaidParticipationAttempt", &err, &r0, &r1)
	return
}

func (f faultyRegistrations) GetPaidParticipationAttempt(a0 context.Context, a1 competios.ParticipationPaymentAttemptID) (r0 competios.PaidParticipationAttempt, err error) {
	r0, err = f.EventRegistrationRepository.GetPaidParticipationAttempt(a0, a1)
	f.script.Results("GetPaidParticipationAttempt", &err, &r0)
	return
}

func (f faultyRegistrations) GetPaidParticipationAttemptByBooking(a0 context.Context, a1 competios.BookingReference) (r0 competios.PaidParticipationAttempt, err error) {
	r0, err = f.EventRegistrationRepository.GetPaidParticipationAttemptByBooking(a0, a1)
	f.script.Results("GetPaidParticipationAttemptByBooking", &err, &r0)
	return
}

func (f faultyRegistrations) EnqueueAttendanceProjection(a0 context.Context, a1 competios.AttendanceProjectionRecord) (r0 competios.AttendanceProjectionRecord, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.EnqueueAttendanceProjection(a0, a1)
	f.script.Results("EnqueueAttendanceProjection", &err, &r0, &r1)
	return
}

func (f faultyRegistrations) ListPendingAttendanceProjections(a0 context.Context, a1 int) (r0 []competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.ListPendingAttendanceProjections(a0, a1)
	f.script.Results("ListPendingAttendanceProjections", &err, &r0)
	return
}

func (f faultyRegistrations) SettleAttendanceProjection(a0 context.Context, a1 competios.EntryID, a2 competios.AttendanceProjectionState, a3 competios.AttendanceProjection, a4 time.Time) (r0 competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.SettleAttendanceProjection(a0, a1, a2, a3, a4)
	f.script.Results("SettleAttendanceProjection", &err, &r0)
	return
}

func (f faultyRegistrations) GetAttendanceProjection(a0 context.Context, a1 competios.EntryID) (r0 competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.GetAttendanceProjection(a0, a1)
	f.script.Results("GetAttendanceProjection", &err, &r0)
	return
}

func (f faultyRegistrations) ListEventAttendanceProjections(a0 context.Context, a1 competios.EventID) (r0 []competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.ListEventAttendanceProjections(a0, a1)
	f.script.Results("ListEventAttendanceProjections", &err, &r0)
	return
}

type faultyEventSeries struct {
	faultyEvents
	competios.EventSeriesRepository
	script *faulttest.Script
}

func (f faultyEventSeries) CreateSeriesFromEvent(a0 context.Context, a1 competios.SeriesCreationFromEvent) (r0 competios.EventSeriesRecord, r1 competios.EventRecord, r2 competios.SeriesEditionAttachment, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventSeriesRepository.CreateSeriesFromEvent(a0, a1)
	f.script.Results("CreateSeriesFromEvent", &err, &r0, &r1, &r2, &r3)
	return
}

func (f faultyEventSeries) AttachEventToSeries(a0 context.Context, a1 competios.SeriesEditionAddition) (r0 competios.EventSeriesRecord, r1 competios.EventRecord, r2 competios.SeriesEditionAttachment, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventSeriesRepository.AttachEventToSeries(a0, a1)
	f.script.Results("AttachEventToSeries", &err, &r0, &r1, &r2, &r3)
	return
}

func (f faultyEventSeries) GetEventSeries(a0 context.Context, a1 competios.SeriesSpaceID) (r0 competios.EventSeriesRecord, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeries(a0, a1)
	f.script.Results("GetEventSeries", &err, &r0)
	return
}

func (f faultyEventSeries) GetEventSeriesBySlug(a0 context.Context, a1 string) (r0 competios.EventSeriesRecord, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesBySlug(a0, a1)
	f.script.Results("GetEventSeriesBySlug", &err, &r0)
	return
}

func (f faultyEventSeries) GetEventSeriesAttachment(a0 context.Context, a1 competios.EventID) (r0 competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesAttachment(a0, a1)
	f.script.Results("GetEventSeriesAttachment", &err, &r0)
	return
}

func (f faultyEventSeries) GetEventSeriesEditionByPath(a0 context.Context, a1 string) (r0 competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesEditionByPath(a0, a1)
	f.script.Results("GetEventSeriesEditionByPath", &err, &r0)
	return
}

func (f faultyEventSeries) ListEventSeriesEditions(a0 context.Context, a1 competios.SeriesSpaceID) (r0 []competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.ListEventSeriesEditions(a0, a1)
	f.script.Results("ListEventSeriesEditions", &err, &r0)
	return
}
