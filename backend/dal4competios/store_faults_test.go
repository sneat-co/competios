package dal4competios

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/competios/backend/seriesinteractiontest"
	"github.com/sneat-co/competios/backend/seriestest"
)

// toleratedStoreFaults are the faults that a transaction may ignore.
var toleratedStoreFaults = []string{
	// Absence means that the command has to create the record.
	"get attendanceProjections missing", "get competitions missing", "get draftOwners missing", "get draftScopedCommands missing",
	"get draftSlots missing", "get draftPrimarySwitchReceipts missing", "get draftStartReceipts missing",
	"get draftScopedCommandNamespaces/legacyCommandBuckets missing", "get draftScopedCommandNamespaces/legacyCommandBuckets/pages missing",
	"get draftScopedCommandNamespaces/legacyDraftPages missing", "get eventCommands missing", "get eventRegistrations missing", "get eventSeriesSeasonKeys missing",
	"get eventSlugs missing", "get eventTournaments missing", "get events missing", "get organiserOperationPlans missing",
	"get organiserOperations missing", "get paidParticipationAttempts missing", "get participationBookings missing",
	"get referenceBootstrapClaims missing", "get seriesCatalogue missing", "get seriesEditionSlugSpaces/seriesEditionSlugs missing",
	"get tournamentCompetitions missing", "get tournamentSlugs missing",
	"get qualificationOutboxBackfill missing", "get qualificationStates missing", "get rateLimits missing", "get seriesSlugs missing",
	// Drafts written before these additions are read without them.
	"get draftMutationResults missing", "get draftStartReceipts Action", "get draftStartReceipts Snapshot",
	// An index field that repeats the document key or a sealed payload is not
	// consulted; the payload is the authority.
	"get attendanceProjections EnqueuedAt", "get eventCommands CommandID", "get eventCommands Kind", "get eventCommands SchemaVersion",
	"get eventSeriesEditionPaths SeriesSpaceID", "get participationBookings BookingReference", "get participationBookings SchemaVersion",
	"get tournamentCompetitions EventID", "next attendanceOutbox EnqueuedAt", "next registrationAccounts/accountRegistrations CommandID",
	"next registrationAccounts/accountRegistrations EventID", "next seriesEditionSlugSpaces/seriesEditionSlugs TargetCompetitionID",
	"next seriesEditionSlugSpaces/seriesEditionSlugs EditionID", "next seriesEditionSlugSpaces/seriesEditionSlugs Name",
	// A counter that only guards writes or bounds the following reads, and a
	// slot that makes another draft the primary one.
	"get draftOwners DraftCount", "get draftOwners Revision", "get seriesCatalogue EntryCount", "get draftSlots DraftID",
	// The place in the catalogue matters only when the entry there changes.
	"get series CatalogueOrdinal",
	// The backfill lists documents for their keys and loads each again; its
	// cursor may fall behind, because the backfill can be repeated.
	"qualification backfill: next qualificationStates", "get qualificationOutboxBackfill Cursor",
	// The existence check of a genesis competition is followed by a full load.
	"get competitions ChunkCount", "get competitions Encoding", "get competitions PayloadSHA256", "get competitions PayloadSize",
	"get competitions SchemaVersion",
	// The row beyond the page limit only proves that there are more.
	"next organiserOperations ExpiresAt", "next organiserOperations Payload", "next organiserOperations RetireAt",
	"next organiserOperations SHA256", "next organiserOperations Schema",
	// Another record of the same list is a valid row.
	"next attendanceEvents/eventAttendance other", "next attendanceOutbox other", "next organiserOperations other",
	"next registrationAccounts/accountRegistrations other", "next attendanceEvents/eventAttendance EntryID", "next attendanceOutbox EntryID",
	"next eventOwnerSpaces/ownedEvents other",
	// A command that names other existing records than it created, and a slug
	// of an Event that names a Series too, are not looked for.
	"get eventCommands other EventID", "get eventCommands other TournamentID", "get eventSlugs other SeriesSpaceID",
}

// storeSuites are the conformance suites of the repositories. Each check gets
// its database from newDB.
var storeSuites = map[string]func(newDB func() dal.DB) []error{
	"competitions": func(newDB func() dal.DB) []error {
		repository := func() competios.Repository { return New(newDB()) }
		return slices.Concat(competiostest.CheckRepository(repository), competiostest.CheckIndividualEnrollmentApplication(repository),
			competiostest.CheckManagedEnrollmentApplication(repository), competiostest.CheckExecutionPolicyIsolation(repository))
	},
	"events": func(newDB func() dal.DB) []error {
		return competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness { return New(newDB()) })
	},
	"registrations": func(newDB func() dal.DB) []error {
		return competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository { return New(newDB()) })
	},
	"event series": func(newDB func() dal.DB) []error {
		return competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness { return New(newDB()) })
	},
	"plans": func(newDB func() dal.DB) []error {
		return competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
			return NewOrganiserOperationPlanRepository(newDB())
		})
	},
	"handles": func(newDB func() dal.DB) []error {
		return competiostest.CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
			return NewOrganiserOperationsRepository(newDB())
		})
	},
	"bootstrap": func(newDB func() dal.DB) []error {
		return append(seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger { return New(newDB()) }),
			seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
				return NewWithReferenceBootstrapClock(newDB(), clock)
			})...)
	},
	"catalogue": func(newDB func() dal.DB) []error {
		return []error{seriestest.CheckSeriesCatalogueRepository(context.Background(), NewSeriesRepository(New(newDB())), storeSuiteTime)}
	},
	"interactions": func(newDB func() dal.DB) []error {
		check := func(suite func(context.Context, *SeriesInteractionRepository, *time.Time) error) error {
			now := storeSuiteTime
			return suite(context.Background(), NewSeriesInteractionRepository(newDB(), func() time.Time { return now }), &now)
		}
		return []error{
			check(func(ctx context.Context, repository *SeriesInteractionRepository, now *time.Time) error {
				return seriesinteraction.CheckRepositoryConformance(ctx, repository, now)
			}),
			check(func(ctx context.Context, repository *SeriesInteractionRepository, now *time.Time) error {
				return seriesinteractiontest.CheckServiceRecoveryConformance(ctx, repository, now, seriesinteractiontest.RecoveryOptions{})
			}),
			check(func(ctx context.Context, repository *SeriesInteractionRepository, now *time.Time) error {
				return seriesinteractiontest.CheckSeriesReceiptBindingRecoveryConformance(ctx, repository, now)
			}),
		}
	},
}

var storeSuiteTime = time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

func TestEveryStoreFaultReachesTheCaller(t *testing.T) {
	t.Parallel()
	for name, suite := range storeSuites {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			probe := newStoreProbe()
			if err := errors.Join(suite(probe.db)...); err != nil {
				t.Fatal(err)
			}
			// The checks expect an empty store, so what they say about a shared one
			// does not matter; it gives the probes records to swap.
			shapes := maps.Clone(probe.seen)
			shared := probe.db()
			_ = suite(func() dal.DB { return shared })
			for _, fault := range slices.Sorted(maps.Keys(probe.unnoticed)) {
				call, _, _ := strings.Cut(fault, ":")
				call = strings.TrimSuffix(call, "~")
				field := strings.Replace(call, " other ", " ", 1)
				record := name + ": " + field[:strings.LastIndex(field, " ")]
				if !slices.ContainsFunc(toleratedStoreFaults, func(tolerated string) bool {
					return tolerated == call || tolerated == field || tolerated == record
				}) {
					t.Errorf("unnoticed: %s", fault)
				}
			}
			for _, shape := range slices.Sorted(maps.Keys(shapes)) {
				lost := newStoreProbe()
				lost.lose = shape
				if shapes[shape] && errors.Join(suite(lost.db)...) == nil {
					t.Errorf("the lost outcome of a transaction went unnoticed: %s", shape)
				}
			}
		})
	}
}
