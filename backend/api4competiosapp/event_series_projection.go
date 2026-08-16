package api4competiosapp

import (
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

// mapPublicEventSeries projects the anonymous Series page: who it is, what it
// scores by and where its editions live. It carries no Series Space, Event or
// participant identity, and no totals — a total is keyed by a durable
// participant identity, and this page has no display name to show one under.
func mapPublicEventSeries(value competios.SeriesWorkspace) (api4competios.EventSeriesDTO, error) {
	series := value.Series
	if competios.ValidateEventSeries(&series) != nil {
		return api4competios.EventSeriesDTO{}, api4competios.ErrInvalid
	}
	result := api4competios.EventSeriesDTO{Slug: series.Slug, CanonicalPath: series.CanonicalPath(),
		Name: series.Name, Status: string(series.Visibility), Version: series.Version,
		ScoringPolicy: api4competios.SeriesScoringPolicyRefDTO{PolicyID: string(series.ScoringPolicy.PolicyID),
			Version: series.ScoringPolicy.Version},
		Editions: make([]api4competios.SeriesEditionDTO, len(value.Editions))}
	for index, edition := range value.Editions {
		mapped, err := mapSeriesEdition(edition)
		if err != nil {
			return api4competios.EventSeriesDTO{}, err
		}
		result.Editions[index] = mapped
	}
	return result, nil
}

// mapManageEventSeries adds exactly the identities an organiser command
// requires: the Series Space that keys the Series, its owning Space and each
// edition's Event. The standings are the Series's own exact integer totals.
func mapManageEventSeries(value competios.SeriesWorkspace) (api4competios.EventSeriesManageDTO, error) {
	public, err := mapPublicEventSeries(value)
	if err != nil {
		return api4competios.EventSeriesManageDTO{}, err
	}
	result := api4competios.EventSeriesManageDTO{Slug: public.Slug, CanonicalPath: public.CanonicalPath,
		Name: public.Name, Status: public.Status, Version: public.Version,
		SeriesSpaceID: string(value.Series.SeriesSpaceID), SpaceID: string(value.Series.OwnerSpaceID),
		ScoringPolicy: public.ScoringPolicy,
		Editions:      make([]api4competios.SeriesEditionManageDTO, len(value.Editions)),
		Standings:     make([]api4competios.SeriesStandingDTO, len(value.Series.Totals))}
	for index, edition := range value.Editions {
		result.Editions[index] = api4competios.SeriesEditionManageDTO{SeriesEditionDTO: public.Editions[index],
			EventID: string(edition.EventID)}
	}
	for index, total := range value.Series.Totals {
		result.Standings[index] = api4competios.SeriesStandingDTO{ParticipantID: string(total.ParticipantID),
			Points: total.Points}
	}
	return result, nil
}

func mapSeriesEdition(value competios.SeriesEditionAttachment) (api4competios.SeriesEditionDTO, error) {
	segments := value.RouteSegments()
	if value.CanonicalPath == "" || len(segments) == 0 {
		return api4competios.SeriesEditionDTO{}, api4competios.ErrInvalid
	}
	result := api4competios.SeriesEditionDTO{CanonicalPath: value.CanonicalPath,
		SupersededPath: value.SupersededPath, PathSegments: segments,
		TotalsDisposition: string(value.Contribution.Disposition)}
	if value.Season != nil {
		result.SeasonKey, result.SeasonLabel = value.Season.Key, value.Season.Label
	}
	return result, nil
}

// mapSeriesMutation answers one conversion with both aggregates it touched, so
// the desk can redraw the Event at its new recurring address without a second
// round trip. The Series is projected from its whole workspace rather than from
// the one edition just attached: a Series page that listed only the newest
// edition would be a partial answer wearing a complete one's shape.
func mapSeriesMutation(workspace competios.SeriesWorkspace, outcome competios.SeriesMutationOutcome) (api4competios.EventSeriesMutationDTO, error) {
	series, err := mapManageEventSeries(workspace)
	if err != nil {
		return api4competios.EventSeriesMutationDTO{}, err
	}
	event, err := mapManageEvent(outcome.Event)
	if err != nil {
		return api4competios.EventSeriesMutationDTO{}, err
	}
	return api4competios.EventSeriesMutationDTO{Series: series, Event: event, Replayed: outcome.Replayed}, nil
}
