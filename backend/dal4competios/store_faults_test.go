package dal4competios

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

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
	"get draftSlots missing", "get eventCommands missing", "get eventRegistrations missing", "get eventSeriesSeasonKeys missing",
	"get eventSlugs missing", "get eventTournaments missing", "get events missing", "get organiserOperationPlans missing",
	"get organiserOperations missing", "get paidParticipationAttempts missing", "get participationBookings missing",
	"get referenceBootstrapClaims missing", "get seriesCatalogue missing", "get seriesEditionSlugSpaces/seriesEditionSlugs missing",
	"get tournamentCompetitions missing", "get tournamentSlugs missing",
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
	// The existence check of a genesis competition is followed by a full load.
	"get competitions ChunkCount", "get competitions Encoding", "get competitions PayloadSHA256", "get competitions PayloadSize",
	"get competitions SchemaVersion",
	// The row beyond the page limit only proves that there are more.
	"next organiserOperations ExpiresAt", "next organiserOperations Payload", "next organiserOperations RetireAt",
	"next organiserOperations SHA256", "next organiserOperations Schema",
}

func TestEveryStoreFaultReachesTheCaller(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	for name, suite := range map[string]func(*storeProbe) []error{
		"competitions": func(p *storeProbe) []error {
			repository := func() competios.Repository { return New(p.db()) }
			return slices.Concat(competiostest.CheckRepository(repository), competiostest.CheckIndividualEnrollmentApplication(repository),
				competiostest.CheckManagedEnrollmentApplication(repository), competiostest.CheckExecutionPolicyIsolation(repository))
		},
		"events": func(p *storeProbe) []error {
			return competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness { return New(p.db()) })
		},
		"registrations": func(p *storeProbe) []error {
			return competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository { return New(p.db()) })
		},
		"event series": func(p *storeProbe) []error {
			return competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness { return New(p.db()) })
		},
		"plans": func(p *storeProbe) []error {
			return competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
				return NewOrganiserOperationPlanRepository(p.db())
			})
		},
		"handles": func(p *storeProbe) []error {
			return competiostest.CheckOrganiserOperationHandleRepository(func() api4competiosapp.OrganiserOperationHandleRepository {
				return NewOrganiserOperationsRepository(p.db())
			})
		},
		"bootstrap": func(p *storeProbe) []error {
			return append(seriestest.CheckReferenceBootstrapLedger(func() series.ReferenceBootstrapLedger { return New(p.db()) }),
				seriestest.CheckEditionRepository(func(clock func() time.Time) seriestest.EditionStorage {
					return NewWithReferenceBootstrapClock(p.db(), clock)
				})...)
		},
		"catalogue": func(p *storeProbe) []error {
			return []error{seriestest.CheckSeriesCatalogueRepository(context.Background(), NewSeriesRepository(New(p.db())), now)}
		},
		"interactions": func(p *storeProbe) []error {
			ctx := context.Background()
			at := func() (*SeriesInteractionRepository, *time.Time) {
				now := now
				return NewSeriesInteractionRepository(p.db(), func() time.Time { return now }), &now
			}
			first, firstNow := at()
			second, secondNow := at()
			third, thirdNow := at()
			return []error{
				seriesinteraction.CheckRepositoryConformance(ctx, first, firstNow),
				seriesinteractiontest.CheckServiceRecoveryConformance(ctx, second, secondNow, seriesinteractiontest.RecoveryOptions{}),
				seriesinteractiontest.CheckSeriesReceiptBindingRecoveryConformance(ctx, third, thirdNow),
			}
		},
		"drafts": func(p *storeProbe) []error {
			drafts := func(hook func(string) error) competios.DraftRepository { return New(p.db()) }
			competiostest.CheckMultiDraftRepository(drafts)
			competiostest.CheckProvisionalDraftRepository(drafts)
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			probe := newStoreProbe()
			for _, violation := range suite(probe) {
				if violation != nil {
					t.Error(violation)
				}
			}
			for _, fault := range slices.Sorted(maps.Keys(probe.unnoticed)) {
				if name, _, _ := strings.Cut(fault, ":"); !slices.Contains(toleratedStoreFaults, strings.TrimSuffix(name, "~")) {
					t.Errorf("unnoticed: %s", fault)
				}
			}
		})
	}
}
