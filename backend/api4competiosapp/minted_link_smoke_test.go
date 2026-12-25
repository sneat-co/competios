package api4competiosapp

// minted_link_smoke_test.go is the end-to-end regression guard for the
// offline-tournament public projection. It proves that the display names,
// scheduled start times, winner names, and champion written through the domain
// Service are correctly reflected in the production RepositoryPublicPresentation
// adapter — for both knockout and round-robin formats.
//
// It fails against pre-fix code because:
//   - pre-fix: Entry has no DisplayName → names are empty / fall back to IDs
//   - pre-fix: competitionPresentation never calls buildCompetitionProjection →
//     Entrants/Fixtures/Champion are always empty
//   - pre-fix: ScheduledAt is never set in the projection

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

// smokeTestNow is the fixed clock for the smoke tests.
var smokeTestNow = time.Date(2026, 8, 14, 9, 0, 0, 0, time.UTC)

// smokeSeries constants shared by both sub-tests.
const (
	smokeSeriesSlug  = "smoke-series"
	smokeEditionSlug = "smoke-season"
	smokeSpaceID     = series.SpaceID("smoke-space")
)

// buildSmokePresentation wires RepositoryPublicPresentation over the SAME
// memoryrepo.Repository that the service mutated, so the adapter reads
// exactly the state the service wrote.
func buildSmokePresentation(
	t *testing.T,
	repo *memoryrepo.Repository,
	compID competios.CompetitionID,
	compSlug string,
) *RepositoryPublicPresentation {
	t.Helper()
	ctx := context.Background()
	now := smokeTestNow

	seriesRepo := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{smokeSpaceID: true}}
	svc, err := series.NewService(
		seriesRepo, spaces,
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{smokeSpaceID: true}},
		&seriestest.Editions{Capacity: 8},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Create(ctx, series.CallerContext{SubjectID: "organiser"},
		series.CreateSeriesCommand{
			CommandID: series.CommandID("create-" + compSlug), SpaceID: smokeSpaceID,
			Slug: smokeSeriesSlug, Name: "Smoke Series",
			Visibility: series.VisibilityPublic, ConfirmedCapacity: 8,
		}); err != nil {
		t.Fatal(err)
	}

	editionID := series.EditionID("ed-" + compSlug)
	edition := adapterEdition(now, smokeSpaceID, editionID, smokeEditionSlug, "Smoke Season", compID)
	store := adapterEditionStore{
		editions: map[series.EditionID]series.Edition{edition.ID: edition},
		slugs:    map[string]series.EditionID{edition.Slug: edition.ID},
	}

	pres, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{
		SeriesService: svc,
		Editions:      store,
		Competitions:  repo,
		Series: []SeriesPresentationConfig{{
			Slug:               smokeSeriesSlug,
			Description:        "smoke description",
			CurrentEditionSlug: smokeEditionSlug,
			Competitions:       []CompetitionPresentationConfig{{Slug: compSlug, EditionSlug: smokeEditionSlug}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return pres
}

// newSmokeService creates a competios.Service backed by the provided shared repo.
func newSmokeService(t *testing.T, repo *memoryrepo.Repository) *competios.Service {
	t.Helper()
	ports := &coverageOrganiserPorts{}
	svc, err := competios.NewService(repo, ports, ports, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// TestMintedLinkSmokeKnockout drives a 2-player knockout through the full
// lifecycle and asserts the production projection carries names, schedule, and
// champion.
func TestMintedLinkSmokeKnockout(t *testing.T) {
	ctx := context.Background()
	now := smokeTestNow
	repo := memoryrepo.New()
	svc := newSmokeService(t, repo)

	compID := competios.CompetitionID("smoke-ko")
	compSlug := "smoke-ko"

	ports := &coverageOrganiserPorts{}
	if _, _, err := svc.CreateCompetition(ctx, "create-smoke-ko", competios.NewCompetitionInput{
		ID:               compID,
		Name:             "Smoke KO Cup",
		OwnerSpaceID:     competios.SpaceID(smokeSpaceID),
		GameID:           ports.GameID(),
		RulesetVersion:   "rules-v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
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

	// Enroll Alice and Bob with real display names.
	for _, p := range []struct{ id, name string }{{"alice", "Alice"}, {"bob", "Bob"}} {
		entry := competios.Entry{
			ID:                competios.EntryID(p.id),
			ParticipantID:     competios.ParticipantID(p.id),
			Kind:              competios.ParticipantKindPerson,
			DisplayName:       p.name,
			PublicDisplayName: true,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "organiser", ActorRole: "organiser",
				EvidenceID: "ev-" + p.id, AcceptedAt: now,
			},
		}
		if _, err := svc.Enroll(ctx, compID, "enroll-"+p.id, entry, now); err != nil {
			t.Fatalf("Enroll %s: %v", p.id, err)
		}
	}

	// Lock enrollment.
	if _, err := svc.LockEnrollment(ctx, compID, "lock-1",
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  []competios.EntryID{"alice", "bob"},
			ActorUserID: "organiser",
		}, now); err != nil {
		t.Fatalf("LockEnrollment: %v", err)
	}

	// Get the contest ID.
	comp, err := svc.GetCompetition(ctx, compID)
	if err != nil || len(comp.Stages) == 0 || len(comp.Stages[0].Contests) == 0 {
		t.Fatalf("no contests after lock: %v", err)
	}
	contestID := comp.Stages[0].Contests[0].ID

	// Schedule and confirm.
	startsAt := now.Add(24 * time.Hour)
	windowStart := startsAt
	windowEnd := windowStart.Add(2 * time.Hour)
	deadline := windowStart.Add(time.Hour)
	if _, err := svc.RequestScheduling(ctx, compID, "sched-req", contestID, windowStart, windowEnd, deadline, now); err != nil {
		t.Fatalf("RequestScheduling: %v", err)
	}
	confirmedAt := windowStart.Add(30 * time.Minute)
	if _, err := svc.ConfirmSchedule(ctx, compID, "sched-confirm", contestID, confirmedAt, now); err != nil {
		t.Fatalf("ConfirmSchedule: %v", err)
	}

	// Record Alice winning.
	if _, err := svc.RecordOrganiserResult(ctx, compID, "result-1",
		competios.OrganiserContestResult{
			ID:          "res-1",
			ContestID:   contestID,
			ActorUserID: "organiser",
			Placements: []competios.Placement{
				{EntryID: "alice", Rank: 1, Status: competios.PlacementStatusFinished},
				{EntryID: "bob", Rank: 2, Status: competios.PlacementStatusFinished},
			},
			RecordedAt: now,
		}, now); err != nil {
		t.Fatalf("RecordOrganiserResult: %v", err)
	}

	// Assert via the production presentation adapter.
	pres := buildSmokePresentation(t, repo, compID, compSlug)
	compView, err := pres.CompetitionPresentation(ctx, compSlug)
	if err != nil {
		t.Fatalf("CompetitionPresentation: %v", err)
	}

	// --- Assertions that fail against pre-fix code ---

	// 1. Entrants must contain typed names (fails pre-fix: Entrants was always empty).
	if len(compView.Entrants) == 0 {
		t.Fatal("Entrants is empty — projection not populating entrants (pre-fix regression)")
	}
	found := map[string]bool{}
	for _, e := range compView.Entrants {
		found[e.DisplayName] = true
	}
	if !found["Alice"] || !found["Bob"] {
		t.Errorf("Entrants %+v missing Alice or Bob", compView.Entrants)
	}

	// 2. Fixtures must be populated and carry the confirmed ScheduledAt.
	if len(compView.Fixtures) == 0 {
		t.Fatal("Fixtures is empty — projection not populating fixtures (pre-fix regression)")
	}
	var scheduledFixture *Fixture
	for i := range compView.Fixtures {
		if compView.Fixtures[i].ScheduledAt != nil {
			scheduledFixture = &compView.Fixtures[i]
			break
		}
	}
	if scheduledFixture == nil {
		t.Fatal("no fixture with ScheduledAt set (pre-fix regression: ScheduledAt was never populated)")
	}
	if !scheduledFixture.ScheduledAt.Equal(confirmedAt) {
		t.Errorf("ScheduledAt = %v, want %v", scheduledFixture.ScheduledAt, confirmedAt)
	}
	if scheduledFixture.WinnerDisplayName != "Alice" {
		t.Errorf("WinnerDisplayName = %q, want %q", scheduledFixture.WinnerDisplayName, "Alice")
	}

	// 3. Champion must be the final winner's typed name.
	if compView.Champion != "Alice" {
		t.Errorf("Champion = %q, want %q", compView.Champion, "Alice")
	}

	// 4. Status must be completed.
	if compView.Status != string(competios.CompetitionStatusCompleted) {
		t.Errorf("Status = %q, want %q", compView.Status, competios.CompetitionStatusCompleted)
	}

	// Also verify via the edition route.
	editionView, err := pres.EditionPresentation(ctx, smokeSpaceID, series.EditionID("ed-"+compSlug), smokeEditionSlug)
	if err != nil {
		t.Fatalf("EditionPresentation: %v", err)
	}
	if len(editionView.Entrants) == 0 {
		t.Fatal("edition route: Entrants is empty")
	}
	if editionView.Champion != "Alice" {
		t.Errorf("edition route: Champion = %q, want %q", editionView.Champion, "Alice")
	}
}

// TestMintedLinkSmokeRoundRobin drives a 3-player round-robin all the way through
// enroll → lock → schedule/confirm/record EVERY contest, then asserts the
// production projection reflects the recorded outcome: typed DisplayNames in the
// entrant list and standings, non-zero points for the winner, and a champion on
// completion. Alice wins every match she plays, so she is the deterministic
// champion.
//
// Recording round-robin results incrementally depends on the multi-contest
// final-stage fix in validateStoredResultOutcome; the domain-level regression
// guard is TestRoundRobinIncrementalResultRecording.
func TestMintedLinkSmokeRoundRobin(t *testing.T) {
	ctx := context.Background()
	now := smokeTestNow
	repo := memoryrepo.New()
	svc := newSmokeService(t, repo)

	compID := competios.CompetitionID("smoke-rr")
	compSlug := "smoke-rr"

	ports := &coverageOrganiserPorts{}
	if _, _, err := svc.CreateCompetition(ctx, "create-smoke-rr", competios.NewCompetitionInput{
		ID:               compID,
		Name:             "Smoke RR Cup",
		OwnerSpaceID:     competios.SpaceID(smokeSpaceID),
		GameID:           ports.GameID(),
		RulesetVersion:   "rules-v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindRoundRobin},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// Enroll Alice, Bob, Carol with real typed display names.
	players := []struct{ id, name string }{
		{"alice", "Alice"},
		{"bob", "Bob"},
		{"carol", "Carol"},
	}
	for _, p := range players {
		entry := competios.Entry{
			ID:                competios.EntryID(p.id),
			ParticipantID:     competios.ParticipantID(p.id),
			Kind:              competios.ParticipantKindPerson,
			DisplayName:       p.name,
			PublicDisplayName: true,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "organiser", ActorRole: "organiser",
				EvidenceID: "ev-" + p.id, AcceptedAt: now,
			},
		}
		if _, err := svc.Enroll(ctx, compID, "enroll-"+p.id, entry, now); err != nil {
			t.Fatalf("Enroll %s: %v", p.id, err)
		}
	}

	// Lock enrollment.
	adminOrder := make([]competios.EntryID, len(players))
	for i, p := range players {
		adminOrder[i] = competios.EntryID(p.id)
	}
	if _, err := svc.LockEnrollment(ctx, compID, "lock-rr",
		competios.SeedInput{
			Policy:      competios.SeedPolicyAdmin,
			AdminOrder:  adminOrder,
			ActorUserID: "organiser",
		}, now); err != nil {
		t.Fatalf("LockEnrollment: %v", err)
	}

	// Schedule, confirm, and record EVERY round-robin contest through the
	// Service — the full production path. Alice wins every match she plays.
	comp, err := svc.GetCompetition(ctx, compID)
	if err != nil || len(comp.Stages) == 0 {
		t.Fatalf("no stages after lock: %v", err)
	}
	stage := comp.Stages[len(comp.Stages)-1]
	if len(stage.Contests) <= 1 {
		t.Fatalf("round-robin must have a multi-contest final stage; got %d", len(stage.Contests))
	}
	for i, contest := range stage.Contests {
		suffix := fmt.Sprintf("-%d", i)
		windowStart := now.Add(time.Duration(24+i*3) * time.Hour)
		windowEnd := windowStart.Add(2 * time.Hour)
		deadline := windowStart.Add(time.Hour)
		if _, err := svc.RequestScheduling(ctx, compID, "sched-req"+suffix, contest.ID, windowStart, windowEnd, deadline, now); err != nil {
			t.Fatalf("RequestScheduling %d: %v", i, err)
		}
		confirmedAt := windowStart.Add(30 * time.Minute)
		if _, err := svc.ConfirmSchedule(ctx, compID, "sched-confirm"+suffix, contest.ID, confirmedAt, now); err != nil {
			t.Fatalf("ConfirmSchedule %d: %v", i, err)
		}
		// Alice wins whenever she is a participant; otherwise slot 0 wins.
		winner, loser := contest.Slots[0].EntryID, contest.Slots[1].EntryID
		if loser == "alice" {
			winner, loser = loser, winner
		}
		if _, err := svc.RecordOrganiserResult(ctx, compID, "result"+suffix,
			competios.OrganiserContestResult{
				ID:          competios.OrganiserResultID("res" + suffix),
				ContestID:   contest.ID,
				ActorUserID: "organiser",
				Placements: []competios.Placement{
					{EntryID: winner, Rank: 1, Status: competios.PlacementStatusFinished},
					{EntryID: loser, Rank: 2, Status: competios.PlacementStatusFinished},
				},
				RecordedAt: now,
			}, now); err != nil {
			t.Fatalf("RecordOrganiserResult %d (contest %s): %v", i, contest.ID, err)
		}
	}

	// Assert via the production presentation adapter — recorded state.
	pres := buildSmokePresentation(t, repo, compID, compSlug)
	compView, err := pres.CompetitionPresentation(ctx, compSlug)
	if err != nil {
		t.Fatalf("CompetitionPresentation: %v", err)
	}

	// Standings: 3 rows, all with typed DisplayNames, and points must have
	// accrued (fails pre-fix on both the DisplayName field and — now — because
	// results could not be recorded at all).
	if len(compView.Standings) != 3 {
		t.Fatalf("Standings rows = %d, want 3", len(compView.Standings))
	}
	var alicePoints, maxPoints int
	standingNames := make(map[string]bool)
	for _, row := range compView.Standings {
		if row.DisplayName == "" {
			t.Errorf("standing row EntryID=%q has empty DisplayName", row.EntryID)
		}
		standingNames[row.DisplayName] = true
		if row.Points > maxPoints {
			maxPoints = row.Points
		}
		if row.DisplayName == "Alice" {
			alicePoints = row.Points
		}
	}
	if maxPoints == 0 {
		t.Fatal("no points accrued after recording every round-robin result")
	}
	if alicePoints != maxPoints {
		t.Errorf("Alice should top the table: alicePoints=%d, maxPoints=%d", alicePoints, maxPoints)
	}
	for _, p := range players {
		if !standingNames[p.name] {
			t.Errorf("standings missing DisplayName %q", p.name)
		}
	}

	// Completion + champion (round-robin champion = standings leader).
	if compView.Status != string(competios.CompetitionStatusCompleted) {
		t.Errorf("Status = %q, want completed", compView.Status)
	}
	if compView.Champion != "Alice" {
		t.Errorf("Champion = %q, want Alice", compView.Champion)
	}

	// Entrants must carry typed names.
	if len(compView.Entrants) == 0 {
		t.Fatal("Entrants is empty for round-robin")
	}
	entrantNames := make(map[string]bool)
	for _, e := range compView.Entrants {
		entrantNames[e.DisplayName] = true
	}
	for _, p := range players {
		if !entrantNames[p.name] {
			t.Errorf("Entrants missing %q", p.name)
		}
	}
}
