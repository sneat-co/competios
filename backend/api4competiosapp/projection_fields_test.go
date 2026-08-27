package api4competiosapp

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// projectionTestNow is the fixed timestamp used by projection tests.
var projectionTestNow = time.Date(2026, 8, 13, 12, 0, 0, 0, time.UTC)

// rrAllowAll is a no-op EnrollmentAuthorizer that approves every enrollment.
type rrAllowAll struct{}

func (rrAllowAll) AuthorizeEnrollment(_ context.Context, _ competios.Competition, _ competios.Entry) error {
	return nil
}

// rrNoopAdj is a no-op AdjudicationAuthorizer.
type rrNoopAdj struct{}

func (rrNoopAdj) AuthorizeAdjudication(_ context.Context, _ competios.Competition, _ competios.Contest, _ competios.AdjudicationInput) error {
	return nil
}

// rrNoopRuleset is a no-op RulesetValidator.
type rrNoopRuleset struct{}

func (rrNoopRuleset) ValidateCompetition(_ context.Context, _ competios.RulesetRef) error {
	return nil
}
func (rrNoopRuleset) ValidateEntry(_ context.Context, _ competios.RulesetRef, _ competios.Entry) error {
	return nil
}
func (rrNoopRuleset) ValidateLineups(_ context.Context, _ competios.RulesetRef, _ competios.Contest, _ []competios.LineupSnapshot) error {
	return nil
}
func (rrNoopRuleset) ValidateResult(_ context.Context, _ competios.RulesetRef, _ competios.Contest, _ competios.OrderedResult) error {
	return nil
}

// rrNoopScheduling is a no-op SchedulingPort.
type rrNoopScheduling struct{}

func (rrNoopScheduling) CreateSchedulingRequest(_ context.Context, commandID string, _ competios.CompetitionID, _ competios.Contest, _, _, _ time.Time) (string, error) {
	return "sched-" + commandID, nil
}
func (rrNoopScheduling) AuthorizeScheduleConfirmation(_ context.Context, _ string, _ competios.CompetitionID, _ competios.Contest, _ time.Time) error {
	return nil
}

// rrNoopExecution is a no-op ExecutionProvider (participant-scheduled tournaments never use it).
type rrNoopExecution struct{}

func (rrNoopExecution) ProviderID() contract4competios.ProviderID { return "noop-provider" }
func (rrNoopExecution) AdapterID() contract4competios.AdapterID   { return "noop-adapter" }
func (rrNoopExecution) GameID() string                            { return "generic-game" }
func (rrNoopExecution) CallbackResource(_ contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{}
}
func (rrNoopExecution) IssueExecutionLaunchEnvelope(_ context.Context, _ contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	return contract4competios.ExecutionLaunchEnvelope{}, nil
}
func (rrNoopExecution) LaunchRawExecution(_ context.Context, _ contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	return contract4competios.ExecutionReceipt{}, nil
}

// newCompetiosService returns a minimal Service wired with no-op stubs.
// The repository is freshly allocated on each call.
func newCompetiosServiceForProjection(t *testing.T) (*competios.Service, *memoryrepo.Repository) {
	t.Helper()
	repo := memoryrepo.New()
	svc, err := competios.NewService(
		repo,
		rrAllowAll{},
		nil, // team authority — nil is allowed when no teams
		rrNoopAdj{},
		rrNoopRuleset{},
		rrNoopScheduling{},
		rrNoopExecution{},
	)
	if err != nil {
		t.Fatalf("NewService() = %v", err)
	}
	return svc, repo
}

// newLockedRoundRobinCompetitionForProjection builds a locked round-robin
// competition with n entries by going through the real service lifecycle
// (create → enroll × n → lockEnrollment). The resulting competition satisfies
// Validate() so it can be stored in a memory repository.
func newLockedRoundRobinCompetitionForProjection(t *testing.T, compID competios.CompetitionID, n int) *competios.Competition {
	t.Helper()
	ctx := context.Background()
	now := projectionTestNow
	svc, repo := newCompetiosServiceForProjection(t)

	_, _, err := svc.CreateCompetition(ctx, "create-"+string(compID), competios.NewCompetitionInput{
		ID:               compID,
		Name:             "RR Test " + string(compID),
		OwnerSpaceID:     "space",
		GameID:           "generic-game",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindRoundRobin},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateCompetition(%s) = %v", compID, err)
	}

	// Enroll n participants via the service.
	adminOrder := make([]competios.EntryID, n)
	for i := 0; i < n; i++ {
		entryID := competios.EntryID(fmt.Sprintf("%s-entry-%c", compID, rune('a'+i)))
		adminOrder[i] = entryID
		entry := competios.Entry{
			ID:            entryID,
			ParticipantID: competios.ParticipantID(fmt.Sprintf("p%c", rune('a'+i))),
			Kind:          competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{
				ActorUserID: "user",
				ActorRole:   "self",
				EvidenceID:  fmt.Sprintf("ev-%d", i),
				AcceptedAt:  now,
			},
		}
		if _, err := svc.Enroll(ctx, compID, fmt.Sprintf("enroll-%d-%s", i, compID), entry, now); err != nil {
			t.Fatalf("Enroll(%d) = %v", i, err)
		}
	}

	// Lock enrollment to build the round-robin stage.
	if _, err := svc.LockEnrollment(ctx, compID, "lock-"+string(compID), competios.SeedInput{
		Policy:      competios.SeedPolicyAdmin,
		AdminOrder:  adminOrder,
		ActorUserID: "organiser",
	}, now.Add(time.Minute)); err != nil {
		t.Fatalf("LockEnrollment(%s) = %v", compID, err)
	}

	// Retrieve the locked competition from the repository.
	locked, err := repo.Get(ctx, compID)
	if err != nil {
		t.Fatalf("repo.Get(%s) = %v", compID, err)
	}
	return locked
}

// TestScheduledAtPopulatedWhenConfirmed proves that mapFixtures carries the
// ScheduledAt pointer into the DTO when the internal Fixture has a non-nil
// value, and omits it (nil) when the pointer is nil (unscheduled contest).
func TestScheduledAtPopulatedWhenConfirmed(t *testing.T) {
	scheduledTime := time.Date(2026, 9, 1, 14, 0, 0, 0, time.UTC)

	scheduled := Fixture{
		Label:       "Round 1",
		Round:       1,
		Position:    1,
		Status:      "ready",
		ScheduledAt: &scheduledTime,
	}
	unscheduled := Fixture{
		Label:       "Round 2",
		Round:       1,
		Position:    2,
		Status:      "ready",
		ScheduledAt: nil,
	}

	dtos := mapFixtures([]Fixture{scheduled, unscheduled})
	if len(dtos) != 2 {
		t.Fatalf("mapFixtures() len = %d, want 2", len(dtos))
	}

	// Scheduled fixture must carry scheduledAt.
	if dtos[0].ScheduledAt == nil {
		t.Error("scheduled fixture: ScheduledAt is nil, want non-nil")
	} else if !dtos[0].ScheduledAt.Equal(scheduledTime) {
		t.Errorf("scheduled fixture: ScheduledAt = %v, want %v", dtos[0].ScheduledAt, scheduledTime)
	}

	// Unscheduled fixture must have nil scheduledAt (omitted in JSON).
	if dtos[1].ScheduledAt != nil {
		t.Errorf("unscheduled fixture: ScheduledAt = %v, want nil", dtos[1].ScheduledAt)
	}
}

// TestFormatFieldOnPublicCompetitionDTO proves that mapCompetition copies
// the Format string into the public DTO for each supported format kind.
func TestFormatFieldOnPublicCompetitionDTO(t *testing.T) {
	for _, kind := range []competios.FormatKind{
		competios.FormatKindFixedKnockout,
		competios.FormatKindByeCapableKnockoutV1,
		competios.FormatKindRoundRobin,
	} {
		t.Run(string(kind), func(t *testing.T) {
			presentation := CompetitionPresentation{
				Slug:   "cup",
				Format: string(kind),
			}
			dto := mapCompetition(presentation)
			if dto.Format != string(kind) {
				t.Errorf("mapCompetition().Format = %q, want %q", dto.Format, kind)
			}
		})
	}
}

// TestStandingsEmptyForKnockout confirms that the Standings field is nil/empty
// for a knockout competition presentation (bracket + champion already covers those).
func TestStandingsEmptyForKnockout(t *testing.T) {
	presentation := CompetitionPresentation{
		Slug:      "cup",
		Format:    string(competios.FormatKindFixedKnockout),
		Standings: nil,
	}
	dto := mapCompetition(presentation)
	if len(dto.Standings) != 0 {
		t.Errorf("knockout competition: Standings = %v, want empty", dto.Standings)
	}
}

// buildProjectionPresentation is a shared factory that wires the
// RepositoryPublicPresentation adapter for a series+competition pair.
func buildProjectionPresentation(
	t *testing.T,
	seriesSlug, editionSlug, compSlug string,
	comp *competios.Competition,
) *RepositoryPublicPresentation {
	t.Helper()
	ctx := context.Background()
	now := projectionTestNow

	seriesRepo := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}
	svc, err := series.NewService(
		seriesRepo, spaces,
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}},
		&seriestest.Editions{Capacity: 4},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Create(ctx, series.CallerContext{SubjectID: "organiser"},
		series.CreateSeriesCommand{
			CommandID: "create", SpaceID: "space", Slug: seriesSlug,
			Name: seriesSlug, Visibility: series.VisibilityPublic, ConfirmedCapacity: 4,
		}); err != nil {
		t.Fatal(err)
	}
	competitions := memoryrepo.New()
	if err = competitions.Create(ctx, comp); err != nil {
		t.Fatal(err)
	}
	edition := adapterEdition(now, "space", series.EditionID("ed-"+compSlug), editionSlug, "Season", comp.ID)
	store := adapterEditionStore{
		editions: map[series.EditionID]series.Edition{edition.ID: edition},
		slugs:    map[string]series.EditionID{edition.Slug: edition.ID},
	}
	pres, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{
		SeriesService: svc, Editions: store, Competitions: competitions,
		Series: []SeriesPresentationConfig{{
			Slug:               seriesSlug,
			Description:        seriesSlug + " description",
			CurrentEditionSlug: editionSlug,
			Competitions:       []CompetitionPresentationConfig{{Slug: compSlug, EditionSlug: editionSlug}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return pres
}

// TestStandingsPopulatedForRoundRobin verifies the full round-trip from the
// competition aggregate through the production presentation adapter produces a
// non-nil Standings slice for a round-robin competition with 3 entries.
func TestStandingsPopulatedForRoundRobin(t *testing.T) {
	ctx := context.Background()
	comp := newLockedRoundRobinCompetitionForProjection(t, "rr-cup", 3)
	pres := buildProjectionPresentation(t, "rrcc", "season-rr", "rr-cup", comp)

	compView, err := pres.CompetitionPresentation(ctx, "rr-cup")
	if err != nil {
		t.Fatalf("CompetitionPresentation() = %v", err)
	}

	// Format must match round-robin.
	if compView.Format != string(competios.FormatKindRoundRobin) {
		t.Errorf("Format = %q, want %q", compView.Format, competios.FormatKindRoundRobin)
	}

	// Standings must be non-nil for round-robin (even with no games played).
	if compView.Standings == nil {
		t.Fatal("Standings is nil for round-robin, want non-nil")
	}
	// 3 entries → 3 rows, all with 0 points (no games played yet).
	if len(compView.Standings) != 3 {
		t.Errorf("Standings len = %d, want 3", len(compView.Standings))
	}
	for _, row := range compView.Standings {
		if row.Points != 0 || row.Played != 0 {
			t.Errorf("pre-game row %q: Points=%d Played=%d, want 0 0", row.EntryID, row.Points, row.Played)
		}
	}

	// DTO mapping layer must also carry standings through.
	dto := mapCompetition(compView)
	if dto.Format != string(competios.FormatKindRoundRobin) {
		t.Errorf("dto.Format = %q, want round-robin", dto.Format)
	}
	if len(dto.Standings) != 3 {
		t.Errorf("dto.Standings len = %d, want 3", len(dto.Standings))
	}
}

// TestStandingsMatchComputeRoundRobinStandings verifies that the standings in
// the public competition presentation exactly match ComputeRoundRobinStandings,
// proving that the projection calls the existing function and does not
// re-implement standings math.
func TestStandingsMatchComputeRoundRobinStandings(t *testing.T) {
	ctx := context.Background()
	comp := newLockedRoundRobinCompetitionForProjection(t, "rr-cup-2", 3)

	// Compute reference standings directly from the same aggregate.
	want, err := comp.ComputeRoundRobinStandings()
	if err != nil {
		t.Fatalf("ComputeRoundRobinStandings() = %v", err)
	}

	// Use a distinct copy of the competition in a fresh memory repo to ensure
	// the presentation adapter reads from the repository rather than the
	// aggregate directly.
	pres := buildProjectionPresentation(t, "rr2", "season-rr2", "rr-cup-2", comp)
	compView, err := pres.CompetitionPresentation(ctx, "rr-cup-2")
	if err != nil {
		t.Fatalf("CompetitionPresentation() = %v", err)
	}

	if len(compView.Standings) != len(want.Rows) {
		t.Fatalf("Standings len = %d, want %d", len(compView.Standings), len(want.Rows))
	}
	for i, row := range compView.Standings {
		wantRow := want.Rows[i]
		if row.EntryID != string(wantRow.EntryID) || row.Rank != wantRow.Rank ||
			row.Points != wantRow.Points || row.Wins != wantRow.Wins ||
			row.Draws != wantRow.Draws || row.Losses != wantRow.Losses ||
			row.Played != wantRow.Played {
			t.Errorf("Standings[%d] = %+v, want %+v", i, row, wantRow)
		}
	}
}

// TestFormatFieldKnockoutInDTO proves a knockout competition carries its
// format string in the public DTO and has no standings.
func TestFormatFieldKnockoutInDTO(t *testing.T) {
	ctx := context.Background()
	now := projectionTestNow

	koComp, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID: "ko-cup", Name: "KO Cup", OwnerSpaceID: "space",
		GameID: "generic-game", RulesetVersion: "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	pres := buildProjectionPresentation(t, "ko-series", "season-ko", "ko-cup", koComp)
	compView, err := pres.CompetitionPresentation(ctx, "ko-cup")
	if err != nil {
		t.Fatalf("CompetitionPresentation() = %v", err)
	}

	if compView.Format != string(competios.FormatKindFixedKnockout) {
		t.Errorf("Format = %q, want %q", compView.Format, competios.FormatKindFixedKnockout)
	}
	// Knockout must have no standings.
	if len(compView.Standings) != 0 {
		t.Errorf("knockout Standings = %v, want empty", compView.Standings)
	}

	dto := mapCompetition(compView)
	if dto.Format != string(competios.FormatKindFixedKnockout) {
		t.Errorf("dto.Format = %q, want fixed-knockout", dto.Format)
	}
	if len(dto.Standings) != 0 {
		t.Errorf("knockout dto.Standings = %v, want empty", dto.Standings)
	}
}

// TestPublicStandingRowDTOFieldNames verifies that the exported
// PublicStandingRowDTO carries the fields the web contracts.ts must mirror.
func TestPublicStandingRowDTOFieldNames(t *testing.T) {
	row := api4competios.PublicStandingRowDTO{
		EntryID: "entry-1",
		Rank:    1,
		Points:  9,
		Wins:    3,
		Draws:   0,
		Losses:  0,
		Played:  3,
	}
	if row.EntryID != "entry-1" || row.Points != 9 || row.Rank != 1 || row.Wins != 3 || row.Played != 3 {
		t.Fatalf("PublicStandingRowDTO field access broken: %+v", row)
	}
}
