package api4competiosapp

// offline_application_test.go covers the five offline-tournament organiser
// application methods introduced in the offline-tournaments-outreach-mvp.
//
// The test uses a real in-memory competition service so it also exercises the
// domain guard that every offline route targets a participant-scheduled
// competition.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

// offlineFixture wires an Application with real in-memory competition and
// series services so the offline mutation paths can be tested end-to-end.
type offlineFixture struct {
	app           *Application
	competitions  *competios.Service
	competitionID competios.CompetitionID
	principal     api4competios.Principal
	slug          string
	editionSlug   string
	now           time.Time
}

type offlineAuthority struct{}

func (offlineAuthority) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error {
	return nil
}

// offlinePresentation is a minimal public presentation port for offline tests.
type offlinePresentation struct{}

func (offlinePresentation) SeriesPresentation(_ context.Context, slug string) (SeriesPresentation, error) {
	return SeriesPresentation{Description: "Offline series"}, nil
}
func (offlinePresentation) EditionPresentation(_ context.Context, _ series.SpaceID, _ series.EditionID, slug string) (EditionPresentation, error) {
	return EditionPresentation{EditionSummary: EditionSummary{Slug: slug}}, nil
}
func (offlinePresentation) CompetitionPresentation(_ context.Context, slug string) (CompetitionPresentation, error) {
	return CompetitionPresentation{Slug: slug}, nil
}
func (offlinePresentation) CompetitionAlias(_ context.Context, _ string) (string, error) {
	return "", series.ErrSeriesNotFound
}

func newOfflineFixture(t *testing.T) *offlineFixture {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)

	spaceID := series.SpaceID("offline-space")
	editionID := series.EditionID("offline-edition")
	competitionID := competios.CompetitionID("offline-cup")

	// Build a competition service with all permissive ports (reuse the existing
	// coverage port that already implements every competios port).
	ports := &coverageOrganiserPorts{}
	repo := memoryrepo.New()
	svc, err := competios.NewService(repo, ports, ports, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.CreateCompetition(ctx, "create-offline-cup", competios.NewCompetitionInput{
		ID:               competitionID,
		Name:             "Offline Cup",
		OwnerSpaceID:     competios.SpaceID(spaceID),
		GameID:           ports.GameID(),
		RulesetVersion:   "rules-v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	edition := coverageOrganiserEdition(now, spaceID, editionID, competitionID)
	editionRepo := coverageEditionRepository{edition: edition}

	offlinePort, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{
		Authority: offlineAuthority{},
		Editions:  editionRepo,
	})
	if err != nil {
		t.Fatal(err)
	}

	seriesRepo := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	seriesSvc, err := series.NewService(seriesRepo,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{spaceID: true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{spaceID: true}},
		&seriestest.Editions{Capacity: 8},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = seriesSvc.Create(ctx, series.CallerContext{SubjectID: "organiser"}, series.CreateSeriesCommand{
		CommandID: "create-offline-series", SpaceID: spaceID, Slug: "offline-series",
		Name: "Offline Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 8,
	}); err != nil {
		t.Fatal(err)
	}

	editionSlugResolver := offlineEditionSlugResolver{
		spaceID:   spaceID,
		editionID: editionID,
		slug:      "season-1",
	}

	app, err := New(Config{
		Service:      seriesSvc,
		Competitions: svc,
		Editions:     editionSlugResolver,
		Public:       offlinePresentation{},
		Offline:      offlinePort,
		Now:          func() time.Time { return now },
		CursorKey:    []byte("offline-test-cursor-key-16bytes!"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &offlineFixture{
		app:           app,
		competitions:  svc,
		competitionID: competitionID,
		principal:     api4competios.Principal{Subject: "organiser"},
		slug:          "offline-series",
		editionSlug:   "season-1",
		now:           now,
	}
}

// offlineEditionSlugResolver is a minimal EditionSlugResolver for the
// offline test fixture. It maps one series slug + edition slug to a fixed
// SpaceID and EditionID.
type offlineEditionSlugResolver struct {
	spaceID   series.SpaceID
	editionID series.EditionID
	slug      string
}

func (r offlineEditionSlugResolver) ResolveEditionSlug(_ context.Context, _ series.SpaceID, slug string) (series.EditionID, error) {
	if slug == r.slug {
		return r.editionID, nil
	}
	return "", series.ErrEditionNotFound
}

func (r offlineEditionSlugResolver) EditionSlug(_ context.Context, _ series.SpaceID, id series.EditionID) (string, error) {
	if id == r.editionID {
		return r.slug, nil
	}
	return "", series.ErrEditionNotFound
}

// enrollTwoEntries enrolls two person entries into the offline competition.
func (f *offlineFixture) enrollTwoEntries(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"player-a", "player-b"} {
		_, err := f.competitions.Enroll(ctx, f.competitionID, "enroll-"+id, competios.Entry{
			ID:            competios.EntryID(id),
			ParticipantID: competios.ParticipantID(id),
			Kind:          competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "organiser", ActorRole: "organiser",
				EvidenceID: "ev-" + id, AcceptedAt: f.now,
			},
		}, f.now)
		if err != nil {
			t.Fatalf("enroll %s: %v", id, err)
		}
	}
}

// lockCompetition locks enrollment and returns the first contest ID without
// activating the competition (no scheduling).
func (f *offlineFixture) lockCompetition(t *testing.T) competios.ContestID {
	t.Helper()
	ctx := context.Background()
	_, err := f.competitions.LockEnrollment(ctx, f.competitionID, "lock-1",
		competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"player-a", "player-b"}, ActorUserID: "organiser"},
		f.now)
	if err != nil {
		t.Fatalf("lock enrollment: %v", err)
	}
	comp, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil || len(comp.Stages) == 0 || len(comp.Stages[0].Contests) == 0 {
		t.Fatalf("locked competition has no contests: %+v, %v", comp, err)
	}
	return comp.Stages[0].Contests[0].ID
}

// lockAndActivateCompetition locks enrollment, schedules and confirms the
// first contest (transitioning competition to Active), and returns the contest ID.
func (f *offlineFixture) lockAndActivateCompetition(t *testing.T) competios.ContestID {
	t.Helper()
	ctx := context.Background()
	_, err := f.competitions.LockEnrollment(ctx, f.competitionID, "lock-1",
		competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"player-a", "player-b"}, ActorUserID: "organiser"},
		f.now)
	if err != nil {
		t.Fatalf("lock enrollment: %v", err)
	}
	comp, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil || len(comp.Stages) == 0 || len(comp.Stages[0].Contests) == 0 {
		t.Fatalf("locked competition has no contests: %+v, %v", comp, err)
	}
	contestID := comp.Stages[0].Contests[0].ID
	windowStart := f.now.Add(24 * time.Hour)
	windowEnd := windowStart.Add(2 * time.Hour)
	deadline := windowStart.Add(time.Hour)
	if _, err := f.competitions.RequestScheduling(ctx, f.competitionID, "sched-req-1", contestID, windowStart, windowEnd, deadline, f.now); err != nil {
		t.Fatalf("RequestScheduling: %v", err)
	}
	startsAt := windowStart.Add(30 * time.Minute)
	if _, err := f.competitions.ConfirmSchedule(ctx, f.competitionID, "sched-confirm-1", contestID, startsAt, f.now); err != nil {
		t.Fatalf("ConfirmSchedule: %v", err)
	}
	return contestID
}

// TestOfflineEnrollOrganiserEntry verifies that the offline enroll path
// reaches the domain Enroll method successfully.
func TestOfflineEnrollOrganiserEntry(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	result, err := f.app.EnrollOrganiserEntry(ctx, f.principal, f.slug, f.editionSlug, api4competios.EnrollOrganiserEntryCommand{
		IdempotencyKey: "offline-enroll-001",
		EntryID:        "player-x",
		DisplayName:    "Player X",
	})
	if err != nil {
		t.Fatalf("EnrollOrganiserEntry: %v", err)
	}
	if result.Replayed {
		t.Fatal("first enroll must not be replayed")
	}
	if _, err := f.app.EnrollOrganiserEntry(ctx, f.principal, f.slug, f.editionSlug, api4competios.EnrollOrganiserEntryCommand{
		IdempotencyKey: "offline-enroll-002", EntryID: "player-y", DisplayName: "Player Y", PublicDisplayName: true,
	}); err != nil {
		t.Fatal(err)
	}
	competition, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	if names := publicEntryNames(competition); names["player-x"] != "Contestant 1" || names["player-y"] != "Player Y" {
		t.Errorf("public names = %v, want only the entrant who agreed", names)
	}
	// Idempotent replay.
	replay, err := f.app.EnrollOrganiserEntry(ctx, f.principal, f.slug, f.editionSlug, api4competios.EnrollOrganiserEntryCommand{
		IdempotencyKey: "offline-enroll-001",
		EntryID:        "player-x",
		DisplayName:    "Player X",
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Replayed {
		t.Fatal("replay must be marked as replayed")
	}
}

// TestOfflineEnrollOrganiserEntryFailsWithoutPort verifies fail-closed when
// the Offline port is absent.
func TestOfflineEnrollOrganiserEntryFailsWithoutPort(t *testing.T) {
	f := newOfflineFixture(t)
	f.app.offline = nil
	_, err := f.app.EnrollOrganiserEntry(context.Background(), f.principal, f.slug, f.editionSlug, api4competios.EnrollOrganiserEntryCommand{
		IdempotencyKey: "k1", EntryID: "p1", DisplayName: "P1",
	})
	if !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("expected ErrInvalid with no port, got %v", err)
	}
}

// TestOfflineRequestAndConfirmMatchSchedule exercises both scheduling steps in
// sequence on a locked 1-round knockout bracket.
func TestOfflineRequestAndConfirmMatchSchedule(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	f.enrollTwoEntries(t)
	contestID := f.lockCompetition(t)

	windowStart := f.now.Add(24 * time.Hour)
	windowEnd := windowStart.Add(2 * time.Hour)
	deadline := windowStart.Add(time.Hour)
	startsAt := windowStart.Add(30 * time.Minute)

	_, err := f.app.RequestMatchSchedule(ctx, f.principal, f.slug, f.editionSlug, api4competios.RequestMatchScheduleCommand{
		IdempotencyKey: "sched-req-001",
		ContestID:      string(contestID),
		WindowStartsAt: windowStart.Format(time.RFC3339),
		WindowEndsAt:   windowEnd.Format(time.RFC3339),
		DeadlineAt:     deadline.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("RequestMatchSchedule: %v", err)
	}

	_, err = f.app.ConfirmMatchSchedule(ctx, f.principal, f.slug, f.editionSlug, api4competios.ConfirmMatchScheduleCommand{
		IdempotencyKey: "sched-confirm-001",
		ContestID:      string(contestID),
		StartsAt:       startsAt.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("ConfirmMatchSchedule: %v", err)
	}
}

// TestOfflineRequestMatchScheduleInvalidTimestamp checks RFC3339 parse gate.
func TestOfflineRequestMatchScheduleInvalidTimestamp(t *testing.T) {
	f := newOfflineFixture(t)
	f.enrollTwoEntries(t)
	f.lockCompetition(t)
	_, err := f.app.RequestMatchSchedule(context.Background(), f.principal, f.slug, f.editionSlug, api4competios.RequestMatchScheduleCommand{
		IdempotencyKey: "k1", ContestID: "c1", WindowStartsAt: "not-a-date", WindowEndsAt: "not-a-date", DeadlineAt: "not-a-date",
	})
	if !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("expected ErrInvalid, got %v", err)
	}
}

// TestOfflineConfirmMatchScheduleInvalidTimestamp checks StartsAt parse gate.
func TestOfflineConfirmMatchScheduleInvalidTimestamp(t *testing.T) {
	f := newOfflineFixture(t)
	f.enrollTwoEntries(t)
	f.lockCompetition(t)
	_, err := f.app.ConfirmMatchSchedule(context.Background(), f.principal, f.slug, f.editionSlug, api4competios.ConfirmMatchScheduleCommand{
		IdempotencyKey: "k1", ContestID: "c1", StartsAt: "not-a-date",
	})
	if !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("expected ErrInvalid, got %v", err)
	}
}

// TestOfflineRecordOrganiserResult exercises the full result recording path.
func TestOfflineRecordOrganiserResult(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	f.enrollTwoEntries(t)
	contestID := f.lockAndActivateCompetition(t)

	_, err := f.app.RecordOrganiserResult(ctx, f.principal, f.slug, f.editionSlug, api4competios.RecordOrganiserResultCommand{
		IdempotencyKey: "result-001",
		ResultID:       "result-a",
		ContestID:      string(contestID),
		Placements: []api4competios.PlacementInput{
			{EntryID: "player-a", Rank: 1, Status: "finished"},
			{EntryID: "player-b", Rank: 2, Status: "finished"},
		},
	})
	if err != nil {
		t.Fatalf("RecordOrganiserResult: %v", err)
	}
}

// TestOfflineAdjudicateContest voids a locked-but-unplayed contest to verify
// the adjudication path reaches the domain service. Adjudication (void) is
// only valid while the competition is Locked or Active and the contest is not
// yet Completed, so we void before recording any result.
func TestOfflineAdjudicateContest(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	f.enrollTwoEntries(t)
	contestID := f.lockCompetition(t)

	comp, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil || len(comp.Stages) == 0 || len(comp.Stages[0].Contests) == 0 {
		t.Fatalf("get competition after lock: %+v, %v", comp, err)
	}
	contestRevision := comp.Stages[0].Contests[0].Revision

	_, err = f.app.AdjudicateContest(ctx, f.principal, f.slug, f.editionSlug, api4competios.AdjudicateContestCommand{
		IdempotencyKey:   "adjudicate-001",
		AdjudicationID:   "adj-a",
		ContestID:        string(contestID),
		Action:           "void",
		Reason:           "Venue cancelled before play",
		ExpectedRevision: contestRevision,
	})
	if err != nil {
		t.Fatalf("AdjudicateContest: %v", err)
	}
}

// TestOfflineNewOfflineTournamentPortRejectsNilDependency verifies fail-closed
// factory behaviour.
func TestOfflineNewOfflineTournamentPortRejectsNilDependency(t *testing.T) {
	if _, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{Authority: nil, Editions: nil}); err == nil {
		t.Fatal("expected error for nil deps")
	}
	if _, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{Authority: offlineAuthority{}, Editions: nil}); err == nil {
		t.Fatal("expected error for nil editions")
	}
}

// TestNewApplicationRejectsIncompleteConfig verifies that New() fails closed
// when mandatory configuration fields are absent.
func TestNewApplicationRejectsIncompleteConfig(t *testing.T) {
	nowFn := func() time.Time { return time.Now() }
	key := []byte("test-cursor-key-16bytes!padding1")

	// nil Service
	if _, err := New(Config{Service: nil, Editions: offlineEditionSlugResolver{}, Public: offlinePresentation{}, Now: nowFn, CursorKey: key}); err == nil {
		t.Fatal("expected error for nil Service")
	}
	// nil Now
	if _, err := New(Config{Service: &series.Service{}, Editions: offlineEditionSlugResolver{}, Public: offlinePresentation{}, Now: nil, CursorKey: key}); err == nil {
		t.Fatal("expected error for nil Now")
	}
	// short CursorKey
	if _, err := New(Config{Service: &series.Service{}, Editions: offlineEditionSlugResolver{}, Public: offlinePresentation{}, Now: nowFn, CursorKey: []byte("short")}); err == nil {
		t.Fatal("expected error for short CursorKey")
	}
}

// TestOfflineEnrollOrganiserEntryBadSlug verifies that an unknown series slug
// propagates correctly through resolveOfflineContext to the caller.
func TestOfflineEnrollOrganiserEntryBadSlug(t *testing.T) {
	f := newOfflineFixture(t)
	_, err := f.app.EnrollOrganiserEntry(context.Background(), f.principal,
		"no-such-series", f.editionSlug,
		api4competios.EnrollOrganiserEntryCommand{IdempotencyKey: "k1", EntryID: "p1", DisplayName: "P1"})
	if err == nil {
		t.Fatal("expected error for unknown series slug")
	}
}

// TestOfflineEnrollOrganiserEntryBadEditionSlug verifies that an unknown
// edition slug propagates correctly through resolveOfflineContext.
func TestOfflineEnrollOrganiserEntryBadEditionSlug(t *testing.T) {
	f := newOfflineFixture(t)
	_, err := f.app.EnrollOrganiserEntry(context.Background(), f.principal,
		f.slug, "no-such-edition",
		api4competios.EnrollOrganiserEntryCommand{IdempotencyKey: "k1", EntryID: "p1", DisplayName: "P1"})
	if err == nil {
		t.Fatal("expected error for unknown edition slug")
	}
}

// deniedOfflineAuthority always rejects authority checks.
type deniedOfflineAuthority struct{}

func (deniedOfflineAuthority) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error {
	return errors.New("authority denied")
}

// TestOfflineResolveCompetitionGuards verifies the ResolveOfflineCompetition
// fail-closed branches: missing context fields, denied authority, and missing
// edition all return errors rather than leaking a zero-value CompetitionID.
func TestOfflineResolveCompetitionGuards(t *testing.T) {
	ctx := context.Background()
	spaceID := series.SpaceID("guard-space")
	editionID := series.EditionID("guard-edition")
	competitionID := competios.CompetitionID("guard-cup")

	now := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	goodEdition := coverageOrganiserEdition(now, spaceID, editionID, competitionID)
	goodRepo := coverageEditionRepository{edition: goodEdition}

	// Authority-denied branch.
	deniedPort, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{
		Authority: deniedOfflineAuthority{},
		Editions:  goodRepo,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deniedPort.ResolveOfflineCompetition(ctx, OrganiserOperationContext{
		ActorSubject: "user-1", SeriesSpace: spaceID, EditionID: editionID,
	}); err == nil {
		t.Fatal("expected error for denied authority")
	}

	// Missing edition branch (wrong edition ID).
	emptyRepo := coverageEditionRepository{edition: series.Edition{}} // no edition stored
	missingEditionPort, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{
		Authority: offlineAuthority{},
		Editions:  emptyRepo,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := missingEditionPort.ResolveOfflineCompetition(ctx, OrganiserOperationContext{
		ActorSubject: "user-1", SeriesSpace: spaceID, EditionID: editionID,
	}); err == nil {
		t.Fatal("expected error for missing edition")
	}

	// Empty context (missing ActorSubject) branch.
	goodPort, err := NewOfflineTournamentPort(OfflineTournamentPortConfig{
		Authority: offlineAuthority{},
		Editions:  goodRepo,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goodPort.ResolveOfflineCompetition(ctx, OrganiserOperationContext{
		ActorSubject: "", SeriesSpace: spaceID, EditionID: editionID,
	}); err == nil {
		t.Fatal("expected error for empty ActorSubject")
	}
}

// TestEnrollOrganiserEntryPersistsDisplayName asserts that after
// EnrollOrganiserEntry the stored Entry carries the typed DisplayName.
func TestEnrollOrganiserEntryPersistsDisplayName(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	_, err := f.app.EnrollOrganiserEntry(ctx, f.principal, f.slug, f.editionSlug, api4competios.EnrollOrganiserEntryCommand{
		IdempotencyKey: "enroll-alice",
		EntryID:        "alice-id",
		DisplayName:    "Alice",
	})
	if err != nil {
		t.Fatalf("EnrollOrganiserEntry: %v", err)
	}
	comp, err := f.competitions.GetCompetition(ctx, f.competitionID)
	if err != nil {
		t.Fatalf("GetCompetition: %v", err)
	}
	for _, entry := range comp.Entries {
		if string(entry.ID) == "alice-id" {
			if entry.DisplayName != "Alice" {
				t.Errorf("entry.DisplayName = %q, want %q", entry.DisplayName, "Alice")
			}
			return
		}
	}
	t.Fatal("entry alice-id not found in competition")
}
