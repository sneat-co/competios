package series_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
)

var errBootstrapBoundary = errors.New("bootstrap boundary unavailable")

func TestReferenceBootstrapRetriesEveryPartialBoundaryWithoutDuplication(t *testing.T) {
	stages := []series.BootstrapStage{
		series.BootstrapStageSpace,
		series.BootstrapStageAssociation,
		series.BootstrapStageSeries,
		series.BootstrapStageEdition,
		series.BootstrapStageCompetition,
	}
	for failedIndex, stage := range stages {
		t.Run(string(stage), func(t *testing.T) {
			fixture := newBootstrapFixture()
			fixture.fail[stage] = errBootstrapBoundary
			bootstrapper := newBootstrapper(t, fixture)
			config := bootstrapConfig("partial-" + string(stage))
			if err := bootstrapper.Bootstrap(context.Background(), config); !errors.Is(err, errBootstrapBoundary) {
				t.Fatalf("Bootstrap() error = %v, want boundary error", err)
			}
			if got := fixture.createdCount(); got != failedIndex {
				t.Fatalf("resources before failed %s = %d, want %d", stage, got, failedIndex)
			}
			delete(fixture.fail, stage)
			if err := bootstrapper.Bootstrap(context.Background(), config); err != nil {
				t.Fatalf("retry after %s: %v", stage, err)
			}
			if got := fixture.createdCount(); got != len(stages) {
				t.Fatalf("resources after retry = %d, want %d", got, len(stages))
			}
			for _, ensured := range stages {
				if got := fixture.creates[ensured]; got != 1 {
					t.Fatalf("%s creates = %d, want 1", ensured, got)
				}
			}
		})
	}
}

func TestReferenceBootstrapExistingSetupIsANullActionWithStableAuditProvenance(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	config := bootstrapConfig("reference-setup")
	ctx := context.Background()
	if err := bootstrapper.Bootstrap(ctx, config); err != nil {
		t.Fatal(err)
	}
	before := fixture.createdCount()
	if err := bootstrapper.Bootstrap(ctx, config); err != nil {
		t.Fatal(err)
	}
	if got := fixture.createdCount(); got != before {
		t.Fatalf("repeat created %d resources, want %d", got, before)
	}
	for _, stage := range []series.BootstrapStage{series.BootstrapStageSpace, series.BootstrapStageAssociation, series.BootstrapStageSeries, series.BootstrapStageEdition, series.BootstrapStageCompetition} {
		provenance, ok := fixture.provenance[stage]
		if !ok || provenance.RootCommandID != config.Command.ID || provenance.ActorID != config.Command.ActorID || provenance.Stage != stage || provenance.StageCommandID != series.BootstrapStageCommandID(config.Command.ID, stage) {
			t.Fatalf("%s provenance = %+v", stage, provenance)
		}
	}
}

func TestReferenceBootstrapOfficialAndCommunitySeriesHaveDifferentAssociationSemantics(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	official := bootstrapConfig("official-reference")
	if err := bootstrapper.Bootstrap(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	community := bootstrapConfig("community-reference")
	community.Space.ID = "community-space"
	community.Series.Slug = "community-series"
	community.Edition.ID, community.Edition.Slug = "community-season", "community-season"
	community.Competition.Input.ID = "community-competition"
	community.Competition.Input.OwnerSpaceID = "community-space"
	community.Association = nil
	if err := bootstrapper.Bootstrap(context.Background(), community); err != nil {
		t.Fatal(err)
	}
	if got := fixture.creates[series.BootstrapStageAssociation]; got != 1 {
		t.Fatalf("official association creates = %d, want 1 (community must omit it)", got)
	}
	if got := fixture.createdCount(); got != 9 {
		t.Fatalf("resource count = %d, want 9", got)
	}
}

func TestReferenceBootstrapRejectsConflictingPayloadBeforeAnyPortCall(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	config := bootstrapConfig("conflicting-reference")
	if err := bootstrapper.Bootstrap(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	calls := fixture.callsCount()
	conflict := config
	conflict.Series.Name = "Different, but using the same command"
	if err := bootstrapper.Bootstrap(context.Background(), conflict); !errors.Is(err, series.ErrReferenceBootstrapCommandConflict) {
		t.Fatalf("conflicting bootstrap = %v", err)
	}
	if got := fixture.callsCount(); got != calls+1 {
		t.Fatalf("payload conflict authority checks = %d, want only claim check %d", got, calls+1)
	}
}

func TestReferenceBootstrapDeniedClaimCannotPoisonAnAuthorisedCommand(t *testing.T) {
	fixture := newBootstrapFixture()
	barrier := &bootstrapAuthorityBarrier{entered: make(chan struct{}, 1), release: make(chan struct{})}
	fixture.barriers[series.BootstrapStageClaim] = barrier
	bootstrapper := newBootstrapper(t, fixture)
	attack := bootstrapConfig("shared-command")
	attack.Series.Name = "Attacker payload"
	errs := make(chan error, 1)
	go func() { errs <- bootstrapper.Bootstrap(context.Background(), attack) }()
	<-barrier.entered
	fixture.mu.Lock()
	fixture.denied[series.BootstrapStageClaim] = errBootstrapBoundary
	fixture.mu.Unlock()
	close(barrier.release)
	if err := <-errs; !errors.Is(err, series.ErrReferenceBootstrapAuthority) || !errors.Is(err, errBootstrapBoundary) {
		t.Fatalf("unauthorised poison attempt = %v", err)
	}
	if fixture.createdCount() != 0 {
		t.Fatalf("unauthorised claim created resources: %+v", fixture.creates)
	}
	fixture.mu.Lock()
	delete(fixture.denied, series.BootstrapStageClaim)
	delete(fixture.barriers, series.BootstrapStageClaim)
	fixture.mu.Unlock()
	legitimate := bootstrapConfig("shared-command")
	if err := bootstrapper.Bootstrap(context.Background(), legitimate); err != nil {
		t.Fatalf("authorised command after poison attempt = %v", err)
	}
}

func TestReferenceBootstrapRevokedCallerCannotReplayOrProbeConflict(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	config := bootstrapConfig("protected-command")
	if err := bootstrapper.Bootstrap(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	before := fixture.callsCount()
	fixture.denied[series.BootstrapStageClaim] = errBootstrapBoundary
	if err := bootstrapper.Bootstrap(context.Background(), config); !errors.Is(err, series.ErrReferenceBootstrapAuthority) || !errors.Is(err, errBootstrapBoundary) {
		t.Fatalf("revoked replay = %v", err)
	}
	conflict := config
	conflict.Series.Name = "Secret conflicting payload"
	if err := bootstrapper.Bootstrap(context.Background(), conflict); !errors.Is(err, series.ErrReferenceBootstrapAuthority) || !errors.Is(err, errBootstrapBoundary) || errors.Is(err, series.ErrReferenceBootstrapCommandConflict) {
		t.Fatalf("revoked conflict probe = %v", err)
	}
	if got := fixture.callsCount(); got != before+2 {
		t.Fatalf("revoked attempts made downstream checks: calls=%d want=%d", got, before+2)
	}
}

func TestReferenceBootstrapChecksCurrentAuthorityAtEachCommitBoundary(t *testing.T) {
	fixture := newBootstrapFixture()
	fixture.denied[series.BootstrapStageCompetition] = errBootstrapBoundary
	bootstrapper := newBootstrapper(t, fixture)
	if err := bootstrapper.Bootstrap(context.Background(), bootstrapConfig("authority-revoked")); !errors.Is(err, errBootstrapBoundary) || !errors.Is(err, series.ErrReferenceBootstrapAuthority) {
		t.Fatalf("revoked authority error = %v", err)
	}
	if fixture.creates[series.BootstrapStageCompetition] != 0 || fixture.createdCount() != 4 {
		t.Fatalf("authority revocation state = %+v", fixture.creates)
	}
	if got := fixture.authorizations[series.BootstrapStageCompetition]; got != 1 {
		t.Fatalf("competition authority checks = %d, want 1", got)
	}
}

func TestReferenceBootstrapConcurrentCallsCreateEachResourceOnce(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	config := bootstrapConfig("concurrent-reference")
	const callers = 32
	errs := make(chan error, callers)
	var wait sync.WaitGroup
	for range callers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errs <- bootstrapper.Bootstrap(context.Background(), config)
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Bootstrap() = %v", err)
		}
	}
	if got := fixture.createdCount(); got != 5 {
		t.Fatalf("concurrent resource count = %d, want 5", got)
	}
	for stage, count := range fixture.creates {
		if count != 1 {
			t.Fatalf("%s creates = %d, want 1", stage, count)
		}
	}
}

func TestReferenceBootstrapValidationAndUnavailableOfficialPortFailClosed(t *testing.T) {
	fixture := newBootstrapFixture()
	bootstrapper := newBootstrapper(t, fixture)
	invalid := bootstrapConfig("invalid-reference")
	invalid.Edition.Slug = "Not a slug"
	if err := bootstrapper.Bootstrap(context.Background(), invalid); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("invalid config = %v", err)
	}
	if fixture.callsCount() != 0 {
		t.Fatalf("invalid config made %d port calls", fixture.callsCount())
	}
	clock := func() time.Time { return fixture.now }
	withoutAssociation, err := series.NewReferenceBootstrapperWithClock(seriesmemory.NewReferenceBootstrapLedgerWithClock(clock), fixture, fixture, nil, fixture, fixture, fixture, clock)
	if err != nil {
		t.Fatal(err)
	}
	if err = withoutAssociation.Bootstrap(context.Background(), bootstrapConfig("missing-association-port")); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("official bootstrap without association port = %v", err)
	}
}

func TestReferenceBootstrapBoundsEveryPersistedConfigField(t *testing.T) {
	oversized128 := strings.Repeat("x", 129)
	oversized200 := strings.Repeat("x", 201)
	for _, test := range []struct {
		name   string
		mutate func(*series.ReferenceBootstrapConfig)
	}{
		{name: "command ID", mutate: func(config *series.ReferenceBootstrapConfig) { config.Command.ID = oversized128 }},
		{name: "actor ID", mutate: func(config *series.ReferenceBootstrapConfig) { config.Command.ActorID = oversized128 }},
		{name: "Space ID", mutate: func(config *series.ReferenceBootstrapConfig) {
			config.Space.ID = series.SpaceID(oversized128)
			config.Competition.Input.OwnerSpaceID = competios.SpaceID(oversized128)
		}},
		{name: "association ID", mutate: func(config *series.ReferenceBootstrapConfig) { config.Association.ID = oversized128 }},
		{name: "Series name", mutate: func(config *series.ReferenceBootstrapConfig) { config.Series.Name = oversized200 }},
		{name: "Edition ID", mutate: func(config *series.ReferenceBootstrapConfig) { config.Edition.ID = series.EditionID(oversized128) }},
		{name: "Edition name", mutate: func(config *series.ReferenceBootstrapConfig) { config.Edition.Name = oversized200 }},
		{name: "Competition name", mutate: func(config *series.ReferenceBootstrapConfig) { config.Competition.Input.Name = oversized200 }},
		{name: "League Space ID", mutate: func(config *series.ReferenceBootstrapConfig) {
			config.Competition.Input.LeagueSpaceID = competios.SpaceID(oversized128)
		}},
		{name: "game ID", mutate: func(config *series.ReferenceBootstrapConfig) { config.Competition.Input.GameID = oversized128 }},
		{name: "ruleset version", mutate: func(config *series.ReferenceBootstrapConfig) { config.Competition.Input.RulesetVersion = oversized128 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newBootstrapFixture()
			config := bootstrapConfig("bounded-config")
			test.mutate(&config)
			if err := newBootstrapper(t, fixture).Bootstrap(context.Background(), config); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("oversized field = %v", err)
			}
			if fixture.callsCount() != 0 {
				t.Fatalf("oversized field made %d port calls", fixture.callsCount())
			}
		})
	}
}

type bootstrapFixture struct {
	mu             sync.Mutex
	fail           map[series.BootstrapStage]error
	denied         map[series.BootstrapStage]error
	creates        map[series.BootstrapStage]int
	resources      map[series.BootstrapStage]map[string]string
	provenance     map[series.BootstrapStage]series.BootstrapProvenance
	authorizations map[series.BootstrapStage]int
	barriers       map[series.BootstrapStage]*bootstrapAuthorityBarrier
	now            time.Time
}

type bootstrapAuthorityBarrier struct {
	entered chan struct{}
	release chan struct{}
}

func newBootstrapFixture() *bootstrapFixture {
	return &bootstrapFixture{
		fail: make(map[series.BootstrapStage]error), denied: make(map[series.BootstrapStage]error), creates: make(map[series.BootstrapStage]int),
		resources: make(map[series.BootstrapStage]map[string]string), provenance: make(map[series.BootstrapStage]series.BootstrapProvenance), authorizations: make(map[series.BootstrapStage]int),
		barriers: make(map[series.BootstrapStage]*bootstrapAuthorityBarrier),
		now:      time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC),
	}
}

func (f *bootstrapFixture) ReserveReferenceBootstrapAuthority(_ context.Context, provenance series.BootstrapProvenance, spaceID series.SpaceID) (series.ReferenceBootstrapAuthorityReservation, error) {
	f.mu.Lock()
	f.authorizations[provenance.Stage]++
	barrier := f.barriers[provenance.Stage]
	f.mu.Unlock()
	if barrier != nil {
		barrier.entered <- struct{}{}
		<-barrier.release
	}
	f.mu.Lock()
	denied := f.denied[provenance.Stage]
	f.mu.Unlock()
	if denied != nil {
		return series.ReferenceBootstrapAuthorityReservation{}, denied
	}
	reservedAt := f.now.Add(-time.Second)
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "authority", ReservationID: "reservation-" + provenance.StageCommandID,
		RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID,
		SpaceID: spaceID, Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence",
		ReservedAt: reservedAt, ExpiresAt: reservedAt.Add(time.Minute),
	}, nil
}

func (f *bootstrapFixture) EnsureTournamentSeriesSpace(_ context.Context, request series.EnsureTournamentSeriesSpaceRequest) error {
	return f.ensure(series.BootstrapStageSpace, string(request.Spec.ID), request.Spec, request.Provenance)
}

func (f *bootstrapFixture) EnsureTrustedOfficialAssociation(_ context.Context, request series.EnsureOfficialAssociationRequest) error {
	return f.ensure(series.BootstrapStageAssociation, string(request.SpaceID), struct {
		Space series.SpaceID
		Spec  series.OfficialAssociationSpec
	}{request.SpaceID, request.Spec}, request.Provenance)
}

func (f *bootstrapFixture) EnsureSeriesCatalogue(_ context.Context, request series.EnsureSeriesCatalogueRequest) error {
	return f.ensure(series.BootstrapStageSeries, string(request.SpaceID), struct {
		Space series.SpaceID
		Spec  series.SeriesCatalogueSpec
	}{request.SpaceID, request.Spec}, request.Provenance)
}

func (f *bootstrapFixture) EnsureEdition(_ context.Context, request series.EnsureEditionRequest) error {
	return f.ensure(series.BootstrapStageEdition, string(request.SpaceID)+"/"+string(request.Spec.ID), struct {
		Space series.SpaceID
		Spec  series.EditionSpec
	}{request.SpaceID, request.Spec}, request.Provenance)
}

func (f *bootstrapFixture) EnsureTargetCompetition(_ context.Context, request series.EnsureTargetCompetitionRequest) error {
	return f.ensure(series.BootstrapStageCompetition, string(request.Spec.Input.ID), struct {
		Space   series.SpaceID
		Edition series.EditionID
		Spec    series.TargetCompetitionSpec
	}{request.SpaceID, request.EditionID, request.Spec}, request.Provenance)
}

func (f *bootstrapFixture) ensure(stage series.BootstrapStage, id string, value any, provenance series.BootstrapProvenance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[stage]; err != nil {
		return err
	}
	encoded := fmt.Sprintf("%#v", value)
	if f.resources[stage] == nil {
		f.resources[stage] = make(map[string]string)
	}
	if previous, exists := f.resources[stage][id]; exists {
		if previous != encoded {
			return series.ErrReferenceBootstrapCommandConflict
		}
		return nil
	}
	f.resources[stage][id] = encoded
	f.creates[stage]++
	f.provenance[stage] = provenance
	return nil
}

func (f *bootstrapFixture) createdCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, created := range f.creates {
		count += created
	}
	return count
}

func (f *bootstrapFixture) callsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, calls := range f.authorizations {
		count += calls
	}
	return count
}

func newBootstrapper(t *testing.T, fixture *bootstrapFixture) *series.ReferenceBootstrapper {
	t.Helper()
	clock := func() time.Time { return fixture.now }
	bootstrapper, err := series.NewReferenceBootstrapperWithClock(seriesmemory.NewReferenceBootstrapLedgerWithClock(clock), fixture, fixture, fixture, fixture, fixture, fixture, clock)
	if err != nil {
		t.Fatal(err)
	}
	return bootstrapper
}

func bootstrapConfig(commandID string) series.ReferenceBootstrapConfig {
	return series.ReferenceBootstrapConfig{
		Command:     series.ReferenceBootstrapCommand{ID: commandID, ActorID: "trusted-organiser"},
		Space:       series.TournamentSeriesSpaceSpec{ID: "series-space"},
		Association: &series.OfficialAssociationSpec{ID: "trusted-association"},
		Series:      series.SeriesCatalogueSpec{Slug: "reference-series", Name: "Reference Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 16},
		Edition:     series.EditionSpec{ID: "season-2026", Slug: "season-2026", Name: "Season 2026"},
		Competition: series.TargetCompetitionSpec{Input: competios.NewCompetitionInput{
			ID: "reference-competition", Name: "Reference Competition", OwnerSpaceID: "series-space", GameID: "example-game", RulesetVersion: "v1",
			ParticipantKind: competios.ParticipantKindIndividual, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
			Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, CreatedAt: time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC),
		}},
	}
}
