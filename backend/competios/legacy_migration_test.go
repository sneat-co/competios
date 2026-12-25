package competios_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// legacyMigrationFixture builds a legacy (pre-Event) Competition together with
// an EventService whose clock is deliberately different from the time the
// Competition was created at, so tests can tell "copied from the source" apart
// from "stamped with the migration time".
func legacyMigrationFixture(t *testing.T, competitionCreatedAt, migratedAt time.Time) (*competios.EventService, *competios.Service, competios.Competition) {
	t.Helper()
	repository := memoryrepo.NewWithCompetitionCreationClock(func() time.Time { return competitionCreatedAt })
	creation := newProtectedCompetitionCreationService(t, repository, &competitionCreationAuthority{now: competitionCreatedAt}, competitionCreatedAt)
	base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewEventService(repository, base, creation, &eventOrganiserAuthorizer{}, nil, nil, func() time.Time { return migratedAt })
	if err != nil {
		t.Fatal(err)
	}
	_, legacy, err := base.CreateCompetition(t.Context(), "create-legacy-fixture", competios.NewCompetitionInput{
		ID: "legacy-fixture-cup", Name: "Legacy Fixture Cup", OwnerSpaceID: "owner-space", GameID: "competios-offline",
		RulesetVersion: "organiser-scored-v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: competitionCreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, base, *legacy
}

func legacyMigrationCommand(competitionID competios.CompetitionID, expectedVersion int64) competios.MigrateLegacyCompetitionCommand {
	return competios.MigrateLegacyCompetitionCommand{CommandID: "migrate-legacy-fixture",
		ExpectedCompetitionVersion: expectedVersion, CompetitionID: competitionID, EventSlug: "legacy-fixture-cup",
		EventName: "Legacy Fixture Cup", TournamentSlug: "main", TournamentName: "Main Draw",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		LegacyAliases: []competios.LegacyRouteAlias{{Path: "/competitions/legacy-fixture-cup",
			CanonicalPath: "/events/legacy-fixture-cup", Visibility: competios.VisibilityPublic}},
	}
}

// TestMigrateLegacyCompetitionPreservesOriginalCreationTimestamp proves the
// migrated Event and Tournament carry the source Competition's creation time
// forward rather than being stamped with the migration time. Regression
// caught: a migrated wrapper reporting the migration moment as if the
// programme were brand new — silently discarding how long the legacy
// Competition has actually existed, which downstream ordering, retention and
// "how old is this" displays all depend on.
func TestMigrateLegacyCompetitionPreservesOriginalCreationTimestamp(t *testing.T) {
	t.Parallel()
	competitionCreatedAt := serviceTestNow
	migratedAt := serviceTestNow.Add(48 * time.Hour)
	if competitionCreatedAt.Equal(migratedAt) {
		t.Fatal("fixture assumption broken: creation and migration times must differ")
	}
	service, base, legacy := legacyMigrationFixture(t, competitionCreatedAt, migratedAt)
	migrated, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), legacyMigrationCommand(legacy.ID, legacy.Version))
	if err != nil || len(migrated.Workspace.Tournaments) != 1 {
		t.Fatalf("migrate = (%+v, %v)", migrated, err)
	}
	event := migrated.Workspace.Event
	tournament := migrated.Workspace.Tournaments[0].Tournament
	if !event.CreatedAt.Equal(competitionCreatedAt) {
		t.Fatalf("migrated Event.CreatedAt = %v, want the source Competition's %v", event.CreatedAt, competitionCreatedAt)
	}
	if !tournament.CreatedAt.Equal(competitionCreatedAt) {
		t.Fatalf("migrated Tournament.CreatedAt = %v, want the source Competition's %v", tournament.CreatedAt, competitionCreatedAt)
	}
	// The UpdatedAt side is expected to move: this is what proves the two
	// timestamps are independently wired rather than the whole wrapper
	// happening to be frozen at one clock value.
	if !event.UpdatedAt.Equal(migratedAt) || !tournament.UpdatedAt.Equal(migratedAt) {
		t.Fatalf("migrated UpdatedAt = event:%v tournament:%v, want the migration time %v", event.UpdatedAt, tournament.UpdatedAt, migratedAt)
	}
	after, err := base.GetCompetition(t.Context(), legacy.ID)
	if err != nil || !after.CreatedAt.Equal(competitionCreatedAt) {
		t.Fatalf("migration altered the source Competition's own CreatedAt: %+v, %v", after, err)
	}
}

// TestMigrateLegacyCompetitionRefusesStaleExpectedVersion proves the command's
// optimistic-concurrency fence is enforced before any wrapper is created.
// Regression caught: a migration racing an organiser's concurrent edit of the
// same legacy Competition silently wrapping a version the organiser never saw,
// rather than being told to reload and resubmit.
func TestMigrateLegacyCompetitionRefusesStaleExpectedVersion(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	service, _, legacy := legacyMigrationFixture(t, now, now)
	stale := legacyMigrationCommand(legacy.ID, legacy.Version+1)
	if _, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), stale); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale expected-version migrate error = %v, want ErrCompetitionStaleVersion", err)
	}
	// No partial wrapper was created: the correct version still migrates
	// cleanly rather than colliding with a leftover half-written attempt.
	command := legacyMigrationCommand(legacy.ID, legacy.Version)
	migrated, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command)
	if err != nil || migrated.Replayed {
		t.Fatalf("migrate after a rejected stale attempt = (%+v, %v), want a fresh (non-replayed) wrapper", migrated, err)
	}
}

// TestMigrateLegacyCompetitionRequiresAuthenticatedCaller proves an
// unauthenticated caller cannot trigger a migration at all. Regression
// caught: a missing-principal request reaching the Competition lookup or
// beyond, rather than being refused up front — the same class of hole the
// authorization-ordering tests elsewhere in this plan defend against.
func TestMigrateLegacyCompetitionRequiresAuthenticatedCaller(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	service, _, legacy := legacyMigrationFixture(t, now, now)
	command := legacyMigrationCommand(legacy.ID, legacy.Version)
	if _, err := service.MigrateLegacyCompetition(t.Context(), contract4competios.CallerContext{}, command); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unauthenticated migrate error = %v, want ErrNotFound", err)
	}
	migrated, err := service.MigrateLegacyCompetition(t.Context(), eventDeskCaller(), command)
	if err != nil || migrated.Replayed {
		t.Fatalf("migrate after a rejected unauthenticated attempt = (%+v, %v), want a fresh (non-replayed) wrapper", migrated, err)
	}
}
