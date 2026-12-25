package competiostest_test

import (
	"context"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// aliasingRegistrations reads back the very receipt it handed to its caller.
type aliasingRegistrations struct {
	competios.EventRegistrationRepository
	handed map[string]competios.EventRegistrationReceipt
}

func (r aliasingRegistrations) EnsureEventRegistrationReceipt(ctx context.Context, receipt competios.EventRegistrationReceipt) (competios.EventRegistrationReceipt, bool, error) {
	stored, created, err := r.EventRegistrationRepository.EnsureEventRegistrationReceipt(ctx, receipt)
	r.handed[receipt.CommandID] = stored
	return stored, created, err
}

func (r aliasingRegistrations) GetEventRegistrationReceipt(ctx context.Context, id string) (competios.EventRegistrationReceipt, error) {
	if handed, exists := r.handed[id]; exists {
		return handed, nil
	}
	return r.EventRegistrationRepository.GetEventRegistrationReceipt(ctx, id)
}

func TestEventSuitesReportEveryDefectiveStore(t *testing.T) {
	t.Parallel()
	type violationsOf = func() []error
	events := func(defect competiostest.EventRepositoryDefect) violationsOf {
		return func() []error {
			return competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
				return competiostest.WithEventRepositoryDefect(memoryrepo.New(), defect)
			})
		}
	}
	registrations := func(defect competiostest.RegistrationRepositoryDefect) violationsOf {
		return func() []error {
			return competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
				return competiostest.WithRegistrationRepositoryDefect(memoryrepo.New(), defect)
			})
		}
	}
	series := func(defect competiostest.EventSeriesRepositoryDefect) violationsOf {
		return func() []error {
			return competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
				return competiostest.WithEventSeriesRepositoryDefect(memoryrepo.New(), defect)
			})
		}
	}
	for name, check := range map[string]violationsOf{
		"no event store":                           func() []error { return competiostest.CheckEventRepository(nil) },
		"no registration store":                    func() []error { return competiostest.CheckEventRegistrationRepository(nil) },
		"no series store":                          func() []error { return competiostest.CheckEventSeriesRepository(nil) },
		"events replay as created":                 events(competiostest.EventDefectReplaysAsCreated),
		"events leak drafts":                       events(competiostest.EventDefectLeaksDraftsPublicly),
		"events forget a mapping":                  events(competiostest.EventDefectForgetsCompetitionMapping),
		"registrations merge a changed selection":  registrations(competiostest.RegistrationDefectMergesChangedSelection),
		"registrations walk a child back":          registrations(competiostest.RegistrationDefectWalksSucceededChildBack),
		"registrations unpay an attempt":           registrations(competiostest.RegistrationDefectUnpaysAttempt),
		"registrations reopen an invitation":       registrations(competiostest.RegistrationDefectReopensDeliveredInvitation),
		"registrations store an unsafe projection": registrations(competiostest.RegistrationDefectStoresUnsafeProjection),
		"registrations alias storage": func() []error {
			return competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
				return aliasingRegistrations{memoryrepo.New(), map[string]competios.EventRegistrationReceipt{}}
			})
		},
		"series replay as created":    series(competiostest.SeriesDefectReplaysAsCreated),
		"series move totals":          series(competiostest.SeriesDefectMovesTotalsOnHistoricalAdd),
		"series forget an attachment": series(competiostest.SeriesDefectForgetsAttachmentIndex),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if len(check()) == 0 {
				t.Error("the suite accepted a defective store")
			}
		})
	}
}
