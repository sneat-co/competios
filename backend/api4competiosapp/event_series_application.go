package api4competiosapp

import (
	"context"
	"strings"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

var _ api4competios.EventSeriesApplication = (*Application)(nil)

// SeriesScoringPolicies is a read of the published Competios-owned catalogue
// the conversion form offers. A Series binds one of these once and can never
// reselect it, so the browser only ever sees definitions, never a mutation.
func (a *Application) SeriesScoringPolicies(_ context.Context) ([]api4competios.SeriesScoringPolicyDTO, error) {
	if a.eventSeries == nil {
		return nil, api4competios.ErrInvalid
	}
	values := a.eventSeries.SeriesScoringPolicies()
	result := make([]api4competios.SeriesScoringPolicyDTO, len(values))
	for index, value := range values {
		result[index] = api4competios.SeriesScoringPolicyDTO{PolicyID: string(value.PolicyID),
			Version: value.Version, PlacementPoints: append([]int64(nil), value.PlacementPoints...)}
	}
	return result, nil
}

func (a *Application) PublicEventSeries(ctx context.Context, slug string) (api4competios.EventSeriesDTO, error) {
	if a.eventSeries == nil {
		return api4competios.EventSeriesDTO{}, api4competios.ErrInvalid
	}
	value, err := a.eventSeries.PublicSeries(ctx, competios.SeriesCanonicalPath(slug))
	if err != nil {
		return api4competios.EventSeriesDTO{}, mapError(err)
	}
	return mapPublicEventSeries(value)
}

func (a *Application) OrganiserEventSeries(ctx context.Context, principal api4competios.Principal, seriesSpaceID string) (api4competios.EventSeriesManageDTO, error) {
	if a.eventSeries == nil {
		return api4competios.EventSeriesManageDTO{}, api4competios.ErrInvalid
	}
	value, err := a.eventSeries.OrganiserSeries(ctx, eventCaller(principal), competios.SeriesSpaceID(seriesSpaceID))
	if err != nil {
		return api4competios.EventSeriesManageDTO{}, mapError(err)
	}
	return mapManageEventSeries(value)
}

// CreateSeriesFromEvent is the primary organiser action on a completed one-off
// Event page: use this Event as edition one of a new Series. The Series Space
// that keys the result is allocated by the trusted boundary, never accepted
// from the browser.
func (a *Application) CreateSeriesFromEvent(ctx context.Context, principal api4competios.Principal, command api4competios.CreateSeriesFromEventCommand) (api4competios.EventSeriesMutationDTO, error) {
	if a.eventSeries == nil {
		return api4competios.EventSeriesMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.eventSeries.CreateSeriesFromEvent(ctx, eventCaller(principal), competios.CreateSeriesFromEventCommand{
		CommandID: command.IdempotencyKey, EventID: competios.EventID(command.EventID),
		ExpectedEventVersion: command.ExpectedEventVersion, Slug: command.Slug, Name: command.Name,
		ScoringPolicyID:      competios.SeriesScoringPolicyID(command.ScoringPolicyID),
		ScoringPolicyVersion: command.ScoringPolicyVersion, Edition: mapSeriesEditionInput(command.Edition)})
	if err != nil {
		return api4competios.EventSeriesMutationDTO{}, mapError(err)
	}
	return a.seriesMutation(ctx, principal, outcome)
}

// AddEventToSeries attaches a completed one-off Event to a Series that already
// exists. It carries no scoring policy: the target Series's bound policy
// governs, and this edition's own delta is excluded from its totals forever.
func (a *Application) AddEventToSeries(ctx context.Context, principal api4competios.Principal, command api4competios.AddEventToSeriesCommand) (api4competios.EventSeriesMutationDTO, error) {
	if a.eventSeries == nil {
		return api4competios.EventSeriesMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.eventSeries.AddEventToSeries(ctx, eventCaller(principal), competios.AddEventToSeriesCommand{
		CommandID: command.IdempotencyKey, SeriesSpaceID: competios.SeriesSpaceID(command.SeriesSpaceID),
		ExpectedSeriesVersion: command.ExpectedSeriesVersion, EventID: competios.EventID(command.EventID),
		ExpectedEventVersion: command.ExpectedEventVersion, Edition: mapSeriesEditionInput(command.Edition)})
	if err != nil {
		return api4competios.EventSeriesMutationDTO{}, mapError(err)
	}
	return a.seriesMutation(ctx, principal, outcome)
}

// seriesMutation reads the Series back under the caller's own authority so the
// answer carries every edition, not only the one this command attached.
func (a *Application) seriesMutation(ctx context.Context, principal api4competios.Principal, outcome competios.SeriesMutationOutcome) (api4competios.EventSeriesMutationDTO, error) {
	workspace, err := a.eventSeries.OrganiserSeries(ctx, eventCaller(principal), outcome.Series.SeriesSpaceID)
	if err != nil {
		return api4competios.EventSeriesMutationDTO{}, mapError(err)
	}
	return mapSeriesMutation(workspace, outcome)
}

// mapSeriesEditionInput turns the browser's one choice into the domain's two
// mutually exclusive representations. A named season carries the segments that
// spell its address; with no season the segments stand alone. Neither side is
// invented here — an empty choice stays empty and the domain refuses it.
func mapSeriesEditionInput(input api4competios.SeriesEditionRouteInput) competios.SeriesEditionRouteInput {
	segments := append([]string(nil), input.PathSegments...)
	if strings.TrimSpace(input.SeasonKey) == "" {
		return competios.SeriesEditionRouteInput{PathSegments: segments}
	}
	return competios.SeriesEditionRouteInput{Season: &competios.EventSeason{Key: input.SeasonKey,
		Label: input.SeasonLabel, PathSegments: segments}}
}
