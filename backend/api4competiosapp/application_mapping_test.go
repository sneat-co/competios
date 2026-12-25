package api4competiosapp

import (
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

// Public presentation maps only the safe, finite navigation vocabulary. This
// checks the web-facing projection rather than internal structs so a new field
// cannot accidentally make private facts or arbitrary routes visible.
func TestMapSeriesPreservesSafePublicPresentationAndDropsUnsafeNavigation(t *testing.T) {
	now := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	presentation := SeriesPresentation{
		Description: "Competition series", Rules: []string{"No spoilers"},
		CurrentEdition: &EditionPresentation{EditionSummary: EditionSummary{
			Slug: "season-one", CompetitionSlug: "cup-one", Title: "Season One", Revision: "v8", Status: "active",
			Dates: Dates{StartsAt: now, EndsAt: later}, Capacity: Capacity{Minimum: 2, Target: 8, Maximum: 8, Confirmed: 3}, Champion: "Champion",
		},
			Entrants:   []Entrant{{DisplayName: "Entry One", CreatorDisplayName: "Creator One", CommunityChampionDisplayName: "Champion"}},
			Qualifiers: []Qualifier{{CreatorDisplayName: "Creator One", Status: "qualified", SourceLabel: "Community bracket", CompetitionSlug: "cup-one", CommunityChampionDisplayName: "Champion"}},
			Fixtures: []Fixture{
				{Label: "Round one", Round: 1, Position: 1, Status: "ready", ParticipantDisplayNames: []string{"Creator One", "Creator Two"}, WinnerDisplayName: "", BattleTarget: &NavigationTarget{Kind: "battle", CompetitionSlug: "cup-one", BattleReference: "battle_1"}},
				{Label: "Unsafe fixture", BattleTarget: &NavigationTarget{Kind: "battle", CompetitionSlug: "cup-one", BattleReference: "not/a/reference"}},
			},
		},
		History: []EditionSummary{{Slug: "season-zero", CompetitionSlug: "cup-zero", Title: "Season Zero", Revision: "v7", Status: "completed", Dates: Dates{NotAnnounced: true}, Capacity: Capacity{Minimum: 2, Target: 4, Maximum: 4, Confirmed: 4}}},
		Actions: []Action{
			{Label: "Series", Target: NavigationTarget{Kind: "series", SeriesSlug: "creators-cup"}},
			{Label: "Rules", Target: NavigationTarget{Kind: "series-rules", SeriesSlug: "creators-cup"}},
			{Label: "Edition", Target: NavigationTarget{Kind: "edition", SeriesSlug: "creators-cup", EditionSlug: "season-one"}},
			{Label: "Application", Target: NavigationTarget{Kind: "creator-application", SeriesSlug: "creators-cup", EditionSlug: "season-one"}},
			{Label: "Qualifier", Target: NavigationTarget{Kind: "player-qualifier", SeriesSlug: "creators-cup", EditionSlug: "season-one"}},
			{Label: "Competition", Target: NavigationTarget{Kind: "competition", CompetitionSlug: "cup-one"}},
			{Label: "Notice", Target: NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "creators-cup", DocumentVersion: "privacy_v1"}},
			{Label: "Terms", Target: NavigationTarget{Kind: "edition-participation-requirements", SeriesSlug: "creators-cup", EditionSlug: "season-one", DocumentVersion: "terms_v1"}},
			{Label: "Battle", Target: NavigationTarget{Kind: "battle", CompetitionSlug: "cup-one", BattleReference: "battle_1"}},
			{Label: "Unsafe", Target: NavigationTarget{Kind: "edition", SeriesSlug: "creators-cup", EditionSlug: "not/a-slug"}},
		},
	}
	value := series.PublicSeriesProjection{
		Slug: "creators-cup", Name: "Creators Cup", EditorialRank: 2, Official: true,
		Creators: []series.PublicCreatorProjection{{
			DisplayName: "Creator One", AvatarURL: "https://cdn.example/avatar", CoarseRegion: "IE", Category: "Chess",
			Primary: series.Channel{Platform: "youtube", URL: "https://youtube.example/creator"}, Status: series.ApplicationApproved,
			Metrics: []series.PublicMetricProjection{
				{Type: series.MetricSubscribers, ExactValue: 1200, Source: series.MetricSourceCreatorReported, VerificationStatus: series.VerificationVerified, ReportedAt: now, VerifiedAt: now},
				{Type: series.MetricMonthlyViews, ExactValue: 5000, Source: series.MetricSourceCreatorReported, VerificationStatus: series.VerificationUnverified, ReportedAt: later},
			},
		}},
		Momentum: series.PublicMomentum{UniqueCreators: 1, ConfirmedCreators: 1, SubscribersFollowers: 1200, MonthlyViews: 5000, ByRegion: map[string]int{"IE": 1}, ByPlatform: map[string]int{"youtube": 1}, Receipt: series.AggregateReceipt{SourceVersion: 8, CountingRuleVersion: "consented-primary-channel-v1"}},
	}

	mapped := mapSeries(value, presentation, now)
	if mapped.CurrentEdition == nil || mapped.CurrentEdition.Dates.StartsAt != now.Format(time.RFC3339) || mapped.CurrentEdition.Dates.EndsAt != later.Format(time.RFC3339) || !mapped.History[0].Dates.NotAnnounced {
		t.Fatalf("edition dates were not safely mapped: %+v", mapped)
	}
	if mapped.History[0].Dates.StartsAt != "" || len(mapped.Actions) != 9 || mapped.Actions[8].Target.Kind != "battle" {
		t.Fatalf("safe navigation mapping = %+v", mapped.Actions)
	}
	if len(mapped.CurrentEdition.Fixtures) != 2 || mapped.CurrentEdition.Fixtures[0].BattleTarget == nil || mapped.CurrentEdition.Fixtures[0].BattleTarget.BattleReference != "battle_1" || mapped.CurrentEdition.Fixtures[1].BattleTarget != nil {
		t.Fatalf("fixture target projection = %+v", mapped.CurrentEdition.Fixtures)
	}
	if len(mapped.Creators) != 1 || len(mapped.Creators[0].Metrics) != 1 || mapped.Creators[0].Metrics[0].VerifiedAt != now.Format(time.RFC3339) || mapped.Momentum.Receipt.SourceRevision != "v8" {
		t.Fatalf("creator/momentum projection = %+v", mapped)
	}

	// All collection-valued fields are copied at the façade. Mutating a source
	// after projection must not mutate a response that is ready to serialize.
	presentation.Rules[0] = "mutated"
	presentation.CurrentEdition.Entrants[0].DisplayName = "mutated"
	value.Momentum.ByRegion["IE"] = 99
	if mapped.Rules[0] != "No spoilers" || mapped.CurrentEdition.Entrants[0].DisplayName != "Entry One" || mapped.Momentum.ByRegion["IE"] != 1 {
		t.Fatalf("public DTO aliases mutable source data: %+v", mapped)
	}
}

func TestApplicationErrorAndReviewStateMappingsRemainClosed(t *testing.T) {
	unknown := errors.New("temporary adapter failure")
	for _, test := range []struct {
		name string
		in   error
		want error
	}{
		{name: "series not found", in: series.ErrSeriesNotFound, want: api4competios.ErrNotFound},
		{name: "series unauthorized", in: series.ErrUnauthorized, want: api4competios.ErrUnauthorized},
		{name: "series conflict", in: series.ErrCommandConflict, want: api4competios.ErrConflict},
		{name: "series stale", in: series.ErrStaleVersion, want: api4competios.ErrStale},
		{name: "competition stale", in: competios.ErrCompetitionStaleVersion, want: api4competios.ErrStale},
		{name: "event stale", in: competios.ErrEventStaleVersion, want: api4competios.ErrStale},
		{name: "event mapping conflict", in: competios.ErrEventMappingConflict, want: api4competios.ErrConflict},
		{name: "competition conflict", in: competios.ErrCompetitionFull, want: api4competios.ErrConflict},
		{name: "invalid qualification", in: competios.ErrInvalidQualification, want: api4competios.ErrInvalid},
		{name: "missing port", in: series.ErrPortNotConfigured, want: api4competios.ErrInvalid},
		{name: "unknown is retained", in: unknown, want: unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := mapError(test.in); !errors.Is(got, test.want) {
				t.Fatalf("mapError(%v) = %v, want %v", test.in, got, test.want)
			}
		})
	}
	for _, state := range []series.ApplicationState{series.ApplicationUnderReview, series.ApplicationShortlisted, series.ApplicationApproved, series.ApplicationDeclined} {
		if got, ok := reviewState(string(state)); !ok || got != state {
			t.Fatalf("review state %q = (%q, %t)", state, got, ok)
		}
	}
	if state, ok := reviewState("submitted"); ok || state != "" {
		t.Fatalf("unreviewable state = (%q, %t)", state, ok)
	}
}
