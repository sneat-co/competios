package api4competiosapp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

func seriesApplicationWorkspace(t *testing.T) competios.SeriesWorkspace {
	t.Helper()
	policy, err := competios.ResolveSeriesScoringPolicy(competios.SeriesScoringPolicyPlacement31, 1)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := policy.Ref()
	if err != nil {
		t.Fatal(err)
	}
	series := competios.EventSeries{SeriesSpaceID: "srs-summer", OwnerSpaceID: "space-1", Slug: "summer-cup",
		Name: "Summer Cup", Visibility: competios.VisibilityPublic, ScoringPolicy: reference,
		Totals:  []competios.SeriesParticipantTotal{{ParticipantID: "participant-ada", Points: 3}},
		Version: 1, EditionEventIDs: []competios.EventID{"evt-summer"},
		CreatedAt: eventApplicationNow, UpdatedAt: eventApplicationNow}
	if err = competios.ValidateEventSeries(&series); err != nil {
		t.Fatal(err)
	}
	edition := competios.SeriesEditionAttachment{SeriesSpaceID: series.SeriesSpaceID, SeriesSlug: series.Slug,
		SeriesVersion: 1, EventID: "evt-summer", CanonicalPath: "/events/summer-cup/2026",
		SupersededPath: "/events/summer-games",
		Season:         &competios.EventSeason{Key: "2026", Label: "2026", PathSegments: []string{"2026"}},
		Contribution:   competios.SeriesContribution{EventID: "evt-summer", Disposition: competios.SeriesTotalsSeededFirstEdition}}
	return competios.SeriesWorkspace{Series: series, Editions: []competios.SeriesEditionAttachment{edition}}
}

// TestSeriesProjectionsKeepIdentityAndTotalsOnTheOrganiserSide proves the two
// Series projections separate cleanly: the anonymous page indexes the editions,
// while the Series Space, the Event behind each edition and the totals keyed by
// durable participant identity stay on the organiser desk.
func TestSeriesProjectionsKeepIdentityAndTotalsOnTheOrganiserSide(t *testing.T) {
	workspace := seriesApplicationWorkspace(t)
	public, err := mapPublicEventSeries(workspace)
	if err != nil || public.CanonicalPath != "/events/summer-cup" || len(public.Editions) != 1 ||
		public.Editions[0].CanonicalPath != "/events/summer-cup/2026" ||
		public.Editions[0].SupersededPath != "/events/summer-games" ||
		public.Editions[0].SeasonKey != "2026" || len(public.Editions[0].PathSegments) != 1 {
		t.Fatalf("public Series projection = (%+v, %v)", public, err)
	}
	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"seriesSpaceID", `"eventID"`, "participantID", "spaceID", "standings", "receipt"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("public Series projection leaks %q: %s", forbidden, encoded)
		}
	}
	manage, err := mapManageEventSeries(workspace)
	if err != nil || manage.SeriesSpaceID != "srs-summer" || manage.SpaceID != "space-1" ||
		len(manage.Editions) != 1 || manage.Editions[0].EventID != "evt-summer" ||
		len(manage.Standings) != 1 || manage.Standings[0].ParticipantID != "participant-ada" ||
		manage.Standings[0].Points != 3 {
		t.Fatalf("manage Series projection = (%+v, %v)", manage, err)
	}
	// The bound policy travels as a reference on both sides: it was chosen once
	// and there is nothing here that could reselect it.
	if public.ScoringPolicy.PolicyID != "placement-3-1" || manage.ScoringPolicy != public.ScoringPolicy {
		t.Fatalf("scoring policy reference = %+v / %+v", public.ScoringPolicy, manage.ScoringPolicy)
	}
}

// TestSeriesEditionInputIsTheOrganisersOwnChoice proves the boundary carries
// the season-or-segments choice through without inventing either side. The
// choice is committed forever, so a defaulted one would be permanent.
func TestSeriesEditionInputIsTheOrganisersOwnChoice(t *testing.T) {
	seasonal := mapSeriesEditionInput(api4competios.SeriesEditionRouteInput{SeasonKey: "2026",
		SeasonLabel: "Season 2026", PathSegments: []string{"2026", "spring"}})
	if seasonal.Season == nil || seasonal.Season.Key != "2026" || seasonal.Season.Label != "Season 2026" ||
		len(seasonal.Season.PathSegments) != 2 || len(seasonal.PathSegments) != 0 {
		t.Fatalf("seasonal edition input = %+v", seasonal)
	}
	plain := mapSeriesEditionInput(api4competios.SeriesEditionRouteInput{PathSegments: []string{"2025"}})
	if plain.Season != nil || len(plain.PathSegments) != 1 || plain.PathSegments[0] != "2025" {
		t.Fatalf("non-seasonal edition input = %+v", plain)
	}
	// An unstated choice stays unstated all the way to the domain, which
	// refuses it rather than guessing an address nobody can change later.
	empty := mapSeriesEditionInput(api4competios.SeriesEditionRouteInput{})
	if empty.Season != nil || len(empty.PathSegments) != 0 {
		t.Fatalf("unstated edition input = %+v", empty)
	}
}
