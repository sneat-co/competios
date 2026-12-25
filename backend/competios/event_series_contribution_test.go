package competios

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// seriesResults is a completed Event with one Tournament whose three contests
// count, were voided and lost their result.
func seriesResults() (*Event, []TournamentWorkspace) {
	event := validDraftEvent()
	tournament := validDraftTournament(event)
	competition := &Competition{ID: tournament.CompetitionID, Version: 7, Status: CompetitionStatusCompleted, CompletedAt: testNow,
		Entries: []Entry{{ID: "a", ParticipantID: "ada"}, {ID: "b", ParticipantID: "bob"}, {ID: "c", ParticipantID: "cy"}}}
	played := func(id ContestID, status ContestStatus) Contest {
		return Contest{ID: id, Status: status, Revision: 2, EffectiveResultID: "r2", Results: []OrderedResult{
			{ID: "r1", Placements: []Placement{{EntryID: "b", Rank: 1, Status: PlacementStatusFinished}}},
			{ID: "r2", Placements: []Placement{{EntryID: "c", Rank: 2, Status: PlacementStatusFinished},
				{EntryID: "a", Rank: 1, Status: PlacementStatusFinished}, {EntryID: "b", Rank: 3, Status: PlacementStatusFinished}}}}}
	}
	lost := played("m2", ContestStatusCompleted)
	lost.EffectiveResultID = "r9"
	competition.Stages = []Stage{{Contests: []Contest{played("m3", ContestStatusCompleted), played("m1", ContestStatusCompleted), played("m0", ContestStatusVoided), lost}}}
	return event, []TournamentWorkspace{{Tournament: *tournament, Competition: competition}}
}

func TestSeriesContributionCountsEffectiveResults(t *testing.T) {
	t.Parallel()
	event, tournaments := seriesResults()
	policy, err := ResolveSeriesScoringPolicy(SeriesScoringPolicyPlacement31, 1)
	if err != nil {
		t.Fatal(err)
	}
	contribution, err := DeriveSeriesContribution(policy, event, tournaments, SeriesTotalsSeededFirstEdition)
	if err != nil {
		t.Fatal(err)
	}
	if want := []SeriesParticipantTotal{{"ada", 6}, {"cy", 2}}; !slices.Equal(contribution.Delta, want) {
		t.Errorf("delta = %+v, want %+v", contribution.Delta, want)
	}
	if len(contribution.Sources) != 2 || contribution.Sources[0].ContestID != "m1" || contribution.Sources[1].ContestID != "m3" ||
		contribution.Sources[0].ResultID != "r2" || contribution.Sources[0].CompetitionVersion != 7 {
		t.Errorf("sources = %+v", contribution.Sources)
	}
	if err = ValidateSeriesContribution(contribution); err != nil {
		t.Error(err)
	}

	totals, err := ApplySeriesContribution([]SeriesParticipantTotal{{"ada", 1}, {"bob", 4}, {"cy", -2}}, contribution)
	if want := []SeriesParticipantTotal{{"ada", 7}, {"bob", 4}}; err != nil || !slices.Equal(totals, want) {
		t.Errorf("seeded totals = %+v, %v, want %+v", totals, err, want)
	}
	contribution.Disposition = SeriesTotalsExcludedHistorical
	observed := []SeriesParticipantTotal{{"ada", 1}}
	if totals, err = ApplySeriesContribution(observed, contribution); err != nil || !slices.Equal(totals, observed) {
		t.Errorf("excluded totals = %+v, %v, want %+v", totals, err, observed)
	}
	contribution.Disposition = "maybe"
	if totals, err = ApplySeriesContribution(observed, contribution); !errors.Is(err, ErrInvalidSeriesRecord) || totals != nil {
		t.Errorf("totals of an unknown disposition = %+v, %v", totals, err)
	}
	crowd := SeriesContribution{Disposition: SeriesTotalsSeededFirstEdition}
	for index := range maxSeriesTotalParticipants + 1 {
		crowd.Delta = append(crowd.Delta, SeriesParticipantTotal{ParticipantID(fmt.Sprint(index)), 1})
	}
	if totals, err = ApplySeriesContribution(nil, crowd); !errors.Is(err, ErrInvalidSeriesRecord) || totals != nil {
		t.Errorf("totals of a crowd = %d, %v", len(totals), err)
	}
}

func TestSeriesContributionsAreRefused(t *testing.T) {
	t.Parallel()
	winner := SeriesScoringPolicy{PolicyID: "winner", Version: 1, PlacementPoints: []int64{1}}
	for name, test := range map[string]struct {
		points      int64
		disposition SeriesTotalsDisposition
		change      func(*Competition)
		want        error
	}{
		"unknown disposition": {points: 1, want: ErrInvalidSeriesCommand},
		"negative points":     {points: -1, disposition: SeriesTotalsSeededFirstEdition, want: ErrInvalidSeriesScoringPolicy},
		"endless points":      {points: maxSeriesScoringPointsPerResult + 1, disposition: SeriesTotalsSeededFirstEdition, want: ErrInvalidSeriesScoringPolicy},
		"other Competition":   {points: 1, disposition: SeriesTotalsSeededFirstEdition, change: func(c *Competition) { c.ID = "cmp-other" }, want: ErrEventMappingConflict},
		"unknown Entry":       {points: 1, disposition: SeriesTotalsSeededFirstEdition, change: func(c *Competition) { c.Entries = c.Entries[1:] }, want: ErrInvalidResult},
		"endless contests": {points: 1, disposition: SeriesTotalsSeededFirstEdition, change: func(c *Competition) {
			c.Stages[0].Contests = slices.Repeat(c.Stages[0].Contests[:1], maxSeriesContributionSources+1)
		}, want: ErrInvalidSeriesRecord},
	} {
		event, tournaments := seriesResults()
		if test.change != nil {
			test.change(tournaments[0].Competition)
		}
		winner.PlacementPoints = []int64{test.points}
		if contribution, err := DeriveSeriesContribution(winner, event, tournaments, test.disposition); !errors.Is(err, test.want) || contribution.EventID != "" {
			t.Errorf("%s: %+v, %v, want %v", name, contribution, err, test.want)
		}
	}
}

func TestOnlyFinishedEventsBecomeEditions(t *testing.T) {
	t.Parallel()
	event, tournaments := seriesResults()
	if err := ValidateEventIsTerminallyCompleted(event, tournaments); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(*Competition)
		want   error
	}{
		"other Competition":   {func(c *Competition) { c.ID = "cmp-other" }, ErrEventMappingConflict},
		"cancelled":           {func(c *Competition) { c.CancelledAt = testNow }, ErrSeriesEventNotTerminal},
		"contest not played":  {func(c *Competition) { c.Stages[0].Contests[0].Status = ContestStatusPending }, ErrSeriesEventNotTerminal},
		"contest still bound": {func(c *Competition) { c.Stages[0].Contests[0].PendingScheduling = &PendingSchedulingRequest{} }, ErrSeriesEventNotTerminal},
	} {
		event, tournaments := seriesResults()
		test.change(tournaments[0].Competition)
		if err := ValidateEventIsTerminallyCompleted(event, tournaments); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	if err := ValidateEventIsTerminallyCompleted(event, nil); !errors.Is(err, ErrSeriesEventNotTerminal) {
		t.Errorf("without Tournaments: %v", err)
	}
}

func TestSeriesPathsOfNothing(t *testing.T) {
	t.Parallel()
	var series *EventSeries
	if series.CanonicalPath() != "" || series.HasEdition("evt-1") || SeriesCanonicalPath("Summer Cup") != "" || (&Event{}).RouteSegments() != nil {
		t.Error("a missing Series or an invalid slug has a path")
	}
	if got := (&EventSeries{Slug: "summer-cup"}).CanonicalPath(); got != "/events/summer-cup" {
		t.Errorf("Series path = %q", got)
	}
}
